package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
	"github.com/floatlab/floatlab-core/internal/overlay"
	"github.com/floatlab/floatlab-core/internal/update"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/docker"
	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
)

const overlayDir = "/floatlab/system/etc/overlay"

const overlayAlias = "floatlab:overlay"
const serviceLink = "flovsvc"
const overlayProtocol = 198

type overlayManager struct {
	mu          sync.Mutex
	status      overlay.Status
	revision    int64
	generations map[string]int64
	serviceNS   netns.NsHandle
	listeners   map[listenerKey]*forwarder
}

func (d *Dispatcher) registerOverlay() {
	m := &overlayManager{serviceNS: netns.None(), generations: map[string]int64{}, listeners: map[listenerKey]*forwarder{}}
	d.overlay = m
	d.srv.Handle("net.overlay.status", func(ctx context.Context, _ json.RawMessage) (any, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.status, nil
	})
	d.handle("net.overlay.sync", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p overlay.Plan
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if err := p.Validate(); err != nil {
			return nil, err
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if d.docker == nil {
			return nil, errors.New("docker unavailable")
		}
		if err := m.accept(p); err != nil {
			return nil, err
		}
		if err := m.sync(ctx, p, d.docker); err != nil {
			// A partially applied plan must never continue admitting old grants.
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err = errors.Join(err, m.applyPolicy(cleanup, overlay.Plan{Self: p.Self, Prefix: p.Prefix}, nil, nil))
			m.status.Error = err.Error()
			m.closeStack("")
			return nil, err
		}
		return m.status, nil
	})
}

func (m *overlayManager) accept(p overlay.Plan) error {
	if p.Revision <= m.revision {
		return errors.New("stale overlay revision")
	}
	for _, a := range p.Stacks {
		if a.Generation < m.generations[a.ID] {
			return errors.New("stale overlay owner")
		}
	}
	m.revision = p.Revision
	for _, a := range p.Stacks {
		m.generations[a.ID] = a.Generation
	}
	return nil
}

func peerLink(h overlay.Host) string { return hostmesh.LinkName(h.Node) }

func ownedLink(name, kind string) (netlink.Link, error) {
	link, err := netlink.LinkByName(name)
	var missing netlink.LinkNotFoundError
	if errors.As(err, &missing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if link.Attrs().Alias != overlayAlias || link.Type() != kind {
		return nil, fmt.Errorf("interface %s is not managed by FloatLab", name)
	}
	return link, nil
}
func (m *overlayManager) mesh(ctx context.Context, p overlay.Plan, routes map[string]bool) error {
	self := p.Self.Address(p.Prefix)
	meshMu.Lock()
	defer meshMu.Unlock()
	if len(p.Peers) != len(activeMesh.Links) || (activeMesh.Address != "" && self.String() != activeMesh.Address) {
		return errors.New("waiting for enrolled host mesh")
	}
	if p.LocalOnly != (activeMesh.Address == "") {
		if len(p.Stacks) == 0 && len(p.Peers) == 0 {
			return nil
		}
		return errors.New("waiting for host mesh identity")
	}
	if p.LocalOnly {
		loop, err := netlink.LinkByName("lo")
		if err != nil {
			return err
		}
		if err = installHostAddress(loop, self); err != nil {
			return err
		}
	}
	if err := route(ctx, routes, p.Prefix.String(), "unreachable", p.Prefix.String(), "metric", "4096"); err != nil {
		return err
	}
	byAddress := map[string]hostmesh.Link{}
	for _, link := range activeMesh.Links {
		byAddress[link.Address] = link
	}
	wanted := map[string][]string{}
	for _, peer := range p.Peers {
		addr := peer.Address(p.Prefix)
		link, ok := byAddress[addr.String()]
		if !ok || link.Name != peerLink(peer) {
			return errors.New("untrusted private network peer")
		}
		for _, s := range p.Stacks {
			if s.Ready && s.Owner == peer.Node {
				wanted[link.Address] = append(wanted[link.Address], s.Prefix.String())
			}
		}
	}
	for _, peer := range p.Peers {
		addr := peer.Address(p.Prefix)
		link := byAddress[addr.String()]
		name := link.Name
		// Use the authenticated link and key from hostd's trust snapshot.
		// Never add a peer from the workload registry.
		keys, err := labRun(ctx, "wg", "show", name, "peers")
		if err != nil {
			return err
		}
		if strings.TrimSpace(keys) != link.PublicKey {
			return errors.New("WireGuard peer changed")
		}
		allowed := append([]string{link.Address + "/128"}, wanted[link.Address]...)
		if _, err = labRun(ctx, "wg", "set", name, "peer", link.PublicKey, "allowed-ips", strings.Join(allowed, ",")); err != nil {
			return err
		}
		for _, dst := range wanted[link.Address] {
			if err = route(ctx, routes, dst, dst, "dev", name, "src", self.String()); err != nil {
				return err
			}
		}
		hs, err := labRun(ctx, "wg", "show", name, "latest-handshakes")
		if err != nil {
			return err
		}
		var last int64
		if f := strings.Fields(hs); len(f) == 2 {
			last, _ = strconv.ParseInt(f[1], 10, 64)
		}
		m.status.Peers = append(m.status.Peers, overlay.PeerStatus{Node: peer.Node, Address: addr, LastHandshake: last, Connected: last > 0 && time.Since(time.Unix(last, 0)) < 3*time.Minute})
	}
	activeMesh.StackRoutes = wanted
	return nil
}

func installHostAddress(loop netlink.Link, self netip.Addr) error {
	// IPv6 address labels are not portable. Persist our one previous address.
	path := overlayDir + "/host-address"
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if len(data) > 0 && string(data) != self.String() {
		old, err := netlink.ParseAddr(string(data) + "/128")
		if err != nil {
			return err
		}
		if err = netlink.AddrDel(loop, old); err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, unix.EADDRNOTAVAIL) {
			return err
		}
	}
	if !self.IsValid() {
		return nil
	}
	if string(data) != self.String() {
		if err = update.WriteFile(path, []byte(self.String()), 0600); err != nil {
			return err
		}
	}
	addr, err := netlink.ParseAddr(self.String() + "/128")
	if err != nil {
		return err
	}
	addr.Flags = unix.IFA_F_NODAD
	return netlink.AddrReplace(loop, addr)
}

