package hostd

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
	"github.com/floatlab/floatlab-core/internal/overlay"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/docker"
	"github.com/google/uuid"
	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
)

func TestPrivatePortBindings(t *testing.T) {
	a := overlay.Stack{ID: uuid.NewString(), Prefix: netip.MustParsePrefix("fd12:3456:789a:7c02:1::/80"), Ports: []compose.PrivatePort{
		{Service: "web", Target: 80, Protocol: "tcp", Published: "9000-9010"},
		{Service: "web", Target: 53, Protocol: "udp", Port: 53},
	}}
	containers := []docker.OverlayContainer{{Service: "web", Healthy: true, Backend: netip.MustParseAddr("172.18.0.2"), Bindings: map[string][]uint16{"80/tcp": {9003, 9200}}}}
	ports := map[listenerKey]binding{}
	if err := resolveBindings(a, containers, ports, &overlay.StackStatus{}); err != nil {
		t.Fatal(err)
	}
	if len(ports) != 2 || ports[listenerKey{"tcp", netip.AddrPortFrom(a.Address(), 9003)}].targets[0].Port() != 80 {
		t.Fatal(ports)
	}
	a.Ports = append(a.Ports, compose.PrivatePort{Service: "web", Target: 81, Port: 9003, Protocol: "tcp"})
	if err := resolveBindings(a, containers, ports, &overlay.StackStatus{}); err == nil {
		t.Fatal("ambiguous dynamic mapping accepted")
	}
}

