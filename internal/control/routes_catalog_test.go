package control

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/go-chi/chi/v5"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCatalogInstallStartsOnSelectedOwner(t *testing.T) {
	t.Setenv("TZ", "Australia/Melbourne")
	const source = "services:\n  app:\n    image: nginx:1.28\n    volumes: [/DATA/app:/data]\n    environment: {TZ: $TZ}\nx-casaos: {title: Test App}\n"
	const index = `{"apps":[
		{"id":"test-app","compose":"apps/test-app/docker-compose.yml","title":"Test App","description":"Example description","tagline":"Example tagline","category":"Utilities","icon":"https://cdn.jsdelivr.net/gh/example/apps@commit/Apps/Test/icon.svg"},
		{"id":"unsafe","compose":"apps/unsafe/docker-compose.yml","icon":"https://other.example/icon.svg"},
		{"id":"legacy","compose":"apps/legacy/docker-compose.yml"}
	]}`
	repo := appCatalog{baseURL: "https://catalog.example/", client: &http.Client{Transport: catalogTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "catalog.example" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected catalog request: %s", r.URL)
		}
		body, status := "", http.StatusOK
		switch r.URL.Path {
		case "/index.json":
			body = index
		case "/apps/test-app/docker-compose.yml":
			body = source
		case "/apps/unsafe/docker-compose.yml":
			body = "services: {app: {image: nginx, privileged: true}}"
		default:
			status = http.StatusNotFound
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})}}

	makeServer := func(node string) *Server {
		s, _ := peerWorkloadServer(t, node)
		s.router = chi.NewRouter()
		s.router.Route("/api/v1", func(r chi.Router) { registerCatalogRoutes(r, s, repo) })
		return s
	}
	owner := makeServer("node-b")
	if err := owner.store.CreateNode(t.Context(), &config.Node{ID: "node-b", Name: "lab-backend"}); err != nil {
		t.Fatal(err)
	}
	if err := owner.SetWorkloadPeers(t.TempDir(), &http.Client{}, func(string) (string, bool) { return "", false }); err != nil {
		t.Fatal(err)
	}
	endpoint := httptest.NewTLSServer(owner.Handler())
	defer endpoint.Close()
	front := makeServer("node-a")
	if err := front.SetWorkloadPeers(t.TempDir(), endpoint.Client(), func(node string) (string, bool) { return endpoint.URL, node == "node-b" }); err != nil {
		t.Fatal(err)
	}

	response := peerRequest(t, front, http.MethodGet, "/api/v1/app-catalog", "")
	var listed []catalogApp
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &listed) != nil || len(listed) != 3 {
		t.Fatalf("catalog listing: %d %s", response.Code, response.Body.String())
	}
	if got := listed[0]; got.ID != "test-app" || got.Title != "Test App" || got.Description != "Example description" || got.Tagline != "Example tagline" || got.Category != "Utilities" || !strings.HasSuffix(got.Icon, "/icon.svg") || listed[1].Icon != "" || listed[2].Title != "" {
		t.Fatalf("unexpected catalog metadata: %+v", listed)
	}

	path := "/api/v1/app-catalog/test-app/node-b/start"
	body := `{"name":"My Test App"}`
	response = peerRequest(t, front, http.MethodPost, path, body)
	if response.Code != http.StatusAccepted {
		t.Fatalf("catalog install: %d %s", response.Code, response.Body.String())
	}
	var result map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	id := result["stack_id"]
	stack, err := owner.store.GetStack(t.Context(), id)
	if err != nil || stack.Name != "my-test-app" || stack.PrimaryNodeID != "node-b" || !strings.Contains(stack.ComposeYAML, "./nginx-data:/data") || strings.Contains(stack.ComposeYAML, "x-casaos") {
		t.Fatalf("unexpected stack: %+v %v", stack, err)
	}
	if !strings.Contains(stack.ComposeYAML, "TZ: Australia/Melbourne") {
		t.Fatalf("catalog environment was not resolved before storing the workload:\n%s", stack.ComposeYAML)
	}
	parsed, err := compose.ParseAndValidate(t.Context(), stack.ComposeYAML, stack.Name)
	if err != nil || parsed.Extension.NodeName("primary") != "lab-backend" {
		t.Fatalf("invalid placement: %+v %v", parsed, err)
	}
	op, err := owner.ops.ActiveForStack(t.Context(), id)
	instance, ok := owner.raft.FSM().State(id)
	if err != nil || op == nil || op.ID != result["operation_id"] || op.Action != "start" || !ok || instance.State != run.StateProvisioning {
		t.Fatalf("invalid start admission: %+v %+v %v", op, instance, err)
	}
	replay := peerRequest(t, front, http.MethodPost, path, body)
	if replay.Code != http.StatusAccepted || replay.Body.String() != response.Body.String() {
		t.Fatalf("install retry: %d %s", replay.Code, replay.Body.String())
	}

	for _, test := range []struct {
		path, name string
		status     int
	}{
		{"/api/v1/app-catalog/missing/node-b/start", "missing", http.StatusNotFound},
		{"/api/v1/app-catalog/test-app/node-b/start?case=reserved", "system", http.StatusBadRequest},
	} {
		response := peerRequest(t, front, http.MethodPost, test.path, `{"name":"`+test.name+`"}`)
		if response.Code != test.status {
			t.Fatalf("invalid install: %d %s", response.Code, response.Body.String())
		}
	}
	response = peerRequest(t, front, http.MethodPost, "/api/v1/app-catalog/unsafe/node-b/start", `{"name":"unsafe"}`)
	if response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), "incompatible") {
		t.Fatalf("incompatible template: %d %s", response.Code, response.Body.String())
	}
}

func TestCatalogRejectsExternalTemplatePath(t *testing.T) {
	catalog := appCatalog{baseURL: "https://catalog.example/", client: &http.Client{Transport: catalogTransport(func(*http.Request) (*http.Response, error) {
		index := `{"apps":[{"id":"test-app","compose":"https://example.com/external.yml"}]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(index)), Header: http.Header{}}, nil
	})}}
	if _, err := catalog.list(t.Context()); err == nil {
		t.Fatal("accepted an external template URL")
	}
}
