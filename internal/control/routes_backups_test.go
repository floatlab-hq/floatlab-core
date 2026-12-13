package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/api/openapi"
	"github.com/floatlab/floatlab-core/internal/testdb"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/notify"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

func TestBackupTargetAPIValidationAndCleanupContract(t *testing.T) {
	db := testdb.Start(t)
	ctx := context.Background()
	if err := rqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	cfg := config.NewStore(db)
	for _, id := range []string{"source", "backup"} {
		if err := cfg.CreateNode(ctx, &config.Node{ID: id, Name: id, Hostname: id, Addresses: []config.NodeAddress{{Type: "LAN-6", Address: "fd00::2"}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := cfg.CreateStack(ctx, &config.Stack{ID: "app", Name: "demo", PrimaryNodeID: "source", ZFSDataset: "floatlab/demo", ComposeYAML: "name: demo\nservices:\n  app:\n    image: nginx\n    volumes:\n      - type: bind\n        source: ./data\n        target: /data\n        x-fl-snapshot: h/24\n"}); err != nil {
		t.Fatal(err)
	}
	s := NewServer(&Config{JWTSecret: "test-secret"}, db, cfg, nil, nil, notify.NewBroker(), nil, zap.NewNop())
	token := signedToken(t, "test-secret", []string{"admin"})
	path := "/api/v1/storage/replication/app/targets"
	call := func(method, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", time.Now().Format("150405.000000000"))
		resp := httptest.NewRecorder()
		s.router.ServeHTTP(resp, req)
		if resp.Code != want {
			t.Fatalf("%s %s = %d %s", method, body, resp.Code, resp.Body.String())
		}
		if want >= 200 && want < 300 {
			if err := openapi.ValidateJSONResponse(method, "/api/v1/storage/replication/{stack_id}/targets", want, resp.Body.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
		return resp
	}
	for _, body := range []string{
		`{"dataset":"floatlab/demo/data","node_id":"source","schedule":"h/24"}`,
		`{"dataset":"floatlab/other/data","node_id":"backup","schedule":"h/24"}`,
		`{"dataset":"floatlab/demo/data","node_id":"unknown","schedule":"h/24"}`,
		`{"dataset":"floatlab/demo/data","node_id":"backup","schedule":"h/0"}`,
		`{"dataset":"floatlab/demo/data","node_id":"backup","schedule":"h/24","monitoring_policy":{"warning_age_seconds":600,"max_age_seconds":300}}`,
	} {
		call("PUT", body, 400)
	}
	body := `{"dataset":"floatlab/demo/data","node_id":"backup","schedule":"h/24 d/28","monitoring_policy":{"start_grace_seconds":180,"completion_budget_seconds":1200,"warning_age_seconds":7200,"max_age_seconds":14400}}`
	resp := call("PUT", body, 200)
	var saved config.BackupTarget
	if err := json.Unmarshal(resp.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.Enabled || saved.SourceNodeID != "source" || saved.Generation < 1 || saved.LocalPolicy != "1h/24" {
		t.Fatalf("invalid saved target %+v", saved)
	}
	if saved.MonitoringPolicy == nil || saved.MonitoringPolicy.StartGraceSeconds != 180 || saved.MonitoringPolicy.MaxAgeSeconds != 14400 {
		t.Fatalf("missing monitoring policy: %+v", saved.MonitoringPolicy)
	}
	unchanged := call("PUT", `{"dataset":"floatlab/demo/data","node_id":"backup","schedule":"h/24 d/28"}`, 200)
	if !bytes.Contains(unchanged.Body.Bytes(), []byte(`"max_age_seconds":14400`)) {
		t.Fatal("omitted monitoring policy cleared the overrides")
	}
	reset := call("PUT", `{"dataset":"floatlab/demo/data","node_id":"backup","schedule":"h/24 d/28","monitoring_policy":{}}`, 200)
	if bytes.Contains(reset.Body.Bytes(), []byte(`"monitoring_policy"`)) {
		t.Fatal("empty monitoring policy did not restore inheritance")
	}
	if !bytes.Contains(call("GET", "", 200).Body.Bytes(), []byte(`"node_id":"backup"`)) {
		t.Fatal("missing target")
	}
	trigger := httptest.NewRequest("POST", "/api/v1/storage/replication/app/trigger", nil)
	trigger.Header.Set("Authorization", "Bearer "+token)
	trigger.Header.Set("Idempotency-Key", "trigger-backup")
	triggered := httptest.NewRecorder()
	s.router.ServeHTTP(triggered, trigger)
	if triggered.Code != 202 {
		t.Fatalf("trigger: %d %s", triggered.Code, triggered.Body.String())
	}
	queued, err := db.Query(ctx, rqlite.Statement{SQL: `SELECT payload FROM tasks WHERE type='snapshot.create'`})
	if err != nil || len(queued.Values) != 1 {
		t.Fatalf("queued snapshot: %+v %v", queued, err)
	}
	var scheduled struct {
		Policy              string           `json:"policy"`
		TransferGenerations map[string]int64 `json:"transfer_generations"`
		TransferTargets     []string         `json:"transfer_targets"`
	}
	if err := json.Unmarshal([]byte(queued.Values[0][0].(string)), &scheduled); err != nil {
		t.Fatal(err)
	}
	if scheduled.Policy != "1h/24" || len(scheduled.TransferGenerations) != 0 || len(scheduled.TransferTargets) != 0 {
		t.Fatalf("manual backup lost source retention or pins unsent history: %+v", scheduled)
	}
	call("DELETE", `{"dataset":"floatlab/demo/data","node_id":"backup"}`, 202)
	var targets []config.BackupTarget
	if err := json.Unmarshal(call("GET", "", 200).Body.Bytes(), &targets); err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Enabled || !targets[0].CleanupPending || targets[0].Generation <= saved.Generation {
		t.Fatalf("removal lost fencing %+v", targets)
	}
	call("PUT", body, 409)
	s.raft = testRaftNode(t)
	if err := s.raft.Apply(run.StackStateChanged{StackID: "app", NodeID: "backup", To: run.StateRunningBackup, Timestamp: time.Now().UTC()}, time.Second); err != nil {
		t.Fatal(err)
	}
	failoverTrigger := httptest.NewRequest("POST", "/api/v1/storage/replication/app/trigger", nil)
	failoverTrigger.Header.Set("Authorization", "Bearer "+token)
	failoverTrigger.Header.Set("Idempotency-Key", "failover-backup")
	failoverResponse := httptest.NewRecorder()
	s.router.ServeHTTP(failoverResponse, failoverTrigger)
	if failoverResponse.Code != 409 || !strings.Contains(failoverResponse.Body.String(), "failover node") {
		t.Fatalf("stale source replication allowed: %d %s", failoverResponse.Code, failoverResponse.Body.String())
	}
}

func TestManualReplicationAdmissionAndHistory(t *testing.T) {
	s, db := peerWorkloadServer(t, "source")
	ctx := t.Context()
	for _, id := range []string{"source", "backup", "unreachable"} {
		node := &config.Node{ID: id, Name: id}
		if id == "backup" {
			node.Addresses = []config.NodeAddress{{Type: "LAN-6", Address: "fd00::2"}}
		}
		if err := s.store.CreateNode(ctx, node); err != nil {
			t.Fatal(err)
		}
	}
	stack := &config.Stack{ID: "app", Name: "demo", PrimaryNodeID: "source", BackupNodeID: "backup", ZFSDataset: "floatlab/demo", ComposeYAML: backupRestoreCompose}
	if err := s.store.CreateStack(ctx, stack); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"backup", "unreachable"} {
		if err := s.store.PutBackupTarget(ctx, config.BackupTarget{StackID: stack.ID, Dataset: "floatlab/demo/data", NodeID: id, SourceNodeID: "source", Schedule: "h/24"}); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/storage/replication/app/trigger"
	for _, suffix := range []string{"", "?dataset=floatlab/demo/unknown"} {
		resp := peerRequest(t, s, "POST", path+suffix, "")
		if resp.Code != 400 {
			t.Errorf("accepted invalid destination selection %q: %d %s", suffix, resp.Code, resp.Body)
		}
		rows, err := db.Query(ctx, rqlite.Statement{SQL: "SELECT id FROM tasks"})
		if err != nil || len(rows.Values) != 0 {
			t.Errorf("rejected selection %q left work queued: %+v %v", suffix, rows, err)
		}
	}
	// A database failure after the snapshot insert must roll back the whole batch.
	if err := db.Execute(ctx, []rqlite.Statement{{SQL: `CREATE TRIGGER reject_transfer BEFORE INSERT ON tasks
		WHEN NEW.type = 'repl.trigger' BEGIN SELECT RAISE(ABORT, 'transfer rejected'); END`}}); err != nil {
		t.Fatal(err)
	}
	if failed := peerRequest(t, s, "POST", path+"?dest_node_id=backup&dataset=floatlab/demo/data", ""); failed.Code != 500 {
		t.Fatalf("expected transfer failure: %d %s", failed.Code, failed.Body)
	}
	if rows, err := db.Query(ctx, rqlite.Statement{SQL: "SELECT id FROM tasks"}); err != nil || len(rows.Values) != 0 {
		t.Fatalf("failed transfer left an orphan snapshot: %+v %v", rows, err)
	}
	if err := db.Execute(ctx, []rqlite.Statement{{SQL: "DROP TRIGGER reject_transfer"}}); err != nil {
		t.Fatal(err)
	}
	resp := peerRequest(t, s, "POST", path+"?dest_node_id=backup", "")
	if resp.Code != 202 || strings.Contains(resp.Body.String(), "started_at") {
		t.Errorf("queued response: %d %s", resp.Code, resp.Body)
	}
	history := func() map[string]any {
		t.Helper()
		resp := peerRequest(t, s, "GET", "/api/v1/storage/replication?stack_id=app", "")
		var jobs []map[string]any
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &jobs) != nil || len(jobs) != 1 {
			t.Fatalf("history: %d %s", resp.Code, resp.Body)
		}
		return jobs[0]
	}
	if row := history(); row["started_at"] != nil || row["completed_at"] != nil || row["state"] != "idle" {
		t.Errorf("pending job: %+v", row)
	}
	if err := db.Execute(ctx, []rqlite.Statement{
		{SQL: "UPDATE tasks SET state='done', started_at='2026-11-01 01:02:03', updated_at='2026-11-01 01:02:30'"},
		{SQL: "UPDATE stacks SET primary_node_id='backup' WHERE id='app'"},
	}); err != nil {
		t.Fatal(err)
	}
	row := history()
	if row["source_node_id"] != "source" || row["started_at"] != "2026-11-01T01:02:03Z" || row["completed_at"] != "2026-11-01T01:02:30Z" {
		t.Fatalf("lost original source or worker times: %+v", row)
	}
}

func TestLegacyReplicationNeverReactivatesRemovedTarget(t *testing.T) {
	s, db := peerWorkloadServer(t, "primary")
	ctx := t.Context()
	for _, id := range []string{"primary", "backup"} {
		if err := s.store.CreateNode(ctx, &config.Node{ID: id, Name: id, Addresses: []config.NodeAddress{{Type: "LAN-6", Address: "fd00::2"}}}); err != nil {
			t.Fatal(err)
		}
	}
	stack := &config.Stack{ID: "legacy", Name: "legacy", PrimaryNodeID: "primary", BackupNodeID: "backup", ZFSDataset: "floatlab/legacy", ComposeYAML: backupRestoreCompose}
	if err := s.store.CreateStack(ctx, stack); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/storage/replication/legacy/trigger"
	if resp := peerRequest(t, s, "POST", path, ""); resp.Code != 202 {
		t.Fatalf("legacy trigger: %d %s", resp.Code, resp.Body)
	}
	if err := s.store.RemoveBackupTarget(ctx, stack.ID, stack.ZFSDataset, "backup"); err != nil {
		t.Fatal(err)
	}
	if err := db.Execute(ctx, []rqlite.Statement{{SQL: "UPDATE backup_targets SET cleanup_pending=0"}}); err != nil {
		t.Fatal(err)
	}
	// Use a distinct idempotency key for a new request after cleanup.
	req := httptest.NewRequest("POST", path, nil)
	req.Header.Set("Authorization", "Bearer "+signedToken(t, "test-secret", []string{"admin"}))
	req.Header.Set("Idempotency-Key", "after-removal")
	resp := httptest.NewRecorder()
	s.Handler().ServeHTTP(resp, req)
	targets, err := s.store.BackupTargets(ctx, stack.ID)
	if resp.Code != 400 || err != nil || len(targets) != 1 || targets[0].Enabled {
		t.Fatalf("removed destination was selected: %d %s %+v %v", resp.Code, resp.Body, targets, err)
	}
}
