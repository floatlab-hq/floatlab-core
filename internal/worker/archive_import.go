package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/run"
)

func (w *Worker) handleStackArchiveImport(ctx context.Context, raw json.RawMessage) error {
	var p StackArchiveImportPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	stack, err := w.store.GetStack(ctx, p.StackID)
	if err != nil {
		return err
	}
	if p.OperationID == "" || p.Dataset != "floatlab/"+stack.Name || stack.PrimaryNodeID != p.NodeID || stack.ZFSDataset != p.Dataset || filepath.Dir(p.Staging) != "/floatlab" || !strings.HasPrefix(filepath.Base(p.Staging), ".archive-import-") {
		return fmt.Errorf("invalid archive import ownership")
	}
	return w.importArchiveProject(ctx, p, "/"+p.Dataset)
}

func (w *Worker) importArchiveProject(ctx context.Context, p StackArchiveImportPayload, root string) error {
	// Once provisioning has started, its ordinary replay owns the mounted data.
	if _, exists := w.raft.FSM().State(p.StackID); exists {
		return os.RemoveAll(p.Staging)
	}
	// Hostd sets ownership in the same ZFS create command and checks it on every retry.
	raw, err := w.pool.Execute(ctx, p.NodeID, "fs.dataset.create", ipc.DatasetCreatePayload{Dataset: p.Dataset, BlockSize: "32K", Compression: "lz4", ArchiveImportID: p.OperationID})
	if err != nil {
		return err
	}
	var created struct {
		ArchiveImportID string `json:"archive_import_id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.ArchiveImportID != p.OperationID {
		return fmt.Errorf("hostd did not confirm atomic archive ownership; update the target host daemon")
	}
	if err := compose.CopyProject(p.Staging, root); err != nil {
		return fmt.Errorf("copy imported data: %w", err)
	}
	if err := w.ops.Update(ctx, p.OperationID, "running", "archive-provisioning", ""); err != nil {
		return err
	}
	if err := w.raft.Apply(run.StackStateChanged{StackID: p.StackID, From: run.StateIdle, To: run.StateProvisioning, Event: run.EventCreateStack, Timestamp: time.Now().UTC(), NodeID: p.NodeID}, 10*time.Second); err != nil {
		return err
	}
	return os.RemoveAll(p.Staging)
}

func cleanupArchiveStaging(directory string) error {
	if filepath.Dir(directory) != "/floatlab" || !strings.HasPrefix(filepath.Base(directory), ".archive-import-") {
		return fmt.Errorf("invalid archive staging path")
	}
	return os.RemoveAll(directory)
}
