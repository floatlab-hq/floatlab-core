package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/run"
)

func TestStackArchiveExportRequiresStoppedAndReleasesLane(t *testing.T) {
	s, _ := peerWorkloadServer(t, "node")
	const id = "stack"
	if err := s.store.CreateStack(t.Context(), &config.Stack{ID: id, Name: "app", PrimaryNodeID: "node", ZFSDataset: "floatlab/app", ComposeYAML: "name: app\nservices:\n  app: {image: alpine}\n"}); err != nil {
		t.Fatal(err)
	}
	if err := s.raft.Apply(run.StackStateChanged{StackID: id, To: run.StateRunningPrimary, Timestamp: time.Now().UTC()}, time.Second); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		response := peerRequest(t, s, http.MethodGet, "/api/v1/stacks/"+id+"/export", "")
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "stop the stack") {
			t.Fatalf("running stack export: %d %s", response.Code, response.Body.String())
		}
		active, err := s.ops.ActiveForStack(t.Context(), id)
		if err != nil || active != nil {
			t.Fatalf("failed export retained mutation lane: %+v %v", active, err)
		}
	}
}

func TestArchiveImportRejectsDestinationBeforeFilesystemMutation(t *testing.T) {
	for _, collision := range []string{"name", "dataset"} {
		t.Run(collision, func(t *testing.T) {
			s, _ := peerWorkloadServer(t, "node")
			if err := s.store.CreateNode(t.Context(), &config.Node{ID: "node", Name: "node"}); err != nil {
				t.Fatal(err)
			}
			if collision == "name" {
				if err := s.store.CreateStack(t.Context(), &config.Stack{ID: "existing", Name: "app", PrimaryNodeID: "node", ComposeYAML: "services: {}"}); err != nil {
					t.Fatal(err)
				}
			}
			s.hosts = moveTestHosts(t, "node", map[string]ipc.Handler{"fs.dataset.list": func(context.Context, json.RawMessage) (any, error) {
				return ipc.DatasetListResult{Datasets: []ipc.DatasetInfoResult{{Name: "floatlab/app"}}}, nil
			}})
			request := httptest.NewRequest(http.MethodPost, "/api/v1/stacks/import?name=app", strings.NewReader("not-a-valid-archive"))
			request.Header.Set("Authorization", "Bearer "+signedToken(t, "test-secret", []string{"admin"}))
			request.Header.Set("Idempotency-Key", "import-collision")
			response := httptest.NewRecorder()
			s.handleImportStackArchive(response, request)
			if response.Code != http.StatusConflict {
				t.Fatalf("collision accepted: %d %s", response.Code, response.Body.String())
			}
		})
	}
}
