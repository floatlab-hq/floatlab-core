package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/monitoring"
	"github.com/floatlab/floatlab-core/pkg/notify"
	"github.com/floatlab/floatlab-core/pkg/operation"
	raftpkg "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/floatlab/floatlab-core/pkg/store"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	pollInterval  = 5 * time.Second
	maxAttempts   = 5
	backoffFactor = 60 // attempt N waits N*backoffFactor seconds
)

// Handler processes a single task payload, returning an error to trigger retry.
type Handler func(ctx context.Context, payload json.RawMessage) error

var ErrMoveMustResume = errors.New("stack move will retry")

var errScheduledReplicationRetired = errors.New("scheduled replication target changed before completion")
var errScheduledReplicationSnapshotFailed = errors.New("scheduled replication snapshot creation failed")

func (w *Worker) SetStackMoveHandler(handler Handler) {
	w.handlers[TaskStackMove] = handler
}

// Worker polls the rqlite tasks table and dispatches tasks via IPC to hostd.
type Worker struct {
	db                   *rqlite.Client
	store                *config.Store
	pool                 *hostclient.Pool
	workerID             string
	handlers             map[string]Handler
	log                  *zap.Logger
	raft                 *raftpkg.Node
	ops                  *operation.Store
	broker               *notify.Broker
	prepareBackupRestore func(context.Context, ipc.BackupRestorePreparePayload) (ipc.BackupRestorePrepareResult, error)
	commitBackupOwner    func(context.Context, BackupRestorePayload) error
	isLocalWorkloadOwner func(context.Context, string) (bool, error)
}

func (w *Worker) SetWorkloadOwnerCheck(check func(context.Context, string) (bool, error)) {
	w.isLocalWorkloadOwner = check
}

func (w *Worker) SetNotificationBroker(broker *notify.Broker) { w.broker = broker }

func New(db *rqlite.Client, cfgStore *config.Store, pool *hostclient.Pool, raft *raftpkg.Node, log *zap.Logger) *Worker {
	h, _ := os.Hostname()
	w := &Worker{
		db:       db,
		store:    cfgStore,
		pool:     pool,
		workerID: h + "-" + uuid.NewString(),
		handlers: make(map[string]Handler),
		log:      log,
		raft:     raft,
		ops:      operation.NewStore(db),
	}
	w.registerHandlers()
	return w
}

func (w *Worker) registerHandlers() {
	w.handlers[TaskStackArchiveImport] = w.handleStackArchiveImport
	w.handlers[TaskBackupRestore] = w.handleBackupRestore
	w.handlers[TaskSnapshotCreate] = w.handleSnapshotCreate
	w.handlers[TaskSnapshotDelete] = w.handleSnapshotDelete
	w.handlers[TaskReplTrigger] = w.handleReplTrigger
	w.handlers[TaskStackUpgrade] = w.handleStackUpgrade
	w.handlers[TaskStackApply] = w.handleStackApply
	w.handlers[TaskStackRestart] = w.handleStackRestart
	w.handlers[TaskStackApply] = w.handleStackApply
	w.handlers[TaskStackDelete] = w.handleStackDelete
	w.handlers[TaskStackRestore] = w.handleStackRestore
	w.handlers[TaskDatasetRollback] = w.handleDatasetRollback
}

