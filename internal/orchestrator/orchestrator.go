package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	raftpkg "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

// Orchestrator drives the stack state machine by reacting to:
//   - Raft FSM state change notifications → dispatch IPC commands for transitional states
//   - IPC events from hostd               → container health/state → FSM events
//   - Config store change events          → new node registrations → start event fanin
type Orchestrator struct {
	store *config.Store
	raft  *raftpkg.Node
	pool  *hostclient.Pool
	sm    run.StateMachine
	log   *zap.Logger

	mu          sync.Mutex
	dispatched  map[string]time.Time // last lifecycle transition dispatched for each stack
	nodeEvents  map[string]struct{}  // tracks which nodes we've subscribed to
	nodeWorkers sync.WaitGroup
	merged      chan ipc.Event // fanin from all node IPC event channels
	ops         *operation.Store
	db          *rqlite.Client
	isOwner     func(context.Context, string) (bool, error)
}

func (o *Orchestrator) SetWorkloadOwnerCheck(check func(context.Context, string) (bool, error)) {
	o.isOwner = check
}

func New(
	store *config.Store,
	raft *raftpkg.Node,
	pool *hostclient.Pool,
	db *rqlite.Client,
	log *zap.Logger,
) *Orchestrator {
	return &Orchestrator{
		store:      store,
		raft:       raft,
		pool:       pool,
		sm:         run.New(),
		log:        log,
		nodeEvents: make(map[string]struct{}),
		dispatched: make(map[string]time.Time),
		merged:     make(chan ipc.Event, 256),
		ops:        operation.NewStore(db),
		db:         db,
	}
}

// Run starts the orchestrator event loop. It blocks until ctx is cancelled.
func (o *Orchestrator) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		o.nodeWorkers.Wait()
	}()
	// Raft replays historical entries during startup. Subscribe only after the
	// leader's committed history is applied, then resume durable pending work.
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for !o.raft.IsLeader() || o.raft.Barrier(5*time.Second) != nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	configChanges := o.store.Watch()
	stateChanges, unsub := o.raft.FSM().Subscribe()
	defer unsub()
	// Notifications can overflow while IPC work occupies the event loop. Durable
	// pending operations remain authoritative, so periodically recover missed work.
	reconcile := time.NewTicker(5 * time.Second)
	defer reconcile.Stop()
	o.resume(ctx)
	for _, nodeID := range o.pool.NodeIDs() {
		o.AddNode(ctx, nodeID)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case leader := <-o.raft.LeadershipChanges():
			if leader && o.raft.Barrier(5*time.Second) == nil {
				o.resume(ctx)
			}
		case <-reconcile.C:
			o.resume(ctx)
		case ev := <-configChanges:
			o.handleConfigChange(ctx, ev)
		case entry, ok := <-stateChanges:
			if !ok {
				return nil
			}
			o.handleStateChange(ctx, entry)
		case ev := <-o.merged:
			o.handleIPCEvent(ctx, ev)
		}
	}
}

func (o *Orchestrator) resume(ctx context.Context) {
	if !o.raft.IsLeader() {
		return
	}
	operations, err := o.ops.Active(ctx)
	if err != nil {
		o.log.Error("orchestrator: load active operations", zap.Error(err))
		return
	}
	for _, op := range operations {
		instance, ok := o.raft.FSM().State(op.StackID)
		if !ok {
			continue
		}
		if op.Action == "start" && o.dispatched[op.StackID].IsZero() && !instance.UpdatedAt.Before(op.CreatedAt) && o.recoverStartOperation(ctx, op, instance) {
			continue
		}
		o.handleStateChange(ctx, run.StackStateChanged{StackID: op.StackID, To: instance.State, Timestamp: instance.UpdatedAt})
	}
}

