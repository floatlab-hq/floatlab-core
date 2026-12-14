package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
)

const (
	applyPreparing = "preparing"
	applyChanging  = "reconciling"
	applyCommit    = "committing"
	applyUndoPrep  = "undo-preparation"
	applyRollback  = "rolling-back"
	applyUndoSave  = "rolling-back-source"
	applyDone      = "succeeded"
)

func (w *Worker) handleStackApply(ctx context.Context, raw json.RawMessage) error {
	var p StackApplyPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	op, err := w.ops.Get(ctx, p.OperationID)
	if err != nil || op.State == "succeeded" || op.State == "failed" {
		return err
	}
	if p.Phase == applyDone || p.Phase == "rolled-back" || p.Phase == "rollback-failed" {
		return w.finishApply(ctx, p)
	}
	stack, err := w.store.CatalogStack(ctx, p.StackID)
	if err != nil {
		return err
	}
	if stack.PrimaryNodeID != p.NodeID || stack.ZFSDataset != p.DatasetPath {
		return w.ops.Update(ctx, p.OperationID, "failed", "stale", "stack placement changed before apply")
	}
	candidate, err := compose.ParseLifecycle(p.Candidate, stack.Name)
	if err != nil {
		return w.ops.Update(ctx, p.OperationID, "failed", "preflight", err.Error())
	}
	previous, err := compose.ParseLifecycle(p.Previous, stack.Name)
	if err != nil && p.ExpectedState == run.StateRunningPrimary {
		return w.ops.Update(ctx, p.OperationID, "failed", "preflight", "cannot safely restore the current running configuration: "+err.Error())
	}
	if previous == nil {
		previous = &compose.LifecycleSpec{}
	}
	if p.Phase == "" {
		if err := w.preflightApply(ctx, &p, stack.Name, previous, candidate); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return w.ops.Update(ctx, p.OperationID, "failed", "preflight", err.Error())
		}
		if err := w.saveApplyPhase(ctx, &p, applyPreparing); err != nil {
			return err
		}
	}
	if p.Phase == applyPreparing {
		if !p.Lifecycle.Timestamp.IsZero() {
			if err := w.applyTaskLifecycle(p.Lifecycle); err != nil {
				if errors.Is(err, run.ErrInvalidTransition) {
					return w.ops.Update(ctx, p.OperationID, "failed", "stale", "workload state changed before apply")
				}
				return err
			}
		}
		_ = w.ops.Update(ctx, p.OperationID, "running", "preparing-resources", "")
		err := w.prepareApply(ctx, p, previous, candidate)
		if err != nil {
			if errors.Is(err, ipc.ErrOutcomeUnknown) || ctx.Err() != nil {
				return err
			}
			if err := w.failApplyPhase(ctx, &p, applyUndoPrep, err); err != nil {
				return err
			}
		} else if err := w.saveApplyPhase(ctx, &p, applyChanging); err != nil {
			return err
		}
	}
	if p.Phase == applyChanging {
		_ = w.ops.Update(ctx, p.OperationID, "running", "reconciling", "")
		if err := w.reconcileApply(ctx, p, stack.Name, candidate); err != nil {
			if errors.Is(err, ipc.ErrOutcomeUnknown) || ctx.Err() != nil {
				return err
			}
			if err := w.failApplyPhase(ctx, &p, applyRollback, err); err != nil {
				return err
			}
		} else if err := w.saveApplyPhase(ctx, &p, applyCommit); err != nil {
			return err
		}
	}
	if p.Phase == applyCommit {
		_ = w.ops.Update(ctx, p.OperationID, "running", "committing", "")
		if err := w.commitApply(ctx, p, candidate); err != nil {
			if err := w.failApplyPhase(ctx, &p, applyUndoSave, err); err != nil {
				return err
			}
		} else {
			return w.finishApplyPhase(ctx, &p, applyDone)
		}
	}

	_ = w.ops.Update(ctx, p.OperationID, "running", "rolling-back", p.Failure)
	phase := "rolled-back"
	if err := w.rollbackApply(ctx, p, stack.Name, previous, candidate); err != nil {
		if errors.Is(err, ipc.ErrOutcomeUnknown) || ctx.Err() != nil {
			return err
		}
		phase = "rollback-failed"
		p.Failure += "; rollback: " + err.Error()
	}
	return w.finishApplyPhase(ctx, &p, phase)
}

