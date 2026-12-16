package hostd

import (
	"context"
	"fmt"
	"maps"
	"net/netip"
	"os/exec"
	"slices"
	"strings"

	"github.com/floatlab/floatlab-core/internal/overlay"
)

// The appliance firewall accepts our mark only after these checks. WireGuard
// AllowedIPs also limits each peer to its current host and workload sources.
func overlayRules(p overlay.Plan, clients map[string]netip.Addr, bindings map[listenerKey]binding) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("add table inet floatlab_overlay")
	line("flush table inet floatlab_overlay")
	line("table inet floatlab_overlay {")
	line(" chain ingress { type filter hook prerouting priority -190; policy accept;")
	line("  iifname \"flov*\" meta nfproto ipv4 drop")
	line("  iifname \"flov*\" meta l4proto ipv6-icmp icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert } ip6 hoplimit 255 accept")
	for _, name := range slices.Sorted(maps.Keys(clients)) {
		line("  iifname %q ip6 saddr %s ip6 daddr %s accept", name, clients[name], p.Prefix)
	}
	line("  iifname \"flovc*\" drop")
	line("  iifname %q ip6 saddr %s ip6 daddr %s meta mark set 0x464c accept", serviceLink, p.Prefix, p.Prefix)
	line("  iifname %q drop", serviceLink)
	// Leave management traffic to the host mesh, including while the
	// workload plan is unavailable. A stack may only reply to a host.
	for _, h := range p.Peers {
		line("  iifname %q ip6 saddr %s ip6 daddr %s ct direction reply ct state established,related meta mark set 0x464c accept", peerLink(h), p.Prefix, p.Self.Address(p.Prefix))
		line("  iifname %q ip6 saddr %s ip6 daddr %s ip6 daddr != %s meta mark set 0x464c accept", peerLink(h), p.Prefix, p.Prefix, p.Self.Address(p.Prefix))
	}
	line("  iifname \"flwg*\" accept")
	line("  iifname != \"lo\" ip6 saddr %s drop", p.Prefix)
	line("  iifname != \"lo\" ip6 daddr %s drop", p.Prefix)
	line(" }")
	line(" chain input { type filter hook input priority -10; policy accept;")
	line("  iifname \"flov*\" meta l4proto ipv6-icmp icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, destination-unreachable, packet-too-big, time-exceeded, parameter-problem } accept")
	line("  iifname \"flov*\" ct state established,related accept")
	line("  iifname \"flov*\" drop")
	line(" }")
	line(" chain forward { type filter hook forward priority -30; policy accept;")
	// Replies can cross a local link or one enrolled WireGuard link.
	// Never forward between two remote hosts.
	for _, pair := range [][2]string{{"flov*", "flov*"}, {"flov*", "flwg*"}, {"flwg*", "flov*"}} {
		line("  iifname %q oifname %q meta l4proto ipv6-icmp icmpv6 type { destination-unreachable, packet-too-big, time-exceeded, parameter-problem } meta mark set 0x464c accept", pair[0], pair[1])
		line("  iifname %q oifname %q ct direction reply ct state established,related meta mark set 0x464c accept", pair[0], pair[1])
	}
	stacks := map[string]overlay.Stack{}
	for _, a := range p.Stacks {
		if !a.Ready {
			continue
		}
		stacks[a.ID] = a
		if a.Owner != p.Self.Node {
			line("  iifname \"flovc*\" oifname \"flwg*\" ip6 daddr %s meta l4proto { tcp, udp } meta mark set 0x464c accept", a.Address())
		}
	}
	var rules []string
	for k, v := range bindings {
		s := stacks[v.stack]
		sources := []string{}
		for _, peer := range p.Peers {
			sources = append(sources, peer.Address(p.Prefix).String())
		}
		for _, id := range s.AllowFrom {
			if src, ok := stacks[id]; ok {
				sources = append(sources, src.Prefix.String())
			}
		}
		if len(sources) > 0 {
			rules = append(rules, fmt.Sprintf("  oifname %q ip6 saddr { %s } ip6 daddr %s %s dport %d meta mark set 0x464c accept", serviceLink, strings.Join(sources, ", "), s.Address(), k.protocol, k.address.Port()))
		}
	}
	slices.Sort(rules)
	for _, rule := range rules {
		line("%s", rule)
	}
	line("  iifname \"flov*\" drop")
	line("  oifname \"flov*\" drop")
	line("  iifname \"flwg*\" drop")
	line("  oifname \"flwg*\" drop")
	line("  ip6 daddr %s drop", p.Prefix)
	line(" }")
	line("}")
	return b.String()
}
func (m *overlayManager) applyPolicy(ctx context.Context, p overlay.Plan, clients map[string]netip.Addr, bindings map[listenerKey]binding) error {
	cmd := exec.CommandContext(ctx, "nft", "-f", "-")
	cmd.Stdin = strings.NewReader(overlayRules(p, clients, bindings))
	if data, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("overlay firewall: %w: %s", err, data)
	}
	return nil
}