func (o *Orchestrator) recoverStartOperation(ctx context.Context, op *operation.Operation, instance *run.StackInstance) bool {
	if o.isOwner != nil {
		if local, err := o.isOwner(ctx, op.StackID); !local || err != nil {
			return false
		}
	}
	// Older start-new operations committed Idle between provisioning and starting.
	if instance.State == run.StateIdle && instance.PreviousState == run.StateProvisioning {
		o.applyEvent(instance.NodeID, op.StackID, run.EventStartStack, instance.UpdatedAt)
		return true
	}
	// A controller can stop after the final state is persisted and before the operation is completed.
	var state, message string
	switch {
	case instance.PreviousState == run.StateStarting && instance.State == run.StateRunningPrimary:
		state = "succeeded"
	case instance.PreviousState == run.StateStarting && (instance.State == run.StateExited || instance.State == run.StateFailing || instance.State == run.StateFailed):
		state, message = "failed", "app startup ended in "+string(instance.State)
	case instance.State == run.StateFailed && (instance.PreviousState == run.StateAdding || instance.PreviousState == run.StateProvisioning):
		state, message = "failed", "app installation failed during "+string(instance.PreviousState)
	default:
		return false
	}
	if err := o.ops.Update(ctx, op.ID, state, state, message); err != nil {
		o.log.Warn("orchestrator: recover start operation", zap.String("operation", op.ID), zap.Error(err))
	}
	return true
}

// AddNode begins multiplexing IPC events from the given node into the orchestrator loop.
// Safe to call multiple times for the same node.
func (o *Orchestrator) AddNode(ctx context.Context, nodeID string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	if _, already := o.nodeEvents[nodeID]; already {
		return
	}
	o.nodeEvents[nodeID] = struct{}{}
	o.nodeWorkers.Add(1)
	go func() {
		defer o.nodeWorkers.Done()
		defer func() {
			o.mu.Lock()
			delete(o.nodeEvents, nodeID)
			o.mu.Unlock()
		}()
		o.pool.FollowEvents(ctx, nodeID, o.merged)
	}()
}

func (o *Orchestrator) handleConfigChange(ctx context.Context, ev config.ChangeEvent) {
	if ev.Entity == "node" && ev.Action == "create" {
		o.AddNode(ctx, ev.ID)
	}
}

func (o *Orchestrator) handleStateChange(ctx context.Context, entry run.StackStateChanged) {
	if !o.raft.IsLeader() {
		return
	}
	current, ok := o.raft.FSM().State(entry.StackID)
	if !ok || current.State != entry.To || !current.UpdatedAt.Equal(entry.Timestamp) {
		return
	}
	if previous, ok := o.dispatched[entry.StackID]; ok && previous.Equal(entry.Timestamp) {
		return
	}
	if o.isOwner != nil {
		local, err := o.isOwner(ctx, entry.StackID)
		if err != nil || !local {
			return
		}
	}
	o.dispatched[entry.StackID] = entry.Timestamp
	switch entry.To {
	case run.StateAdding:
		go o.doAdd(ctx, entry.StackID, entry.Timestamp)
	case run.StateProvisioning:
		go o.doProvision(ctx, entry.StackID, entry.Timestamp)
	case run.StateStarting:
		go o.doStart(ctx, entry.StackID, entry.Timestamp)
	case run.StateStopping:
		go o.doStop(ctx, entry.StackID, entry.Timestamp)
		// StateFailingOver, StateRestoring, StateUpdating → Sprint 3
	}
}

func (o *Orchestrator) handleIPCEvent(ctx context.Context, ev ipc.Event) {
	switch ev.Name {
	case "container.state":
		var e ipc.ContainerStateEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return
		}
		o.handleContainerState(ctx, e)
	case "container.health":
		var e ipc.ContainerHealthEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return
		}
		o.handleContainerHealth(ctx, e)
	case "hostd.ready":
		var e ipc.HostdReadyEvent
		if err := json.Unmarshal(ev.Payload, &e); err != nil {
			return
		}
		o.log.Info("hostd ready", zap.String("host", e.Hostname))
	}
}