func (w *Worker) preflightApply(ctx context.Context, p *StackApplyPayload, name string, previous, candidate *compose.LifecycleSpec) error {
	instance, ok := w.raft.FSM().State(p.StackID)
	if !ok || instance.State != p.ExpectedState || !instance.UpdatedAt.Equal(p.ExpectedUpdatedAt) {
		return errors.New("workload state changed before apply")
	}
	source, err := w.store.ReadStackCompose(ctx, p.StackID)
	if err != nil {
		return err
	}
	if source != p.Previous {
		return errors.New("the saved Compose configuration changed; reload it before applying")
	}
	if p.ExpectedState == run.StateFailed {
		// Failed starts can leave a partially running project. Never apply it as stopped.
		raw, err := w.pool.Execute(ctx, p.NodeID, "docker.list", ipc.DockerListPayload{StackID: p.StackID})
		var containers ipc.DockerListResult
		if err != nil || json.Unmarshal(raw, &containers) != nil || containers.Containers == nil {
			return errors.New("cannot verify that stack containers are stopped")
		}
		for _, container := range containers.Containers {
			if container.State != "exited" && container.State != "dead" && container.State != "created" {
				return errors.New("stop all stack containers before repairing Compose")
			}
		}
	}
	if p.ExpectedState == run.StateRunningPrimary {
		runtime, err := w.runtimeCompose(ctx, p.StackID, name, p.Previous)
		if err != nil {
			return fmt.Errorf("render the saved Compose for rollback: %w", err)
		}
		raw, err := w.pool.Execute(ctx, p.NodeID, "compose.running-images", ipc.InspectStackImagesPayload{
			ComposeUpPayload: ipc.ComposeUpPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: runtime},
			Source:           p.Previous,
		})
		if err != nil {
			return fmt.Errorf("verify the running Compose before apply: %w", err)
		}
		var running ipc.ComposeRunningImages
		if err := json.Unmarshal(raw, &running); err != nil {
			return fmt.Errorf("verify the running Compose before apply: %w", err)
		}
		if !running.ConfigurationMatches {
			return errors.New("cannot verify the saved Compose matches the running app; the previous runtime could not be restored safely")
		}
	}
	for dataset := range candidate.Mounts {
		if !strings.HasPrefix(dataset, p.DatasetPath+"/") {
			return fmt.Errorf("managed mount %s is outside the stack dataset", dataset)
		}
	}
	if candidate.HasPorts {
		reserved, err := ipam.CheckStackNetworkPool(ctx, w.db, w.pool, p.StackID, p.NodeID, candidate.NetworkPool)
		if err != nil {
			return err
		}
		p.AddedNetwork = !reserved
	}
	runtime, err := compose.RuntimeYAML(p.Candidate, name, "192.0.2.1")
	if err != nil {
		return err
	}
	if _, err := w.pool.Execute(ctx, p.NodeID, "compose.validate", ipc.ComposeUpPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: runtime}); err != nil {
		return fmt.Errorf("validate Compose on workload host: %w", err)
	}
	var images []string
	for service, config := range candidate.Project.Services {
		if config.Image == "" || config.Build != nil {
			continue
		}
		if previous.Project == nil || previous.Project.Services[service].Image != config.Image {
			images = append(images, service)
		}
	}
	if len(images) > 0 {
		slices.Sort(images)
		if _, err := w.pool.Execute(ctx, p.NodeID, "compose.pull", ipc.ComposePullPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: runtime, Services: images}); err != nil {
			return fmt.Errorf("prepare changed images: %w", err)
		}
	}
	return w.captureRetainedMounts(ctx, p, previous.Mounts, candidate.Mounts)
}

func (w *Worker) captureRetainedMounts(ctx context.Context, p *StackApplyPayload, previous, candidate map[string]compose.Mount) error {
	var addsMount bool
	for dataset := range candidate {
		if previous[dataset].Dataset == "" {
			addsMount = true
			break
		}
	}
	if !addsMount {
		return nil
	}
	raw, err := w.pool.Execute(ctx, p.NodeID, "fs.dataset.list", ipc.DatasetListPayload{Parent: p.DatasetPath})
	if err != nil {
		return err
	}
	var result ipc.DatasetListResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return err
	}
	p.RetainedMounts = make(map[string]compose.Mount)
	for _, item := range result.Datasets {
		if candidate[item.Name].Dataset == "" || previous[item.Name].Dataset != "" {
			continue
		}
		if item.RecordSize == "" || item.Compression == "" || item.Mountpoint != "/"+item.Name {
			return fmt.Errorf("cannot confirm the properties of retained dataset %s", item.Name)
		}
		quota := ""
		if item.Quota > 0 {
			quota = fmt.Sprint(item.Quota)
		}
		p.RetainedMounts[item.Name] = compose.Mount{Dataset: item.Name, Source: candidate[item.Name].Source, RecordSize: item.RecordSize, Compression: item.Compression, Quota: quota}
	}
	return nil
}

