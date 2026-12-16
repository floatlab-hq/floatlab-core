package integration_test

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
)

// Keep the first observation of each guest across joins, partitions, reboot
// and removal. Removed addresses stay in the map for route withdrawal checks.
type labMesh map[*labGuest]meshIdentity

type meshIdentity struct {
	id, prefix, address, publicKey string
}

func (node *labGuest) meshIdentity(t testT) meshIdentity {
	t.Helper()
	membership, err := node.membership()
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range membership.Members {
		if member.NodeID == membership.NodeID && member.Status == "active" {
			address, err := hostmesh.Address(member.MeshPrefix, member.NodeID)
			if err != nil || member.WireGuardPublicKey == "" || member.MeshAddress != address {
				t.Fatalf("%s missing mesh identity or invalid prefix: %v", node.name, err)
			}
			return meshIdentity{member.NodeID, member.MeshPrefix, address, member.WireGuardPublicKey}
		}
	}
	t.Fatalf("%s missing active local mesh member", node.name)
	return meshIdentity{}
}

func (mesh labMesh) check(t testT, active ...*labGuest) {
	t.Helper()
	for _, node := range active {
		local := node.meshIdentity(t)
		if old, ok := mesh[node]; ok && old != local {
			t.Fatalf("%s changed mesh identity", node.name)
		}
		for other, peer := range mesh {
			if other != node && (peer.prefix != local.prefix || peer.address == local.address || peer.publicKey == local.publicKey) {
				t.Fatalf("%s and %s need distinct identities on the same mesh prefix", node.name, other.name)
			}
		}
		mesh[node] = local
	}
	for _, node := range active {
		var script strings.Builder
		local := mesh[node]
		fmt.Fprintf(&script, "local_ip=%s\nlocal_key=%s\nexpected=%d\n", shellQuote(local.address), shellQuote(local.publicKey), len(active)-1)
		script.WriteString(meshProbe)
		for other, peer := range mesh {
			switch {
			case other == node:
				continue
			case slices.Contains(active, other):
				fmt.Fprintf(&script, "check_peer %s %s\n", shellQuote(peer.address), shellQuote(peer.publicKey))
			default:
				fmt.Fprintf(&script, "route=$(ip -6 route show exact %s/128)\ntest -z \"$route\"\n", shellQuote(peer.address))
			}
		}
		waitFor(t, 90*time.Second, func() error {
			if out, err := node.guest(script.String()); err != nil {
				return fmt.Errorf("%s mesh: %s %w", node.name, out, err)
			}
			return nil
		})
	}
}

// The excluded host may still hold the previous membership. Probe from
// that guest after reconnecting its NIC. A guest-agent error must fail the
// check rather than count as a blocked ping.
func (mesh labMesh) checkRemoved(t testT, removed *labGuest, survivors ...*labGuest) {
	t.Helper()
	for _, survivor := range survivors {
		probe := "command -v ping >/dev/null && ! ping -6 -n -I " + shellQuote(mesh[removed].address) +
			" -c 1 -W 3 " + shellQuote(mesh[survivor].address)
		if out, err := removed.guest(probe); err != nil {
			t.Fatalf("expected mesh access from %s to %s to be revoked: %s %v", removed.name, survivor.name, out, err)
		}
	}
}

// Query only public WireGuard fields. A dump would expose private keys.
const meshProbe = `
set -eux
ip -6 -o addr show dev flwg0 | grep -F "inet6 $local_ip/128 "
links=$(wg show interfaces)
set -- $links
test "$#" -eq "$expected"
ports=""
check_peer() {
    route=$(ip -6 route show exact "$1/128")
    link=$(echo "$route" | awk '$2 == "dev" {print $3}')
    case "$link" in flwg*) ;; *) exit 1 ;; esac
    test "$(wg show "$link" public-key)" = "$local_key"
    test "$(wg show "$link" peers)" = "$2"
    wg show "$link" allowed-ips | cut -f2 | tr ' ' '\n' | grep -Fx "$1/128"
    port=$(wg show "$link" listen-port)
    test "$port" -gt 0
    case " $ports " in *" $port "*) exit 1 ;; esac
    ports="$ports $port"
    ping -6 -n -I "$local_ip" -c 1 -W 3 "$1"
}
`
