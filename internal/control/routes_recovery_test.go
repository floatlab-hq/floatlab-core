package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
)

func TestDeploymentRecovery(t *testing.T) {
	const id = "5afb34d9-7fa4-46a7-a5eb-f4c073cda364"
	const path = "/api/v1/stacks/" + id + "/recovery"
	const project = "name: web\nservices:\n  web:\n    image: alpine\n    volumes: ['./data:/data']\n"
	for _, test := range []struct {
		name           string
		previous, next run.State
		code           int
	}{
		{"retry", run.StateProvisioning, run.StateAdding, 202},
		{"startup", run.StateStarting, run.StateStarting, 202},
		{"stale", run.StateAdding, run.StateFailed, 409},
		{"conflict", run.StateProvisioning, run.StateFailed, 409},
		{"wrong name", run.StateProvisioning, run.StateFailed, 409},
		{"busy", run.StateProvisioning, run.StateFailed, 409},
		{"snapshot error", run.StateProvisioning, run.StateFailed, 502},
		{"wrong receipt", run.StateProvisioning, run.StateFailed, 502},
		{"unrelated failure", run.StateStopping, run.StateFailed, 409},
		{"network", run.StateStarting, run.StateFailed, 409},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _ := peerWorkloadServer(t, "node-a")
			source := project
			if test.name == "network" {
				source += "    ports: ['8080:80']\n"
			}
			if err := s.store.CreateStack(t.Context(), &config.Stack{ID: id, Name: "web", PrimaryNodeID: "node-a", ZFSDataset: "floatlab/web", ComposeYAML: source}); err != nil {
				t.Fatal(err)
			}
			for _, state := range []run.State{test.previous, run.StateFailed} {
				if err := s.raft.Apply(run.StackStateChanged{StackID: id, NodeID: "node-a", To: state, Timestamp: time.Now().UTC()}, time.Second); err != nil {
					t.Fatal(err)
				}
			}
			var snapshots, reads atomic.Int32
			s.hosts = moveTestHosts(t, "node-a", map[string]ipc.Handler{
				"fs.dataset.list": func(context.Context, json.RawMessage) (any, error) {
					datasets := []ipc.DatasetInfoResult{
						{Name: "floatlab/web", Mountpoint: "/floatlab/web"},
						{Name: "floatlab/web/data", Mountpoint: "/floatlab/web/data"},
						{Name: "floatlab/web2", Mountpoint: "/floatlab/web2"},
					}
					if reads.Add(1) > 1 && test.name == "stale" {
						datasets[1].CreatedAt = "different"
					}
					if test.name == "conflict" {
						datasets[2].Mountpoint = "/floatlab/web/data"
					}
					return ipc.DatasetListResult{Datasets: datasets}, nil
				},
				"net.config.status": func(context.Context, json.RawMessage) (any, error) { return map[string]any{}, nil },
				"fs.snapshot.create": func(_ context.Context, raw json.RawMessage) (any, error) {
					snapshots.Add(1)
					var p ipc.SnapshotCreatePayload
					if json.Unmarshal(raw, &p) != nil || !p.Recursive || p.Dataset != "floatlab/web" || p.Name != "recovery-"+p.Properties["floatlab:operation-id"] {
						t.Errorf("snapshot %s", raw)
					}
					if test.name == "snapshot error" {
						return nil, errors.New("disk unavailable")
					}
					if test.name == "wrong receipt" {
						return map[string]string{"snapshot": "another"}, nil
					}
					return map[string]string{"snapshot": p.Dataset + "@" + p.Name}, nil
				},
			})
			unauth := httptest.NewRecorder()
			s.Handler().ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, path, nil))
			if unauth.Code != 401 {
				t.Fatalf("unauthenticated %d", unauth.Code)
			}
			if test.name == "busy" {
				if err := s.db.Execute(t.Context(), []rqlite.Statement{{SQL: "INSERT INTO operations(id,stack_id,action,actor,state,checkpoint,payload,created_at,updated_at) VALUES('other',?,'start','operator','pending','accepted','',?,?)", Params: []any{id, time.Now(), time.Now()}}}); err != nil {
					t.Fatal(err)
				}
			}
			response := peerRequest(t, s, "GET", path, "")
			if test.name == "unrelated failure" {
				if response.Code != 409 || reads.Load() != 0 {
					t.Fatalf("unexpected preview %d", response.Code)
				}
				return
			}
			var p recoveryPreview
			if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &p) != nil || len(p.Datasets) != 2 || p.Datasets[1].Action != "reuse" || snapshots.Load() != 0 {
				t.Fatalf("preview %d %s", response.Code, response.Body.String())
			}
			if (test.name == "conflict" || test.name == "network" || test.name == "busy") != (len(p.Blockers) > 0) {
				t.Fatalf("blockers %v", p.Blockers)
			}
			name := "web"
			if test.name == "wrong name" {
				name = "other"
			}
			body := fmt.Sprintf(`{"token":%q,"confirm_name":%q}`, p.Token, name)
			response = peerRequest(t, s, "POST", path, body)
			if response.Code != test.code {
				t.Fatalf("retry %d %s", response.Code, response.Body.String())
			}
			if state, _ := s.raft.FSM().State(id); state.State != test.next {
				t.Fatalf("unexpected state %s", state.State)
			}
			if test.code == 202 {
				replay := peerRequest(t, s, "POST", path, body)
				if replay.Body.String() != response.Body.String() || !strings.Contains(response.Body.String(), "recovery-") {
					t.Fatalf("replay %s", replay.Body.String())
				}
				op, err := s.ops.ActiveForStack(t.Context(), id)
				if err != nil || op == nil || op.Action != "start" {
					t.Fatalf("operation %v %v", op, err)
				}
				if busy := peerRequest(t, s, "POST", strings.TrimSuffix(path, "recovery")+"start", ""); busy.Code != 409 {
					t.Fatalf("duplicate start %d", busy.Code)
				}
			}
			if (test.code == 409 && snapshots.Load() != 0) || (test.code != 409 && snapshots.Load() != 1) {
				t.Fatalf("unexpected snapshots %d", snapshots.Load())
			}
		})
	}
}