// Run only in an empty, disposable user + network namespace. This test replaces
// routing policy inside that namespace and must never run on a real host.
func TestOverlayIsolatedKernel(t *testing.T) {
	if os.Getenv("FLOATLAB_ISOLATED_NETNS") != "1" {
		t.Skip("requires unshare -Urn")
	}
	links, err := net.Interfaces()
	if err != nil || len(links) != 1 || links[0].Name != "lo" || links[0].Flags&net.FlagUp != 0 {
		t.Fatal("requires a fresh network namespace")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := func(name string, args ...string) { t.Helper(); _, err := labRun(ctx, name, args...); check(err) }
	run("ip", "link", "set", "lo", "up")
	oldMesh := activeMesh
	defer func() { activeMesh = oldMesh }()
	localKey := t.TempDir() + "/private.key"
	key, err := meshPublicKey(localKey, true)
	check(err)
	remoteDir := t.TempDir()
	remoteKey, err := meshPublicKey(remoteDir+"/private.key", true)
	check(err)
	p := overlay.Plan{Prefix: netip.MustParsePrefix("fd12:3456:789a:7c00::/56"), Revision: 1, Self: overlay.Host{Node: "alpha"}, Peers: []overlay.Host{{Node: "beta"}}}
	members := []hostmesh.Member{{NodeID: "alpha", PeerURL: "https://192.0.2.1", Prefix: p.Prefix.String(), PublicKey: key}, {NodeID: "beta", PeerURL: "https://192.0.2.2", Prefix: p.Prefix.String(), PublicKey: remoteKey}}
	trust, err := hostmesh.Build("alpha", key, members)
	check(err)
	check(applyHostMesh(ctx, trust, localKey))
	m := &overlayManager{listeners: map[listenerKey]*forwarder{}, serviceNS: netns.None(), generations: map[string]int64{}}
	defer m.closeStack("")
	a := overlay.Stack{ID: uuid.NewString(), Prefix: netip.MustParsePrefix("fd12:3456:789a:7c02:1::/80"), Owner: "alpha", Ready: true, Ports: []compose.PrivatePort{{Service: "web", Target: 80, Port: 8080, Protocol: "tcp"}}}
	p.Stacks = []overlay.Stack{a}
	check(p.Validate())
	desired, routes := map[string]bool{}, map[string]bool{}
	run("ip", "link", "add", "eth0", "type", "veth", "peer", "name", "remote0")
	run("ip", "addr", "add", "192.0.2.1/24", "dev", "eth0")
	run("ip", "link", "set", "eth0", "up")
	check(m.mesh(ctx, p, routes))
	check(m.services(ctx, p, desired))
	if !m.serviceNS.IsOpen() {
		t.Fatal("missing namespace")
	}
	var client netns.NsHandle
	check(inNamespace(netns.None(), func() error { var err error; client, err = netns.New(); return err }))
	defer client.Close()
	src := netip.MustParseAddr("fd12:3456:789a:7c02:2::3")
	check(attachLink("flovc1", client, p.Prefix, src))
	check(attachLink("flovc1", client, p.Prefix, src))
	check(route(ctx, routes, src.String()+"/128", src.String()+"/128", "via", "fe80::2", "dev", "flovc1"))
	check(route(ctx, routes, a.Address().String()+"/128", a.Address().String()+"/128", "via", "fe80::2", "dev", serviceLink, "src", p.Self.Address(p.Prefix).String()))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	check(err)
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			io.WriteString(conn, "ok")
			conn.Close()
		}
	}()
	endpoint := netip.AddrPortFrom(a.Address(), 8080)
	backendNS, err := netns.Get()
	check(err)
	defer backendNS.Close()
	backend := func(addr netip.AddrPort) []backendTarget {
		return []backendTarget{{addr, fmt.Sprintf("/proc/self/fd/%d", backendNS), backendNS.UniqueId()}}
	}
	wanted := map[listenerKey]binding{{"tcp", endpoint}: {stack: a.ID, targets: backend(listener.Addr().(*net.TCPAddr).AddrPort())}}
	udp, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:0")))
	check(err)
	defer udp.Close()
	go func() {
		var data [2048]byte
		for {
			n, src, err := udp.ReadFromUDPAddrPort(data[:])
			if err != nil {
				return
			}
			udp.WriteToUDPAddrPort(data[:n], src)
		}
	}()
	wanted[listenerKey{"udp", endpoint}] = binding{stack: a.ID, targets: backend(udp.LocalAddr().(*net.UDPAddr).AddrPort())}
	probeUDP := func() error {
		client, err := net.DialUDP("udp6", nil, net.UDPAddrFromAddrPort(endpoint))
		if err != nil {
			return err
		}
		defer client.Close()
		client.SetDeadline(time.Now().Add(3 * time.Second))
		data := strings.Repeat("v6", 600)
		if _, err = client.Write([]byte(data)); err != nil {
			return err
		}
		response := make([]byte, len(data))
		n, err := client.Read(response)
		if err != nil {
			return err
		}
		if string(response[:n]) != data {
			return fmt.Errorf("wrong datagram payload")
		}
		return nil
	}
	clients := map[string]netip.Addr{"flovc1": src}
	check(m.applyPolicy(ctx, p, clients, wanted))
	check(m.reconcileListeners(wanted))
	delay := time.Second * 2
	probe := func() error {
		conn, err := net.DialTimeout("tcp6", endpoint.String(), delay)
		if err != nil {
			return err
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(2 * time.Second))
		b := make([]byte, 2)
		if _, err = io.ReadFull(conn, b); err != nil {
			return err
		}
		if string(b) != "ok" {
			return fmt.Errorf("unexpected response %q", b)
		}
		return nil
	}
	check(probe())
	check(os.WriteFile("/proc/sys/net/ipv6/conf/all/forwarding", []byte("1"), 0600))
	if err = inNamespace(client, probe); err == nil {
		t.Fatal("unlisted caller reached service")
	}
	caller := overlay.Stack{ID: uuid.NewString(), Owner: "alpha", Prefix: netip.PrefixFrom(src, 80).Masked(), Ready: true}
	p.Stacks[0].AllowFrom = []string{caller.ID}
	p.Stacks = append(p.Stacks, caller)
	check(m.applyPolicy(ctx, p, clients, wanted))
	check(inNamespace(client, probe))
	check(m.mesh(ctx, p, routes))
	// Create an independent peer with its own WireGuard socket and underlay.
	delay = 10 * time.Second
	var peer netns.NsHandle
	check(inNamespace(netns.None(), func() error { var err error; peer, err = netns.New(); return err }))
	defer peer.Close()
	eth, err := netlink.LinkByName("remote0")
	check(err)
	check(netlink.LinkSetNsFd(eth, int(peer)))
	defer func() {
		if t.Failed() {
			out, _ := labRun(context.Background(), "wg", "show")
			t.Log(out)
			out, _ = labRun(context.Background(), "ip", "-6", "route")
			t.Log(out)
		}
	}()
	check(inNamespace(peer, func() error {
		for _, args := range [][]string{
			{"ip", "link", "set", "lo", "up"},
			{"ip", "link", "set", "remote0", "up"},
			{"ip", "addr", "add", "192.0.2.2/24", "dev", "remote0"},
			{"ip", "link", "add", "peer", "type", "wireguard"},
			{"wg", "set", "peer", "listen-port", "51820", "private-key", remoteDir + "/private.key", "peer", key, "allowed-ips", p.Prefix.String(), "endpoint", "192.0.2.1:51821"},
			{"ip", "link", "set", "peer", "mtu", "1280", "up"},
			{"ip", "-6", "addr", "add", p.Peers[0].Address(p.Prefix).String() + "/128", "dev", "lo", "nodad"},
			{"ip", "-6", "route", "add", p.Prefix.String(), "dev", "peer", "src", p.Peers[0].Address(p.Prefix).String()},
		} {
			if _, err := labRun(ctx, args[0], args[1:]...); err != nil {
				return err
			}
		}
		if err := probe(); err != nil {
			remote, _ := labRun(ctx, "wg", "show")
			return fmt.Errorf("%w peer %s", err, remote)
		}
		return nil
	}))
	check(m.mesh(ctx, p, routes))
	if !m.status.Peers[len(m.status.Peers)-1].Connected {
		t.Fatal("missing handshake")
	}
	check(inNamespace(peer, probe))
	check(inNamespace(peer, probeUDP))
	// Reuse the tunnel with an ordinary caller address instead of the host
	// identity. First withhold permission, then grant and revoke it.
	remote := overlay.Stack{ID: uuid.NewString(), Prefix: netip.MustParsePrefix("fd12:3456:789a:7c02:3::/80"), Ready: true, Owner: "beta"}
	p.Stacks = append(p.Stacks, remote)
	check(m.mesh(ctx, p, routes))
	check(m.applyPolicy(ctx, p, clients, wanted))
	// A periodic trust refresh must keep the stack route and AllowedIPs.
	check(applyHostMesh(ctx, trust, localKey))
	if out, err := labRun(ctx, "ip", "-6", "route", "show", "exact", remote.Prefix.String()); err != nil || !strings.Contains(out, peerLink(p.Peers[0])) {
		t.Fatalf("trust refresh lost workload route: %s %v", out, err)
	}
	remoteAddr := remote.Container("reader", "1").String()
	check(inNamespace(peer, func() error {
		if _, err := labRun(ctx, "ip", "-6", "addr", "add", remoteAddr+"/128", "dev", "lo", "nodad"); err != nil {
			return err
		}
		_, err := labRun(ctx, "ip", "-6", "route", "replace", p.Prefix.String(), "dev", "peer", "src", remoteAddr)
		return err
	}))
	delay = time.Second
	if err = inNamespace(peer, probe); err == nil {
		t.Fatal("unlisted remote caller connected")
	}
	p.Stacks[0].AllowFrom = []string{remote.ID}
	check(m.applyPolicy(ctx, p, clients, wanted))
	check(inNamespace(peer, probe))
	check(inNamespace(peer, probeUDP))
	p.Stacks[0].AllowFrom = nil
	check(m.applyPolicy(ctx, p, clients, wanted))
	if err = inNamespace(peer, probe); err == nil {
		t.Fatal("revoked remote caller connected")
	}
	// Removing a peer must withdraw its interface, routes and permissions.
	name := peerLink(p.Peers[0])
	singleton, err := hostmesh.Build("alpha", key, members[:1])
	check(err)
	check(applyHostMesh(ctx, singleton, localKey))
	if err := m.mesh(ctx, p, routes); err == nil {
		t.Fatal("stale workload plan accepted a retired peer")
	}
	p.Peers = nil
	check(m.applyPolicy(ctx, p, clients, wanted))
	check(pruneOverlay(map[string]bool{serviceLink: true, "flovc1": true}, routes))
	if _, err := netlink.LinkByName(name); err == nil {
		t.Fatal("removed peer still has a link")
	}
}

func TestOverlayGenerations(t *testing.T) {
	m := overlayManager{generations: map[string]int64{}}
	p := overlay.Plan{Revision: 3, Stacks: []overlay.Stack{{ID: "one", Generation: 2}}}
	if m.accept(p) != nil || m.accept(p) == nil {
		t.Fatal("revision fence")
	}
	p.Revision++
	p.Stacks[0].Generation--
	if m.accept(p) == nil {
		t.Fatal("accepted stale ownership")
	}
}
