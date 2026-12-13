package hostd

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// In an unprivileged user namespace, exercise both ends of the host path
// without changing links or packet filters in the invoking namespace.
func TestMeshAcrossNamespaces(t *testing.T) {
	for _, tool := range []string{"ip", "wg", "ping", "nft"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
	t.Run("IPv4", func(t *testing.T) { checkMeshNamespaces(t, false) })
	t.Run("IPv6", func(t *testing.T) { checkMeshNamespaces(t, true) })
}

func checkMeshNamespaces(t *testing.T, ipv6 bool) {
	runtime.LockOSThread()
	// Never unlock a thread inside a temporary namespace. Go discards it
	// when the test goroutine exits.
	var ns [2]int
	for i := range ns {
		if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
			t.Skip(err)
		}
		fd, err := unix.Open("/proc/thread-self/ns/net", unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		ns[i] = fd
	}
	enter := func(i int) {
		t.Helper()
		if err := unix.Setns(ns[i], unix.CLONE_NEWNET); err != nil {
			t.Fatal(err)
		}
	}
	run := func(stdin, name string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Stdin = strings.NewReader(stdin)
		if out, err := cmd.CombinedOutput(); err != nil {
			for i := range ns {
				enter(i)
				for _, probe := range []string{"ip -br addr", "ip -6 route", "wg show all latest-handshakes", "wg show all transfer", "wg show all endpoints", "nft list ruleset"} {
					fields := strings.Fields(probe)
					result, _ := exec.Command(fields[0], fields[1:]...).CombinedOutput()
					t.Logf("node %d %s: %s", i, probe, result)
				}
			}
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
	}
	run("", "ip", "link", "add", "test1", "type", "veth", "peer", "name", "test0")
	h, err := netlink.NewHandle(unix.NETLINK_ROUTE)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	other, err := h.LinkByName("test0")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.LinkSetNsFd(other, ns[0]); err != nil {
		t.Fatal(err)
	}
	members, paths := meshFixture(t)
	var plans [2]hostmesh.Plan
	for i, link := range []string{"test0", "test1"} {
		enter(i)
		run("", "ip", "link", "set", "lo", "up")
		if ipv6 {
			addr := []string{"2001:db8::1", "2001:db8::2"}[i]
			members[i].PeerURL = "https://[" + addr + "]:9443"
			run("", "ip", "-6", "addr", "add", addr+"/64", "dev", link, "nodad")
		} else {
			run("", "ip", "addr", "add", []string{"192.0.2.1/24", "192.0.2.2/24"}[i], "dev", link)
		}
		run("", "ip", "link", "set", link, "up")
	}
	for i := range ns {
		enter(i)
		plans[i], err = meshPlan(members[i].NodeID, members[i].WireGuardPublicKey, members[:2])
		if err != nil {
			t.Fatal(err)
		}
		// Exercise the same mark required by the NixOS input chain.
		run("table inet test { chain input { type filter hook input priority 0; policy accept; udp dport 51820-52075 meta mark != 0x464c5747 drop; }\n}\n", "nft", "-f", "-")
		for range 2 {
			run(meshRules(plans[i]), "nft", "-f", "-")
			if err := hostmesh.Reconcile(t.Context(), plans[i], paths[i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := range ns {
		enter(i)
		// The first keepalive can race the second peer's configuration.
		run("", "ping", "-6", "-c", "1", "-W", "7", plans[1-i].Address)
	}
	// A management trust refresh must not lift recovery quarantine.
	enter(0)
	quarantine, err := labRecoveryFirewallRules("test0", false)
	if err != nil {
		t.Fatal(err)
	}
	run(quarantine, "nft", "-f", "-")
	run(meshRules(plans[0]), "nft", "-f", "-")
	expectBlocked := func() {
		t.Helper()
		enter(1)
		if err := exec.CommandContext(t.Context(), "ping", "-6", "-c", "1", "-W", "1", plans[0].Address).Run(); err == nil {
			t.Fatal("quarantined or revoked peer was still reachable")
		}
		enter(0)
	}
	expectBlocked()
	run("", "nft", "delete", "table", "inet", "floatlab_lab_recovery")
	run("", "ping", "-6", "-c", "1", "-W", "3", plans[1].Address)
	// Revoke access before deleting the interface, including established peers.
	run(meshRules(hostmesh.Plan{}), "nft", "-f", "-")
	expectBlocked()
}