// Run polls for pending tasks on the configured interval until ctx is cancelled.
func (w *Worker) Run(ctx context.Context) error {
	if err := w.db.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE tasks SET state='pending', locked_by=NULL WHERE state='running'`}}); err != nil {
		return fmt.Errorf("worker: recover running tasks: %w", err)
	}
	go w.runBackupCleanup(ctx)
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := w.poll(ctx); err != nil {
				w.log.Error("worker: poll error", zap.Error(err))
			}
		}
	}
}

func (w *Worker) handleStackUpgrade(ctx context.Context, raw json.RawMessage) error {
	var p StackUpgradePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("stack.upgrade: parse: %w", err)
	}
	op, err := w.ops.Get(ctx, p.OperationID)
	if err != nil {
		return fmt.Errorf("stack.upgrade: operation: %w", err)
	}
	if op.State == "succeeded" || op.State == "failed" {
		return nil
	}
	if p.Lifecycle.Timestamp.IsZero() {
		// Older queued jobs already committed their initial transition.
		instance, ok := w.raft.FSM().State(p.StackID)
		if !ok || (instance.State != run.StateUpdating && instance.State != run.StateRollingBack) {
			return fmt.Errorf("legacy upgrade has no active lifecycle")
		}
		event := run.EventUpdateStack
		if instance.State == run.StateRollingBack {
			event = run.EventUpdateFailed
		}
		p.Lifecycle = run.StackStateChanged{StackID: p.StackID, To: instance.State, Event: event, Timestamp: instance.UpdatedAt, NodeID: p.NodeID}
		if err := w.saveUpgrade(ctx, p); err != nil {
			return err
		}
	}
	if p.Lifecycle.Event == run.EventUpdateDone || p.Lifecycle.Event == run.EventRollbackDone || p.Lifecycle.Event == run.EventRollbackFailed {
		if err := w.applyTaskLifecycle(p.Lifecycle); err != nil {
			return err
		}
		return w.finishUpgrade(ctx, p)
	}
	stack, err := w.store.CatalogStack(ctx, p.StackID)
	if err != nil {
		return err
	}
	if p.Candidate != "" && p.Lifecycle.Event == run.EventUpdateStack && op.State == "pending" {
		instance, ok := w.raft.FSM().State(p.StackID)
		started := ok && instance.State == p.Lifecycle.To && instance.UpdatedAt.Equal(p.Lifecycle.Timestamp)
		if !started {
			source, err := w.store.ReadStackCompose(ctx, p.StackID)
			if err != nil {
				return err
			}
			if source != p.OldCompose || p.StartBefore == nil || !time.Now().Before(*p.StartBefore) ||
				!ok || instance.State != p.Lifecycle.From || !instance.UpdatedAt.Equal(p.Lifecycle.ExpectedUpdatedAt) {
				return w.ops.Update(ctx, p.OperationID, "succeeded", "deferred", "")
			}
		}
	}
	newRuntime, err := w.runtimeCompose(ctx, p.StackID, stack.Name, p.NewCompose)
	if err != nil {
		return err
	}
	rollbackCompose := p.OldCompose
	if p.RollbackCompose != "" {
		rollbackCompose = p.RollbackCompose
	}
	oldRuntime, err := w.runtimeCompose(ctx, p.StackID, stack.Name, rollbackCompose)
	if err != nil {
		return err
	}
	snapshot, err := store.AutomatedSnapshotName(op.CreatedAt)
	if err != nil {
		return err
	}
	rollback := func() error {
		if p.Candidate != "" && !p.SnapshotCreated {
			return nil // The old workload is still serving, so there's nothing to restore.
		}
		if p.SnapshotCreated {
			if _, err := w.pool.Execute(ctx, p.NodeID, "compose.down", ipc.ComposeDownPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ProjectOnly: w.store.ProjectComposeEnabled()}); err != nil {
				return err
			}
			if err := w.restoreDatasets(ctx, p.NodeID, p.DatasetPath, snapshot, p.OperationID); err != nil {
				return err
			}
		}
		if err := w.publishCompose(ctx, p.StackID, p.NodeID, p.DatasetPath, rollbackCompose); err != nil {
			return err
		}
		if _, err := w.pool.Execute(ctx, p.NodeID, "compose.up", ipc.ComposeUpPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: oldRuntime}); err != nil {
			return err
		}
		return waitForComposeReady(ctx, w.pool, p.NodeID, p.StackID, oldRuntime, timeout(p.HealthTimeout))
	}
	finishRollback := func() error {
		event := run.EventRollbackDone
		if err := rollback(); err != nil {
			event = run.EventRollbackFailed
			p.Failure += "; rollback: " + err.Error()
		}
		if err := w.advanceUpgrade(ctx, &p, event); err != nil {
			return err
		}
		return w.finishUpgrade(ctx, p)
	}
	fail := func(cause error) error {
		p.Failure = cause.Error()
		if err := w.advanceUpgrade(ctx, &p, run.EventUpdateFailed); err != nil {
			return err
		}
		return finishRollback()
	}
	if err := w.applyTaskLifecycle(p.Lifecycle); err != nil {
		return err
	}
	if p.Lifecycle.To == run.StateRollingBack {
		return finishRollback()
	}

	_ = w.ops.Update(ctx, p.OperationID, "running", "pulling-images", "")
	if _, err := w.pool.Execute(ctx, p.NodeID, "compose.pull", ipc.ComposePullPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: p.NewCompose, Services: p.Services}); err != nil {
		return fail(err)
	}
	_ = w.ops.Update(ctx, p.OperationID, "running", "snapshotting", "")
	if _, err := w.pool.Execute(ctx, p.NodeID, "fs.snapshot.create", ipc.SnapshotCreatePayload{Dataset: p.DatasetPath, Name: snapshot, Recursive: true, Properties: map[string]string{"floatlab:operation-id": p.OperationID, "floatlab:purpose": "upgrade"}}); err != nil {
		return fail(err)
	}
	p.SnapshotCreated = true
	if err := w.saveUpgrade(ctx, p); err != nil {
		return err
	}
	now := time.Now().UTC()
	_ = w.db.Execute(ctx, []rqlite.Statement{
		{SQL: `INSERT OR IGNORE INTO stack_snapshots(id,stack_id,operation_id,zfs_name,kind,created_at) VALUES(?,?,?,?,?,?)`, Params: []interface{}{uuid.NewString(), p.StackID, p.OperationID, snapshot, "pre-upgrade", now}},
		{SQL: `INSERT OR IGNORE INTO recovery_points(id,stack_id,snapshot_id,dataset_path,compose_yaml,created_at) VALUES(?,?,?,?,?,?)`, Params: []interface{}{uuid.NewString(), p.StackID, snapshot, p.DatasetPath, rollbackCompose, now}},
	})
	_ = w.ops.Update(ctx, p.OperationID, "running", "updating-source", "")
	if err := w.publishCompose(ctx, p.StackID, p.NodeID, p.DatasetPath, p.NewCompose); err != nil {
		return fail(err)
	}
	_ = w.ops.Update(ctx, p.OperationID, "running", "reconciling", "")
	if _, err := w.pool.Execute(ctx, p.NodeID, "compose.up", ipc.ComposeUpPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: newRuntime}); err != nil {
		return fail(err)
	}
	if err := waitForComposeReady(ctx, w.pool, p.NodeID, p.StackID, newRuntime, timeout(p.HealthTimeout)); err != nil {
		return fail(err)
	}
	if err := w.advanceUpgrade(ctx, &p, run.EventUpdateDone); err != nil {
		return err
	}
	return w.finishUpgrade(ctx, p)
}

func (w *Worker) handleStackRestart(ctx context.Context, raw json.RawMessage) error {
	var p StackRestartPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if w.operationDone(ctx, p.OperationID) {
		return nil
	}
	_ = w.ops.Update(ctx, p.OperationID, "running", "stopping", "")
	if _, err := w.pool.Execute(ctx, p.NodeID, "compose.down", ipc.ComposeDownPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ProjectOnly: w.store.ProjectComposeEnabled()}); err != nil {
		return err
	}
	_ = w.ops.Update(ctx, p.OperationID, "running", "starting", "")
	if _, err := w.pool.Execute(ctx, p.NodeID, "compose.up", ipc.ComposeUpPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: p.ComposeFile}); err != nil {
		return err
	}
	if err := waitForComposeReady(ctx, w.pool, p.NodeID, p.StackID, p.ComposeFile, timeout(p.HealthTimeout)); err != nil {
		return err
	}
	_ = operation.RecordEvent(ctx, w.db, operation.Event{StackID: p.StackID, Type: "Restart", Outcome: "succeeded", OperationID: p.OperationID, Actor: p.Actor})
	return w.ops.Update(ctx, p.OperationID, "succeeded", "succeeded", "")
}

func (w *Worker) handleStackDelete(ctx context.Context, raw json.RawMessage) error {
	var p StackDeletePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if w.operationDone(ctx, p.OperationID) {
		return nil
	}
	_ = w.ops.Update(ctx, p.OperationID, "running", "compose-down", "")
	if _, err := w.pool.Execute(ctx, p.NodeID, "compose.down", ipc.ComposeDownPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ProjectOnly: w.store.ProjectComposeEnabled()}); err != nil {
		return err
	}
	_ = w.ops.Update(ctx, p.OperationID, "running", "network-release", "")
	if _, err := w.pool.Execute(ctx, p.NodeID, "net.veth.delete", ipc.VethPayload{StackID: p.StackID, HostName: vethName("flh", p.StackID)}); err != nil {
		return err
	}
	if service, ok, err := ipam.StackService(ctx, w.db, p.StackID); err != nil {
		return err
	} else if ok {
		if _, err = w.pool.Execute(ctx, p.NodeID, "net.service.del", service); err != nil {
			return err
		}
	}
	if err := ipam.ReleaseIPv4(ctx, w.db, p.StackID); err != nil {
		return err
	}
	if p.Purge {
		_ = w.ops.Update(ctx, p.OperationID, "running", "purging", "")
		operations, err := w.db.Query(ctx, rqlite.Statement{SQL: `SELECT id FROM operations WHERE stack_id=? ORDER BY created_at DESC, id`, Params: []interface{}{p.StackID}})
		if err != nil {
			return err
		}
		// Promoted restores leave sibling clones that depend on the active tree.
		var pending []string
		for _, row := range operations.Values {
			operationID, ok := row[0].(string)
			if !ok || operationID == "" {
				return fmt.Errorf("purge: invalid recovery operation identity")
			}
			for _, kind := range []string{"recovery", "restore"} {
				pending = append(pending, p.DatasetPath+"-"+kind+"-"+operationID)
			}
		}
		for len(pending) > 0 {
			var blocked []string
			var firstErr error
			for _, dataset := range pending {
				if _, err := w.pool.Execute(ctx, p.NodeID, "fs.dataset.destroy", ipc.DatasetDestroyPayload{Dataset: dataset, Recursive: true}); err != nil {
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
		if _, err := w.pool.Execute(ctx, p.NodeID, "fs.dataset.destroy", ipc.DatasetDestroyPayload{Dataset: p.DatasetPath, Recursive: true}); err != nil {
			return err
		}
	}
	if err := w.store.DeleteStack(ctx, p.StackID); err != nil {
		return err
	}
	_ = operation.RecordEvent(ctx, w.db, operation.Event{StackID: p.StackID, Type: "Delete", Outcome: "succeeded", OperationID: p.OperationID, Actor: p.Actor})
	return w.ops.Update(ctx, p.OperationID, "succeeded", "succeeded", "")
}

func (w *Worker) publishCompose(ctx context.Context, stackID, nodeID, dataset, source string) error {
	if w.store.ProjectComposeEnabled() {
		stack, err := w.store.CatalogStack(ctx, stackID)
		if err != nil {
			return err
		}
		if !stack.ComposeFile && stack.ComposeYAML != source {
			// Older operations may have entered their swap before the cutover mounted the project.
			if err := w.store.UpdateStackCompose(ctx, stackID, source); err != nil {
				return err
			}
		}
		stack.ComposeYAML = source
		return w.store.PublishStackCompose(ctx, stack)
	}
	if err := w.store.UpdateStackCompose(ctx, stackID, source); err != nil {
		return err
	}
	_, err := w.pool.Execute(ctx, nodeID, "compose.source.write", ipc.ComposeSourcePayload{StackID: stackID, DatasetPath: dataset, ComposeFile: source})
	return err
}

func (w *Worker) handleStackRestore(ctx context.Context, raw json.RawMessage) error {
	var p StackRestorePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if w.operationDone(ctx, p.OperationID) {
		return nil
	}
	op, err := w.ops.Get(ctx, p.OperationID)
	if err != nil {
		return err
	}
	swapStarted := op.Checkpoint == "activating-snapshot" || op.Checkpoint == "starting"
	if p.WasRunning && op.Checkpoint != "activating-snapshot" {
		if !swapStarted {
			_ = w.ops.Update(ctx, p.OperationID, "running", "stopping", "")
		}
		if _, err := w.pool.Execute(ctx, p.NodeID, "compose.down", ipc.ComposeDownPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ProjectOnly: w.store.ProjectComposeEnabled()}); err != nil {
			return err
		}
	}
	restoreSnapshot, err := store.AutomatedSnapshotName(op.CreatedAt)
	if err != nil {
		return err
	}
	if !swapStarted {
		currentCompose, err := w.store.ReadStackCompose(ctx, p.StackID)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		_ = w.ops.Update(ctx, p.OperationID, "running", "preserving-current", "")
		if _, err := w.pool.Execute(ctx, p.NodeID, "fs.snapshot.create", ipc.SnapshotCreatePayload{Dataset: p.DatasetPath, Name: restoreSnapshot, Recursive: true, Properties: map[string]string{"floatlab:operation-id": p.OperationID, "floatlab:purpose": "restore"}}); err != nil {
			return err
		}
		// The original file can move out of the active dataset during the swap.
		if currentCompose != "" {
			if err := w.db.Execute(ctx, []rqlite.Statement{{SQL: `INSERT OR IGNORE INTO recovery_points(id,stack_id,snapshot_id,dataset_path,compose_yaml,created_at) VALUES(?,?,?,?,?,?)`, Params: []interface{}{uuid.NewString(), p.StackID, restoreSnapshot, p.DatasetPath + "-recovery-" + p.OperationID, currentCompose, time.Now().UTC()}}}); err != nil {
				return err
			}
		}
	}
	if err := w.ops.Update(ctx, p.OperationID, "running", "activating-snapshot", ""); err != nil {
		return err
	}
	if err := w.restoreDatasets(ctx, p.NodeID, p.DatasetPath, p.Snapshot, p.OperationID); err != nil {
		return err
	}
	if err := w.publishCompose(ctx, p.StackID, p.NodeID, p.DatasetPath, p.SourceCompose); err != nil {
		return err
	}
	if p.WasRunning {
		if err := w.ops.Update(ctx, p.OperationID, "running", "starting", ""); err != nil {
			return err
		}
		if _, err := w.pool.Execute(ctx, p.NodeID, "compose.up", ipc.ComposeUpPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: p.ComposeFile}); err != nil {
			return err
		}
		if err := waitForComposeReady(ctx, w.pool, p.NodeID, p.StackID, p.ComposeFile, timeout(p.HealthTimeout)); err != nil {
			return err
		}
	}
	_ = operation.RecordEvent(ctx, w.db, operation.Event{StackID: p.StackID, Type: "Restore", Outcome: "succeeded", OperationID: p.OperationID, Actor: p.Actor})
	return w.ops.Update(ctx, p.OperationID, "succeeded", "succeeded", "")
}

func (w *Worker) restoreDatasets(ctx context.Context, nodeID, root, snapshot, operationID string) error {
	temporary := root + "-restore-" + operationID
	recovery := root + "-recovery-" + operationID
	parent := root
	if slash := strings.LastIndex(root, "/"); slash > 0 {
		parent = root[:slash]
	}
	raw, err := w.pool.Execute(ctx, nodeID, "fs.dataset.list", ipc.DatasetListPayload{Parent: parent})
	if err != nil {
		return err
	}
	var result ipc.DatasetListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	var current []ipc.DatasetInfoResult
	hasRoot, hasTemporary, hasRecovery := false, false, false
	for _, dataset := range result.Datasets {
		switch {
		case dataset.Name == root || strings.HasPrefix(dataset.Name, root+"/"):
			hasRoot = true
			current = append(current, dataset)
		case dataset.Name == temporary || strings.HasPrefix(dataset.Name, temporary+"/"):
			hasTemporary = true
		case dataset.Name == recovery || strings.HasPrefix(dataset.Name, recovery+"/"):
			hasRecovery = true
		}
	}
	// The swap completed before the worker stopped. Promoting again is harmless,
	// but cloning and renaming again would create a second recovery tree.
	if hasRoot && hasRecovery {
		if err := w.restoreMountpoints(ctx, nodeID, recovery, recovery, result.Datasets); err != nil {
			return err
		}
		if err := w.restoreMountpoints(ctx, nodeID, root, root, result.Datasets); err != nil {
			return err
		}
		return w.promoteTree(ctx, nodeID, root, result.Datasets)
	}
	// The old tree was renamed but the temporary clone was not activated yet.
	if !hasRoot && hasRecovery && hasTemporary {
		if err := w.restoreMountpoints(ctx, nodeID, recovery, recovery, result.Datasets); err != nil {
			return err
		}
		if _, err := w.pool.Execute(ctx, nodeID, "fs.dataset.rename", ipc.DatasetRenamePayload{Source: temporary, Target: root}); err != nil {
			return err
		}
		if err := w.restoreMountpoints(ctx, nodeID, temporary, root, result.Datasets); err != nil {
			return err
		}
		return w.promoteTree(ctx, nodeID, root, result.Datasets)
	}
	if !hasRoot {
		return fmt.Errorf("restore: source dataset %s is missing", root)
	}
	for _, dataset := range current {
		suffix := strings.TrimPrefix(dataset.Name, root)
		if _, err := w.pool.Execute(ctx, nodeID, "fs.dataset.clone", ipc.DatasetClonePayload{Snapshot: dataset.Name + "@" + snapshot, Target: temporary + suffix}); err != nil {
			return err
		}
	}
	if _, err := w.pool.Execute(ctx, nodeID, "fs.dataset.rename", ipc.DatasetRenamePayload{Source: root, Target: recovery}); err != nil {
		return err
	}
	if err := w.restoreMountpoints(ctx, nodeID, root, recovery, current); err != nil {
		return err
	}
	if _, err := w.pool.Execute(ctx, nodeID, "fs.dataset.rename", ipc.DatasetRenamePayload{Source: temporary, Target: root}); err != nil {
		return err
	}
	if err := w.restoreMountpoints(ctx, nodeID, root, root, current); err != nil {
		return err
	}
	return w.promoteTree(ctx, nodeID, root, current)
}

func (w *Worker) restoreMountpoints(ctx context.Context, nodeID, source, target string, datasets []ipc.DatasetInfoResult) error {
	// Renames retain explicit mountpoints; clones inherit the pool's none.
	var names []string
	for _, dataset := range datasets {
		if dataset.Name != source && !strings.HasPrefix(dataset.Name, source+"/") {
			continue
		}
		names = append(names, target+strings.TrimPrefix(dataset.Name, source))
	}
	sort.Slice(names, func(i, j int) bool {
		left, right := strings.Count(names[i], "/"), strings.Count(names[j], "/")
		if left != right {
			return left < right
		}
		return names[i] < names[j]
	})
	// Explicit child mounts must be released before their parent can move.
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		if _, err := w.pool.Execute(ctx, nodeID, "fs.dataset.set", ipc.DatasetSetPayload{Dataset: name, Properties: map[string]string{"mountpoint": "none"}}); err != nil {
			return fmt.Errorf("restore: unmount %s: %w", name, err)
		}
	}
	for _, name := range names {
		if _, err := w.pool.Execute(ctx, nodeID, "fs.dataset.set", ipc.DatasetSetPayload{Dataset: name, Properties: map[string]string{"mountpoint": "/" + name}}); err != nil {
			return fmt.Errorf("restore: mount %s at /%s: %w", name, name, err)
		}
	}
	return nil
}

func (w *Worker) promoteTree(ctx context.Context, nodeID, root string, datasets []ipc.DatasetInfoResult) error {
	for _, dataset := range datasets {
		name := dataset.Name
		temporaryPrefix := root + "-restore-"
		if name != root && strings.HasPrefix(name, temporaryPrefix) {
			if slash := strings.Index(name[len(temporaryPrefix):], "/"); slash >= 0 {
				name = root + name[len(temporaryPrefix)+slash:]
			} else {
				name = root
			}
		}
		if name != root && !strings.HasPrefix(name, root+"/") {
			continue
		}
		if _, err := w.pool.Execute(ctx, nodeID, "fs.dataset.promote", ipc.DatasetPromotePayload{Dataset: name}); err != nil {
			return err
		}
	}
	return nil
}

func timeout(value string) time.Duration {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 2 * time.Minute
	}
	return duration
}

func vethName(prefix, stackID string) string {
	stackID = strings.ReplaceAll(stackID, "-", "")
	if len(stackID) > 10 {
		stackID = stackID[:10]
	}
	return prefix + stackID
}

func (w *Worker) operationDone(ctx context.Context, id string) bool {
	op, err := w.ops.Get(ctx, id)
	return err == nil && (op.State == "succeeded" || op.State == "failed")
}

func (w *Worker) runtimeCompose(ctx context.Context, stackID, name, source string) (string, error) {
	stackIP := ""
	result, err := w.db.Query(ctx, rqlite.Statement{SQL: `SELECT stack_ip FROM stack_runtime WHERE stack_id=?`, Params: []interface{}{stackID}})
	if err == nil && len(result.Values) > 0 {
		stackIP, _ = result.Values[0][0].(string)
	}
	return compose.RuntimeYAML(source, name, stackIP)
}

// applyTaskLifecycle replays an exact durable intent, never a later generation
// that merely happens to have returned to the same state.
func (w *Worker) applyTaskLifecycle(entry run.StackStateChanged) error {
	if instance, ok := w.raft.FSM().State(entry.StackID); ok && instance.State == entry.To && instance.UpdatedAt.Equal(entry.Timestamp) {
		return nil
	}
	return w.raft.Apply(entry, 10*time.Second)
}

func (w *Worker) saveUpgrade(ctx context.Context, p StackUpgradePayload) error {
	return w.db.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE tasks SET payload=? WHERE id=?`, Params: []any{marshalPayload(p), "upgrade-" + p.OperationID}}})
}

