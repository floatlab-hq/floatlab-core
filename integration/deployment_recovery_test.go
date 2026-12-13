package integration_test

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Reproduce a failed catalogue launch after its bind dataset was created.
// An explicit nonexistent pool makes the failure independent of host defaults.
func runDeploymentRecovery(t testT, c *apiClient) {
	name := fmt.Sprintf("recover-%d", time.Now().UnixNano())
	project := fmt.Sprintf(`name: %s
x-fl-stack:
  nodes:
    %q: {type: primary}
  storage: {pool: floatlab}
services:
  app:
    image: alpine:3.20
    command: ["sleep", "3600"]
    volumes: ["./data:/data"]
`, name, c.nodeName)
	failed := c.startNewStack(name, project+"    ports: [\"8088:80\"]\nx-fl-network-pool: "+name+"-missing\n")
	id := failed.StackID
	t.Cleanup(func() { c.cleanupStack(id) })
	c.waitStackState(id, "Failed")
	path := "/api/v1/stacks/" + id
	blocked := c.object("GET", path+"/recovery", nil, 200)
	if len(blocked["blockers"].([]any)) == 0 {
		t.Fatal("missing network pool did not block retry")
	}
	c.expect("PUT", path+"/compose", map[string]string{"compose_file": project}, 200)
	c.expect("POST", path+"/recovery", map[string]any{"token": blocked["token"], "confirm_name": name}, 409)
	data := "floatlab/" + name + "/data"
	if out, err := guestCommand(c.vm, "printf retained > "+shellQuote("/"+data+"/marker")); err != nil {
		t.Fatalf("seed retained data: %s %v", out, err)
	}
	preview := c.object("GET", path+"/recovery", nil, 200)
	if len(preview["blockers"].([]any)) != 0 {
		t.Fatalf("unexpected recovery blockers: %v", preview["blockers"])
	}
	accepted := c.object("POST", path+"/recovery", map[string]any{"token": preview["token"], "confirm_name": name}, 202)
	c.waitOperation(accepted["operation_id"].(string))
	c.waitStackState(id, "RunningPrimary")
	snapshot := accepted["snapshot"].(string)
	if out, err := guestCommand(c.vm, "zfs list -H -t snapshot -o name "+shellQuote(data+"@"+snapshot)+" >/dev/null && cat "+shellQuote("/"+data+"/marker")); err != nil || strings.TrimSpace(out) != "retained" {
		t.Fatalf("expected a recursive safety snapshot and retained data: %s %v", out, err)
	}
	c.expect("POST", path+"/recovery", map[string]any{"token": preview["token"], "confirm_name": name}, 409)
	c.object("GET", "/api/v1/nodes/"+c.nodeID+"/diagnostics", nil, 200)
	query := url.Values{"dataset": {data}, "dest_node_id": {c.nodeID}}
	c.expect("GET", "/api/v1/storage/replication/"+id+"/verification?"+query.Encode(), nil, 404)
}
