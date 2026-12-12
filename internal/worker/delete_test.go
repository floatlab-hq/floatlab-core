package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	floatraft "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

func TestStackDeletePurgesOwnedRecoveryTrees(t *testing.T) {
	for _, scenario := range []struct {
		name, blocked, dependency string
		purge                     bool
		separate                  bool
	}{
		{name: "retain"},
		{name: "purge", purge: true},
		{name: "terminate then purge", purge: true, separate: true},
		{name: "newer-depends-on-older", purge: true, blocked: "restore-newer", dependency: "restore-older"},
		{name: "older-depends-on-newer", purge: true, blocked: "restore-older", dependency: "restore-newer"},
		{name: "foreign-clone-blocks-purge", purge: true, blocked: "restore-older", dependency: "restore-foreign"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "delete.sqlite"), "node")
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
			if err := store.CreateStack(ctx, &config.Stack{ID: "app", Name: "app", ZFSDataset: "floatlab/app", ComposeYAML: "services: {}"}); err != nil {
				t.Fatal(err)
			}
			raft, err := floatraft.NewLocalNode(ctx, db, "node", zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			if err := raft.Apply(run.StackStateChanged{StackID: "app", To: run.StateRunningPrimary, NodeID: "node", Timestamp: time.Now().UTC()}, time.Second); err != nil {
				t.Fatal(err)
			}
			assertPhase := func(want run.State) error {
				instance, ok := raft.FSM().State("app")
				if !ok || instance.State != want {
					return errors.New("expected stack to be " + string(want))
				}
				return nil
			}
			ops := operation.NewStore(db)
			for _, op := range []operation.Operation{
				{ID: "restore-older", StackID: "app", Action: "restore", State: "succeeded"},
				{ID: "restore-newer", StackID: "app", Action: "restore", State: "succeeded"},
				{ID: "restore-foreign", StackID: "another", Action: "restore", State: "succeeded"},
				{ID: "delete", StackID: "app", Action: "delete", State: "pending"},
			} {
				if err := ops.Create(ctx, op); err != nil {
					t.Fatal(err)
				}
			}
			dir, err := os.MkdirTemp("/tmp", "delete-worker-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			socket := filepath.Join(dir, "host.sock")
			daemon := ipc.NewServer(socket, zap.NewNop())
			for _, command := range []string{"ping", "net.veth.delete"} {
				daemon.Handle(command, func(context.Context, json.RawMessage) (any, error) { return nil, nil })
			}
			daemon.Handle("compose.stop", func(context.Context, json.RawMessage) (any, error) { return nil, assertPhase(run.StateStopping) })
			daemon.Handle("compose.down", func(_ context.Context, raw json.RawMessage) (any, error) {
				var p ipc.ComposeDownPayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if !p.RemoveVolumes || !p.ProjectOnly {
					return nil, errors.New("termination must remove project-owned Docker volumes")
				}
				return nil, assertPhase(run.StateTerminating)
			})
			remaining := map[string]bool{"floatlab/app-recovery-restore-older": true, "floatlab/app-recovery-restore-newer": true, "floatlab/app-restore-restore-older": true, "floatlab/app-recovery-restore-foreign": true}
			daemon.Handle("fs.dataset.destroy", func(_ context.Context, raw json.RawMessage) (any, error) {
				if err := assertPhase(run.StatePurging); err != nil {
					return nil, err
				}
				var p ipc.DatasetDestroyPayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if !p.Recursive {
					return nil, errors.New("purge must include descendants")
				}
				if p.Dataset == "floatlab/app-recovery-"+scenario.blocked && remaining["floatlab/app-recovery-"+scenario.dependency] {
					return nil, errors.New("snapshot has dependent clone")
				}
				if p.Dataset == "floatlab/app" && (remaining["floatlab/app-recovery-restore-older"] || remaining["floatlab/app-recovery-restore-newer"] || remaining["floatlab/app-restore-restore-older"]) {
					return nil, errors.New("active snapshots have dependent recovery clones")
				}
				delete(remaining, p.Dataset)
				return nil, nil
			})
			done := make(chan error, 1)
			go func() { done <- daemon.Run(ctx) }()
			defer func() { cancel(); <-done }()
			pool := hostclient.NewPool(zap.NewNop())
			defer pool.Close()
			pool.Register("node", socket)
			deadline := time.Now().Add(time.Second)
			for {
				if _, err := pool.Execute(ctx, "node", "ping", nil); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("IPC did not start")
				}
				time.Sleep(time.Millisecond)
			}
			w := &Worker{db: db, store: store, ops: ops, pool: pool, raft: raft}
			payload := StackDeletePayload{OperationID: "delete", StackID: "app", NodeID: "node", DatasetPath: "floatlab/app", Purge: scenario.purge}
			if scenario.separate {
				payload.Purge = false
				raw, _ := json.Marshal(payload)
				if err := w.handleStackDelete(ctx, raw); err != nil {
					t.Fatal(err)
				}
				if err := assertPhase(run.StateTerminated); err != nil {
					t.Fatal(err)
				}
				if err := ops.Create(ctx, operation.Operation{ID: "purge", StackID: "app", Action: "delete", State: "pending"}); err != nil {
					t.Fatal(err)
				}
				payload.OperationID, payload.Purge = "purge", true
			}
			raw, _ := json.Marshal(payload)
			err = w.handleStackDelete(ctx, raw)
			if scenario.dependency == "restore-foreign" {
				if err == nil || !remaining["floatlab/app-recovery-restore-foreign"] || !remaining["floatlab/app-recovery-restore-older"] {
					t.Fatalf("foreign clone was not protected: %v, remaining %v", err, remaining)
				}
				if err := assertPhase(run.StatePurging); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]bool{"floatlab/app-recovery-restore-foreign": true}
			if !scenario.purge {
				want["floatlab/app-recovery-restore-older"] = true
				want["floatlab/app-recovery-restore-newer"] = true
				want["floatlab/app-restore-restore-older"] = true
			}
			if !reflect.DeepEqual(remaining, want) {
				t.Fatalf("remaining datasets = %v; want %v", remaining, want)
			}
			phase := run.StateTerminated
			if scenario.purge {
				phase = run.StatePurged
			}
			if err := assertPhase(phase); err != nil {
				t.Fatal(err)
			}
			stack, err := store.CatalogStack(ctx, "app")
			if scenario.purge && !errors.Is(err, config.ErrStackNotFound) || !scenario.purge && (err != nil || stack.ComposeYAML != "services: {}") {
				t.Fatalf("catalog after removal: %+v, %v", stack, err)
			}
		})
	}
}