func (p StackApplyPayload) previousMounts(previous map[string]compose.Mount) map[string]compose.Mount {
	if len(p.RetainedMounts) == 0 {
		return previous
	}
	merged := maps.Clone(p.RetainedMounts)
	maps.Copy(merged, previous)
	return merged
}

func (w *Worker) prepareApply(ctx context.Context, p StackApplyPayload, previous, candidate *compose.LifecycleSpec) error {
	if p.AddedNetwork {
		if err := ipam.EnsureStackIPv4(ctx, w.db, w.pool, p.StackID, p.NodeID, candidate.NetworkPool); err != nil {
			return err
		}
	}
	for dataset, mount := range candidate.Mounts {
		if previous.Mounts[dataset].Dataset != "" {
			continue
		}
		if mount.Type == "bind" {
			if _, retained := p.RetainedMounts[dataset]; !retained {
				if err := compose.StageBindData(candidate.Name, map[string]compose.Mount{dataset: mount}); err != nil {
					return err
				}
			}
		}
		if _, err := w.pool.Execute(ctx, p.NodeID, "fs.dataset.create", ipc.DatasetCreatePayload{Dataset: dataset, BlockSize: mount.RecordSize, Compression: mount.Compression, Quota: mount.Quota}); err != nil {
			return fmt.Errorf("prepare managed mount %s: %w", mount.Source, err)
		}
		if mount.Type == "bind" {
			if err := compose.RestoreBindData(candidate.Name, map[string]compose.Mount{dataset: mount}); err != nil {
				return err
			}
		}
	}
	return w.setApplyMountProperties(ctx, p, p.previousMounts(previous.Mounts), candidate.Mounts)
}

func (w *Worker) setApplyMountProperties(ctx context.Context, p StackApplyPayload, from, to map[string]compose.Mount) error {
	var errs []error
	for _, dataset := range slices.Sorted(maps.Keys(to)) {
		mount, prior := to[dataset], from[dataset]
		if prior.Dataset == "" {
			continue
		}
		changes := map[string]string{}
		if prior.RecordSize != mount.RecordSize {
			changes["recordsize"] = mount.RecordSize
		}
		if prior.Compression != mount.Compression {
			changes["compression"] = mount.Compression
		}
		if prior.Quota != mount.Quota {
			changes["quota"] = mount.Quota
			if mount.Quota == "" {
				changes["quota"] = "none"
			}
		}
		if len(changes) > 0 {
			if _, err := w.pool.Execute(ctx, p.NodeID, "fs.dataset.set", ipc.DatasetSetPayload{Dataset: dataset, Properties: changes}); err != nil {
				errs = append(errs, fmt.Errorf("set properties for managed mount %s: %w", mount.Source, err))
			}
		}
	}
	return errors.Join(errs...)
}

func (w *Worker) reconcileApply(ctx context.Context, p StackApplyPayload, name string, candidate *compose.LifecycleSpec) error {
	if err := w.checkApplySource(ctx, p); err != nil {
		return err
	}
	if p.ExpectedState == run.StateRunningPrimary {
		return w.runApplyCompose(ctx, p, name, p.Candidate, candidate)
	}
	return nil
}

func (w *Worker) checkApplySource(ctx context.Context, p StackApplyPayload) error {
	source, err := w.store.ReadStackCompose(ctx, p.StackID)
	if err != nil {
		return err
	}
	if source != p.Previous && source != p.Candidate {
		return errors.New("the saved Compose configuration changed; reload it before applying")
	}
	return nil
}

func (w *Worker) commitApply(ctx context.Context, p StackApplyPayload, candidate *compose.LifecycleSpec) error {
	if err := w.checkApplySource(ctx, p); err != nil {
		return err
	}
	if err := SyncStackAlerts(ctx, w.db, p.StackID, candidate.Alerts); err != nil {
		return err
	}
	return w.publishAppliedCompose(ctx, p, p.Candidate, p.Previous)
}

func (w *Worker) publishAppliedCompose(ctx context.Context, p StackApplyPayload, source, expected string) error {
	if err := w.store.UpdateAppliedStackCompose(ctx, p.StackID, source, expected); err != nil {
		return err
	}
	if w.store.ProjectComposeEnabled() {
		return nil
	}
	_, err := w.pool.Execute(ctx, p.NodeID, "compose.source.write", ipc.ComposeSourcePayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: source})
	return err
}