func (w *Worker) advanceUpgrade(ctx context.Context, p *StackUpgradePayload, event run.Event) error {
	instance, ok := w.raft.FSM().State(p.StackID)
	if !ok || instance.State != p.Lifecycle.To || !instance.UpdatedAt.Equal(p.Lifecycle.Timestamp) {
		return fmt.Errorf("upgrade lifecycle changed: %w", run.ErrInvalidTransition)
	}
	next, err := run.New().Apply(ctx, instance, event)
	if err != nil {
		return err
	}
	p.Lifecycle = run.StackStateChanged{StackID: p.StackID, From: instance.State, ExpectedUpdatedAt: instance.UpdatedAt, To: next.State, Event: event, Timestamp: time.Now().UTC(), NodeID: p.NodeID}
	// Persist each transition before applying it so a crash can replay the same intent.
	if err := w.saveUpgrade(ctx, *p); err != nil {
		return err
	}
	return w.applyTaskLifecycle(p.Lifecycle)
}

func (w *Worker) finishUpgrade(ctx context.Context, p StackUpgradePayload) error {
	state, checkpoint, outcome := "succeeded", "succeeded", "succeeded"
	if p.Lifecycle.Event == run.EventRollbackDone {
		state, checkpoint, outcome = "failed", "rolled-back", "failed-rolled-back"
	}
	if p.Lifecycle.Event == run.EventRollbackFailed {
		state, checkpoint, outcome = "failed", "rollback-failed", "failed-rollback-failed"
	}
	if err := operation.RecordEvent(ctx, w.db, operation.Event{StackID: p.StackID, Type: "Upgrade", Outcome: outcome, OperationID: p.OperationID, Actor: p.Actor, Error: p.Failure}); err != nil {
		return err
	}
	if state == "failed" {
		if err := w.reportUpgradeFailure(ctx, p, checkpoint, p.Failure); err != nil {
			return err
		}
	}
	return w.ops.Update(ctx, p.OperationID, state, checkpoint, p.Failure)
}

