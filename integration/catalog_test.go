package integration_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Exercise both sides of the catalog boundary. Build the real publisher against
// a local Git tree and put only its published files on the disposable guest.
// No test depends on which apps happen to be on the upstream main branch.
func runCatalog(t testT, c *apiClient) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	repo := filepath.Join(work, "source")
	output := filepath.Join(work, "published")
	publisher := filepath.Join(work, "floatlab-catalog-sanitize")
	counters := filepath.Join(suiteDirectory, "single-node", "coverage", "catalog-publisher")
	if err := os.MkdirAll(counters, 0755); err != nil {
		t.Fatal(err)
	}
	run(t, root, nil, "go", "build", "-cover", "-covermode=atomic", "-coverpkg=./...", "-o", publisher, "./cmd/floatlab-catalog-sanitize")
	rejected, err := catalogCheckout(repo)
	if err != nil {
		t.Fatal(err)
	}
	run(t, repo, nil, "git", "init", "-q", "--initial-branch=codex/catalog-fixture")
	run(t, repo, nil, "git", "remote", "add", "origin", "https://github.com/floatlab-hq/integration-fixture.git")
	run(t, repo, nil, "git", "add", "Apps", "LICENSE")
	run(t, repo, nil, "git", "-c", "user.name=Integration", "-c", "user.email=integration@example.invalid", "commit", "--no-gpg-sign", "-qm", "Catalog fixture")
	coverage := []string{"GOCOVERDIR=" + counters}
	run(t, root, coverage, publisher, "--catalog", output, repo)
	published := func(file string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(output, file))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var skipped struct {
		Apps []struct{ Source, Reason string }
	}
	if err := json.Unmarshal(published("skipped.json"), &skipped); err != nil {
		t.Fatal(err)
	}
	for _, app := range skipped.Apps {
		want, ok := rejected[app.Source]
		if !ok || !strings.Contains(app.Reason, want) {
			t.Fatalf("%s skipped for %q, expected %q", app.Source, app.Reason, want)
		}
		delete(rejected, app.Source)
	}
	if len(rejected) != 0 {
		t.Fatalf("missing rejected templates: %v", rejected)
	}
	const manifest = "apps/records/docker-compose.yml"
	template := string(published(manifest))
	if !strings.Contains(template, "$PUID") || !strings.Contains(template, "x-casaos") || strings.Contains(template, "container_name") || strings.Contains(template, "/DATA/") {
		t.Fatalf("published template was not portable: %s", template)
	}
	// The standalone stdin mode must produce the same template as the
	// catalog builder before its attribution header is added.
	preview := exec.CommandContext(t.Context(), publisher, "records")
	preview.Env = append(os.Environ(), coverage...)
	preview.Stdin = strings.NewReader(catalogRecords)
	if data, err := preview.Output(); err != nil || len(data) == 0 || !strings.HasSuffix(template, string(data)) {
		t.Fatalf("standalone catalog preview differs from publication: %v", err)
	}
	const remote = "/run/floatlab/integration-catalog/"
	uploadUpgradeGuestFile(t, c.vm, filepath.Join(output, "index.json"), remote+"index.json")
	apps := c.expect("GET", "/api/v1/app-catalog", nil, 200).([]any)
	if len(apps) != 1 {
		t.Fatalf("unexpected published apps: %v", apps)
	}
	app := apps[0].(map[string]any)
	icon, _ := app["icon"].(string)
	if app["id"] != "records" || app["title"] != "Test records" || !strings.HasSuffix(icon, "/Apps/records/icon.svg") || strings.Contains(icon, "@main/") {
		t.Fatalf("catalog metadata or pinned icon missing: %v", app)
	}
	name := fmt.Sprintf("records-%d", time.Now().UnixNano())
	endpoint := "/api/v1/app-catalog/records/" + c.nodeID + "/start"
	c.expect("POST", endpoint, map[string]string{"name": "system"}, 400)
	// An index can arrive before its template. Reject the incomplete
	// publication without creating a project or consuming its name.
	c.expect("POST", endpoint, map[string]string{"name": name}, 502)
	uploadUpgradeGuestFile(t, c.vm, filepath.Join(output, manifest), remote+manifest)
	started := c.mutateJSON("POST", endpoint, map[string]string{"name": name})
	t.Cleanup(func() { c.cleanupStack(started.StackID) })
	c.waitOperation(started.OperationID)
	c.waitStackState(started.StackID, "RunningPrimary")
	stack := c.object("GET", "/api/v1/stacks/"+started.StackID, nil, 200)
	saved := stack["compose_file"].(string)
	if stack["name"] != name || stack["primary_node"] != c.nodeID || strings.Contains(saved, "x-casaos") || strings.Contains(saved, "$PUID") || !strings.Contains(saved, "./alpine-data:/data") {
		t.Fatalf("installed source or node mismatch: %+v", stack)
	}
	waitFor(t, time.Minute, func() error {
		out, err := guestCommand(c.vm, "cat /floatlab/"+name+"/alpine-data/ready")
		if err != nil || strings.TrimSpace(out) != "catalog-ready" {
			return fmt.Errorf("shared catalog data: %s %v", out, err)
		}
		return nil
	})
	// A bad template introduced after publication still has to fail import.
	uploadUpgradeGuestFile(t, c.vm, filepath.Join(repo, "Apps", "privileged", "docker-compose.yml"), remote+manifest)
	c.expect("POST", endpoint, map[string]string{"name": name + "-invalid"}, 502)
	uploadUpgradeGuestFile(t, c.vm, filepath.Join(output, "skipped.json"), remote+"index.json")
	c.expect("GET", "/api/v1/app-catalog", nil, 502)
	c.expect("POST", endpoint, map[string]string{"name": name + "-bad-index"}, 502)
}

