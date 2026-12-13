package hostmesh

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func fixtureMembers(t *testing.T) []Member {
	t.Helper()
	var members []Member
	for i, host := range []string{"10.1.0.1", "10.1.0.2", "[2001:db8::3]"} {
		private, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		members = append(members, Member{
			NodeID:  []string{"west", "south", "east"}[i],
			PeerURL: "https://" + host + ":9443", PublicKey: base64.StdEncoding.EncodeToString(private.PublicKey().Bytes()),
			Prefix: "fd12:3456:789a:7c00::/56",
		})
	}
	return members
}

func TestMeshPlansAreReciprocalAndIndependentOfOrder(t *testing.T) {
	members := fixtureMembers(t)
	plans := map[string]Plan{}
	for _, m := range members {
		plan, err := Build(m.NodeID, m.PublicKey, members)
		if err != nil || len(plan.Links) != 2 || !netip.MustParsePrefix("fd12:3456:789a:7c00::/64").Contains(netip.MustParseAddr(plan.Address)) {
			t.Fatalf("plan for %s: %+v %v", m.NodeID, plan, err)
		}
		plans[m.PublicKey] = plan
		single, err := Build(m.NodeID, m.PublicKey, []Member{m})
		if err != nil || single.Address != plan.Address || len(single.Links) != 0 {
			t.Fatalf("singleton identity: %+v %v", single, err)
		}
	}
	slices.Reverse(members)
	for _, m := range members {
		plan, err := Build(m.NodeID, m.PublicKey, members)
		if err != nil || !reflect.DeepEqual(plan, plans[m.PublicKey]) {
			t.Fatal("plan depends on member order")
		}
		ports := map[int]bool{}
		for _, link := range plan.Links {
			if ports[link.ListenPort] || link.ListenPort < FirstPort || link.ListenPort >= FirstPort+PortCount || len(link.Name) > 15 || !strings.HasPrefix(link.Name, "flwg") {
				t.Fatalf("invalid link %+v", link)
			}
			ports[link.ListenPort] = true
			peer := plans[link.PublicKey]
			if link.Address != peer.Address || !slices.ContainsFunc(peer.Links, func(back Link) bool {
				return back.Address == plan.Address && back.PublicKey == m.PublicKey &&
					back.ListenPort == int(netip.MustParseAddrPort(link.Endpoint).Port())
			}) {
				t.Fatalf("no reciprocal route for %s via %s", m.NodeID, link.Name)
			}
		}
	}
}

func TestRejectConflictingOrRecursiveMesh(t *testing.T) {
	members := fixtureMembers(t)
	for _, change := range []func(*Member){
		func(m *Member) { m.Prefix = "fdab::/56" },
		func(m *Member) { m.PublicKey = members[0].PublicKey },
		func(m *Member) { m.NodeID = members[0].NodeID },
		func(m *Member) { m.PeerURL = members[0].PeerURL },
		func(m *Member) { m.PeerURL = "https://[fd12:3456:789a:7c02::1]:9443" },
		func(m *Member) { m.PeerURL = "https://127.0.0.1" },
		func(m *Member) { m.PeerURL = "https://[fe80::1%25eth0]" },
		func(m *Member) { m.PeerURL = "https://host.example" },
		func(m *Member) { m.PeerURL = "http://192.0.2.1" },
	} {
		bad := slices.Clone(members)
		change(&bad[1])
		if _, err := Build(bad[0].NodeID, bad[0].PublicKey, bad); err == nil {
			t.Fatalf("accepted %+v", bad[1])
		}
	}
	for _, prefix := range []string{"fd00::/48", "fd00::1/56", "2001:db8::/56", "fc00::/56", "not-a-prefix"} {
		if _, err := Address(prefix, "a"); err == nil {
			t.Fatalf("accepted prefix %q", prefix)
		}
	}
}

func TestRejectInvalidMeshKeys(t *testing.T) {
	for _, key := range []string{"", "not-base64", base64.StdEncoding.EncodeToString(make([]byte, 32)),
		base64.StdEncoding.EncodeToString(append([]byte{1}, make([]byte, 31)...)), strings.Repeat("/", 42) + "8=", fixtureMembers(t)[0].PublicKey + "\n"} {
		if ValidatePublicKey(key) == nil {
			t.Fatal("accepted malformed WireGuard identity")
		}
	}
}