func (w *Worker) reportUpgradeFailure(ctx context.Context, p StackUpgradePayload, checkpoint, message string) error {
	now := time.Now().UTC()
	id := "workload-upgrade-failed:" + p.OperationID
	severity := "warning"
	if checkpoint == "rollback-failed" {
		severity = "critical"
	}
	transition := monitoring.Transition{
		Result: monitoring.Result{CheckID: id, Producer: "workload-upgrade", Kind: "failure", Status: "failing", ObservedAt: now, EvaluatedAt: now,
			Resource: monitoring.Resource{WorkloadID: p.StackID, HostID: p.NodeID}, Labels: map[string]string{"operation_id": p.OperationID}},
		RuleID: id, Title: "Workload image upgrade failed", Message: message, Severity: severity, Action: "open", Notify: true,
	}
	if p.Candidate != "" {
		transition.Extra = func(_ string, guard string, params []interface{}) ([]rqlite.Statement, error) {
			return []rqlite.Statement{{SQL: `INSERT OR IGNORE INTO failed_workload_upgrades(stack_id,candidate) SELECT ?,? WHERE ` + guard,
				Params: append([]any{p.StackID, p.Candidate}, params...)}}, nil
		}
	}
	return monitoring.Record(ctx, w.db, w.broker, transition)
}

