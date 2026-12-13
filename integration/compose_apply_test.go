package integration_test

import (
	"fmt"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostnetwork"
	"github.com/floatlab/floatlab-core/internal/ipam"
)

func runComposeApply(t testT, c *apiClient) {
	name := fmt.Sprintf("apply-%d", time.Now().UnixNano())
	poolName := name + "-pool"
	var pools []ipam.Pool
	var network struct {
		Live hostnetwork.Live `json:"live"`
	}
	if err := c.doJSON("GET", "/api/v1/settings/network-pools", c.token, "", nil, &pools); err != nil {
		t.Fatal(err)
	}
	if err := c.doJSON("GET", "/api/v1/nodes/"+c.nodeID+"/settings/network", c.token, "", nil, &network); err != nil {
		t.Fatal(err)
	}
	prefix, start, end, err := caddyPoolRange(network.Live, pools)
	if err != nil {
		t.Fatal(err)
	}
	pool := c.object("POST", "/api/v1/settings/network-pools", map[string]any{
		"name": poolName, "cidr": prefix.String(), "start_ip": start.String(), "end_ip": end.String(), "node_ids": []string{c.nodeID},
	}, 201)
	t.Cleanup(func() {
		if err := c.doJSON("DELETE", "/api/v1/settings/network-pools/"+pool["id"].(string), c.token, "", nil, nil, name+"-cleanup"); err != nil {
			t.Errorf("delete pool: %v", err)
		}
	})

	source := func(revision, options string) string {
		return fmt.Sprintf(`name: %s
x-fl-stack:
  nodes:
    %q: {type: primary}
  storage: {pool: floatlab}
services:
  app:
    image: alpine:3.20
    command: ["sh", "-ec", "echo %s >/tmp/version; exec sleep 3600"]
%s`, name, c.nodeName, revision, options)
	}
	created := c.object("POST", "/api/v1/stacks", map[string]string{"name": name, "compose_file": source("initial", "")}, 201)
	id := created["id"].(string)
	t.Cleanup(func() { c.cleanupStack(id) })
	path := "/api/v1/stacks/" + id
	c.waitStackState(id, "Idle")
	guest := func(cmd string) string {
		t.Helper()
		out, err := guestCommand(c.vm, "set -eu; "+cmd)
		if err != nil {
			t.Fatalf("guest %q: %s (%v)", cmd, out, err)
		}
		return strings.TrimSpace(out)
	}
	saved := func() string { return c.object("GET", path, nil, 200)["compose_file"].(string) }
	// Only the fixture needs direct disk access. Preview and conversion must
	// work even when the current Compose parser rejects the installed file.
	legacy := strings.Replace(source("initial", ""), fmt.Sprintf("  nodes:\n    %q: {type: primary}", c.nodeName),
		fmt.Sprintf("  schema_version: 1\n  primary_node: %q", c.nodeID), 1)
	guest("printf %s " + shellQuote(legacy) + " > " + shellQuote("/floatlab/"+name+"/docker-compose.yml"))
	migration := path + "/compose/migration"
	preview := c.object("GET", migration, nil, 200)
	if preview["required"] != true || preview["node_id"] != c.nodeID {
		t.Fatalf("expected a migration on the existing primary: %+v", preview)
	}
	result := c.object("POST", migration, map[string]any{"revision": preview["revision"]}, 200)
	if backup := guest("cat " + shellQuote(result["backup_path"].(string))); backup != strings.TrimSpace(legacy) {
		t.Fatal("placement conversion changed the backup")
	}
	if c.object("GET", migration, nil, 200)["required"] != false || strings.Contains(saved(), "primary_node:") {
		t.Fatal("legacy placement still present after migration")
	}
	c.waitStackState(id, "Idle")
	apply := func(candidate, checkpoint string) {
		t.Helper()
		op := c.mutateJSON("POST", path+"/compose/apply", map[string]string{"compose_file": candidate, "expected_compose_file": saved()})
		waitFor(t, 3*time.Minute, func() error {
			row := c.object("GET", "/api/v1/operations/"+op.OperationID, nil, 200)
			if row["state"] != "succeeded" && row["state"] != "failed" {
				return fmt.Errorf("apply pending: %+v", row)
			}
			if row["checkpoint"] != checkpoint || (row["state"] == "succeeded") != (checkpoint == "succeeded") {
				t.Fatalf("want %s: %+v", checkpoint, row)
			}
			if checkpoint == "rolled-back" && !strings.Contains(fmt.Sprint(row["error"]), "did not become ready") {
				t.Fatalf("unexpected rollback reason: %+v", row)
			}
			return nil
		})
	}
	const bind = `    volumes:
      - type: bind
        source: ./data
        target: /data
        x-fl-recordsize: 16K
        x-fl-compression: zstd
        x-fl-quota: 128M
`
	dataset := "floatlab/" + name + "/data"
	container := "docker ps -q --filter label=com.docker.compose.project=" + id
	apply(source("mounted", bind), "succeeded")
	mounted := saved()
	c.waitStackState(id, "Idle")
	if got := guest(container); got != "" {
		t.Fatalf("idle apply started containers: %s", got)
	}
	c.waitOperation(c.mutate("POST", path+"/start", nil, "application/json").OperationID)
	c.waitStackState(id, "RunningPrimary")
	guest("docker exec $(" + container + ") sh -ec 'test $(cat /tmp/version) = mounted; echo persistent >/data/value'")
	apply(source("detached", ""), "succeeded")
	c.waitStackState(id, "RunningPrimary")
	before := saved()
	assertDetached := func() {
		t.Helper()
		if got := guest("docker exec $(" + container + ") sh -ec 'test ! -f /data/value; cat /tmp/version'"); got != "detached" {
			t.Fatalf("running revision = %q", got)
		}
		if got := guest("zfs list -Hp -o recordsize,compression,quota " + dataset + "; cat /" + dataset + "/value"); got != "16384\tzstd\t134217728\npersistent" {
			t.Fatalf("retained data and properties = %q", got)
		}
	}
	assertDetached()

	// Admission failures must leave the current revision and retained data alone.
	endpoint := path + "/compose/apply"
	candidate := source("rejected", bind)
	response, payload, err := c.request("POST", endpoint, c.token, name+"-malformed", "application/json", strings.NewReader(`{"compose_file":`))
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 400 || !strings.Contains(string(payload), "invalid JSON") {
		t.Fatalf("malformed apply returned %s: %s", response.Status, payload)
	}
	missing := c.object("POST", "/api/v1/stacks/00000000-0000-4000-8000-000000000001/compose/apply", map[string]string{"compose_file": candidate}, 404)
	if !strings.Contains(fmt.Sprint(missing["error"]), "stack not found") {
		t.Fatalf("missing stack: %+v", missing)
	}
	unknownNode := strings.Replace(candidate, fmt.Sprintf("%q: {type: primary}", c.nodeName), "unknown-host: {type: primary}", 1)
	unknownPool := source("rejected", "    ports: [\"8088:80\"]\nx-fl-network-pool: missing-pool\n")
	for _, tc := range []struct {
		body         map[string]string
		status       int
		code, reason string
	}{
		{map[string]string{}, 400, "", "compose_file is required"},
		{map[string]string{"compose_file": candidate, "expected_compose_file": mounted}, 409, "compose_changed", "saved Compose configuration changed"},
		{map[string]string{"compose_file": candidate + "include: extra.yaml\n"}, 400, "compose_validation", "include requires additional Compose files"},
		{map[string]string{"compose_file": unknownNode}, 400, "compose_validation", "unknown node"},
		{map[string]string{"compose_file": unknownPool}, 400, "compose_validation", "no eligible named or host-default network pool"},
	} {
		rejection := c.object("POST", endpoint, tc.body, tc.status)
		if (tc.code != "" && rejection["code"] != tc.code) || !strings.Contains(fmt.Sprint(rejection["error"]), tc.reason) {
			t.Fatalf("expected %q rejection, got %+v", tc.reason, rejection)
		}
	}
	if saved() != before {
		t.Fatal("rejected edit changed the published Compose source")
	}
	assertDetached()

	// Reattach retained data with different properties and a new address. Keep
	// the health probe in 'starting' until the readiness deadline expires.
	const broken = `    volumes:
      - type: bind
        source: ./data
        target: /data
    ports: ["8088:80"]
    healthcheck:
      test: ["CMD-SHELL", "cp /tmp/version /data/attempt; exit 1"]
      interval: 1s
      retries: 90
x-fl-health-timeout: 20s
`
	apply(source("broken", broken)+"x-fl-network-pool: "+poolName+"\n", "rolled-back")
	if got := guest("cat /" + dataset + "/attempt"); got != "broken" {
		t.Fatalf("candidate did not reach readiness checks: %q", got)
	}
	c.waitStackState(id, "RunningPrimary")
	assertDetached()
	if saved() != before {
		t.Fatal("rollback changed the published Compose source")
	}
	var allocations []map[string]any
	if err := c.doJSON("GET", "/api/v1/network/allocations?stack_id="+id, c.token, "", nil, &allocations); err != nil || len(allocations) != 0 {
		t.Fatalf("allocations after rollback: %+v (%v)", allocations, err)
	}
}
