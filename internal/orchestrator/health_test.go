package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/testdb"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	floatraft "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

func TestDelayedStopEventDoesNotFailHealthyReplacement(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := testdb.Start(t)
	if err := rqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(db)
	source := "name: test\nservices:\n  app: {image: alpine}\n  setup: {image: alpine, x-fl-one-shot: true}\n"
	if err := store.CreateStack(ctx, &config.Stack{ID: "stack", Name: "test", PrimaryNodeID: "node", ComposeYAML: source}); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	node, err := floatraft.NewNode(floatraft.Config{NodeID: "test", BindAddr: address, AdvertiseAddr: address, DataDir: t.TempDir(), Bootstrap: true}, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer node.Shutdown()
	deadline := time.Now().Add(3 * time.Second)
	for !node.IsLeader() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !node.IsLeader() {
		t.Fatal("raft leader not ready")
	}
	socket := filepath.Join(t.TempDir(), "host.sock")
	server := ipc.NewServer(socket, zap.NewNop())
	var listing atomic.Value
	listing.Store(ipc.DockerListResult{})
	server.Handle("docker.list", func(context.Context, json.RawMessage) (any, error) { return listing.Load(), nil })
	go server.Run(ctx)
	pool := hostclient.NewPool(zap.NewNop())
	defer pool.Close()
	pool.Register("node", socket)
	for {
		if _, err := pool.Execute(ctx, "node", "docker.list", ipc.DockerListPayload{StackID: "stack"}); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("IPC not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	orch := New(store, node, pool, db, zap.NewNop())
	for _, test := range []struct {
		name, id, state, service, health string
		exitCode                         int
		want                             run.State
	}{
		{"removed old container", "replacement", "running", "app", "none", 0, run.StateRunningPrimary},
		{"same container restarted", "old", "running", "app", "none", 0, run.StateRunningPrimary},
		{"current long-running container exited", "old", "exited", "app", "none", 0, run.StateExited},
		{"exit could not be confirmed", "old", "exited", "app", "unknown", 0, run.StateRunningPrimary},
		{"one-shot completed successfully", "old", "exited", "setup", "none", 0, run.StateRunningPrimary},
		{"one-shot failed", "old", "exited", "setup", "none", 2, run.StateExited},
	} {
		t.Run(test.name, func(t *testing.T) {
			listing.Store(ipc.DockerListResult{Containers: []ipc.ContainerInfo{{ID: test.id, State: test.state, StackID: "stack", Service: test.service, Health: test.health, ExitCode: test.exitCode}}})
			if err := node.Apply(run.StackStateChanged{StackID: "stack", To: run.StateRunningPrimary, Timestamp: time.Now().UTC()}, time.Second); err != nil {
				t.Fatal(err)
			}
			orch.handleContainerState(ctx, ipc.ContainerStateEvent{StackID: "stack", ContainerID: "old", Status: "die"})
			instance, _ := node.FSM().State("stack")
			if instance.State != test.want {
				t.Fatalf("state %s want %s", instance.State, test.want)
			}
		})
	}
	t.Run("confirmed unhealthy container recovers on the active host", func(t *testing.T) {
		if err := node.Apply(run.StackStateChanged{StackID: "stack", To: run.StateRunningPrimary, Timestamp: time.Now().UTC()}, time.Second); err != nil {
			t.Fatal(err)
		}
		assertState := func(want run.State) {
			t.Helper()
			instance, _ := node.FSM().State("stack")
			if instance.State != want {
				t.Fatalf("state = %s, want %s", instance.State, want)
			}
		}
		setHealth := func(health string) {
			listing.Store(ipc.DockerListResult{Containers: []ipc.ContainerInfo{
				{ID: "current", Service: "app", State: "running", Health: health},
				{ID: "done", Service: "setup", State: "exited", Health: "none"},
			}})
		}
		setHealth("unhealthy")
		orch.handleContainerHealth(ctx, ipc.ContainerHealthEvent{StackID: "stack", ContainerID: "removed", Health: "unhealthy"})
		assertState(run.StateRunningPrimary)
		orch.handleContainerHealth(ctx, ipc.ContainerHealthEvent{StackID: "stack", ContainerID: "current", Health: "unhealthy"})
		assertState(run.StateFailing)
		setHealth("healthy")
		orch.handleContainerHealth(ctx, ipc.ContainerHealthEvent{StackID: "stack", ContainerID: "current", Health: "healthy"})
		assertState(run.StateRunningPrimary)
	})
}

func TestControlRestartDoesNotRedispatchCommittedHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db := testdb.Start(t)
	if err := rqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(db)
	source := "name: restored\nx-fl-stack:\n  nodes: {node: {type: primary}}\n  failover: {mode: manual}\n  storage: {pool: floatlab}\nservices:\n  app: {image: 'alpine:3.20'}\n"
	if err := store.CreateStack(ctx, &config.Stack{ID: "restored", Name: "restored", PrimaryNodeID: "node", ZFSDataset: "floatlab/restored", ComposeYAML: source}); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	makeNode := func() *floatraft.Node {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := listener.Addr().String()
		listener.Close()
		node, err := floatraft.NewNode(floatraft.Config{NodeID: "test", BindAddr: address, AdvertiseAddr: address, DataDir: dataDir, Bootstrap: true}, zap.NewNop())
		if err != nil {
			t.Fatal(err)
		}
		return node
	}
	waitLeader := func(node *floatraft.Node) {
		deadline := time.Now().Add(3 * time.Second)
		for !node.IsLeader() && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if !node.IsLeader() {
			t.Fatal("raft leader not ready")
		}
		if err := node.Barrier(time.Second); err != nil {
			t.Fatal(err)
		}
	}
	original := makeNode()
	waitLeader(original)
	for _, state := range []run.State{run.StateProvisioning, run.StateIdle, run.StateStarting, run.StateRunningPrimary} {
		if err := original.Apply(run.StackStateChanged{StackID: "restored", To: state, Timestamp: time.Now().UTC()}, time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if err := original.Shutdown(); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "restore.sock")
	server := ipc.NewServer(socket, zap.NewNop())
	var calls atomic.Int32
	for _, name := range []string{"fs.dataset.create", "compose.up"} {
		server.Handle(name, func(context.Context, json.RawMessage) (any, error) {
			calls.Add(1)
			return nil, fmt.Errorf("historical action was redispatched")
		})
	}
	go server.Run(ctx)
	pool := hostclient.NewPool(zap.NewNop())
	defer pool.Close()
	pool.Register("node", socket)
	restored := makeNode()
	defer restored.Shutdown()
	orch := New(store, restored, pool, db, zap.NewNop())
	done := make(chan error, 1)
	go func() { done <- orch.Run(ctx) }()
	waitLeader(restored)
	time.Sleep(200 * time.Millisecond) // Allow a wrongly replayed action to reach the IPC handler.
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("orchestrator: %v", err)
	}
	state, ok := restored.FSM().State("restored")
	if !ok || state.State != run.StateRunningPrimary || calls.Load() != 0 {
		t.Fatalf("restart replay: state=%+v commands=%d", state, calls.Load())
	}
}

func TestProvisioningFailureFinishesStartOperation(t *testing.T) {
	ctx := t.Context()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "local.sqlite"), "node")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := rqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(db)
	node, err := floatraft.NewLocalNode(ctx, db, "node", zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	pool := hostclient.NewPool(zap.NewNop())
	defer pool.Close()
	now := time.Now().UTC()
	stack := &config.Stack{ID: "app", Name: "app", PrimaryNodeID: "node", ZFSDataset: "floatlab/app", ComposeYAML: "services: {app: {image: nginx}}"}
	if err := store.CreateStack(ctx, stack); err != nil {
		t.Fatal(err)
	}
	if err := node.Apply(run.StackStateChanged{StackID: stack.ID, NodeID: "node", From: run.StateIdle, To: run.StateProvisioning, Event: run.EventCreateStack, Timestamp: now}, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := db.Execute(ctx, []rqlite.Statement{{
		SQL:    `INSERT INTO operations(id,stack_id,action,actor,state,checkpoint,created_at,updated_at) VALUES(?,?, 'start','test','running','accepted',?,?)`,
		Params: []any{"install-operation", stack.ID, now, now},
	}}); err != nil {
		t.Fatal(err)
	}
	orch := New(store, node, pool, db, zap.NewNop())
	orch.doProvision(ctx, stack.ID, now)
	instance, found := node.FSM().State(stack.ID)
	result, err := db.Query(ctx, rqlite.Statement{SQL: `SELECT state, error FROM operations WHERE id='install-operation'`})
	if !found || instance.State != run.StateFailed || err != nil || len(result.Values) != 1 || result.Values[0][0] != "failed" || result.Values[0][1] == nil {
		t.Fatalf("expected failed provisioning and operation: %+v %+v %v", instance, result, err)
	}
}
