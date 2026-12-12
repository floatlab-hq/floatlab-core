package orchestrator

import (
	"context"
	"encoding/json"

	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

// handleContainerState reacts to container.state IPC events from hostd.
// Confirm current Docker state because events can arrive after a replacement or restart.
func (o *Orchestrator) handleContainerState(ctx context.Context, ev ipc.ContainerStateEvent) {
	if ev.StackID == "" {
		return
	}
	inst, ok := o.raft.FSM().State(ev.StackID)
	if !ok {
		return
	}

	switch ev.Status {
	case "start":
		if inst.State == run.StateExited {
			o.handleContainerHealth(ctx, ipc.ContainerHealthEvent{StackID: ev.StackID, ContainerID: ev.ContainerID, Health: "healthy"})
		}
	case "die", "oom":
		if inst.State == run.StateRunningPrimary || inst.State == run.StateRunningBackup || inst.State == run.StateFailing {
			stack, nodeID, current := o.runtimeContainers(ctx, inst)
			stopped := false
			for _, container := range current {
				if container.ID != ev.ContainerID {
					continue
				}
				if container.Health == "unknown" {
					return
				}
				stopped = container.State == "exited" || container.State == "dead" || container.State == "stopped"
				if container.State == "exited" && container.ExitCode == 0 {
					spec, err := compose.ParseLifecycle(stack.ComposeYAML, stack.Name)
					if err == nil && spec.OneShotServices[container.Service] > 0 {
						return
					}
				}
				break
			}
			if !stopped {
				return
			}
			o.log.Warn("container died unexpectedly",
				zap.String("stack", ev.StackID),
				zap.String("container", ev.ContainerID),
				zap.String("event", ev.Status))
			if _, applied := o.applyEvent(nodeID, ev.StackID, run.EventContainerExited, inst.UpdatedAt); !applied {
				return
			}
			details, _ := json.Marshal(map[string]string{"container_id": ev.ContainerID, "service": ev.Service, "image": ev.Image, "exit_status": ev.ExitStatus})
			containers, _ := json.Marshal([]string{ev.ContainerID})
			_ = operation.RecordEvent(ctx, o.db, operation.Event{StackID: ev.StackID, Type: "Crashed", Outcome: "failed", Details: details, Containers: containers})
		}
	}
}

func (o *Orchestrator) handleContainerHealth(ctx context.Context, ev ipc.ContainerHealthEvent) {
	instance, found := o.raft.FSM().State(ev.StackID)
	if !found {
		return
	}
	switch ev.Health {
	case "unhealthy":
		if instance.State != run.StateRunningPrimary && instance.State != run.StateRunningBackup {
			return
		}
		_, nodeID, containers := o.runtimeContainers(ctx, instance)
		for _, container := range containers {
			if container.ID == ev.ContainerID && container.State == "running" && container.Health == "unhealthy" {
				o.applyEvent(nodeID, ev.StackID, run.EventHealthFailed, instance.UpdatedAt)
				return
			}
		}
	case "healthy":
		if instance.State != run.StateFailing && instance.State != run.StateExited {
			return
		}
		stack, nodeID, containers := o.runtimeContainers(ctx, instance)
		if len(containers) == 0 {
			return
		}
		oneShots, err := compose.ReadOneShotServices(stack.ComposeYAML)
		if err != nil {
			return
		}
		if ready, _ := worker.ContainersReady(containers, oneShots); ready {
			event := run.EventPrimaryHealthy
			if nodeID == stack.BackupNodeID {
				event = run.EventBackupHealthy
			}
			o.applyEvent(nodeID, ev.StackID, event, instance.UpdatedAt)
		}
	}
}

func (o *Orchestrator) runtimeContainers(ctx context.Context, inst *run.StackInstance) (*config.Stack, string, []ipc.ContainerInfo) {
	if !o.raft.IsLeader() {
		return nil, "", nil
	}
	if o.isOwner != nil {
		if local, err := o.isOwner(ctx, inst.ID); !local || err != nil {
			return nil, "", nil
		}
	}
	if active, err := o.ops.ActiveForStack(ctx, inst.ID); err != nil || active != nil && (active.Action == "stop" || active.Action == "restart" || active.Action == "delete") {
		return nil, "", nil
	}
	stack, err := o.store.GetStack(ctx, inst.ID)
	if err != nil {
		return nil, "", nil
	}
	nodeID := inst.NodeID
	if inst.State == run.StateRunningBackup {
		nodeID = stack.BackupNodeID
	} else if nodeID == "" {
		nodeID = stack.PrimaryNodeID
	}
	raw, err := o.pool.Execute(ctx, nodeID, "docker.list", ipc.DockerListPayload{StackID: inst.ID})
	var result ipc.DockerListResult
	if err == nil {
		err = json.Unmarshal(raw, &result)
	}
	if err != nil {
		o.log.Warn("could not verify container event", zap.String("stack", inst.ID), zap.Error(err))
		return nil, "", nil
	}
	return stack, nodeID, result.Containers
}