func route(ctx context.Context, desired map[string]bool, dst string, args ...string) error {
	desired[dst] = true
	args = append([]string{"-6", "route", "replace"}, args...)
	_, err := labRun(ctx, "ip", append(args, "proto", strconv.Itoa(overlayProtocol))...)
	return err
}
func pruneOverlay(links, routes map[string]bool) error {
	all, err := netlink.LinkList()
	if err != nil {
		return err
	}
	for _, l := range all {
		if l.Attrs().Alias == overlayAlias && !links[l.Attrs().Name] {
			if err = netlink.LinkDel(l); err != nil {
				return err
			}
		}
	}
	installed, err := netlink.RouteListFiltered(netlink.FAMILY_V6, &netlink.Route{Protocol: overlayProtocol}, netlink.RT_FILTER_PROTOCOL)
	if err != nil {
		return err
	}
	for _, r := range installed {
		if r.Dst == nil || routes[r.Dst.String()] {
			continue
		}
		bits, _ := r.Dst.Mask.Size()
		// Leave unrelated routes alone even if they use the same protocol number.
		owned := bits == 56 && r.Type == unix.RTN_UNREACHABLE && r.Priority == 4096 && r.Dst.IP[0] == 0xfd
		for _, link := range all {
			if (link.Attrs().Alias == overlayAlias || (bits == 80 && link.Attrs().Alias == "floatlab:hostmesh")) && link.Attrs().Index == r.LinkIndex {
				owned = true
				break
			}
		}
		if owned {
			if err = netlink.RouteDel(&r); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *overlayManager) sync(ctx context.Context, p overlay.Plan, dc *docker.Client) error {
	if m.status.Prefix != p.Prefix || m.status.Error != "" {
		// Block all managed forwarding before bringing up the first link.
		if err := m.applyPolicy(ctx, p, nil, nil); err != nil {
			return err
		}
	}
	m.status = overlay.Status{Address: p.Self.Address(p.Prefix), Prefix: p.Prefix, Stacks: map[string]overlay.StackStatus{}, Peers: []overlay.PeerStatus{}}
	links, routes := map[string]bool{}, map[string]bool{}
	if err := m.mesh(ctx, p, routes); err != nil {
		return err
	}
	if err := m.services(ctx, p, links); err != nil {
		return err
	}
	bindings := map[listenerKey]binding{}
	clients := map[string]netip.Addr{}
	for _, a := range p.Stacks {
		if a.Owner != p.Self.Node {
			continue
		}
		status := overlay.StackStatus{Address: a.Address(), Prefix: a.Prefix, State: "inactive", Ports: []compose.PrivatePort{}}
		if a.Ready {
			containers, err := dc.OverlayContainers(ctx, a.ID)
			if err == nil && len(containers) == 0 {
				err = errors.New("no running containers")
			}
			if err == nil {
				err = m.attach(ctx, p, a, containers, clients, links, routes)
			}
			if err == nil {
				err = resolveBindings(a, containers, bindings, &status)
			}
			if err != nil {
				status.State = "degraded"
				status.Error = err.Error()
				status.Ports = []compose.PrivatePort{}
				for k, b := range bindings {
					if b.stack == a.ID {
						delete(bindings, k)
					}
				}
			} else {
				status.State = "ready"
			}
		}
		m.status.Stacks[a.ID] = status
	}
	if err := m.applyPolicy(ctx, p, clients, bindings); err != nil {
		return err
	}
	if err := pruneOverlay(links, routes); err != nil {
		return err
	}
	return m.reconcileListeners(bindings)
}
