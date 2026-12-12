package orchestrator

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/monitoring"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/floatlab/floatlab-core/pkg/store"

	"go.uber.org/zap"
)

// RunScheduler starts a minute-tick loop that checks snapshot schedules for
// provisioned stacks and enqueues worker tasks when a snapshot is due.
// It aligns to the wall-clock minute boundary before starting.
func RunScheduler(ctx context.Context, orch *Orchestrator, db *rqlite.Client, log *zap.Logger) {
	now := time.Now().UTC()
	wait := time.Until(now.Truncate(time.Minute).Add(time.Minute))
	select {
	case <-ctx.Done():
		return
	case <-time.After(wait):
	}

	scheduleTick(ctx, orch, db, time.Now().UTC().Truncate(time.Minute), log)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-ticker.C:
			scheduleTick(ctx, orch, db, t.UTC(), log)
		}
	}
}

func scheduleTick(ctx context.Context, orch *Orchestrator, db *rqlite.Client, now time.Time, log *zap.Logger) {
	stacks, err := orch.store.ListStackCatalog(ctx)
	if err != nil {
		log.Error("snapshot scheduler: list stacks", zap.Error(err))
		return
	}

	for _, stack := range stacks {
		busy := false
		if active, err := orch.ops.Active(ctx); err == nil {
			for _, operation := range active {
				if operation.StackID == stack.ID && operation.Action != "stop" {
					busy = true
					break
				}
			}
		}
		inst, ok := orch.raft.FSM().State(stack.ID)
		if !ok {
			continue
		}
		if inst.State == run.StateRunningBackup {
			// shortcut: policies retain primary ownership, migrate recovery points before enabling failover-source backups.
			log.Warn("backup scheduling suspended: workload active on failover node", zap.String("stack", stack.ID))
			continue
		}
		if !scheduledProtectionState(inst, stack.PrimaryNodeID) {
			continue
		}
		if stack.ComposeFile {
			stack, err = orch.store.GetStack(ctx, stack.ID)
			if err != nil {
				log.Warn("snapshot scheduler: read Compose", zap.Error(err))
				continue
			}
		}

		lifecycle, lifecycleErr := compose.ParseLifecycle(stack.ComposeYAML, stack.Name)
		if lifecycleErr != nil {
			log.Warn("snapshot scheduler: parse compose", zap.String("stack", stack.ID), zap.Error(lifecycleErr))
			continue
		}
		targets, err := orch.store.BackupTargets(ctx, stack.ID)
		if err != nil {
			log.Error("backup targets", zap.Error(err))
			continue
		}
		for _, mount := range lifecycle.Mounts {
			localPolicy := config.MountPolicy(mount)
			localDue := false
			for _, tier := range mount.Snapshots {
				localDue = localDue || store.SnapshotDue(now, tier.Interval)
			}
			var selected []config.BackupTarget
			for _, target := range targets {
				if !target.Enabled || target.Dataset != mount.Dataset {
					continue
				}
				tiers, err := store.ParseSnapshotPolicy(target.Schedule)
				if err != nil {
					continue
				}
				targetDue := false
				for _, tier := range tiers {
					targetDue = targetDue || store.SnapshotDue(now, tier.Interval)
				}
				if targetDue {
					selected = append(selected, target)
				}
			}
			if !localDue && len(selected) == 0 {
				continue
			}
			name, err := store.AutomatedSnapshotName(now)
			if err != nil {
				log.Error("snapshot timestamp", zap.Error(err))
				continue
			}
			taskID := fmt.Sprintf("snapshot-%s-%s-%s", stack.ID, strings.ReplaceAll(mount.Dataset, "/", "-"), name)
			payload := worker.SnapshotCreatePayload{Dataset: mount.Dataset, NodeID: stack.PrimaryNodeID, StackID: stack.ID, SnapType: "scheduled", Name: name, Policy: localPolicy, OperationID: taskID}
			if localDue {
				if err := saveProtectionOccurrence(ctx, db, taskID, "snapshot", stack, mount.Dataset, "", 0, now); err != nil {
					log.Error("snapshot occurrence", zap.Error(err))
				}
			}
			snapshotQueued := !busy
			if snapshotQueued {
				if err := worker.EnqueueTask(ctx, db, taskID, worker.TaskSnapshotCreate, stack.ID, payload); err != nil {
					log.Error("snapshot scheduler", zap.Error(err))
					snapshotQueued = false
				}
			}
			for _, target := range selected {
				id := taskID + "-" + target.NodeID
				if err := saveProtectionOccurrence(ctx, db, id, "replication", stack, mount.Dataset, target.NodeID, target.Generation, now); err != nil {
					log.Error("replication occurrence", zap.Error(err))
				}
				if !snapshotQueued {
					continue
				}
				payload, ok := orch.scheduledReplication(ctx, stack, target, taskID, name)
				if !ok {
					continue
				}
				if err := worker.EnqueueTask(ctx, db, id, worker.TaskReplTrigger, stack.ID, payload); err != nil {
					log.Error("backup scheduler", zap.Error(err))
				}
			}
		}
	}
}