// doAdd creates the project root and publishes Compose before creating child datasets.
func (o *Orchestrator) doAdd(parent context.Context, stackID string, generation time.Time) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	stack, err := o.store.GetStack(ctx, stackID)
	if err == nil {
		_, err = o.pool.Execute(ctx, stack.PrimaryNodeID, "fs.dataset.create", projectDataset(stack))
	}
	if err == nil {
		err = o.publishCompose(ctx, stack)
	}
	if parent.Err() != nil {
		return
	}
	if err != nil {
		o.log.Error("orchestrator: add stack", zap.String("stack_id", stackID), zap.Error(err))
		if _, applied := o.applyEvent("", stackID, run.EventFailStack, generation); applied {
			_ = o.ops.FinishForStack(context.Background(), stackID, "start", "failed", err.Error())
		}
		return
	}
	o.applyEvent(stack.PrimaryNodeID, stackID, run.EventAddDone, generation)
}

func projectDataset(stack *config.Stack) ipc.DatasetCreatePayload {
	return ipc.DatasetCreatePayload{Dataset: stack.ZFSDataset, BlockSize: "32K", Compression: "lz4"}
}

func (o *Orchestrator) publishCompose(ctx context.Context, stack *config.Stack) error {
	if o.store.ProjectComposeEnabled() {
		return o.store.PublishStackCompose(ctx, stack)
	}
	_, err := o.pool.Execute(ctx, stack.PrimaryNodeID, "compose.source.write", ipc.ComposeSourcePayload{StackID: stack.ID, DatasetPath: stack.ZFSDataset, ComposeFile: stack.ComposeYAML})
	return err
}