func (w *Worker) poll(ctx context.Context) error {
	claimSQL := `
		UPDATE tasks
		SET state = 'running', locked_by = ?, started_at = COALESCE(started_at, datetime('now')), updated_at = datetime('now')
		WHERE id = (
			SELECT id FROM tasks
			WHERE state = 'pending'
			  AND attempts < ?
			  AND (type <> 'repl.trigger' OR COALESCE(json_extract(payload,'$.scheduled'),0) = 0 OR EXISTS (
			      SELECT 1 FROM tasks snapshot WHERE snapshot.id=json_extract(tasks.payload,'$.snapshot_task_id')
			      AND snapshot.type='snapshot.create' AND snapshot.state IN ('done','failed')
			  ))
			  AND (
			      attempts = 0
			      OR updated_at <= datetime('now', '-' || (attempts * ?) || ' seconds')
			  )
			ORDER BY created_at ASC
			LIMIT 1
		)`

	claim, err := w.db.Request(ctx, rqlite.Statement{
		SQL:    claimSQL,
		Params: []interface{}{w.workerID, maxAttempts, backoffFactor},
	})
	if err != nil {
		return fmt.Errorf("worker: claim query: %w", err)
	}
	if claim.RowsAffected == 0 {
		return nil
	}
	result, err := w.db.Query(ctx, rqlite.Statement{SQL: `SELECT id,type,payload,attempts,stack_id FROM tasks WHERE state='running' AND locked_by=? ORDER BY updated_at DESC LIMIT 1`, Params: []interface{}{w.workerID}})
	if err != nil {
		return fmt.Errorf("worker: read claimed task: %w", err)
	}
	if len(result.Values) == 0 {
		return fmt.Errorf("worker: claimed task is missing")
	}

	row := result.Values[0]
	taskID, _ := row[0].(string)
	taskType, _ := row[1].(string)
	payloadStr, _ := row[2].(string)
	attempts, _ := row[3].(float64)
	stackID, _ := row[4].(string)

	w.log.Info("worker: executing task",
		zap.String("id", taskID),
		zap.String("type", taskType),
		zap.Int("attempt", int(attempts)+1),
	)

	handler, ok := w.handlers[taskType]
	if !ok {
		w.failTask(ctx, taskID, fmt.Sprintf("no handler for task type %q", taskType))
		return nil
	}

	var execErr error
	fenced := false
	checkOwner := taskType != TaskStackMove
	if taskType == TaskBackupRestore {
		var restore BackupRestorePayload
		if json.Unmarshal([]byte(payloadStr), &restore) == nil {
			// A takeover prepares its replica before it claims ownership.
			checkOwner = restore.OwnerGeneration == 0 || restore.Lifecycle.Event == run.EventBackupRestorePrepared
		}
	}
	if w.isLocalWorkloadOwner != nil && stackID != "" && checkOwner {
		local, err := w.isLocalWorkloadOwner(ctx, stackID)
		execErr = err
		if err == nil && !local {
			fenced = true
			execErr = errors.New("workload is owned by another node")
		}
	}
	if execErr == nil {
		execErr = handler(ctx, json.RawMessage(payloadStr))
	}
	if execErr != nil {
		w.log.Error("worker: task failed",
			zap.String("id", taskID),
			zap.String("type", taskType),
			zap.Error(execErr),
		)
		if errors.Is(execErr, ErrMoveMustResume) {
			return w.db.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE tasks SET state='pending',attempts=1,error=?,updated_at=datetime('now'),locked_by=NULL WHERE id=?`, Params: []any{execErr.Error(), taskID}}})
		}
		if taskType == TaskStackApply && !fenced && int(attempts)+1 >= maxAttempts {
			// Keep the recovery checkpoint until Apply can finish or roll back.
			result, err := w.db.Request(ctx, rqlite.Statement{SQL: `UPDATE tasks SET state='pending',attempts=1,error=?,updated_at=datetime('now'),locked_by=NULL WHERE id=? AND json_extract(payload, '$.phase') <> ''`, Params: []any{execErr.Error(), taskID}})
			if err != nil || result.RowsAffected != 0 {
				return err
			}
		}
		if fenced || errors.Is(execErr, errScheduledReplicationRetired) || errors.Is(execErr, errScheduledReplicationSnapshotFailed) || int(attempts)+1 >= maxAttempts {
		if taskType == TaskStackApply && !fenced && int(attempts)+1 >= maxAttempts {
			// Keep the recovery checkpoint until Apply can finish or roll back.
			result, err := w.db.Request(ctx, rqlite.Statement{SQL: `UPDATE tasks SET state='pending',attempts=1,error=?,updated_at=datetime('now'),locked_by=NULL WHERE id=? AND json_extract(payload, '$.phase') <> ''`, Params: []any{execErr.Error(), taskID}})
			if err != nil || result.RowsAffected != 0 {
				return err
			}
		}
			terminal := []rqlite.Statement{{SQL: `UPDATE tasks SET state='failed',attempts=attempts+1,error=?,updated_at=datetime('now'),locked_by=NULL WHERE id=?`, Params: []interface{}{execErr.Error(), taskID}}}
			if taskType == TaskStackUpgrade {
				var upgrade StackUpgradePayload
				if json.Unmarshal([]byte(payloadStr), &upgrade) == nil && upgrade.OperationID != "" {
					if err := w.reportUpgradeFailure(ctx, upgrade, "failed", execErr.Error()); err != nil {
						return w.db.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE tasks SET state='pending',attempts=?,error=?,updated_at=datetime('now'),locked_by=NULL WHERE id=?`, Params: []any{maxAttempts - 1, err.Error(), taskID}}})
					}
					terminal = append(terminal, rqlite.Statement{SQL: `UPDATE operations SET state='failed',checkpoint='failed',error=?,updated_at=? WHERE id=? AND state IN ('pending','running')`, Params: []any{execErr.Error(), time.Now().UTC(), upgrade.OperationID}})
				}
			}
			if taskType == TaskBackupRestore {
				var restore BackupRestorePayload
				if json.Unmarshal([]byte(payloadStr), &restore) == nil && restore.OwnerGeneration != 0 {
					terminal = append(terminal,
						rqlite.Statement{SQL: `UPDATE operations SET state='failed',checkpoint='failed',error=?,updated_at=? WHERE id=? AND state IN ('pending','running')`, Params: []any{execErr.Error(), time.Now().UTC(), restore.OperationID}},
						rqlite.Statement{SQL: `DELETE FROM workload_move_reservations WHERE operation_id=?`, Params: []any{restore.OperationID}},
					)
				}
			}
			if err := w.db.Execute(ctx, terminal); err != nil {
				return err
			}
			if taskType == TaskStackArchiveImport {
				var imported StackArchiveImportPayload
				if json.Unmarshal([]byte(payloadStr), &imported) == nil {
					if err := cleanupArchiveStaging(imported.Staging); err != nil {
						w.log.Warn("worker: archive staging cleanup failed", zap.Error(err))
					}
				}
			}
			if taskType == TaskBackupRestore {
				// The handler may have durably advanced its intent during this attempt.
				rows, err := w.db.Query(ctx, rqlite.Statement{SQL: `SELECT payload FROM tasks WHERE id=?`, Params: []any{taskID}})
				if err == nil && len(rows.Values) == 1 && w.raft != nil {
					var restore BackupRestorePayload
					if json.Unmarshal([]byte(rows.Values[0][0].(string)), &restore) == nil && restore.Lifecycle.To == run.StateRestoring && !restore.Lifecycle.Timestamp.IsZero() {
						_ = w.raft.Apply(run.StackStateChanged{StackID: restore.StackID, From: run.StateRestoring, ExpectedUpdatedAt: restore.Lifecycle.Timestamp, To: run.StateFailed, Event: run.EventRestoreFailed, Timestamp: time.Now().UTC(), NodeID: restore.DestinationNodeID}, 10*time.Second)
					}
				}
			}
			var payload map[string]interface{}
			if json.Unmarshal([]byte(payloadStr), &payload) == nil {
				if operationID, ok := payload["operation_id"].(string); ok {
					_ = w.ops.Update(ctx, operationID, "failed", "failed", execErr.Error())
					stackID, _ := payload["stack_id"].(string)
					_ = operation.RecordEvent(ctx, w.db, operation.Event{StackID: stackID, Type: taskType, Outcome: "failed", OperationID: operationID, Error: execErr.Error()})
				}
			}
		} else {
			w.failTask(ctx, taskID, execErr.Error())
		}
		return nil
	}

	return w.db.Execute(ctx, []rqlite.Statement{{
		SQL:    `UPDATE tasks SET state = 'done', error='', updated_at = datetime('now'), locked_by = NULL WHERE id = ?`,
		Params: []interface{}{taskID},
	}})
}