const catalogRecords = `
x-casaos:
  title: {en_US: Test records}
  icon: https://cdn.jsdelivr.net/gh/floatlab-hq/integration-fixture@main/Apps/records/icon.svg
  category: Utilities
services:
  app:
    image: alpine:3.20
    container_name: upstream
    network_mode: bridge
    command: ["sh", "-ec", "echo catalog-ready >/data/ready; exec sleep 3600"]
    environment: {PUID: $PUID, KEEP: text}
    volumes: ["records:/data"]
    x-casaos: {main: true}
    healthcheck: {test: ["CMD", "test", "-s", "/data/ready"], interval: 2s}
    deploy:
      resources:
        limits: {memory: 64M}
        reservations: {memory: 8M}
  reader:
    image: alpine:3.20
    command: ["sh", "-ec", "test -s /data/ready; exec sleep 3600"]
    environment: ["TZ=$TZ", "PGID=$PGID"]
    depends_on: {app: {condition: service_healthy}}
    volumes:
      - {type: volume, source: records, target: /data, read_only: true}
      - {type: bind, source: /DATA/AppData/$AppID/cache, target: /cache}
volumes: {records: {}}
`

// Every rejected app travels through Git, the publisher and the skipped index.
func catalogCheckout(root string) (map[string]string, error) {
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(root, "LICENSE"), []byte("CC0 test fixtures\n"), 0644); err != nil {
		return nil, err
	}
	rejected := map[string]string{}
	service := func(fields string) string { return "services:\n  app:\n    image: alpine\n    " + fields + "\n" }
	for _, app := range []struct{ id, source, reason string }{
		{"records", catalogRecords, ""},
		{"records_", catalogRecords, "duplicate app ID"},
		{"---", catalogRecords, "invalid stack name"},
		{"oversize", strings.Repeat("x", 1<<20+1), "exceeds 1 MiB"},
		{"bad-yaml", "services: [", "invalid YAML"},
		{"two-documents", catalogRecords + "---\n{}\n", "single YAML"},
		{"duplicate", "services: {}\nservices: {}", "unique string key"},
		{"alias", "services: {one: &one {image: alpine}, two: *one}", "aliases"},
		{"bad-tag", "services: !custom {}", "mapping tags"},
		{"bad-list", "services: {app: {image: alpine, volumes: !custom []}}", "sequence tags"},
		{"bad-scalar", "services: {app: {image: !custom alpine}}", "YAML tag"},
		{"deep", "nested: " + strings.Repeat("[", 34) + "0" + strings.Repeat("]", 34), "nesting"},
		{"list", "[app]", "Compose mapping"},
		{"no-service", "services: {}", "at least one"},
		{"bad-service", "services: {app: []}", "mapping"},
		{"wrong-shape", "services: []", "mapping"},
		{"network", service("restart: always") + "networks: {lan: {}}", "networks"},
		{"remote-volume", service("restart: always") + "volumes: {data: {external: true}}", "local volume"},
		{"bad-image", "services: {app: {image: '$IMAGE'}}", "literal"},
		{"privileged", service("privileged: true"), "privileged"},
		{"socket", service("volumes: ['/var/run/docker.sock:/socket']"), "Docker socket"},
		{"reserved-label", service("labels: [com.floatlab.stack_id=other]"), "reserved label"},
		{"fixed-address", service("ports: ['127.0.0.1:8080:80']"), "host IP"},
		{"port-options", service("ports: [{target: 80, published: '8080', mode: host}]"), "mode"},
		{"env-map", service("environment: {SECRET: null}"), "explicit value"},
		{"env-list", service("environment: [SECRET]"), "explicit value"},
		{"env-reference", service("environment: ['SECRET=$HOST_SECRET']"), "interpolation"},
		{"env-key", service("environment: {'$SECRET': value}"), "mapping keys"},
		{"health", service("healthcheck: {shell: true}"), "shell"},
		{"deployment", service("deploy: {resources: {unsupported: 1}}"), "unsupported"},
		{"device", service("deploy: {resources: {limits: {devices: []}}}"), "devices"},
		{"dependency", service("depends_on: {other: {outside: 1}}"), "outside"},
		{"invalid-options", service("deploy: []"), "mapping"},
		{"invalid-size", service("shm_size: invalid"), "shm_size"},
		{"volume-map", service("volumes: {}"), "sequence"},
		{"duplicate-target", service("volumes: ['/data', '/data']"), "duplicate mount"},
		{"undeclared", service("volumes: ['data:/data']"), "empty local"},
		{"system-bind", service("volumes: ['/etc:/data']"), "system"},
		{"unsafe-path", service("volumes: ['../root:/data']"), "project-relative"},
		{"bad-mount-target", service("volumes: ['./cache:relative']"), "absolute container"},
		{"system-target", service("volumes: ['./cache:/proc']"), "system"},
		{"bad-bind-options", service("volumes: [{type: bind, source: ./cache, target: /cache, bind: {create_host_path: false}}]"), "create_host_path"},
		{"bad-read-only", service("volumes: [{type: bind, source: ./cache, target: /cache, read_only: 'false'}]"), "boolean"},
		{"wrong-kind", service("volumes: [{type: tmpfs, target: /cache}]"), "mount type"},
	} {
		relative := "Apps/" + app.id + "/docker-compose.yml"
		file := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(file, []byte(app.source), 0644); err != nil {
			return nil, err
		}
		if app.reason != "" {
			rejected[relative] = app.reason
		}
	}
	return rejected, os.WriteFile(filepath.Join(root, "Apps/records/icon.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0644)
}