// doProvision creates the mount datasets and sets up configured backup targets.
func (o *Orchestrator) doProvision(parent context.Context, stackID string, generation time.Time) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	instance, ok := o.raft.FSM().State(stackID)
	if !ok || instance.State != run.StateProvisioning || !instance.UpdatedAt.Equal(generation) {
		return
	}
	projectPrepared := instance.PreviousState == run.StateAdding
	deferNetwork := projectPrepared || instance.PreviousState == run.StateTerminated

	log := o.log.With(zap.String("stack_id", stackID))
	stack, err := o.store.GetStack(ctx, stackID)
	if err != nil {
		log.Error("orchestrator: provision: get stack", zap.Error(err))
		if parent.Err() == nil {
			if _, applied := o.applyEvent(instance.NodeID, stackID, run.EventFailStack, generation); applied {
				o.finishProvisionFailure(stackID, err)
			}
		}
		return
	}
	log = log.With(zap.String("stack", stack.Name), zap.String("node_id", stack.PrimaryNodeID))
	log.Info("orchestrator: provisioning")

	var networkAttempted bool
	var staged map[string]compose.Mount
	fail := func(err error) {
		if parent.Err() != nil {
			return
		}
		instance, ok := o.raft.FSM().State(stack.ID)
		if !ok || instance.State != run.StateProvisioning || !instance.UpdatedAt.Equal(generation) {
			return
		}
		if networkAttempted {
			cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancelCleanup()
			if cleanupErr := ipam.RemoveStackIPv4(cleanupCtx, o.db, o.pool, stack.ID, stack.PrimaryNodeID); cleanupErr != nil {
				log.Warn("orchestrator: clean up network", zap.Error(cleanupErr))
				err = errors.Join(err, fmt.Errorf("release network: %w", cleanupErr))
			}
		}
		for _, mount := range staged {
			if cleanupErr := compose.RestoreUncreatedBindData(stack.Name, mount); cleanupErr != nil {
				log.Warn("orchestrator: recover staged data", zap.Error(cleanupErr))
				err = errors.Join(err, cleanupErr)
			}
		}
		if _, applied := o.applyEvent(stack.PrimaryNodeID, stackID, run.EventFailStack, generation); !applied {
			return
		}
		o.finishProvisionFailure(stackID, err)
	}

	spec, err := compose.ParseLifecycle(stack.ComposeYAML, stack.Name)
	if err != nil {
		log.Error("orchestrator: provision: parse compose", zap.Error(err))
		fail(err)
		return
	}
	var datasets []ipc.DatasetCreatePayload
	if !projectPrepared {
		datasets = append(datasets, projectDataset(stack))
	}
	for _, dataset := range slices.Sorted(maps.Keys(spec.Mounts)) {
		mount := spec.Mounts[dataset]
		datasets = append(datasets, ipc.DatasetCreatePayload{Dataset: mount.Dataset, BlockSize: mount.RecordSize, Compression: mount.Compression, Quota: mount.Quota})
	}
	restoreTasks, restoreErr := o.db.Query(ctx, rqlite.Statement{SQL: `SELECT id FROM tasks WHERE stack_id=? AND type=? LIMIT 1`, Params: []interface{}{stackID, worker.TaskBackupRestore}})
	if restoreErr != nil {
		log.Error("orchestrator: provision: query restore tasks", zap.Error(restoreErr))
		fail(restoreErr)
		return
	}
	if spec.HasPorts && !deferNetwork {
		networkAttempted = true
		if err := ipam.PrepareStackIPv4(ctx, o.db, o.pool, stack.ID, stack.PrimaryNodeID, spec.NetworkPool); err != nil {
			log.Error("orchestrator: provision: configure network", zap.Error(err))
			fail(err)
			return
		}
	}
	importProjectData := len(restoreTasks.Values) == 0
	if importProjectData {
		staged, err = o.newProvisionBinds(ctx, stack, spec.Mounts)
		if err != nil {
			fail(fmt.Errorf("inspect existing bind datasets: %w", err))
			return
		}
		if err := compose.StageBindData(stack.Name, staged); err != nil {
			log.Error("orchestrator: provision: stage bind data", zap.Error(err))
			fail(err)
			return
		}
	}
	for _, payload := range datasets {
		if _, err := o.pool.Execute(ctx, stack.PrimaryNodeID, "fs.dataset.create", payload); err != nil {
			log.Error("orchestrator: provision: create dataset on primary", zap.String("dataset", payload.Dataset), zap.Error(err))
			fail(err)
			return
		}
	}
	if importProjectData {
		if err := compose.RestoreBindData(stack.Name, spec.Mounts); err != nil {
			log.Error("orchestrator: provision: restore bind data", zap.Error(err))
			fail(err)
			return
		}
		staged = nil
	}
	if !projectPrepared {
		if err := o.publishCompose(ctx, stack); err != nil {
			log.Error("orchestrator: provision: write compose source", zap.Error(err))
			fail(err)
			return
		}
	}
	if networkAttempted {
		if err := ipam.ActivateIPv4(ctx, o.db, stack.ID); err != nil {
			log.Error("orchestrator: provision: activate network", zap.Error(err))
			fail(err)
			return
		}
	}
	if err := SyncStackAlerts(ctx, o.db, stack.ID, spec.Alerts); err != nil {
		log.Warn("orchestrator: provision: sync alerts", zap.Error(err))
	}

	if stack.BackupNodeID != "" {
		backupDatasets := datasets
		if projectPrepared {
			backupDatasets = append([]ipc.DatasetCreatePayload{projectDataset(stack)}, datasets...)
		}
		for _, payload := range backupDatasets {
			if _, err := o.pool.Execute(ctx, stack.BackupNodeID, "fs.dataset.create", payload); err != nil {
				log.Warn("orchestrator: provision: create dataset on secondary (non-fatal)", zap.String("secondary_node_id", stack.BackupNodeID), zap.String("dataset", payload.Dataset), zap.Error(err))
			}
		}
	}
	if deferNetwork {
		if err := o.queueInitialReplication(ctx, stack, spec, generation); err != nil {
			fail(fmt.Errorf("queue initial replication: %w", err))
			return
		}
	}

	log.Info("orchestrator: provisioned")
	op, err := o.ops.ActiveForStack(ctx, stackID)
	if err != nil {
		fail(err)
		return
	}
	event := run.EventProvisionDone
	created := operation.Event{StackID: stackID, Type: "Created", Outcome: "succeeded", OccurredAt: time.Now().UTC()}
	if op != nil {
		created.Actor, created.OperationID = op.Actor, op.ID
		if op.Action == "start" {
			event = run.EventProvisionAndStart
		}
	}
	_, applied := o.applyEvent(stack.PrimaryNodeID, stackID, event, generation)
	if !applied {
		return
	}
	_ = operation.RecordEvent(context.Background(), o.db, created)
	if event == run.EventProvisionDone {
		_ = o.ops.FinishForStack(context.Background(), stackID, "create", "succeeded", "")
	}
}

