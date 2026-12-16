package hostd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"runtime"

	"github.com/floatlab/floatlab-core/internal/overlay"
	"github.com/floatlab/floatlab-core/pkg/docker"
	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
)

// Never return a thread in another network namespace to the Go scheduler.
func inNamespace(ns netns.NsHandle, fn func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		original, err := netns.Get()
		if err != nil {
			done <- err
			return
		}
		defer original.Close()
		if ns.IsOpen() {
			if err = netns.Set(ns); err != nil {
				done <- err
				return
			}
		}
		err = fn()
		if restore := netns.Set(original); restore != nil {
			done <- restore
			return
		}
		runtime.UnlockOSThread()
		done <- err
	}()
	return <-done
}

// Every workload has a point-to-point link. No new shared Ethernet segment
// joins previously isolated Compose networks.
func attachLink(name string, ns netns.NsHandle, prefix netip.Prefix, addr netip.Addr) error {
	link, err := ownedLink(name, "veth")
	if err != nil {
		return err
	}
	if link == nil {
		link = &netlink.Veth{LinkAttrs: netlink.LinkAttrs{Name: name, Alias: overlayAlias, MTU: 1280}, PeerName: "flov0", PeerNamespace: netlink.NsFd(ns), PeerMTU: 1280}
		if err = netlink.LinkAdd(link); err != nil {
			return err
		}
		if err = netlink.LinkSetAlias(link, overlayAlias); err != nil {
			return err
		}
	}
	if err = netlink.LinkSetUp(link); err != nil {
		return err
	}
	gateway, _ := netlink.ParseAddr("fe80::1/64")
	gateway.Flags = unix.IFA_F_NODAD
	if err = netlink.AddrReplace(link, gateway); err != nil {
		return err
	}
	return inNamespace(ns, func() error {
		l, err := netlink.LinkByName("flov0")
		if err != nil {
			return err
		}
		if l.Type() != "veth" || l.Attrs().ParentIndex != link.Attrs().Index {
			return errors.New("unexpected private network peer")
		}
		if err = os.WriteFile("/proc/sys/net/ipv6/conf/flov0/disable_ipv6", []byte("0"), 0600); err != nil {
			return err
		}
		if err = netlink.LinkSetUp(l); err != nil {
			return err
		}
		ll, _ := netlink.ParseAddr("fe80::2/64")
		ll.Flags = unix.IFA_F_NODAD
		if err = netlink.AddrReplace(l, ll); err != nil {
			return err
		}
		if addr.IsValid() {
			ip, _ := netlink.ParseAddr(addr.String() + "/128")
			ip.Flags = unix.IFA_F_NODAD
			if err = netlink.AddrReplace(l, ip); err != nil {
				return err
			}
		}
		dst, err := netlink.ParseIPNet(prefix.String())
		if err != nil {
			return err
		}
		r := netlink.Route{LinkIndex: l.Attrs().Index, Dst: dst, Gw: gateway.IP, Protocol: overlayProtocol}
		if addr.IsValid() {
			r.Src = addr.AsSlice()
		}
		return netlink.RouteReplace(&r)
	})
}

func (m *overlayManager) services(ctx context.Context, p overlay.Plan, links map[string]bool) error {
	if !m.serviceNS.IsOpen() {
		if err := inNamespace(netns.None(), func() error {
			ns, err := netns.New()
			if err != nil {
				return err
			}
			m.serviceNS = ns
			return nil
		}); err != nil {
			return err
		}
	}
	links[serviceLink] = true
	if err := attachLink(serviceLink, m.serviceNS, p.Prefix, netip.Addr{}); err != nil {
		return fmt.Errorf("private listener link: %w", err)
	}
	return inNamespace(m.serviceNS, func() error {
		lo, err := netlink.LinkByName("lo")
		if err != nil {
			return err
		}
		if err = netlink.LinkSetUp(lo); err != nil {
			return err
		}
		wanted := map[string]bool{}
		for _, a := range p.Stacks {
			if a.Owner != p.Self.Node || !a.Ready {
				continue
			}
			wanted[a.Address().String()] = true
			addr, _ := netlink.ParseAddr(a.Address().String() + "/128")
			addr.Flags = unix.IFA_F_NODAD
			if err = netlink.AddrReplace(lo, addr); err != nil {
				return err
			}
		}
		old, err := netlink.AddrList(lo, netlink.FAMILY_V6)
		if err != nil {
			return err
		}
		for _, a := range old {
			if !a.IP.IsLoopback() && !wanted[a.IP.String()] {
				if err = netlink.AddrDel(lo, &a); err != nil {
					return err
				}
			}
		}
		return ctx.Err()
	})
}

func (m *overlayManager) attach(ctx context.Context, p overlay.Plan, a overlay.Stack, containers []docker.OverlayContainer, clients map[string]netip.Addr, links, routes map[string]bool) error {
	host, err := netns.Get()
	if err != nil {
		return err
	}
	defer host.Close()
	seen := map[netip.Addr]bool{}
	for i, c := range containers {
		addr := a.Container(c.Service, c.Replica)
		if seen[addr] {
			return errors.New("duplicate container address")
		}
		seen[addr] = true
		ns, err := netns.GetFromPath(c.Sandbox)
		if err != nil {
			return err
		}
		if ns.Equal(host) {
			ns.Close()
			return errors.New("refusing host network namespace")
		}
		containers[i].Namespace = ns.UniqueId()
		hash := sha256.Sum256([]byte(c.ID + ns.UniqueId()))
		name := fmt.Sprintf("flovc%x", hash[:5])
		err = attachLink(name, ns, p.Prefix, addr)
		ns.Close()
		if err != nil {
			return fmt.Errorf("private link for %s: %w", c.Service, err)
		}
		clients[name], links[name] = addr, true
		if !c.Backend.IsValid() {
			containers[i].Backend = addr
		}
		dst := addr.String() + "/128"
		if err = route(ctx, routes, dst, dst, "via", "fe80::2", "dev", name, "src", m.status.Address.String()); err != nil {
			return err
		}
	}
	dst := a.Address().String() + "/128"
	return route(ctx, routes, dst, dst, "via", "fe80::2", "dev", serviceLink, "src", m.status.Address.String())
}
