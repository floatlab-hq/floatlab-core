package control

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/go-chi/chi/v5"
)

func registerRecoveryRoutes(r chi.Router, s *Server) {
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdminJWT)
		r.Use(s.routeWorkloadOwner)
		r.Use(s.idempotency)
		r.Get("/stacks/{id}/recovery", s.handleDeploymentRecovery)
		r.Post("/stacks/{id}/recovery", s.handleDeploymentRecovery)
	})
}

type recoveryDataset struct {
	Name       string `json:"name"`
	Mountpoint string `json:"mountpoint"`
	Action     string `json:"action"`
	CreatedAt  string `json:"created_at,omitempty"`
}

type recoveryPreview struct {
	StackID      string            `json:"stack_id"`
	Name         string            `json:"name"`
	NodeID       string            `json:"node_id"`
	FailedDuring run.State         `json:"failed_during"`
	Datasets     []recoveryDataset `json:"datasets"`
	Blockers     []string          `json:"blockers"`
	Token        string            `json:"token"`
}

// Only the catalogued project's own tree can be snapshotted and reused.
// A foreign dataset mounted inside it is a blocker, never a repair target.
func (p *recoveryPreview) inspectStorage(root string, mounts map[string]compose.Mount, result ipc.DatasetListResult) {
	expected := map[string]bool{root: true}
	for name := range mounts {
		expected[name] = true
	}
	for _, ds := range result.Datasets {
		if ds.Name != root && !strings.HasPrefix(ds.Name, root+"/") {
			if ds.Mountpoint == "/"+root || strings.HasPrefix(ds.Mountpoint, "/"+root+"/") {
				p.Blockers = append(p.Blockers, "Another dataset occupies "+ds.Mountpoint+". Resolve the mount conflict before retrying.")
			}
			continue
		}
		action := "retain"
		if expected[ds.Name] {
			action = "reuse"
			delete(expected, ds.Name)
		}
		if ds.Mountpoint != "/"+ds.Name {
			action = "blocked"
			p.Blockers = append(p.Blockers, "Unexpected mountpoint for "+ds.Name+". Expected /"+ds.Name+".")
		}
		p.Datasets = append(p.Datasets, recoveryDataset{ds.Name, ds.Mountpoint, action, ds.CreatedAt})
	}
	for name := range expected {
		action := "create"
		if name == root || p.FailedDuring == run.StateStarting {
			action = "blocked"
			p.Blockers = append(p.Blockers, "Missing retained dataset "+name+". Check storage before retrying.")
		}
		p.Datasets = append(p.Datasets, recoveryDataset{name, "/" + name, action, ""})
	}
	slices.SortFunc(p.Datasets, func(a, b recoveryDataset) int { return strings.Compare(a.Name, b.Name) })
	slices.Sort(p.Blockers)
}

