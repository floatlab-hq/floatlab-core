package integration_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostnetwork"
	"github.com/floatlab/floatlab-core/internal/ipam"
)

// Only the disposable network fixture, independent observations and teardown use
// the API. All workload mutations must go through the installed dashboard.
func runCatalogGUI(t testT, c *apiClient) {
	// The instrumented controller reads its catalog from the guest filesystem.
	const remote = "/run/floatlab/integration-catalog/"
	for _, file := range []string{"apps/mariadb/docker-compose.yml", "index.json"} {
		uploadUpgradeGuestFile(t, c.vm, filepath.Join("testdata", "catalog-gui", file), remote+file)
	}
	name := fmt.Sprintf("gui-db-%d", time.Now().UnixNano())
	var pools []ipam.Pool
	if err := c.doJSON("GET", "/api/v1/settings/network-pools", c.token, "", nil, &pools); err != nil {
		t.Fatal(err)
	}
	var network hostnetwork.Status
	if err := c.doJSON("GET", "/api/v1/nodes/"+c.nodeID+"/settings/network", c.token, "", nil, &network); err != nil {
		t.Fatal(err)
	}
	prefix, start, end, err := caddyPoolRange(network.Live, pools)
	if err != nil {
		t.Fatal(err)
	}
	var pool ipam.Pool
	body := mustJSON(t, map[string]any{"name": name + "-pool", "cidr": prefix.String(), "start_ip": start.String(), "end_ip": end.String(), "node_ids": []string{c.nodeID}})
	if err := c.doJSON("POST", "/api/v1/settings/network-pools", c.token, "application/json", bytes.NewReader(body), &pool, name+"-pool"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.doJSON("DELETE", "/api/v1/settings/network-pools/"+pool.ID, c.token, "", nil, nil, name+"-cleanup"); err != nil {
			t.Errorf("remove GUI pool: %v", err)
		}
	})
	findStack := func(appName string) string {
		var stacks []struct{ ID, Name string }
		if err := c.doJSON("GET", "/api/v1/stacks", c.token, "", nil, &stacks); err != nil {
			t.Fatal(err)
		}
		for _, stack := range stacks {
			if stack.Name == appName {
				return stack.ID
			}
		}
		return ""
	}
	internalName := name + "-internal"
	t.Cleanup(func() { c.cleanupStack(findStack(name)) })
	t.Cleanup(func() { c.cleanupStack(findStack(internalName)) })
	browser := func(action string) {
		evidence := filepath.Join(t.TempDir(), "requests.json")
		run(t, ".", nil, "node", "catalog-gui.mjs", action, c.baseURL, c.nodeID, name, pool.Name, evidence)
		data, err := os.ReadFile(evidence)
		if err != nil {
			t.Fatal(err)
		}
		var requests []struct {
			Method, Path string
			Status       int
		}
		if err := json.Unmarshal(data, &requests); err != nil {
			t.Fatal(err)
		}
		for _, request := range requests {
			c.coverage.observe(request.Method, request.Path, request.Status)
		}
	}
	browser("install")
	id, internalID := findStack(name), findStack(internalName)
	if id == "" || internalID == "" {
		t.Fatal("app library did not create both database stacks")
	}
	c.waitStackState(internalID, "RunningPrimary")
	internal := c.object("GET", "/api/v1/stacks/"+internalID+"/status", nil, 200)
	if internal["stack_ip"] != "" {
		t.Fatal("unchecked External IP assigned a stack address")
	}
	var reserved []json.RawMessage
	if err := c.doJSON("GET", "/api/v1/network/allocations?stack_id="+internalID, c.token, "", nil, &reserved); err != nil || len(reserved) != 0 {
		t.Fatalf("expected no internal-only allocation, got %d: %v", len(reserved), err)
	}
	c.waitStackState(id, "RunningPrimary")
	verify := func(port string) string {
		var status struct {
			IP string `json:"stack_ip"`
		}
		if err := c.doJSON("GET", "/api/v1/stacks/"+id+"/status", c.token, "", nil, &status); err != nil {
			t.Fatal(err)
		}
		addr, err := netip.ParseAddr(status.IP)
		if err != nil || addr.Compare(start) < 0 || addr.Compare(end) > 0 {
			t.Fatalf("stack address %q outside selected pool", status.IP)
		}
		var allocations []struct {
			PoolID         string `json:"pool_id"`
			Address, State string
		}
		if err := c.doJSON("GET", "/api/v1/network/allocations?stack_id="+id, c.token, "", nil, &allocations); err != nil || len(allocations) != 1 || allocations[0].PoolID != pool.ID || allocations[0].Address != status.IP || allocations[0].State != "active" {
			t.Fatalf("expected one active allocation in selected pool: %+v %v", allocations, err)
		}
		// A TCP accept by Docker's proxy alone doesn't prove the database started.
		waitFor(t, 2*time.Minute, func() error {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(status.IP, port), 3*time.Second)
			if err != nil {
				return err
			}
			defer conn.Close()
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			var greeting [5]byte
			if _, err := io.ReadFull(conn, greeting[:]); err != nil {
				return err
			}
			if greeting[3] != 0 || greeting[4] != 10 {
				return fmt.Errorf("expected MySQL protocol 10 greeting on port %s", port)
			}
			return nil
		})
		return status.IP
	}
	address := verify("3306")
	browser("edit")
	c.waitStackState(id, "RunningPrimary")
	if verify("3307") != address {
		t.Fatal("Compose edit changed the stack address")
	}
}