func (o *Orchestrator) finishProvisionFailure(stackID string, cause error) {
	ctx := context.Background()
	op, _ := o.ops.ActiveForStack(ctx, stackID)
	if op != nil && (op.Action == "start" || op.Action == "create") {
		_ = o.ops.FinishForStack(ctx, stackID, op.Action, "failed", cause.Error())
	}
}

func SyncStackAlerts(ctx context.Context, db *rqlite.Client, stackID string, alerts []compose.LifecycleAlert) error {
	return worker.SyncStackAlerts(ctx, db, stackID, alerts)
}

func lifecycleVeth(prefix, stackID string) string {
	stackID = strings.ReplaceAll(stackID, "-", "")
	if len(stackID) > 10 {
		stackID = stackID[:10]
	}
	return prefix + stackID
}

// doStart runs compose.up on the primary node for a stack entering Starting state.
func (o *Orchestrator) doStart(parent context.Context, stackID string, generation time.Time) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
	defer cancel()
	fail := func(nodeID string, event run.Event, cause error) {
		o.log.Error("orchestrator: start", zap.String("id", stackID), zap.Error(cause))
		if parent.Err() == nil {
			if _, applied := o.applyEvent(nodeID, stackID, event, generation); applied {
				_ = o.ops.FinishForStack(context.Background(), stackID, "start", "failed", cause.Error())
			}
		}
	}

	stack, err := o.store.GetStack(ctx, stackID)
	if err != nil {
		// A source edit can race admission. Preserve the catalog owner when failing the start.
		var nodeID string
		if current, ok := o.raft.FSM().State(stackID); ok {
			nodeID = current.NodeID
		}
		fail(nodeID, run.EventStartFailed, err)
		return
	}

	composeFile := stack.ComposeYAML
	spec, specErr := compose.ParseLifecycle(stack.ComposeYAML, stack.Name)
	if specErr != nil && stack.ComposeFile {
		fail(stack.PrimaryNodeID, run.EventStartFailed, specErr)
		return
	}
	if specErr == nil {
		stackIP := ""
		if spec.HasPorts {
			stackIP, err = o.connectStackNetwork(ctx, stack, spec.NetworkPool)
			if err != nil {
				fail(stack.PrimaryNodeID, run.EventStartFailed, fmt.Errorf("connect published ports to the network: %w", err))
				return
			}
		}
		composeFile, err = compose.RuntimeYAML(stack.ComposeYAML, stack.Name, stackIP)
		if err != nil {
			fail(stack.PrimaryNodeID, run.EventStartFailed, err)
			return
		}
		if stack.ComposeFile {
			if err := o.store.SyncBackupTargets(ctx, stack); err != nil {
				o.log.Warn("orchestrator: start: sync backup targets", zap.Error(err))
			}
			if err := SyncStackAlerts(ctx, o.db, stack.ID, spec.Alerts); err != nil {
				o.log.Warn("orchestrator: start: sync alerts", zap.Error(err))
			}
		}
	}
	instance, _ := o.raft.FSM().State(stackID)
	configuredChecks := spec != nil && hasStartupChecks(spec)
	checkedStart := spec != nil && (configuredChecks || instance != nil && (instance.PreviousState == run.StateProvisioning || instance.PreviousState == run.StateFailed || instance.PreviousState == run.StateExited))
	startCtx := ctx
	if checkedStart {
		var cancelStart context.CancelFunc
		startCtx, cancelStart = context.WithTimeout(ctx, spec.HealthTimeout)
		defer cancelStart()
	}
	// Compose can wait for dependencies before returning, so it shares the readiness deadline.
	_, startErr := o.pool.Execute(startCtx, stack.PrimaryNodeID, "compose.up", ipc.ComposeUpPayload{StackID: stack.ID, DatasetPath: stack.ZFSDataset, ComposeFile: composeFile})
	if startErr == nil && checkedStart {
		startErr = worker.WaitHealthy(startCtx, o.pool, stack.PrimaryNodeID, stackID, spec.HealthTimeout, spec.OneShotServices)
	} else if startErr != nil && instance != nil && configuredChecks {
		// Compose can return early when a dependency's health check fails.
		_, _, containers := o.runtimeContainers(ctx, instance)
		if _, healthErr := worker.ContainersReady(containers, spec.OneShotServices); errors.Is(healthErr, worker.ErrContainerUnhealthy) {
			startErr = errors.Join(startErr, healthErr)
		}
	}
	if startErr != nil {
		event := run.EventContainerExited
		if errors.Is(startErr, worker.ErrContainerUnhealthy) {
			event = run.EventHealthFailed
		}
		fail(stack.PrimaryNodeID, event, startErr)
		return
	}

	o.log.Info("orchestrator: started", zap.String("stack", stack.Name))
	if _, applied := o.applyEvent(stack.PrimaryNodeID, stackID, run.EventStartDone, generation); !applied {
		return
	}
	actor, operationID := o.activeOperationIdentity(ctx, stackID)
	_ = o.ops.FinishForStack(context.Background(), stackID, "start", "succeeded", "")
	_ = operation.RecordEvent(context.Background(), o.db, operation.Event{StackID: stackID, Type: "Start", Outcome: "succeeded", Actor: actor, OperationID: operationID})
}

