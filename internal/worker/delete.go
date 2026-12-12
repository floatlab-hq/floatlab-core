package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
)

func StackRemovalAllowed(state run.State, purge bool) bool {
	switch state {
	case run.StateRunningPrimary, run.StateRunningBackup, run.StateExited, run.StateFailing, run.StateFailed,
		run.StateIdle, run.StateStopping, run.StateStopped, run.StateTerminating, run.StateTerminated:
		return true
	case run.StatePurging, run.StatePurged:
		return purge
	default:
		return false
	}
}

func (w *Worker) handleStackDelete(ctx context.Context, raw json.RawMessage) error {
	var p StackDeletePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if w.operationDone(ctx, p.OperationID) {
		return nil
	}
	stack, err := w.store.CatalogStack(ctx, p.StackID)
	if err != nil && !errors.Is(err, config.ErrStackNotFound) {
		return err
	}
	if stack != nil {
		if p.DatasetPath != stack.ZFSDataset || (p.PrimaryNodeID != "" && p.PrimaryNodeID != stack.PrimaryNodeID) {
			return fmt.Errorf("stack storage placement changed before removal")
		}
		p.PrimaryNodeID = stack.PrimaryNodeID
		if p.PrimaryNodeID != "" && p.NodeID != p.PrimaryNodeID && p.NodeID != stack.BackupNodeID {
			return fmt.Errorf("stack execution placement changed before removal")
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		instance, ok := w.raft.FSM().State(p.StackID)
		if !ok {
			instance = &run.StackInstance{ID: p.StackID, State: run.StateIdle}
		}
		if stack == nil && instance.State != run.StatePurged {
			return config.ErrStackNotFound
		}
		if !StackRemovalAllowed(instance.State, p.Purge) {
			return fmt.Errorf("stack removal cannot proceed from %s", instance.State)
		}
		var event run.Event
		switch instance.State {
		case run.StateRunningPrimary, run.StateRunningBackup, run.StateExited, run.StateFailing, run.StateFailed, run.StateIdle:
			event = run.EventStopStack
		case run.StateStopping:
			if err := w.ops.Update(ctx, p.OperationID, "running", "stopping", ""); err != nil {
				return err
			}
			if _, err := w.pool.Execute(ctx, p.NodeID, "compose.stop", ipc.DockerListPayload{StackID: p.StackID}); err != nil {
				return err
			}
			event = run.EventStopDone
		case run.StateStopped:
			event = run.EventTerminateStack
		case run.StateTerminating:
			if err := w.ops.Update(ctx, p.OperationID, "running", "terminating", ""); err != nil {
				return err
			}
			if err := w.terminateStack(ctx, p); err != nil {
				return err
			}
			event = run.EventTerminateDone
		case run.StateTerminated:
			if !p.Purge {
				return w.finishStackRemoval(ctx, p, "Terminate")
			}
			event = run.EventPurgeStack
		case run.StatePurging:
			if err := w.ops.Update(ctx, p.OperationID, "running", "purging", ""); err != nil {
				return err
			}
			if err := w.purgeStackDatasets(ctx, p); err != nil {
				return err
			}
			event = run.EventPurgeDone
		case run.StatePurged:
			if err := w.store.DeleteStack(ctx, p.StackID); err != nil {
				return err
			}
			return w.finishStackRemoval(ctx, p, "Purge")
		}
		next, err := run.New().Apply(ctx, instance, event)
		if err != nil {
			return err
		}
		if err := w.raft.Apply(run.StackStateChanged{
			StackID: p.StackID, From: instance.State, ExpectedUpdatedAt: instance.UpdatedAt,
			To: next.State, Event: event, Timestamp: next.UpdatedAt, NodeID: p.NodeID,
		}, 10*time.Second); err != nil {
			return err
		}
	}
}

func (w *Worker) terminateStack(ctx context.Context, p StackDeletePayload) error {
	if _, err := w.pool.Execute(ctx, p.NodeID, "compose.down", ipc.ComposeDownPayload{
		StackID: p.StackID, DatasetPath: p.DatasetPath, ProjectOnly: true, RemoveVolumes: true,
	}); err != nil {
		return err
	}
	if _, err := w.pool.Execute(ctx, p.NodeID, "net.veth.delete", ipc.VethPayload{StackID: p.StackID, HostName: vethName("flh", p.StackID)}); err != nil {
		return err
	}
	return ipam.RemoveStackIPv4(ctx, w.db, w.pool, p.StackID, p.NodeID)
}

func (w *Worker) purgeStackDatasets(ctx context.Context, p StackDeletePayload) error {
	if _, err := compose.ProjectSourcePath(p.DatasetPath); err != nil {
		return err
	}
	pool, project, ok := strings.Cut(p.DatasetPath, "/")
	if !ok || strings.Contains(project, "/") || (pool == "floatlab" && (project == "system" || project == "backups" || project == "restores" || project == "os")) {
		return fmt.Errorf("invalid project dataset for purge %q", p.DatasetPath)
	}
	targets, err := w.store.BackupTargets(ctx, p.StackID)
	if err != nil {
		return err
	}
	for _, target := range targets {
		if !target.Enabled {
			continue
		}
		if err := w.store.RemoveBackupTarget(ctx, p.StackID, target.Dataset, target.NodeID); err != nil {
			return err
		}
	}
	if len(targets) > 0 {
		targets, err = w.store.BackupTargets(ctx, p.StackID)
		if err != nil {
			return err
		}
		for _, target := range targets {
			if target.CleanupPending {
				if err := w.cleanupBackupTarget(ctx, target); err != nil {
					return err
				}
			}
		}
	}
	operations, err := w.db.Query(ctx, rqlite.Statement{SQL: `SELECT id FROM operations WHERE stack_id=? ORDER BY created_at DESC, id`, Params: []any{p.StackID}})
	if err != nil {
		return err
	}
	// Promoted restores leave sibling clones that can depend on the active tree.
	var siblings []string
	for _, row := range operations.Values {
		operationID, ok := row[0].(string)
		if !ok || operationID == "" {
			return fmt.Errorf("purge: invalid recovery operation identity")
		}
		for _, kind := range []string{"recovery", "restore"} {
			siblings = append(siblings, p.DatasetPath+"-"+kind+"-"+operationID)
		}
	}
	nodes := []string{p.NodeID}
	if p.PrimaryNodeID != "" && p.PrimaryNodeID != p.NodeID {
		nodes = append(nodes, p.PrimaryNodeID)
	}
	for _, node := range nodes {
		if err := w.destroyStackTree(ctx, node, p.DatasetPath, siblings); err != nil {
			return fmt.Errorf("purge stack storage on %s: %w", node, err)
		}
	}
	return w.db.Execute(ctx, []rqlite.Statement{{SQL: `DELETE FROM stack_runtime WHERE stack_id=?`, Params: []any{p.StackID}}})
}

func (w *Worker) destroyStackTree(ctx context.Context, node, root string, siblings []string) error {
	for pending := siblings; len(pending) > 0; {
		var blocked []string
		var firstErr error
		for _, dataset := range pending {
			if _, err := w.pool.Execute(ctx, node, "fs.dataset.destroy", ipc.DatasetDestroyPayload{Dataset: dataset, Recursive: true}); err != nil {
				blocked = append(blocked, dataset)
				if firstErr == nil {
					firstErr = err
				}
			}
		}
		if len(blocked) == len(pending) {
			return firstErr
		}
		pending = blocked
	}
	_, err := w.pool.Execute(ctx, node, "fs.dataset.destroy", ipc.DatasetDestroyPayload{Dataset: root, Recursive: true})
	return err
}

func (w *Worker) finishStackRemoval(ctx context.Context, p StackDeletePayload, action string) error {
	_ = operation.RecordEvent(ctx, w.db, operation.Event{StackID: p.StackID, Type: action, Outcome: "succeeded", OperationID: p.OperationID, Actor: p.Actor})
	return w.ops.Update(ctx, p.OperationID, "succeeded", "succeeded", "")
}
