package hostd

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
	"github.com/floatlab/floatlab-core/internal/lab"
	"github.com/floatlab/floatlab-core/internal/update"
	"github.com/vishvananda/netlink"
)

const meshKeyPath = "/floatlab/system/etc/hostmesh/wireguard.key"

var meshMu sync.Mutex

// The most recently applied trust snapshot. Only lab enrollment creates
// interfaces and chooses WireGuard peers. Stack updates may narrow or extend
// their AllowedIPs within the same lab under meshMu.
var activeMesh hostmesh.Plan

// Keep the key outside the lab enrollment bundle, the rqlite bind mount
// and the management rollback tree. Only the public half crosses IPC.
func meshPublicKey(path string, create bool) (string, error) {
	info, err := os.Lstat(path)
	var raw []byte
	switch {
	case errors.Is(err, os.ErrNotExist) && create:
		raw = make([]byte, 32)
		rand.Read(raw)
		raw[0] &= 248
		raw[31] = raw[31]&127 | 64
		encoded := base64.StdEncoding.EncodeToString(raw) + "\n"
		if err := update.WriteFile(path, []byte(encoded), 0600); err != nil {
			return "", err
		}
	case err != nil:
		return "", err
	case !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 45:
		return "", errors.New("invalid WireGuard identity file or permissions")
	default:
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		raw, err = base64.StdEncoding.Strict().DecodeString(strings.TrimSuffix(string(data), "\n"))
		if err != nil || len(raw) != 32 || raw[0]&7 != 0 || raw[31]&192 != 64 {
			return "", errors.New("invalid WireGuard identity")
		}
	}
	key, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

func (d *Dispatcher) registerHostMesh() {
	// A management restart during activation needs to read its existing
	// identity. Only creating a new key requires a mutation permit.
	initialize := d.fencedMutation(func(context.Context, json.RawMessage) (any, error) {
		key, err := meshPublicKey(meshKeyPath, true)
		return map[string]string{"public_key": key}, err
	})
	d.srv.Handle("lab.mesh.public-key", func(ctx context.Context, raw json.RawMessage) (any, error) {
		meshMu.Lock()
		defer meshMu.Unlock()
		key, err := meshPublicKey(meshKeyPath, false)
		if errors.Is(err, os.ErrNotExist) {
			return initialize(ctx, raw)
		}
		return map[string]string{"public_key": key}, err
	})
	d.handle("lab.mesh.configure", func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			NodeID  string       `json:"node_id"`
			Members []lab.Member `json:"members"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return map[string]string{"status": "applied"}, configureHostMesh(ctx, req.NodeID, req.Members)
	})
}

func meshPlan(nodeID, publicKey string, members []lab.Member) (hostmesh.Plan, error) {
	var local *lab.Member
	var active []hostmesh.Member
	for i, m := range members {
		if m.NodeID == nodeID {
			if local != nil || nodeID == "" {
				return hostmesh.Plan{}, errors.New("ambiguous local mesh identity")
			}
			local = &members[i]
		}
		if m.Status == "active" {
			active = append(active, hostmesh.Member{NodeID: m.NodeID, PeerURL: m.PeerURL, Prefix: m.MeshPrefix, PublicKey: m.WireGuardPublicKey})
		}
	}
	if local == nil {
		return hostmesh.Plan{}, errors.New("local mesh identity missing")
	}
	if local.MeshPrefix == "" || local.Status != "active" {
		// Legacy membership or an inactive local node must have no links,
		// including an old singleton address left behind during enrollment.
		return hostmesh.Plan{}, nil
	}
	return hostmesh.Build(nodeID, publicKey, active)
}

func configureHostMesh(ctx context.Context, nodeID string, members []lab.Member) error {
	meshMu.Lock()
	defer meshMu.Unlock()
	// The root lost-quorum recovery command runs outside the hostd process.
	unlock, err := update.Acquire(filepath.Dir(meshKeyPath))
	if err != nil {
		return err
	}
	defer unlock()
	key, err := meshPublicKey(meshKeyPath, false)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	plan, err := meshPlan(nodeID, key, members)
	if err != nil {
		return err
	}
	if plan.Address != "" && activeMesh.Address == "" {
		// Move the standalone source address from loopback onto flwg0.
		loop, err := netlink.LinkByName("lo")
		if err != nil {
			return err
		}
		if err = installHostAddress(loop, netip.Addr{}); err != nil {
			return err
		}
	}
	return applyHostMesh(ctx, plan, meshKeyPath)
}

func applyHostMesh(ctx context.Context, plan hostmesh.Plan, keyPath string) error {
	if plan.Address == activeMesh.Address {
		plan.StackRoutes = make(map[string][]string)
		for _, l := range plan.Links {
			plan.StackRoutes[l.Address] = activeMesh.StackRoutes[l.Address]
		}
	}
	activeMesh = hostmesh.Plan{}
	// Withdraw access for retired peers before touching any links. The
	// entire ruleset is submitted as one atomic nft transaction.
	cmd := exec.CommandContext(ctx, "nft", "-f", "-")
	cmd.Stdin = strings.NewReader(meshRules(plan))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("host mesh firewall: %w: %s", err, out)
	}
	if err := hostmesh.Reconcile(ctx, plan, keyPath); err != nil {
		return err
	}
	activeMesh = plan
	return nil
}

func meshRules(plan hostmesh.Plan) string {
	var rules strings.Builder
	rules.WriteString(`add table inet floatlab_hostmesh
delete table inet floatlab_hostmesh
table inet floatlab_hostmesh {
 chain input { type filter hook input priority -25; policy accept;
`)
	for _, l := range plan.Links {
		addr := netip.MustParseAddrPort(l.Endpoint).Addr()
		family := "ip"
		if addr.Is6() {
			family = "ip6"
		}
		fmt.Fprintf(&rules, "  %s saddr %s udp dport %d meta mark set 0x464c5747\n", family, addr, l.ListenPort)
	}
	rules.WriteString(` }
 chain ingress { type filter hook prerouting priority -115; policy accept;
`)
	// Host traffic keeps its original permission. Only the workload
	// firewall can mark traffic for forwarding to or from a stack.
	for _, l := range plan.Links {
		fmt.Fprintf(&rules, "  iifname %q ip6 saddr %s ip6 daddr %s accept\n", l.Name, l.Address, plan.Address)
		fmt.Fprintf(&rules, "  iifname %q meta mark 0x464c accept\n", l.Name)
	}
	rules.WriteString("  iifname \"flwg*\" drop\n")
	if plan.Address != "" {
		rules.WriteString("  iifname \"flovsvc\" meta mark 0x464c accept\n")
		prefix := netip.PrefixFrom(netip.MustParseAddr(plan.Address), 64).Masked()
		fmt.Fprintf(&rules, "  iifname != \"lo\" ip6 saddr %s drop\n  iifname != \"lo\" ip6 daddr %s drop\n", prefix, prefix)
	}
	rules.WriteString(` }
 chain forward { type filter hook forward priority -25; policy accept;
  meta mark 0x464c accept
  iifname "flwg*" drop
  oifname "flwg*" drop
 }
}
`)
	return rules.String()
}
