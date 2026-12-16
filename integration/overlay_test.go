package integration_test

import (
	"fmt"
	"net/netip"
	"strings"
	"time"
)

func privateEndpoint(t testT, owner *labGuest, id string) netip.Addr {
	t.Helper()
	var status struct {
		Address netip.Addr   `json:"private_ipv6"`
		Prefix  netip.Prefix `json:"private_prefix"`
		State   string       `json:"private_network_status"`
		Error   string       `json:"private_network_error"`
	}
	waitFor(t, time.Minute, func() error {
		if err := owner.json("GET", "/api/v1/stacks/"+id+"/status", nil, &status); err != nil {
			return err
		}
		if status.State != "ready" || !status.Address.IsPrivate() || status.Prefix.Bits() != 80 || status.Address != status.Prefix.Addr().Next() {
			return fmt.Errorf("private endpoint: %+v", status)
		}
		return nil
	})
	return status.Address
}

func assertPrivateHTTP(t testT, guest *labGuest, address netip.Addr, port int, path, expected string) {
	t.Helper()
	waitFor(t, time.Minute, func() error {
		out, err := guest.guest("curl -gfsS --max-time 3 " + shellQuote(fmt.Sprintf("http://[%s]:%d%s", address, port, path)))
		if err != nil || expected != "" && out != expected {
			return fmt.Errorf("private IPv6 HTTP: %q %v", out, err)
		}
		return nil
	})
}

func verifyPrivateMesh(t testT, first, second, third *labGuest, allowed, denied string) {
	t.Helper()
	const name = "private-only-web"
	yaml := labWebCompose(name, third.client.nodeName, name, third.pool)
	yaml = strings.Replace(yaml, "x-fl-network-pool: "+third.pool+"\n", "", 1)
	yaml = strings.Replace(yaml, "    ports: [\"8088:8080\"]", "    expose: [8080]", 1)
	yaml = strings.Replace(yaml, "x-fl-stack:", "x-fl-stack:\n  network: {allow_from: ["+allowed+"]}", 1)
	srv := third.client.startNewStack(name, strings.Replace(yaml, "image: caddy:2-alpine", "image: "+third.webImage, 1))
	third.client.waitOperation(srv.OperationID)
	third.client.waitStackState(srv.StackID, "RunningPrimary")
	dest := privateEndpoint(t, third, srv.StackID)
	for _, node := range []*labGuest{first, second, third} {
		assertPrivateHTTP(t, node, dest, 8080, "/", name)
	}
	for _, client := range []struct {
		node *labGuest
		id   string
	}{{first, allowed}, {second, denied}} {
		assertPrivateHTTP(t, third, privateEndpoint(t, client.node, client.id), 8088, "/", "")
	}
	command := fmt.Sprintf("wget -T 3 -qO- 'http://[%s]:8080/' || echo denied", dest)
	if got := first.execWeb(allowed, command); got != name {
		t.Fatalf("allowed caller: %q", got)
	}
	if got := second.execWeb(denied, command); strings.TrimSpace(got) != "denied" {
		t.Fatalf("unlisted caller: %q", got)
	}
	third.stopStartPrivate(srv.StackID)
	if got := privateEndpoint(t, third, srv.StackID); got != dest {
		t.Fatalf("stop/start changed private address: %s -> %s", dest, got)
	}
	third.deleteStack(srv.StackID)
}
func (n *labGuest) stopStartPrivate(id string) {
	for _, op := range []string{"stop", "start"} {
		result := n.client.mutate("POST", "/api/v1/stacks/"+id+"/"+op, nil, "application/json")
		n.client.waitOperation(result.OperationID)
	}
}
