// Package hostmesh builds the direct, host-only part of the lab overlay.
package hostmesh

import (
	"crypto/ecdh"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
)

const (
	FirstPort = 51820
	PortCount = 256
)

type Plan struct {
	Address string
	Links   []Link
	// StackRoutes is keyed by the authenticated peer management address.
	StackRoutes map[string][]string
}

type Link struct {
	Name, Address, PublicKey, Endpoint string
	ListenPort                         int
}

// Member is the public subset of an active membership record.
type Member struct {
	NodeID, PeerURL, PublicKey, Prefix string
}

func ValidatePublicKey(s string) error {
	raw, err := base64.StdEncoding.Strict().DecodeString(s)
	if err != nil || len(raw) != 32 || base64.StdEncoding.EncodeToString(raw) != s || raw[31]&128 != 0 {
		return errors.New("invalid WireGuard public key")
	}
	// Reject non-canonical field elements and low-order points, including
	// the all-zero key that would disable a WireGuard peer.
	if raw[31] == 127 && raw[0] >= 237 {
		overflow := true
		for _, b := range raw[1:31] {
			overflow = overflow && b == 255
		}
		if overflow {
			return errors.New("non-canonical WireGuard public key")
		}
	}
	curve := ecdh.X25519()
	public, err := curve.NewPublicKey(raw)
	if err != nil {
		return err
	}
	probe, err := curve.NewPrivateKey(make([]byte, 32))
	if err != nil {
		return err
	}
	if _, err := probe.ECDH(public); err != nil {
		return errors.New("invalid WireGuard public point")
	}
	return nil
}

func labPrefix(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil || p.Bits() != 56 || !p.Addr().Is6() || p.Addr().As16()[0] != 0xfd || p != p.Masked() || p.String() != s {
		return netip.Prefix{}, errors.New("expected a canonical fd00::/8 lab /56")
	}
	return p, nil
}

func Underlay(peerURL, prefix string) (netip.Addr, error) {
	p, err := labPrefix(prefix)
	if err != nil {
		return netip.Addr{}, err
	}
	u, err := url.Parse(peerURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return netip.Addr{}, errors.New("expected an HTTPS lab peer origin")
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil || addr.Zone() != "" || addr.Is4In6() || !addr.IsGlobalUnicast() || p.Contains(addr) {
		return netip.Addr{}, errors.New("lab peer endpoint must be a unicast IP outside the mesh")
	}
	return addr, nil
}

// Address keeps the host in the first /64 regardless of membership order,
// endpoint changes or certificate rotation. No address is a next-hop subnet.
func Address(prefix, nodeID string) (string, error) {
	p, err := labPrefix(prefix)
	if err != nil {
		return "", err
	}
	if nodeID == "" {
		return "", errors.New("empty mesh node ID")
	}
	b := p.Addr().As16()
	sum := sha256.Sum256([]byte(nodeID))
	copy(b[8:], sum[:8])
	if binary.BigEndian.Uint64(b[8:]) == 0 {
		return "", errors.New("reserved mesh address")
	}
	return netip.AddrFrom16(b).String(), nil
}

func LinkName(nodeID string) string {
	hash := sha256.Sum256([]byte(nodeID))
	return fmt.Sprintf("flwg%x", hash[:5])
}

// Build produces reciprocal link configurations from the same committed set
// on every node. A port identifies the remote member, even on the return path.
func Build(localID, publicKey string, members []Member) (Plan, error) {
	var plan Plan
	if len(members) == 0 || len(members) > PortCount {
		return plan, errors.New("invalid host mesh size")
	}
	ids := make([]string, 0, len(members))
	keys := make(map[string]bool)
	names := make(map[string]bool)
	ips := make(map[netip.Addr]bool)
	links := make(map[string]Link)
	for _, m := range members {
		if m.Prefix != members[0].Prefix || keys[m.PublicKey] {
			return Plan{}, errors.New("conflicting mesh allocation or key")
		}
		if err := ValidatePublicKey(m.PublicKey); err != nil {
			return Plan{}, err
		}
		addr, err := Address(m.Prefix, m.NodeID)
		if err != nil {
			return Plan{}, err
		}
		ip, err := Underlay(m.PeerURL, m.Prefix)
		if err != nil {
			return Plan{}, err
		}
		name := LinkName(m.NodeID)
		if names[name] || ips[ip] {
			return Plan{}, errors.New("duplicate mesh link identity or endpoint")
		}
		names[name], ips[ip], keys[m.PublicKey] = true, true, true
		links[m.NodeID] = Link{Name: name, Address: addr, PublicKey: m.PublicKey, Endpoint: ip.String()}
		ids = append(ids, m.NodeID)
	}
	if local, ok := links[localID]; !ok || local.PublicKey != publicKey {
		return Plan{}, errors.New("local WireGuard identity differs from membership")
	}
	plan.Address = links[localID].Address
	sort.Strings(ids)
	localPort := strconv.Itoa(FirstPort + sort.SearchStrings(ids, localID))
	for i, id := range ids {
		if id == localID {
			continue
		}
		link := links[id]
		link.ListenPort = FirstPort + i
		link.Endpoint = net.JoinHostPort(link.Endpoint, localPort)
		plan.Links = append(plan.Links, link)
	}
	return plan, nil
}
