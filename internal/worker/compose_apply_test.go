package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostnetwork"
	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	floatraft "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

func TestComposeApplyRecoveryStaysQueuedPastRetryLimit(t *testing.T) {
	ctx := t.Context()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "worker.sqlite"), "node")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := rqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := EnqueueTask(ctx, db, "apply-op", TaskStackApply, "app", StackApplyPayload{Phase: applyRollback}); err != nil {
		t.Fatal(err)
	}
	if err := db.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE tasks SET attempts=?,updated_at='2000-01-01' WHERE id='apply-op'`, Params: []any{maxAttempts - 1}}}); err != nil {
		t.Fatal(err)
	}
	w := &Worker{db: db, log: zap.NewNop(), workerID: "test"}
	w.handlers = map[string]Handler{
		TaskStackApply: func(context.Context, json.RawMessage) error { return errors.New("temporary database failure") },
	}
	if err := w.poll(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(ctx, rqlite.Statement{SQL: `SELECT state,json_extract(payload,'$.phase') FROM tasks WHERE id='apply-op'`})
	if err != nil || len(rows.Values) != 1 || rows.Values[0][0] != "pending" || rows.Values[0][1] != applyRollback {
		t.Fatalf("rollback did not stay queued: %+v, %v", rows, err)
	}
}

func TestComposeApplyPreflightAndRollback(t *testing.T) {
	const readinessTimeout = 2 * time.Second
	const previous = `name: app
services:
  db:
    image: postgres
    volumes:
      - type: volume
        source: data
        target: /data
        x-fl-quota: 1G
volumes:
  data: {}
`
	const candidate = `name: app
services:
  db:
    image: postgres
    environment:
      MODE: candidate
    ports:
      - "5432:5432"
    volumes:
      - type: volume
        source: data
        target: /data
        x-fl-quota: 2G
      - cache:/cache
volumes:
  data: {}
  cache: {}
