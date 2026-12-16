//go:build linux

package hostmesh

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Run with unshare -Urn and iproute2 + wireguard-tools on PATH. Never
// manipulate the caller's network namespace, even when running as root.
func TestMeshNamespace(t *testing.T) {
	for _, bin := range []string{"wg", "ip"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(err)
		}
	}
	runtime.LockOSThread()
	if err := unix.Unshare(unix.CLONE_NEWNET); err != nil {
		t.Skip(err)
	}
	// Leave the thread locked so Go discards it on return.
	command := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), name, args...).Output()
		if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return strings.TrimSpace(string(out))
	}
	key := func() (string, string) {
		path := filepath.Join(t.TempDir(), "key")
		private := command("wg", "genkey") + "\n"
		if err := os.WriteFile(path, []byte(private), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("wg", "pubkey")
		cmd.Stdin = strings.NewReader(private)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return path, strings.TrimSpace(string(out))
	}
	path, local := key()
	remotePath, remote := key()
	_, other := key()
	// A separate unmanaged peer on loopback provides a real handshake.
	command("ip", "link", "set", "lo", "up")
	command("ip", "link", "add", "counterpart", "type", "wireguard")
	command("wg", "set", "counterpart", "private-key", remotePath, "listen-port", "51820", "peer", local, "allowed-ips", "fd00::1/128")
	command("ip", "link", "set", "counterpart", "up")
	a := Link{"flwgabc", "fd00::2", remote, "127.0.0.1:51820", 51821}
	b := Link{"flwgdef", "fd00::3", other, "192.0.2.3:51820", 51822}
	plan := Plan{Address: "fd00::1", Links: []Link{a, b}}
	apply := func() {
		t.Helper()
		if err := Reconcile(t.Context(), plan, path); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	handshake := func() string { return command("wg", "show", a.Name, "latest-handshakes") }
	deadline := time.Now().Add(5 * time.Second)
	for handshake() == remote+"\t0" {
		if time.Now().After(deadline) {
			t.Fatal("no handshake")
		}
		time.Sleep(20 * time.Millisecond)
	}
	before := handshake()
	index := command("ip", "-o", "link", "show", "dev", a.Name)
	apply()
	if handshake() != before || command("ip", "-o", "link", "show", "dev", a.Name) != index {
		t.Fatal("recreated unchanged link")
	}
	command("wg", "set", a.Name, "peer", b.PublicKey, "allowed-ips", "::/0")
	command("ip", "-6", "route", "del", a.Address+"/128", "dev", a.Name)
	apply()
	if got := command("wg", "show", a.Name, "allowed-ips"); got != a.PublicKey+"\t"+a.Address+"/128" {
		t.Fatal("unexpected allowed IPs", got)
	}
	if got := command("ip", "-6", "route", "show", a.Address+"/128"); !strings.Contains(got, "dev "+a.Name+" src "+plan.Address) {
		t.Fatal(got)
	}
	plan.Links[0].ListenPort, plan.Links[1].ListenPort = b.ListenPort, a.ListenPort
	apply()
	if command("wg", "show", a.Name, "listen-port") != "51822" {
		t.Fatal("port swap failed")
	}
	if err := os.WriteFile(path, []byte("invalid-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Reconcile(t.Context(), plan, path); err == nil || strings.Contains(err.Error(), "invalid-secret") {
		t.Fatal("malformed private key was accepted or leaked")
	}
	command("ip", "link", "add", "flwgforeign", "type", "dummy")
	plan = Plan{}
	apply()
	apply()
	if command("wg", "show", "interfaces") != "counterpart" || strings.Contains(command("ip", "link", "show"), managementDev) {
		t.Fatal("stale devices")
	}
	command("ip", "link", "show", "dev", "flwgforeign")
	command("ip", "link", "add", managementDev, "type", "dummy")
	if err := Reconcile(t.Context(), Plan{Address: "fd00::1"}, path); err == nil {
		t.Fatal("adopted an unowned management interface")
	}
	apply()
	command("ip", "link", "show", "dev", managementDev)
}
