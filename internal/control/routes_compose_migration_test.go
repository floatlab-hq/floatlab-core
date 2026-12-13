package control

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

const legacyProject = `name: webdav
x-fl-network-pool: lan
x-fl-stack:
  schema_version: 1
  primary_node: node-a
  secondary_node: node-b
  storage: {pool: floatlab}
  failover: {mode: manual}
services:
  web:
    image: nginx:alpine
    ports: ["8088:80"]
    # Keep this
    environment: {SECRET: private}
    command: |
      echo "hello"
      sleep 10
`

func TestConvertPlacement(t *testing.T) {
	stack := &config.Stack{Name: "webdav", PrimaryNodeID: "node-a", BackupNodeID: "node-b"}
	nodes := []*config.Node{{ID: "node-a", Name: "alpha"}, {ID: "node-b", Name: "beta"}}
	got, changes, err := convertPlacement(legacyProject, stack, nodes)
	if err != nil || len(changes) != 2 || !strings.Contains(got, "# Keep this") {
		t.Fatalf("migration %s %v %v", got, changes, err)
	}
	var old, next map[string]any
	if yaml.Unmarshal([]byte(legacyProject), &old) != nil || yaml.Unmarshal([]byte(got), &next) != nil {
		t.Fatal("invalid source")
	}
	ext := old["x-fl-stack"].(map[string]any)
	for _, key := range []string{"schema_version", "primary_node", "secondary_node"} {
		delete(ext, key)
	}
	ext["nodes"] = map[string]any{"alpha": map[string]any{"type": "primary"}, "beta": map[string]any{"type": "secondary"}}
	if !reflect.DeepEqual(old, next) {
		t.Fatalf("unrelated edits: %s", got)
	}
	if same, c, err := convertPlacement(got, stack, nodes); err != nil || same != got || len(c) > 0 {
		t.Fatalf("already current: %s %v", same, err)
	}
	for _, bad := range []string{"primary_node: missing", "primary_node: node-b", "primary_node: node-a\n  nodes: {}", "primary_node: node-a\n  primary_node: node-a", "primary_node: node-a\n  backup: {enabled: true}"} {
		if _, _, err := convertPlacement(strings.Replace(legacyProject, "primary_node: node-a", bad, 1), stack, nodes); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	for _, name := range []string{"alpha", "node-a"} {
		if _, _, err := convertPlacement(legacyProject, stack, append(nodes, &config.Node{ID: "other", Name: name})); err == nil {
			t.Errorf("accepted ambiguous %s", name)
		}
	}
	if _, _, err := convertPlacement(legacyProject+"---\nname: extra\n", stack, nodes); err == nil {
		t.Error("second document discarded")
	}
}

func TestComposeMigrationPreviewAndStaleApply(t *testing.T) {
	s, db := peerWorkloadServer(t, "node-a")
	ctx := t.Context()
	source := strings.Replace(legacyProject, "  secondary_node: node-b\n", "", 1)
	s.store = config.NewProjectStore(db, nil, func(context.Context, *config.Stack) (string, error) { return source, nil }, func(context.Context, *config.Stack) error { return nil })
	if err := s.store.CreateNode(ctx, &config.Node{ID: "node-a", Name: "alpha"}); err != nil {
		t.Fatal(err)
	}
	stack := &config.Stack{ID: "app", Name: "webdav", PrimaryNodeID: "node-a", ZFSDataset: "floatlab/webdav", ComposeYAML: "name: webdav\nservices: {}\nx-fl-stack: {nodes: {alpha: {type: primary}}}\n"}
	if err := s.store.CreateStack(ctx, stack); err != nil {
		t.Fatal(err)
	}
	if err := s.store.PublishStackCompose(ctx, stack); err != nil {
		t.Fatal(err)
	}
	if err := s.raft.Apply(run.StackStateChanged{StackID: "app", NodeID: "node-a", To: run.StateIdle, Timestamp: time.Now().UTC()}, time.Second); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/stacks/app/compose/migration"
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
	if res.Code != 401 {
		t.Fatalf("anonymous preview %d", res.Code)
	}
	res = peerRequest(t, s, "GET", path, "")
	var preview migrationPreview
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &preview) != nil || !preview.Required || len(preview.Revision) != 64 || strings.Contains(res.Body.String(), "private") {
		t.Fatalf("preview %d %s", res.Code, res.Body)
	}
	source += "# concurrent change\n"
	res = peerRequest(t, s, "POST", path, `{"revision":"`+preview.Revision+`"}`)
	if res.Code != 409 || !strings.Contains(res.Body.String(), "compose_changed") {
		t.Fatalf("stale %d %s", res.Code, res.Body)
	}
	res = peerRequest(t, s, "GET", path, "")
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &preview) != nil {
		t.Fatal("could not refresh preview")
	}
	socket := filepath.Join(t.TempDir(), "hostd.sock")
	daemon := ipc.NewServer(socket, zap.NewNop())
	daemon.Handle("compose.source.migrate", func(_ context.Context, raw json.RawMessage) (any, error) {
		var p ipc.ComposeMigrationPayload
		if json.Unmarshal(raw, &p) != nil || p.OriginalSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(source))) || p.StackID != stack.ID || p.DatasetPath != stack.ZFSDataset || !strings.Contains(p.ComposeFile, "alpha:") || strings.Contains(p.ComposeFile, "primary_node:") {
			return nil, fmt.Errorf("invalid migration payload")
		}
		return ipc.ComposeMigrationResult{BackupPath: "original.yml"}, nil
	})
	daemonCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- daemon.Run(daemonCtx) }()
	defer func() { cancel(); <-done }()
	waitForSocket(t, socket)
	s.hosts = hostclient.NewPool(zap.NewNop())
	defer s.hosts.Close()
	s.hosts.Register("node-a", socket)
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"revision":"`+preview.Revision+`"}`))
	req.Header.Set("Authorization", "Bearer "+signedToken(t, "test-secret", []string{"admin"}))
	req.Header.Set("Idempotency-Key", "apply-refreshed-preview")
	res = httptest.NewRecorder()
	s.Handler().ServeHTTP(res, req)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "original.yml") || strings.Contains(res.Body.String(), "private") {
		t.Fatalf("apply %d %s", res.Code, res.Body)
	}

}