func (w *Worker) rollbackApply(ctx context.Context, p StackApplyPayload, name string, previous, candidate *compose.LifecycleSpec) error {
	var errs []error
	errs = append(errs, w.setApplyMountProperties(ctx, p, candidate.Mounts, p.previousMounts(previous.Mounts)))
	for dataset, mount := range candidate.Mounts {
		if mount.Type == "bind" && previous.Mounts[dataset].Dataset == "" {
			errs = append(errs, compose.RestoreUncreatedBindData(candidate.Name, mount))
		}
	}
	if p.Phase == applyUndoSave {
		if err := w.checkApplySource(ctx, p); err != nil {
			errs = append(errs, err)
		} else {
			errs = append(errs, w.publishAppliedCompose(ctx, p, p.Previous, p.Candidate))
		}
		errs = append(errs, SyncStackAlerts(ctx, w.db, p.StackID, previous.Alerts))
	}
	if (p.Phase == applyRollback || p.Phase == applyUndoSave) && p.ExpectedState == run.StateRunningPrimary {
		errs = append(errs, w.runApplyCompose(ctx, p, name, p.Previous, previous))
	}
	if p.AddedNetwork {
		errs = append(errs, ipam.RemoveStackIPv4(ctx, w.db, w.pool, p.StackID, p.NodeID))
	}
	return errors.Join(errs...)
}

func (w *Worker) runApplyCompose(ctx context.Context, p StackApplyPayload, name, source string, spec *compose.LifecycleSpec) error {
	waitCtx, cancel := context.WithTimeout(ctx, spec.HealthTimeout)
	defer cancel()
	runtime, err := w.runtimeCompose(waitCtx, p.StackID, name, source)
	if err == nil {
		_, err = w.pool.Execute(waitCtx, p.NodeID, "compose.up", ipc.ComposeUpPayload{StackID: p.StackID, DatasetPath: p.DatasetPath, ComposeFile: runtime})
		if err == nil {
			err = WaitHealthy(waitCtx, w.pool, p.NodeID, p.StackID, spec.HealthTimeout, spec.OneShotServices)
		}
	}
	if errors.Is(err, ipc.ErrOutcomeUnknown) {
		return err
	}
	// The daemon can report the shared deadline before the local context timer fires.
	deadline, _ := waitCtx.Deadline()
	if errors.Is(waitCtx.Err(), context.DeadlineExceeded) || (err != nil && ctx.Err() == nil && !time.Now().Before(deadline)) {
		return fmt.Errorf("stack %s did not become ready within %s: %w", p.StackID, spec.HealthTimeout, context.DeadlineExceeded)
	}
	return err
}

func (w *Worker) saveApplyPhase(ctx context.Context, p *StackApplyPayload, phase string) error {
	p.Phase = phase
	return w.db.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE tasks SET payload=? WHERE id=?`, Params: []any{marshalPayload(p), "apply-" + p.OperationID}}})
}

func (w *Worker) failApplyPhase(ctx context.Context, p *StackApplyPayload, phase string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.Failure = err.Error()
	return w.saveApplyPhase(ctx, p, phase)
}

func (w *Worker) finishApplyPhase(ctx context.Context, p *StackApplyPayload, phase string) error {
	if !p.Lifecycle.Timestamp.IsZero() {
		to, event := run.StateRunningPrimary, run.EventUpdateDone
		if phase == "rollback-failed" {
			to, event = run.StateFailed, run.EventFailStack
		}
		p.Next = run.StackStateChanged{
			StackID: p.StackID, From: run.StateUpdating, ExpectedUpdatedAt: p.Lifecycle.Timestamp,
			To: to, Event: event, Timestamp: time.Now().UTC(), NodeID: p.NodeID,
		}
	}
	if err := w.saveApplyPhase(ctx, p, phase); err != nil {
		return err
	}
	return w.finishApply(ctx, *p)
}

func (w *Worker) finishApply(ctx context.Context, p StackApplyPayload) error {
	if !p.Next.Timestamp.IsZero() {
		if err := w.applyTaskLifecycle(p.Next); err != nil {
			return err
		}
	}
	state := "succeeded"
	if p.Phase != applyDone {
		state = "failed"
	}
	if err := operation.RecordEvent(ctx, w.db, operation.Event{StackID: p.StackID, Type: "Apply Compose", Outcome: p.Phase, OperationID: p.OperationID, Actor: p.Actor, Error: p.Failure}); err != nil {
		return err
	}
	return w.ops.Update(ctx, p.OperationID, state, p.Phase, p.Failure)
}