func (s *Server) handleDeploymentRecovery(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	var confirmation struct {
		Token string `json:"token"`
		Name  string `json:"confirm_name"`
	}
	if r.Method == http.MethodPost {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&confirmation) != nil || decoder.Decode(new(any)) != io.EOF || len(confirmation.Token) != 64 || confirmation.Name == "" {
			writeError(w, 400, "supply the preview token and exact app name")
			return
		}
	}
	stack, err := s.store.GetStack(ctx, id)
	if errors.Is(err, config.ErrStackNotFound) {
		writeError(w, 404, "app not found")
		return
	}
	if err != nil {
		writeError(w, 409, "cannot read the saved project")
		return
	}
	inst, ok := s.raft.FSM().State(id)
	if !ok || inst.State != run.StateFailed || (inst.PreviousState != run.StateAdding && inst.PreviousState != run.StateProvisioning && inst.PreviousState != run.StateStarting) {
		writeError(w, 409, "recovery requires a failed installation or startup")
		return
	}
	if stack.PrimaryNodeID == "" || stack.ZFSDataset != "floatlab/"+stack.Name ||
		(s.peerWorkloads != nil && stack.PrimaryNodeID != s.cfg.LocalNodeID) ||
		(inst.NodeID != "" && inst.NodeID != stack.PrimaryNodeID) {
		writeError(w, 409, "cannot verify primary storage ownership")
		return
	}
	spec, err := compose.ParseLifecycle(stack.ComposeYAML, stack.Name)
	if err != nil || spec.Name != stack.Name || spec.ValidateDeployment() != nil {
		writeError(w, 409, "validate and correct the saved Compose project before retrying")
		return
	}
	preview := recoveryPreview{StackID: id, Name: stack.Name, NodeID: stack.PrimaryNodeID, FailedDuring: inst.PreviousState, Blockers: []string{}}
	// POST already owns the stack's operation slot via idempotency.
	if r.Method == http.MethodGet {
		active, err := s.ops.ActiveForStack(ctx, id)
		if err != nil {
			writeError(w, 500, "cannot check active operations")
			return
		}
		if active != nil {
			preview.Blockers = append(preview.Blockers, "Another operation is active. Check Activity and inspect again when it finishes.")
		}
	}
	tasks, err := s.db.Query(ctx, rqlite.Statement{SQL: `SELECT id FROM tasks WHERE stack_id=? AND type IN (?,?) AND state!='done' LIMIT 1`, Params: []any{id, worker.TaskBackupRestore, worker.TaskStackArchiveImport}})
	if err != nil {
		writeError(w, 500, "cannot check restore status")
		return
	}
	if len(tasks.Values) > 0 {
		preview.Blockers = append(preview.Blockers, "Import or backup restore is incomplete.")
	}
	if err := s.checkComposeNetwork(ctx, id, stack.PrimaryNodeID, spec); err != nil {
		preview.Blockers = append(preview.Blockers, "Check the network pool on the primary host. "+err.Error())
	}
	raw, err := s.hosts.Execute(ctx, stack.PrimaryNodeID, "fs.dataset.list", ipc.DatasetListPayload{Parent: "floatlab"})
	var result ipc.DatasetListResult
	if err != nil || json.Unmarshal(raw, &result) != nil || result.Datasets == nil {
		writeError(w, 502, "cannot inspect primary datasets")
		return
	}
	preview.inspectStorage(stack.ZFSDataset, spec.Mounts, result)
	fingerprint, _ := json.Marshal([]any{preview, inst.UpdatedAt, stack.UpdatedAt, stack.BackupNodeID, stack.ComposeYAML})
	preview.Token = fmt.Sprintf("%x", sha256.Sum256(fingerprint))
	if r.Method == http.MethodGet {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, preview)
		return
	}
	if len(preview.Blockers) > 0 || confirmation.Name != stack.Name || confirmation.Token != preview.Token {
		writeError(w, 409, "recovery blocked or preview changed. Inspect again and confirm the app name.")
		return
	}
	event := run.EventAddStack
	if inst.PreviousState == run.StateStarting {
		event = run.EventStartStack
	}
	next, err := s.sm.Apply(ctx, inst, event)
	if err != nil {
		writeError(w, 409, err.Error())
		return
	}
	op := operationID(ctx)
	snapshot := "recovery-" + op
	raw, err = s.hosts.Execute(ctx, stack.PrimaryNodeID, "fs.snapshot.create", ipc.SnapshotCreatePayload{
		Dataset: stack.ZFSDataset, Name: snapshot, Recursive: true,
		Properties: map[string]string{"floatlab:operation-id": op, "floatlab:purpose": "deployment-recovery"},
	})
	var receipt struct {
		Snapshot string `json:"snapshot"`
	}
	if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Snapshot != stack.ZFSDataset+"@"+snapshot {
		writeError(w, 502, "could not confirm the safety snapshot. Deployment was not retried.")
		return
	}
	err = s.raft.Apply(run.StackStateChanged{StackID: id, NodeID: stack.PrimaryNodeID, From: inst.State, ExpectedUpdatedAt: inst.UpdatedAt, To: next.State, Event: event, Timestamp: time.Now().UTC()}, 10*time.Second)
	if err != nil {
		writeError(w, 409, "could not confirm retry after snapshot "+snapshot+". Check app activity.")
		return
	}
	writeJSON(w, 202, map[string]string{"snapshot": snapshot, "state": string(next.State)})
}