func (o *Orchestrator) queueInitialReplication(ctx context.Context, stack *config.Stack, spec *compose.LifecycleSpec, generation time.Time) error {
	targets, err := o.store.BackupTargets(ctx, stack.ID)
	if err != nil || len(targets) == 0 {
		return err
	}
	name, err := store.AutomatedSnapshotName(generation)
	if err != nil {
		return err
	}
	var tasks []rqlite.Statement
	for _, dataset := range slices.Sorted(maps.Keys(spec.Mounts)) {
		mount := spec.Mounts[dataset]
		taskID := fmt.Sprintf("snapshot-%s-%s-%s", stack.ID, strings.ReplaceAll(dataset, "/", "-"), name)
		before := len(tasks)
		for _, target := range targets {
			if !target.Enabled || target.Dataset != dataset {
				continue
			}
			payload, ok := o.scheduledReplication(ctx, stack, target, taskID, name)
			if !ok {
				continue
			}
			id := taskID + "-" + target.NodeID
			if err := saveProtectionOccurrence(ctx, o.db, id, "replication", stack, dataset, target.NodeID, target.Generation, generation); err != nil {
				return err
			}
			tasks = append(tasks, worker.TaskInsert(id, worker.TaskReplTrigger, stack.ID, payload))
		}
		if len(tasks) > before {
			payload := worker.SnapshotCreatePayload{Dataset: dataset, NodeID: stack.PrimaryNodeID, StackID: stack.ID, SnapType: "scheduled", Name: name, Policy: config.MountPolicy(mount), OperationID: taskID}
			tasks = append(tasks, worker.TaskInsert(taskID, worker.TaskSnapshotCreate, stack.ID, payload))
		}
	}
	if len(tasks) == 0 {
		return nil
	}
	return o.db.Execute(ctx, tasks)
}

func (o *Orchestrator) scheduledReplication(ctx context.Context, stack *config.Stack, target config.BackupTarget, taskID, snapshot string) (worker.ReplTriggerPayload, bool) {
	destination, err := o.store.GetNode(ctx, target.NodeID)
	if err != nil {
		return worker.ReplTriggerPayload{}, false
	}
	for _, address := range destination.Addresses {
		if address.Type == "LAN-6" && address.Address != "" {
			return worker.ReplTriggerPayload{SnapshotTaskID: taskID, Scheduled: true, Generation: target.Generation, TargetRevision: target.Revision, StackID: stack.ID, Dataset: target.Dataset, NodeID: stack.PrimaryNodeID, DestNodeID: target.NodeID, DestHost: address.Address, DestPort: 22, Snapshot: snapshot, Policy: target.Schedule}, true
		}
	}
	return worker.ReplTriggerPayload{}, false
}

func scheduledProtectionState(stack *run.StackInstance, primary string) bool {
	if (stack.NodeID != "" && stack.NodeID != primary) || (stack.State == run.StateStopping && stack.PreviousState == run.StateRunningBackup) {
		return false
	}
	return stack.State == run.StateRunningPrimary || stack.State == run.StateFailing || run.IsStopped(stack.State) || stack.State == run.StateStopping
}

func saveProtectionOccurrence(ctx context.Context, db *rqlite.Client, id, kind string, stack *config.Stack, dataset, destination string, generation int64, now time.Time) error {
	return monitoring.SaveExecution(ctx, db, monitoring.Execution{
		ID: id, Kind: kind, State: "scheduled", Generation: generation, ScheduledAt: now.UTC().Truncate(time.Minute),
		Resource: monitoring.Resource{HostID: stack.PrimaryNodeID, WorkloadID: stack.ID, Dataset: dataset, SourceID: stack.PrimaryNodeID, DestinationID: destination},
	})
}

func snapshotDue(now time.Time, interval string) bool {
	return store.SnapshotDue(now, interval)
}
