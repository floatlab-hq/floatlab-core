package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/worker"
	"github.com/floatlab/floatlab-core/pkg/config"
	floatraft "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
)

func TestComposeApplyQueuesValidatedSourceAgainstPublishedVersion(t *testing.T) {
	for _, state := range []run.State{run.StateIdle, run.StateFailed} {
		t.Run(string(state), func(t *testing.T) { testComposeApply(t, state) })
	}
}

func testComposeApply(t *testing.T, state run.State) {
	ctx := t.Context()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "main.sqlite"), "node")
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
	var published string
	cfg := config.NewProjectStore(db, nil,
		func(context.Context, *config.Stack) (string, error) { return published, nil },
		func(_ context.Context, stack *config.Stack) error { published = stack.ComposeYAML; return nil },
	)
	if err := cfg.CreateNode(ctx, &config.Node{ID: "node", Name: "lab"}); err != nil {
		t.Fatal(err)
	}
	stack := &config.Stack{
		ID: "app", Name: "app", PrimaryNodeID: "node", ZFSDataset: "floatlab/app",
		ComposeYAML: "name: app\nservices:\n  web:\n    image: sha256:" + strings.Repeat("a", 64) + "\nx-fl-stack:\n  nodes:\n    lab: {type: primary}\n",
	}
	if err := cfg.CreateStack(ctx, stack); err != nil {
		t.Fatal(err)
	}
	if err := cfg.PublishStackCompose(ctx, stack); err != nil {
		t.Fatal(err)
	}
	lifecycle, err := floatraft.NewLocalNode(ctx, db, "node", zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.Apply(run.StackStateChanged{StackID: stack.ID, NodeID: "node", To: state, Timestamp: time.Now().UTC()}, time.Second); err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db, store: cfg, raft: lifecycle}
	router := chi.NewRouter()
	router.Post("/stacks/{id}/compose/apply", s.handleApplyStackCompose)
	submit := func(candidate, expected string) *httptest.ResponseRecorder {
		body, err := json.Marshal(updateStackComposeRequest{ComposeFile: candidate, ExpectedComposeFile: &expected})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/stacks/app/compose/apply", strings.NewReader(string(body)))
		req = req.WithContext(context.WithValue(req.Context(), keyOperationID, "op"))
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	candidate := strings.Replace(published, "    image:", "    environment: {MODE: changed}\n    image:", 1)
	if res := submit(candidate, "old"); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "compose_changed") {
		t.Fatalf("expected source conflict, got %d %s", res.Code, res.Body.String())
	}
	if res := submit("services: {}\n", published); res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "compose_validation") {
		t.Fatalf("expected bad config, got %d %s", res.Code, res.Body.String())
	}
	if res := submit(candidate, published); res.Code != http.StatusAccepted || !strings.Contains(res.Body.String(), "pending") {
		t.Fatalf("expected accepted apply, got %d %s", res.Code, res.Body.String())
	}
	rows, err := db.Query(ctx, rqlite.Statement{SQL: `SELECT payload FROM tasks WHERE type=?`, Params: []any{worker.TaskStackApply}})
	if err != nil || len(rows.Values) != 1 {
		t.Fatalf("apply not queued once: %+v, %v", rows, err)
	}
	var task worker.StackApplyPayload
	if err := json.Unmarshal([]byte(rows.Values[0][0].(string)), &task); err != nil {
		t.Fatal(err)
	}
	if task.Previous != published || !strings.Contains(task.Candidate, "changed") || task.ExpectedState != state {
		t.Fatalf("unexpected task: %+v", task)
	}
}
