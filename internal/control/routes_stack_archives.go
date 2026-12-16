package control

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (s *Server) handleExportStackArchive(w http.ResponseWriter, r *http.Request) {
	contentType, extension, err := compose.StackArchiveCompression(r.URL.Query().Get("compression"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	id := chi.URLParam(r, "id")
	stack, err := s.store.GetStack(r.Context(), id)
	if err != nil {
		writeError(w, 404, "stack not found")
		return
	}
	if s.cfg.LocalNodeID != "" && stack.PrimaryNodeID != s.cfg.LocalNodeID {
		writeError(w, 409, "export through the stack owner")
		return
	}
	if stack.ZFSDataset != "floatlab/"+stack.Name || archiveReservedName(stack.Name) {
		writeError(w, 409, "export requires a managed stack dataset")
		return
	}
	// Reserve the same persistent lane as mutations, so start/delete cannot race the export.
	now := time.Now().UTC()
	op := operation.Operation{ID: uuid.NewString(), StackID: id, Action: "export", Actor: actor(r), State: "running", Checkpoint: "archiving", CreatedAt: now, UpdatedAt: now}
	if err := s.ops.Create(r.Context(), op); err != nil {
		writeError(w, 409, "stack already has an active operation")
		return
	}
	succeeded := false
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		state, message := "failed", "archive export did not complete"
		if succeeded {
			state, message = "succeeded", ""
		}
		_ = s.ops.Update(ctx, op.ID, state, state, message)
	}()
	instance, ok := s.raft.FSM().State(id)
	if !ok || (!run.IsStopped(instance.State) && instance.State != run.StateTerminated) {
		writeError(w, 409, "stop the stack before exporting its data")
		return
	}
	raw, err := s.hosts.Execute(r.Context(), stack.PrimaryNodeID, "docker.list", ipc.DockerListPayload{StackID: id})
	var containers ipc.DockerListResult
	if err != nil || json.Unmarshal(raw, &containers) != nil {
		writeError(w, 503, "cannot verify that stack containers are stopped")
		return
	}
	for _, container := range containers.Containers {
		if container.State == "running" || container.State == "restarting" || container.State == "paused" {
			writeError(w, 409, "stop all stack containers before exporting")
			return
		}
	}
	source, err := compose.PortableArchiveSource(stack.ComposeYAML, stack.Name)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	meta := compose.StackArchiveMetadata{ExportedAt: now, StackID: stack.ID, StackName: stack.Name, SourceNode: stack.PrimaryNodeID, SourceDataset: stack.ZFSDataset}
	addresses, err := s.db.Query(r.Context(), rqlite.Statement{SQL: `SELECT COALESCE(stack_ip,''),COALESCE(network_pool,'') FROM stack_runtime WHERE stack_id=?`, Params: []any{id}})
	if err != nil {
		writeError(w, 503, "cannot read stack network metadata")
		return
	}
	if len(addresses.Values) != 0 {
		if address := str(addresses.Values[0][0]); address != "" {
			meta.Addresses = []string{address}
		}
		meta.NetworkPool = str(addresses.Values[0][1])
	}
	if err := os.MkdirAll("/floatlab", 0755); err != nil {
		writeError(w, 503, "archive storage unavailable")
		return
	}
	archive, err := os.CreateTemp("/floatlab", ".archive-export-*")
	if err != nil {
		writeError(w, 503, "cannot stage archive")
		return
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	if err := compose.WriteStackArchive(r.Context(), archive, "/"+stack.ZFSDataset, source, r.URL.Query().Get("compression"), meta); err != nil {
		writeError(w, 409, err.Error())
		return
	}
	info, err := archive.Stat()
	if err != nil {
		writeError(w, 503, "cannot read completed archive")
		return
	}
	if info.Size() > compose.MaxStackArchiveBytes {
		writeError(w, 409, "compressed stack archive exceeds 1 TiB")
		return
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		writeError(w, 503, "cannot read completed archive")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s%s"`, stack.Name, extension))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", fmt.Sprint(info.Size()))
	_, err = io.Copy(w, archive)
	succeeded = err == nil
}

func archiveReservedName(name string) bool {
	return name == "system" || name == "backups" || name == "restores" || name == "os" || name == "floatlab-config" || name == "floatlab-stats" || name == "floatlab-logs"
}

func (s *Server) handleImportStackArchive(w http.ResponseWriter, r *http.Request) {
	name, err := compose.Slug(r.URL.Query().Get("name"))
	if err != nil || archiveReservedName(name) {
		writeError(w, 400, "choose a valid non-reserved stack name")
		return
	}
	node := s.cfg.LocalNodeID
	if node == "" {
		writeError(w, 503, "local execution node unavailable")
		return
	}
	if _, err := s.store.GetNode(r.Context(), node); err != nil {
		writeError(w, 503, "local execution node is not registered")
		return
	}
	s.moveNames.Lock()
	defer s.moveNames.Unlock()
	rows, err := s.db.Query(r.Context(), rqlite.Statement{SQL: `SELECT name FROM stacks WHERE name=? UNION ALL SELECT name FROM workload_move_reservations WHERE name=? LIMIT 1`, Params: []any{name, name}})
	if err != nil {
		writeError(w, 503, "cannot check destination name")
		return
	}
	if len(rows.Values) != 0 {
		writeError(w, 409, "stack name is already in use or reserved")
		return
	}
	raw, err := s.hosts.Execute(r.Context(), node, "fs.dataset.list", ipc.DatasetListPayload{Parent: "floatlab"})
	var datasets ipc.DatasetListResult
	if err != nil || json.Unmarshal(raw, &datasets) != nil {
		writeError(w, 503, "cannot check destination datasets")
		return
	}
	dataset := "floatlab/" + name
	for _, existing := range datasets.Datasets {
		if existing.Name == dataset || strings.HasPrefix(existing.Name, dataset+"/") {
			writeError(w, 409, "destination dataset already exists")
			return
		}
	}
	if _, err := os.Lstat("/" + dataset); !os.IsNotExist(err) {
		writeError(w, 409, "destination path already exists or is inaccessible")
		return
	}
	if err := os.MkdirAll("/floatlab", 0755); err != nil {
		writeError(w, 503, "archive storage unavailable")
		return
	}
	staging, err := os.MkdirTemp("/floatlab", ".archive-import-*")
	if err != nil {
		writeError(w, 503, "cannot stage import")
		return
	}
	queued := false
	defer func() {
		if !queued {
			_ = os.RemoveAll(staging)
		}
	}()
	if _, err := compose.ExtractStackArchive(r.Context(), r.Body, staging); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	data, err := os.ReadFile(filepath.Join(staging, "docker-compose.yml"))
	if err != nil {
		writeError(w, 400, "cannot read archive Compose")
		return
	}
	destination, err := s.store.GetNode(r.Context(), node)
	if err != nil {
		writeError(w, 409, "unknown destination node")
		return
	}
	source, err := compose.RemapArchiveSource(string(data), name, destination.Name, r.URL.Query().Get("network_pool"))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if spec, err := compose.ParseLifecycleAt(source, name, staging); err != nil {
		writeError(w, 400, err.Error())
		return
	} else if _, err = spec.PrivatePorts(); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	// Staging is private, and the durable task will only publish this validated source after data is copied.
	if err := os.Remove(filepath.Join(staging, "docker-compose.yml")); err != nil {
		writeError(w, 503, "cannot prepare imported project")
		return
	}
	now := time.Now().UTC()
	stack := &config.Stack{ID: uuid.NewString(), Name: name, PrimaryNodeID: node, ZFSDataset: dataset, ComposeYAML: source, FailoverMode: "manual", CreatedAt: now, UpdatedAt: now}
	opID := operationID(r.Context())
	if err := s.reservePrivate(r.Context(), stack.ID); err != nil {
		writeError(w, 503, err.Error())
		return
	}
	payload := worker.StackArchiveImportPayload{OperationID: opID, StackID: stack.ID, NodeID: node, Dataset: dataset, Staging: staging}
	if err := s.db.Execute(r.Context(), []rqlite.Statement{
		config.StackInsert(stack),
		{SQL: `UPDATE operations SET stack_id=?,action='create',checkpoint='archive-queued' WHERE id=?`, Params: []any{stack.ID, opID}},
		worker.TaskInsert("archive-import-"+opID, worker.TaskStackArchiveImport, stack.ID, payload),
	}); err != nil {
		writeError(w, 409, "cannot reserve imported stack")
		return
	}
	queued = true
	writeJSON(w, 202, map[string]string{"operation_id": opID, "stack_id": stack.ID, "status": "pending"})
}
