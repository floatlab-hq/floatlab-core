package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	floatraft "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

func TestProvisionFailureCleansUpNetwork(t *testing.T) {
	for _, tc := range []struct {
		name, failAt, wantError string
		wantCommands            []string
	}{
		{
			name: "missing pool leaves storage untouched", wantError: "no eligible named or host-default network pool",
		},
		{
			name: "address install fails after reservation", failAt: "net.service.add", wantError: "injected failure",
			wantCommands: []string{"net.service.add", "net.service.del"},
		},
		{
			name: "child dataset creation fails after address and root dataset", failAt: "child", wantError: "injected failure",
			wantCommands: []string{"net.service.add", "create floatlab/partial-app", "create floatlab/partial-app/data", "net.service.del"},
		},
		{
			name: "Compose write fails after network and datasets", failAt: "compose.source.write", wantError: "injected failure",
			wantCommands: []string{"net.service.add", "create floatlab/partial-app", "create floatlab/partial-app/data", "compose.source.write", "net.service.del"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			orch, generation := provisionFixture(t, "services: {app: {image: nginx, ports: ['8080:80'], volumes: ['data:/data']}}\nvolumes: {data: {}}")
			if tc.failAt != "" {
				pool := ipam.Pool{Name: "lan", CIDR: "192.0.2.0/24", StartIP: "192.0.2.20", EndIP: "192.0.2.20", NodeIDs: []string{"node"}}
				if err := ipam.SavePool(ctx, orch.db, &pool); err != nil {
					t.Fatal(err)
				}
				status := map[string]any{
					"config": map[string]string{"default_pool_id": pool.ID},
					"live":   map[string][]string{"primary_addresses": {"192.0.2.10/24"}},
				}
				stackNetworkFixture(t, orch, generation, tc.failAt, tc.wantError, tc.wantCommands, status)
				return
			}
			stackNetworkFixture(t, orch, generation, tc.failAt, tc.wantError, tc.wantCommands, map[string]any{})
		})
	}
}

func stackNetworkFixture(t *testing.T, orch *Orchestrator, generation time.Time, failAt, wantError string, wantCommands []string, status map[string]any) {
	t.Helper()
	commands := make(chan string, 12)
	handler := func(action string) ipc.Handler {
		return func(_ context.Context, raw json.RawMessage) (any, error) {
			command, failingAction := action, action
			if action == "fs.dataset.create" {
				var p ipc.DatasetCreatePayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				command = "create " + p.Dataset
				if p.Dataset == "floatlab/partial-app/data" {
					failingAction = "child"
				}
			}
			commands <- command
			if failingAction == failAt {
				return nil, errors.New("injected failure")
			}
			return nil, nil
		}
	}
	stackHostHandlers(t, orch, map[string]ipc.Handler{
		"net.settings.get": func(context.Context, json.RawMessage) (any, error) { return status, nil },
		"net.service.add":  handler("net.service.add"), "net.service.del": handler("net.service.del"),
		"fs.dataset.create": handler("fs.dataset.create"), "compose.source.write": handler("compose.source.write"),
	})
	ctx := t.Context()
	orch.doProvision(ctx, "app", generation)
	var got []string
	for len(commands) > 0 {
		got = append(got, <-commands)
	}
	if !slices.Equal(got, wantCommands) {
		t.Errorf("host effects = %v, want %v", got, wantCommands)
	}
	if _, allocated, err := ipam.StackService(ctx, orch.db, "app"); err != nil || allocated {
		t.Fatalf("failed provision kept its IP allocation: allocated=%v, err=%v", allocated, err)
	}
	events, err := orch.db.Query(ctx, rqlite.Statement{SQL: "SELECT type FROM dns_outbox WHERE stack_id='app'"})
	if err != nil || len(events.Values) != 0 {
		t.Fatalf("failed provision announced its IP: events=%+v, err=%v", events, err)
	}
	state, _ := orch.raft.FSM().State("app")
	op, err := orch.ops.Get(ctx, "install")
	if err != nil || state.State != run.StateFailed || op.State != "failed" || !strings.Contains(op.Error, wantError) {
		t.Fatalf("provisioning outcome = %+v, operation = %+v, err = %v", state, op, err)
	}
}

func provisionFixture(t *testing.T, source string) (*Orchestrator, time.Time) {
	t.Helper()
	ctx := t.Context()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "local.sqlite"), "node")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := rqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(db)
	if err := store.CreateStack(ctx, &config.Stack{ID: "app", Name: "partial-app", PrimaryNodeID: "node", ZFSDataset: "floatlab/partial-app", ComposeYAML: source}); err != nil {
		t.Fatal(err)
	}
	raft, err := floatraft.NewLocalNode(ctx, db, "node", zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	generation := time.Now().UTC()
	if err := raft.Apply(run.StackStateChanged{StackID: "app", NodeID: "node", To: run.StateProvisioning, Timestamp: generation}, time.Second); err != nil {
		t.Fatal(err)
	}
	pool := hostclient.NewPool(zap.NewNop())
	t.Cleanup(pool.Close)
	orch := New(store, raft, pool, db, zap.NewNop())
	if err := orch.ops.Create(ctx, operation.Operation{ID: "install", StackID: "app", Action: "start", Actor: "test", State: "running", CreatedAt: generation, UpdatedAt: generation}); err != nil {
		t.Fatal(err)
	}
	return orch, generation
}

func TestProvisionStagingLeavesRetainedBindDataInPlace(t *testing.T) {
	orch, _ := provisionFixture(t, "services: {app: {image: nginx}}")
	const existing = "floatlab/partial-app/data"
	const newBind = "floatlab/partial-app/new"
	const volume = "floatlab/partial-app/volume"
	requested := map[string]compose.Mount{
		existing: {Type: "bind", Dataset: existing, Source: "./data"},
		newBind:  {Type: "bind", Dataset: newBind, Source: "./new"},
		volume:   {Type: "volume", Dataset: volume},
	}
	stackHost(t, orch, "fs.dataset.list", func(_ context.Context, raw json.RawMessage) (any, error) {
		var p ipc.DatasetListPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if p.Parent != "floatlab" {
			return nil, errors.New("list must work before the app's parent dataset exists")
		}
		return ipc.DatasetListResult{Datasets: []ipc.DatasetInfoResult{{Name: existing, Mountpoint: "/" + existing}}}, nil
	})
	stack, err := orch.store.GetStack(t.Context(), "app")
	if err != nil {
		t.Fatal(err)
	}
	binds, err := orch.newProvisionBinds(t.Context(), stack, requested)
	if err != nil {
		t.Fatal(err)
	}
	if len(binds) != 1 || binds[newBind].Source != "./new" {
		t.Fatalf("only the new bind should be staged: %+v", binds)
	}
}