func (w *Worker) failTask(ctx context.Context, id, errMsg string) {
	_ = w.db.Execute(ctx, []rqlite.Statement{{
		SQL: `UPDATE tasks
		      SET state = 'pending', attempts = attempts + 1, error = ?, updated_at = datetime('now'), locked_by = NULL
		      WHERE id = ?`,
		Params: []interface{}{errMsg, id},
	}})
}

func (w *Worker) handleSnapshotCreate(ctx context.Context, raw json.RawMessage) error {
	var p SnapshotCreatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("snapshot.create: parse: %w", err)
	}
	var name string
	if p.Name != "" {
		name = p.Name
	} else if p.SnapType == "user" {
		name = store.UserSnapshotName(p.Label)
	} else {
		var err error
		name, err = store.AutomatedSnapshotName(time.Now().UTC())
		if err != nil {
			return err
		}
	}
	properties := map[string]string{"floatlab:operation-id": p.OperationID, "floatlab:purpose": p.SnapType}
	if p.Name != "" && store.IsAutomatedSnapshot(name) && (p.SnapType == "scheduled" || p.SnapType == "replication") {
		// Scheduler and manual replication share the same three-second point.
		properties["floatlab:operation-id"] = "snapshot:" + p.Dataset + "@" + name
	}
	if _, err := w.pool.Execute(ctx, p.NodeID, "fs.snapshot.create", ipc.SnapshotCreatePayload{
		Dataset:    p.Dataset,
		Name:       name,
		Recursive:  p.Recursive,
		Properties: properties,
	}); err != nil {
		return fmt.Errorf("snapshot.create %s: %w", p.Dataset, err)
	}
	if p.Policy != "" || p.SnapType == "scheduled" || p.SnapType == "replication" {
		if _, err := w.pool.Execute(ctx, p.NodeID, "fs.snapshot.prune", map[string]string{"dataset": p.Dataset, "policy": p.Policy}); err != nil {
			return err
		}
	} else if p.Keep > 0 {
		if err := w.applyRetentionViaIPC(ctx, p.NodeID, p.Dataset, p.SnapType, p.Keep); err != nil {
			w.log.Warn("worker: retention cleanup failed", zap.String("dataset", p.Dataset), zap.Error(err))
		}
	}
	if p.OperationID != "" && p.SnapType == "user" {
		if p.ProjectSource {
			// Retain saved sources for older hostd builds that cannot read ZFS snapshots.
			raw, err := w.pool.Execute(ctx, p.NodeID, "compose.source.read", ipc.ComposeSourceReadPayload{StackID: p.StackID, DatasetPath: p.Dataset, Snapshot: name})
			var captured ipc.ComposeSourceReadResult
			if err == nil && json.Unmarshal(raw, &captured) == nil && captured.ComposeFile != "" {
				if err := w.db.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE recovery_points SET compose_yaml='' WHERE stack_id=? AND snapshot_id=?`, Params: []any{p.StackID, name}}}); err != nil {
					return err
				}
			}
		}
		_ = operation.RecordEvent(ctx, w.db, operation.Event{StackID: p.StackID, Type: "Snapshot", Outcome: "succeeded", OperationID: p.OperationID, Actor: p.Actor})
		return w.ops.Update(ctx, p.OperationID, "succeeded", "succeeded", "")
	}
	return nil
}

func (w *Worker) handleSnapshotDelete(ctx context.Context, raw json.RawMessage) error {
	var p SnapshotDeletePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("snapshot.delete: parse: %w", err)
	}
	_, err := w.pool.Execute(ctx, p.NodeID, "fs.snapshot.destroy", ipc.SnapshotDestroyPayload{
		Dataset: p.Dataset,
		Name:    p.Snapshot,
	})
	if err == nil && p.RecoveryDataset != "" {
		_, err = w.pool.Execute(ctx, p.NodeID, "fs.dataset.destroy", ipc.DatasetDestroyPayload{Dataset: p.RecoveryDataset, Recursive: true})
	}
	if err == nil && p.OperationID != "" {
		_ = w.ops.Update(ctx, p.OperationID, "succeeded", "succeeded", "")
	}
	return err
}

func (w *Worker) handleReplTrigger(ctx context.Context, raw json.RawMessage) error {
	var p ReplTriggerPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("repl.trigger: parse: %w", err)
	}
	if p.DestNodeID != "" {
		active, err := w.backupActive(ctx, p)
		if err != nil {
			return err
		}
		if !active {
			if p.Scheduled {
				return errScheduledReplicationRetired
			}
			return nil
		}
	}
	if p.SnapshotTaskID != "" {
		rows, err := w.db.Query(ctx, rqlite.Statement{SQL: `SELECT state FROM tasks WHERE id=? AND type=?`, Params: []interface{}{p.SnapshotTaskID, TaskSnapshotCreate}})
		if err != nil {
			return err
		}
		if p.Scheduled && len(rows.Values) == 1 && rows.Values[0][0] == "failed" {
			return errScheduledReplicationSnapshotFailed
		}
		if len(rows.Values) != 1 || rows.Values[0][0] != "done" {
			return fmt.Errorf("repl.trigger: snapshot creation %s has not succeeded", p.SnapshotTaskID)
		}
	}
	jobID := fmt.Sprintf("repl-%s-%s-%s", p.StackID, p.DestNodeID, p.Snapshot)
	result, err := w.pool.Execute(ctx, p.NodeID, "fs.repl.send", ipc.ReplSendPayload{
		Dataset: p.Dataset, DestHost: p.DestHost, DestPort: p.DestPort, JobID: jobID,
		Generation: p.Generation, DestNodeID: p.DestNodeID, SourceNodeID: p.NodeID, DestDataset: p.DestDataset, Snapshot: p.Snapshot, Policy: p.Policy,
	})
	if p.DestNodeID != "" {
		active, checkErr := w.backupActive(ctx, p)
		if checkErr != nil {
			return checkErr
		}
		if !active {
			if err := w.cleanupBackups(ctx); err != nil {
				return err
			}
			if p.Scheduled {
				return errScheduledReplicationRetired
			}
			return nil
		}
	}
	if err == nil {
		targets, listErr := w.store.BackupTargets(ctx, p.StackID)
		if listErr != nil {
			return listErr
		}
		for _, target := range targets {
			if target.Enabled && target.Dataset == p.Dataset && target.NodeID == p.DestNodeID {
				_, pruneErr := w.pool.Execute(ctx, p.NodeID, "fs.snapshot.prune", map[string]string{"dataset": p.Dataset, "policy": target.LocalPolicy})
				if alertErr := w.backupOutcome(ctx, p, "source_pruning", pruneErr); alertErr != nil {
					return alertErr
				}
			}
		}
	}
	if err == nil {
		var resultBody store.SendResult
		if parseErr := json.Unmarshal(result, &resultBody); parseErr != nil {
			return parseErr
		}
		if err := w.saveRecoveryPoint(ctx, p, resultBody); err != nil {
			return err
		}
		var pruneErr error
		if resultBody.PruneError != "" {
			pruneErr = fmt.Errorf("%s", resultBody.PruneError)
		}
		if alertErr := w.backupOutcome(ctx, p, "backup_pruning", pruneErr); alertErr != nil {
			return alertErr
		}
	}
	if !p.Scheduled {
		if alertErr := w.replicationOutcome(ctx, p, err); alertErr != nil {
			return alertErr
		}
	}
	return err
}

// applyRetentionViaIPC lists snapshots of the given type and destroys those
// beyond the keep limit, using IPC calls to the target node.
func (w *Worker) applyRetentionViaIPC(ctx context.Context, nodeID, dataset, snapType string, keep int) error {
	raw, err := w.pool.Execute(ctx, nodeID, "fs.snapshot.list", ipc.SnapshotListPayload{Dataset: dataset})
	if err != nil {
		return fmt.Errorf("retention list: %w", err)
	}
	var result ipc.SnapshotListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("retention parse: %w", err)
	}

	prefix := store.PrefixScheduled + "-"
	suffix := "-" + snapType
	var matching []ipc.SnapshotInfoResult
	for _, s := range result.Snapshots {
		if strings.HasPrefix(s.Name, prefix) && strings.HasSuffix(s.Name, suffix) {
			matching = append(matching, s)
		}
	}
	sort.Slice(matching, func(i, j int) bool { return matching[i].Name > matching[j].Name })

	for i := keep; i < len(matching); i++ {
		if _, err := w.pool.Execute(ctx, nodeID, "fs.snapshot.destroy", ipc.SnapshotDestroyPayload{
			Dataset: matching[i].Dataset,
			Name:    matching[i].Name,
		}); err != nil {
			return fmt.Errorf("retention destroy %s@%s: %w", matching[i].Dataset, matching[i].Name, err)
		}
	}
	return nil
}

// EnqueueTask inserts a new pending task into the rqlite tasks table.
func EnqueueTask(ctx context.Context, db *rqlite.Client, id, taskType, stackID string, payload interface{}) error {
	return db.Execute(ctx, []rqlite.Statement{TaskInsert(id, taskType, stackID, payload)})
}

// TaskInsert allows admission to atomically create related local records.
func TaskInsert(id, taskType, stackID string, payload interface{}) rqlite.Statement {
	return rqlite.Statement{
		SQL: `INSERT OR IGNORE INTO tasks (id, type, stack_id, payload, state, attempts, created_at, updated_at)
		      VALUES (?, ?, ?, ?, 'pending', 0, datetime('now'), datetime('now'))`,
		Params: []interface{}{id, taskType, stackID, marshalPayload(payload)},
	}
}

func (w *Worker) handleDatasetRollback(ctx context.Context, raw json.RawMessage) error {
	var p DatasetRollbackPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if w.operationDone(ctx, p.OperationID) {
		return nil
	}
	instance, ok := w.raft.FSM().State(p.StackID)
	if !ok || instance.State != run.StateIdle {
		return fmt.Errorf("dataset rollback requires Idle stack")
	}
	if _, err := w.pool.Execute(ctx, p.NodeID, "fs.snapshot.rollback", ipc.SnapshotRollbackPayload{Dataset: p.Dataset, Name: p.Name, DestroyNewer: p.DestroyNewer}); err != nil {
		return err
	}
	return w.ops.Update(ctx, p.OperationID, "succeeded", "succeeded", "")
}