func TestDeploymentRecoveryStorage(t *testing.T) {
	const root = "floatlab/web"
	mounts := map[string]compose.Mount{root + "/data": {Type: "bind"}}
	result := ipc.DatasetListResult{Datasets: []ipc.DatasetInfoResult{
		{Name: root, Mountpoint: "/" + root},
		{Name: root + "/old", Mountpoint: "/" + root + "/old"},
	}}
	preview := recoveryPreview{FailedDuring: run.StateProvisioning}
	preview.inspectStorage(root, mounts, result)
	if len(preview.Blockers) != 0 || len(preview.Datasets) != 3 || preview.Datasets[1].Action != "create" || preview.Datasets[2].Action != "retain" {
		t.Fatalf("new bind or unused dataset misidentified: %+v", preview)
	}
	preview = recoveryPreview{FailedDuring: run.StateStarting}
	preview.inspectStorage(root, mounts, result)
	if len(preview.Blockers) != 1 || preview.Datasets[1].Action != "blocked" {
		t.Fatalf("start would bypass missing dataset: %+v", preview)
	}
	result.Datasets[1].Mountpoint = "/other"
	preview = recoveryPreview{FailedDuring: run.StateProvisioning}
	preview.inspectStorage(root, mounts, result)
	if len(preview.Blockers) != 1 || preview.Datasets[2].Action != "blocked" {
		t.Fatalf("unexpected retained mountpoint accepted: %+v", preview)
	}
	preview = recoveryPreview{FailedDuring: run.StateAdding}
	preview.inspectStorage(root, nil, ipc.DatasetListResult{})
	if len(preview.Blockers) != 1 || preview.Datasets[0].Action != "blocked" {
		t.Fatalf("missing project root accepted: %+v", preview)
	}
}
