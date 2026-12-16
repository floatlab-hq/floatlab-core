// Package overlay defines the desired state at the control/hostd boundary.
package overlay

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/netip"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/google/uuid"
)

type Host struct {
	Node string `json:"node"`
}
type Stack struct {
	ID         string                `json:"id"`
	Prefix     netip.Prefix          `json:"prefix"`
	Owner      string                `json:"owner"`
	Generation int64                 `json:"generation"`
	Ready      bool                  `json:"ready"`
	Ports      []compose.PrivatePort `json:"ports,omitempty"`
	AllowFrom  []string              `json:"allow_from,omitempty"`
}
type Plan struct {
	LocalOnly bool         `json:"local_only,omitempty"`
	Prefix    netip.Prefix `json:"prefix"`
	Self      Host         `json:"self"`
	Peers     []Host       `json:"peers"`
	Stacks    []Stack      `json:"stacks"`
	Revision  int64        `json:"revision"`
}
type PeerStatus struct {
	Node          string     `json:"node"`
	Address       netip.Addr `json:"address"`
	LastHandshake int64      `json:"last_handshake"`
	Connected     bool       `json:"connected"`
}
type StackStatus struct {
	Address netip.Addr            `json:"private_ipv6"`
	Prefix  netip.Prefix          `json:"private_prefix"`
	Ports   []compose.PrivatePort `json:"private_ports"`
	State   string                `json:"private_network_status"`
	Error   string                `json:"private_network_error,omitempty"`
}
type Status struct {
	Address netip.Addr             `json:"address"`
	Prefix  netip.Prefix           `json:"prefix"`
	Peers   []PeerStatus           `json:"peers"`
	Stacks  map[string]StackStatus `json:"stacks"`
	Error   string                 `json:"error,omitempty"`
}

func NewLab() netip.Prefix {
	var a [16]byte
	a[0] = 0xfd
	rand.Read(a[1:7])
	return netip.PrefixFrom(netip.AddrFrom16(a), 56)
}
func newStack(lab netip.Prefix) netip.Prefix {
	a := lab.Addr().As16()
	for a[7] < 2 {
		rand.Read(a[7:10])
	}
	return netip.PrefixFrom(netip.AddrFrom16(a), 80)
}
func (h Host) Address(lab netip.Prefix) netip.Addr {
	address, _ := hostmesh.Address(lab.String(), h.Node)
	addr, _ := netip.ParseAddr(address)
	return addr
}
func (s Stack) Address() netip.Addr { return s.Prefix.Addr().Next() }
func (s Stack) Container(service, replica string) netip.Addr {
	sum := sha256.Sum256([]byte(service + "\x00" + replica))
	a := s.Prefix.Addr().As16()
	copy(a[10:], sum[:6])
	a[10] |= 0x80
	return netip.AddrFrom16(a)
}
func ValidLab(p netip.Prefix) bool {
	return p.Bits() == 56 && p == p.Masked() && p.Addr().Is6() && p.Addr().As16()[0] == 0xfd
}
func (p Plan) Validate() error {
	if !ValidLab(p.Prefix) || p.Revision <= 0 || (p.LocalOnly && len(p.Peers) > 0) {
		return fmt.Errorf("invalid overlay lab or revision")
	}
	nodes := map[string]bool{}
	for _, h := range append([]Host{p.Self}, p.Peers...) {
		if nodes[h.Node] || !h.Address(p.Prefix).IsValid() {
			return fmt.Errorf("invalid or duplicate overlay host")
		}
		nodes[h.Node] = true
	}
	ids, prefixes := map[string]bool{}, map[netip.Prefix]bool{}
	for _, s := range p.Stacks {
		a := s.Prefix.Addr()
		if uuid.Validate(s.ID) != nil || ids[s.ID] || prefixes[s.Prefix] || !nodes[s.Owner] || s.Generation < 0 || s.Prefix.Bits() != 80 || s.Prefix != s.Prefix.Masked() || !p.Prefix.Contains(a) || a.As16()[7] < 2 {
			return fmt.Errorf("invalid overlay stack %q", s.ID)
		}
		ids[s.ID], prefixes[s.Prefix] = true, true
		for _, port := range s.Ports {
			if port.Target == 0 || port.Service == "" || (port.Protocol != "tcp" && port.Protocol != "udp" && port.Protocol != "sctp") {
				return fmt.Errorf("invalid overlay port")
			}
		}
	}
	return nil
}