`
	for _, test := range []struct {
		name, fail, wantPhase string
		state                 run.State
		wantCalls             []string
		retained              bool
	}{
		{name: "invalid on host", state: run.StateRunningPrimary, fail: "compose.validate", wantPhase: "preflight", wantCalls: []string{"baseline", "validate"}},
		{name: "saved runtime differs", state: run.StateRunningPrimary, fail: "baseline", wantPhase: "preflight", wantCalls: []string{"baseline"}},
		{name: "failed before address assignment", state: run.StateFailed, wantPhase: applyDone, wantCalls: []string{"verify-stopped", "validate", "network-add", "create-cache", "quota-2G", "publish"}},
		{name: "failed with live containers", state: run.StateFailed, fail: "active", wantPhase: "preflight", wantCalls: []string{"verify-stopped"}},
		{name: "failed with missing container status", state: run.StateFailed, fail: "unknown", wantPhase: "preflight", wantCalls: []string{"verify-stopped"}},
		{name: "stopped", state: run.StateIdle, wantPhase: applyDone, wantCalls: []string{"validate", "network-add", "create-cache", "quota-2G", "publish"}},
		{name: "running failure", state: run.StateRunningPrimary, fail: "compose.up", wantPhase: "rolled-back", wantCalls: []string{"baseline", "validate", "network-add", "create-cache", "quota-2G", "up-candidate", "quota-1G", "up-previous", "network-del"}},
		{name: "candidate up exceeds readiness timeout", state: run.StateRunningPrimary, fail: "deadline", wantPhase: "rolled-back", wantCalls: []string{"baseline", "validate", "network-add", "create-cache", "quota-2G", "up-candidate", "quota-1G", "up-previous", "network-del"}},
		{name: "publication failure", state: run.StateRunningPrimary, fail: "compose.source.write", wantPhase: "rolled-back", wantCalls: []string{"baseline", "validate", "network-add", "create-cache", "quota-2G", "up-candidate", "publish", "quota-1G", "publish", "up-previous", "network-del"}},
		{name: "retained mount properties roll back", state: run.StateRunningPrimary, fail: "compose.up", wantPhase: "rolled-back", retained: true, wantCalls: []string{"baseline", "validate", "network-add", "create-cache", "quota-none", "quota-2G", "up-candidate", "quota-3221225472", "quota-1G", "up-previous", "network-del"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			candidate := candidate
			previous := previous
			if test.state == run.StateFailed {
				previous = strings.Replace(previous, "    volumes:", "    ports: ['5432:5432']\n    volumes:", 1)
				candidate = "x-fl-network-pool: lan\n" + candidate
			}
			if test.fail == "deadline" {
				candidate = "x-fl-health-timeout: " + readinessTimeout.String() + "\n" + candidate
			}
			db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "apply.sqlite"), "node")
			if err != nil {
				cancel()
				t.Fatal(err)
			}
			defer db.Close()
			defer cancel()
			if err := rqlite.Migrate(ctx, db); err != nil {
				t.Fatal(err)
			}
			if err := config.Migrate(ctx, db); err != nil {
				t.Fatal(err)
			}
			cfg := config.NewStore(db)
			stack := &config.Stack{ID: "app", Name: "app", PrimaryNodeID: "node", ZFSDataset: "floatlab/app", ComposeYAML: previous}
			if err := cfg.CreateStack(ctx, stack); err != nil {
				t.Fatal(err)
			}
			pool := ipam.Pool{Name: "lan", CIDR: "192.0.2.0/24", StartIP: "192.0.2.10", EndIP: "192.0.2.20", NodeIDs: []string{"node"}}
			if err := ipam.SavePool(ctx, db, &pool); err != nil {
				t.Fatal(err)
			}
			lifecycle, err := floatraft.NewLocalNode(ctx, db, "node", zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			generation := time.Now().UTC()
			if err := lifecycle.Apply(run.StackStateChanged{StackID: "app", NodeID: "node", To: test.state, Timestamp: generation}, time.Second); err != nil {
				t.Fatal(err)
			}
			ops := operation.NewStore(db)
			if err := ops.Create(ctx, operation.Operation{ID: "one", StackID: "app", Action: "apply", State: "pending"}); err != nil {
				t.Fatal(err)
			}
			dir, err := os.MkdirTemp("/tmp", "apply-worker-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(dir)
			socket := filepath.Join(dir, "host.sock")
			host := ipc.NewServer(socket, zap.NewNop())
			var calls []string
			host.Handle("ping", func(context.Context, json.RawMessage) (any, error) { return nil, nil })
			host.Handle("compose.running-images", func(_ context.Context, raw json.RawMessage) (any, error) {
				calls = append(calls, "baseline")
				var p ipc.InspectStackImagesPayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if p.Source != previous || strings.Contains(p.ComposeFile, "candidate") {
					return nil, errors.New("checked the wrong baseline")
				}
				return ipc.ComposeRunningImages{ConfigurationMatches: test.fail != "baseline"}, nil
			})
			host.Handle("compose.validate", func(_ context.Context, raw json.RawMessage) (any, error) {
				calls = append(calls, "validate")
				if test.fail == "compose.validate" {
					return nil, errors.New("invalid on workload host")
				}
				return nil, nil
			})
			host.Handle("net.settings.get", func(context.Context, json.RawMessage) (any, error) {
				status := hostnetwork.Status{Live: hostnetwork.Live{PrimaryAddresses: []string{"192.0.2.2/24"}}}
				if test.state != run.StateFailed {
					status.Config.DefaultPoolID = pool.ID
				}
				return status, nil
			})
			for cmd, event := range map[string]string{"net.service.add": "network-add", "net.service.del": "network-del"} {
				host.Handle(cmd, func(context.Context, json.RawMessage) (any, error) {
					calls = append(calls, event)
					return nil, nil
				})
			}
			host.Handle("compose.source.write", func(_ context.Context, raw json.RawMessage) (any, error) {
				calls = append(calls, "publish")
				var p ipc.ComposeSourcePayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if test.fail == "compose.source.write" && p.ComposeFile == candidate {
					return nil, errors.New("candidate failed to publish to project dataset")
				}
				return nil, nil
			})
			host.Handle("fs.dataset.create", func(_ context.Context, raw json.RawMessage) (any, error) {
				var p ipc.DatasetCreatePayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				calls = append(calls, "create-"+filepath.Base(p.Dataset))
				return nil, nil
			})
			host.Handle("fs.dataset.list", func(context.Context, json.RawMessage) (any, error) {
				result := ipc.DatasetListResult{}
				if test.retained {
					result.Datasets = append(result.Datasets, ipc.DatasetInfoResult{Name: "floatlab/app/cache", Mountpoint: "/floatlab/app/cache", RecordSize: "16384", Compression: "gzip", Quota: 3221225472})
				}
				return result, nil
			})
			host.Handle("fs.dataset.set", func(_ context.Context, raw json.RawMessage) (any, error) {
				var p ipc.DatasetSetPayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				calls = append(calls, "quota-"+p.Properties["quota"])
				return nil, nil
			})
			host.Handle("compose.up", func(ctx context.Context, raw json.RawMessage) (any, error) {
				var p ipc.ComposeUpPayload
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if strings.Contains(p.ComposeFile, "candidate") {
					calls = append(calls, "up-candidate")
					if !strings.Contains(p.ComposeFile, "192.0.2.10") {
						return nil, errors.New("candidate runtime missing allocated IP")
					}
					if test.fail == "compose.up" {
						return nil, errors.New("cannot start candidate")
					}
					if test.fail == "deadline" {
						deadline, ok := ctx.Deadline()
						if !ok || time.Until(deadline) > readinessTimeout {
							return nil, errors.New("candidate Compose did not receive the readiness deadline")
						}
						<-ctx.Done()
						return nil, ctx.Err()
					}
				} else {
					calls = append(calls, "up-previous")
				}
				return nil, nil
			})
			host.Handle("docker.list", func(context.Context, json.RawMessage) (any, error) {
				if test.state == run.StateFailed {
					calls = append(calls, "verify-stopped")
					if test.fail == "unknown" {
						return ipc.DockerListResult{}, nil
					}
					if test.fail != "active" {
						return ipc.DockerListResult{Containers: []ipc.ContainerInfo{}}, nil
					}
				}
				return ipc.DockerListResult{Containers: []ipc.ContainerInfo{{Service: "db", State: "running", Health: "none"}}}, nil
			})
			done := make(chan error, 1)
			go func() { done <- host.Run(ctx) }()
			defer func() { cancel(); <-done }()
			hosts := hostclient.NewPool(zap.NewNop())
			defer hosts.Close()
			hosts.Register("node", socket)
			deadline := time.Now().Add(time.Second)
			for {
				if _, err := hosts.Execute(ctx, "node", "ping", nil); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("IPC did not start")
				}
				time.Sleep(time.Millisecond)
			}
			job := StackApplyPayload{OperationID: "one", StackID: "app", NodeID: "node", DatasetPath: "floatlab/app", Previous: previous, Candidate: candidate, ExpectedState: test.state, ExpectedUpdatedAt: generation}
			if test.state == run.StateRunningPrimary {
				job.Lifecycle = run.StackStateChanged{StackID: "app", NodeID: "node", From: test.state, ExpectedUpdatedAt: generation, To: run.StateUpdating, Event: run.EventUpdateStack, Timestamp: time.Now().UTC()}
			}
			if err := EnqueueTask(ctx, db, "apply-one", TaskStackApply, "app", job); err != nil {
				t.Fatal(err)
			}
			w := New(db, cfg, hosts, lifecycle, zap.NewNop())
			if err := w.poll(ctx); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(calls, test.wantCalls) {
				t.Errorf("calls = %v, want %v", calls, test.wantCalls)
			}
			op, err := ops.Get(ctx, "one")
			if err != nil || op.Checkpoint != test.wantPhase {
				t.Fatalf("operation = %+v, err = %v", op, err)
			}
			if test.fail == "deadline" && !strings.Contains(op.Error, "within "+readinessTimeout.String()) {
				t.Fatalf("operation did not report its readiness deadline: %+v", op)
			}
			wantSource := previous
			if test.wantPhase == applyDone {
				wantSource = candidate
			}
			source, err := cfg.ReadStackCompose(ctx, "app")
			if err != nil || source != wantSource {
				t.Fatalf("unexpected saved Compose: %v\n%s", err, source)
			}
			if inst, ok := lifecycle.FSM().State("app"); !ok || inst.State != test.state {
				t.Fatalf("workload lifecycle changed: %+v", inst)
			}
			_, allocated, err := ipam.StackService(ctx, db, "app")
			if err != nil || allocated != (test.wantPhase == applyDone) {
				t.Fatalf("network allocated = %v, err = %v", allocated, err)
			}
		})
	}
}