func (o *Orchestrator) connectStackNetwork(ctx context.Context, stack *config.Stack, pool string) (string, error) {
	_, reserved, err := ipam.StackService(ctx, o.db, stack.ID)
	if err != nil {
		return "", err
	}
	if reserved {
		rows, err := o.db.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT active_node_id FROM stack_runtime WHERE stack_id=?`, Params: []any{stack.ID}})
		if err != nil {
			return "", err
		}
		if len(rows.Values) > 0 {
			if nodeID, _ := rows.Values[0][0].(string); nodeID != "" && nodeID != stack.PrimaryNodeID {
				return "", fmt.Errorf("the stack address is assigned to another host (%s)", nodeID)
			}
		}
	}
	if err := ipam.EnsureStackIPv4(ctx, o.db, o.pool, stack.ID, stack.PrimaryNodeID, pool); err != nil {
		if !reserved && ctx.Err() == nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			err = errors.Join(err, ipam.RemoveStackIPv4(cleanup, o.db, o.pool, stack.ID, stack.PrimaryNodeID))
		}
		return "", err
	}
	service, ok, err := ipam.StackService(ctx, o.db, stack.ID)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("stack has no assigned IP for published ports")
	}
	address, _, _ := strings.Cut(service.Address, "/")
	return address, nil
}

func hasStartupChecks(spec *compose.LifecycleSpec) bool {
	if len(spec.OneShotServices) > 0 {
		return true
	}
	for _, service := range spec.Project.Services {
		if service.HealthCheck != nil && !service.HealthCheck.Disable {
			return true
		}
	}
	return false
}

func (o *Orchestrator) activeOperationIdentity(ctx context.Context, stackID string) (string, string) {
	op, err := o.ops.ActiveForStack(ctx, stackID)
	if err != nil || op == nil {
		return "system", ""
	}
	return op.Actor, op.ID
}

// doStop stops the containers without removing project resources.
func (o *Orchestrator) doStop(ctx context.Context, stackID string, generation time.Time) {
	current, ok := o.raft.FSM().State(stackID)
	if ctx.Err() != nil || !ok || current.State != run.StateStopping || !current.UpdatedAt.Equal(generation) {
		return
	}
	nodeID := current.NodeID
	fail := func(cause error) {
		if ctx.Err() != nil {
			// Controller shutdown leaves durable work for its replacement.
			return
		}
		if _, applied := o.applyEvent(nodeID, stackID, run.EventStopFailed, generation); applied {
			_ = o.ops.FinishForStack(context.Background(), stackID, "stop", "failed", cause.Error())
		}
	}

	stack, err := o.store.CatalogStack(ctx, stackID)
	if err != nil {
		o.log.Error("orchestrator: stop: get stack", zap.String("id", stackID), zap.Error(err))
		fail(err)
		return
	}

	if current.PreviousState == run.StateRunningBackup {
		nodeID = stack.BackupNodeID
		if nodeID == "" {
			fail(fmt.Errorf("backup host required to stop stack %s", stackID))
			return
		}
	}
	if nodeID == "" {
		nodeID = stack.PrimaryNodeID
	}

	stopOperation, err := o.ops.ActiveForStack(ctx, stackID)
	if err != nil {
		fail(err)
		return
	}
	if stopOperation != nil && stopOperation.Action == "delete" {
		// The deletion worker owns the stop and subsequent teardown under its operation.
		return
	}
	uncertain := stopOperation != nil && stopOperation.Action == "stop" && stopOperation.Checkpoint == "stopping"
	if stopOperation != nil && stopOperation.Action == "stop" {
		// A restart after dispatch cannot distinguish a stopped client from a
		// remote command still unwinding. Keep its reservation until confirmed.
		if err := o.ops.Update(ctx, stopOperation.ID, "running", "stopping", ""); err != nil {
			fail(err)
			return
		}
	}
	for {
		current, ok := o.raft.FSM().State(stackID)
		if !ok || current.State != run.StateStopping || !current.UpdatedAt.Equal(generation) {
			return
		}
		attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
		_, err := o.pool.Execute(attempt, nodeID, "compose.stop", ipc.DockerListPayload{StackID: stackID})
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			break
		}
		o.log.Error("orchestrator: stop: compose.stop", zap.String("id", stackID), zap.Error(err))
		uncertain = uncertain || errors.Is(err, ipc.ErrOutcomeUnknown)
		if !uncertain {
			fail(err)
			return
		}
		// Keep the stack reserved until a retry confirms the uncertain stop exited.
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	o.log.Info("orchestrator: stopped", zap.String("stack", stack.Name))
	if _, applied := o.applyEvent(nodeID, stackID, run.EventStopDone, generation); !applied {
		return
	}
	actor, operationID := o.activeOperationIdentity(ctx, stackID)
	_ = o.ops.FinishForStack(context.Background(), stackID, "stop", "succeeded", "")
	_ = operation.RecordEvent(context.Background(), o.db, operation.Event{StackID: stackID, Type: "Stop", Outcome: "succeeded", Actor: actor, OperationID: operationID})
}

// applyEvent runs a state machine event against the FSM's current state and Raft-applies it.
func (o *Orchestrator) applyEvent(nodeID, stackID string, ev run.Event, generation time.Time) (time.Time, bool) {
	inst, ok := o.raft.FSM().State(stackID)
	if !ok {
		inst = &run.StackInstance{ID: stackID}
	}

	if !inst.UpdatedAt.Equal(generation) {
		return time.Time{}, false
	}

	updated, err := o.sm.Apply(context.Background(), inst, ev)
	if err != nil {
		o.log.Error("orchestrator: FSM apply rejected",
			zap.String("stack", stackID),
			zap.String("state", string(inst.State)),
			zap.String("event", string(ev)),
			zap.Error(err))
		return time.Time{}, false
	}

	entry := run.StackStateChanged{
		StackID:           stackID,
		From:              inst.State,
		ExpectedUpdatedAt: generation,
		To:                updated.State,
		Event:             ev,
		Timestamp:         time.Now().UTC(),
		NodeID:            nodeID,
	}
	if err := o.raft.Apply(entry, 10*time.Second); err != nil {
		o.log.Error("orchestrator: Raft apply failed",
			zap.String("stack", stackID),
			zap.Error(err))
		return time.Time{}, false
	}
	return entry.Timestamp, true
}
