package control

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/go-chi/chi/v5"
)

type catalogTransport func(*http.Request) (*http.Response, error)

func (f catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCatalogInstallStartsOnSelectedOwner(t *testing.T) {
	t.Setenv("TZ", "Australia/Melbourne")
	const source = "services:\n  app:\n    image: mysql:8\n    ports: ['3306:3306']\n    volumes: [/DATA/app:/data]\n    environment: {TZ: $TZ}\nx-casaos: {title: Test App}\n"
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
		case "/apps/legacy/docker-compose.yml":
			body = "services: {app: {image: nginx}}"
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

	owner.hosts = moveTestHosts(t, "node-b", map[string]ipc.Handler{
		"net.settings.get": func(context.Context, json.RawMessage) (any, error) {
			return json.RawMessage(`{"live":{"primary_addresses":["192.0.2.20/24"]}}`), nil
		},
	})
	pool := ipam.Pool{Name: "database", CIDR: "192.0.2.0/24", StartIP: "192.0.2.200", EndIP: "192.0.2.200", NodeIDs: []string{"node-b"}}
	if err := ipam.SavePool(t.Context(), owner.db, &pool); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/app-catalog/test-app/node-b/start"
	for name, input := range map[string]string{
		"missing-default":  `{"name":"missing-default"}`,
		"conflicting-pool": `{"name":"conflict","external_ip":false,"network_pool":"database"}`,
		"unknown-pool":     `{"name":"unknown-pool","network_pool":"missing"}`,
	} {
		res := peerRequest(t, front, http.MethodPost, path+"?case="+name, input)
		if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "pool") {
			t.Errorf("expected pool error, got %d %s", res.Code, res.Body.String())
		}
	}
	if stacks, err := owner.store.ListStacks(t.Context()); err != nil || len(stacks) != 0 {
		t.Fatalf("failed preflight created stacks: %d %v", len(stacks), err)
	}
	preview := peerRequest(t, front, http.MethodGet, "/api/v1/app-catalog/test-app/node-b/network", "")
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), `"requires_network":true`) || !strings.Contains(preview.Body.String(), `"name":"database"`) {
		t.Fatalf("wrong destination network: %d %s", preview.Code, preview.Body.String())
	}
	if res := peerRequest(t, front, http.MethodPost, "/api/v1/app-catalog/legacy/node-b/start", `{"name":"internal"}`); res.Code != 202 {
		t.Fatalf("portless install: %d %s", res.Code, res.Body.String())
	}
	body := `{"name":"My Test App","external_ip":true,"network_pool":"database"}`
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
	if err != nil || stack.Name != "my-test-app" || stack.PrimaryNodeID != "node-b" || !strings.Contains(stack.ComposeYAML, "./mysql-data:/data") || strings.Contains(stack.ComposeYAML, "x-casaos") {
		t.Fatalf("unexpected stack: %+v %v", stack, err)
	}
	if !strings.Contains(stack.ComposeYAML, "TZ: Australia/Melbourne") {
		t.Fatalf("catalog environment was not resolved before storing the workload:\n%s", stack.ComposeYAML)
	}
	parsed, err := compose.ParseAndValidate(t.Context(), stack.ComposeYAML, stack.Name)
	if err != nil || parsed.Extension.NodeName("primary") != "lab-backend" {
		t.Fatalf("invalid placement: %+v %v", parsed, err)
	}
	spec, err := compose.ParseLifecycle(stack.ComposeYAML, stack.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !spec.HasPorts || spec.NetworkPool != "database" {
		t.Fatalf("expected published port on database pool, got pool %q", spec.NetworkPool)
	}
	op, err := owner.ops.ActiveForStack(t.Context(), id)
	instance, ok := owner.raft.FSM().State(id)
	if err != nil || op == nil || op.ID != result["operation_id"] || op.Action != "start" || !ok || instance.State != run.StateAdding {
		t.Fatalf("invalid start admission: %+v %+v %v", op, instance, err)
	}
	replay := peerRequest(t, front, http.MethodPost, path, body)
	if replay.Code != http.StatusAccepted || replay.Body.String() != response.Body.String() {
		t.Fatalf("install retry: %d %s", replay.Code, replay.Body.String())
	}

	runtime, err := compose.RuntimeYAML(stack.ComposeYAML, stack.Name, pool.StartIP)
	if err != nil || !strings.Contains(runtime, "host_ip: "+pool.StartIP) || !strings.Contains(runtime, "target: 3306") {
		t.Fatalf("expected MySQL on the allocated stack IP, error %v", err)
	}
	if _, err := ipam.AllocateIPv4(t.Context(), owner.db, pool, id); err != nil {
		t.Fatal(err)
	}
	preview = peerRequest(t, front, http.MethodGet, "/api/v1/app-catalog/test-app/node-b/network", "")
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), `"pools":[]`) {
		t.Fatalf("full pool offered: %d %s", preview.Code, preview.Body.String())
	}
	if res := peerRequest(t, front, http.MethodPost, path+"?case=full", `{"name":"overflow","network_pool":"database"}`); res.Code != 400 || !strings.Contains(res.Body.String(), "exhausted") {
		t.Fatalf("exhausted pool: %d %s", res.Code, res.Body.String())
	}
	hostDefault := ipam.Pool{ID: "default-id", Name: "lan", CIDR: pool.CIDR, StartIP: "192.0.2.201", EndIP: "192.0.2.204", NodeIDs: pool.NodeIDs}
	if err := ipam.SavePool(t.Context(), owner.db, &hostDefault); err != nil {
		t.Fatal(err)
	}
	owner.hosts = moveTestHosts(t, "node-b", map[string]ipc.Handler{
		"net.settings.get": func(context.Context, json.RawMessage) (any, error) {
			return json.RawMessage(`{"config":{"default_pool_id":"default-id"},"live":{"primary_addresses":["192.0.2.20/24"]}}`), nil
		},
	})
	preview = peerRequest(t, front, http.MethodGet, "/api/v1/app-catalog/test-app/node-b/network", "")
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), `"default_pool":"lan"`) || strings.Contains(preview.Body.String(), `"name":"database"`) {
		t.Fatalf("expected eligible default only: %d %s", preview.Code, preview.Body.String())
	}
	if res := peerRequest(t, front, http.MethodPost, path+"?case=default", `{"name":"default-db"}`); res.Code != 202 {
		t.Fatalf("host-default install: %d %s", res.Code, res.Body.String())
	}
	// Opting out must also suppress the host default and the original port mappings.
	private := peerRequest(t, front, http.MethodPost, path+"?case=internal", `{"name":"private-db","external_ip":false}`)
	var installed struct {
		ID string `json:"stack_id"`
	}
	if private.Code != 202 || json.Unmarshal(private.Body.Bytes(), &installed) != nil {
		t.Fatalf("internal install: %d %s", private.Code, private.Body.String())
	}
	hidden, err := owner.store.GetStack(t.Context(), installed.ID)
	if err != nil {
		t.Fatal(err)
	}
	local, err := compose.ParseLifecycle(hidden.ComposeYAML, hidden.Name)
	if err != nil || local.HasPorts || local.NetworkPool != "" {
		t.Fatalf("internal install retained an external binding: %v", err)
	}
	if _, err := compose.RuntimeYAML(hidden.ComposeYAML, hidden.Name, ""); err != nil {
		t.Fatalf("internal install still requires an IP: %v", err)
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
