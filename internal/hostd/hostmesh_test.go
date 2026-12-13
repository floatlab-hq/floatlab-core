package hostd

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
	"github.com/floatlab/floatlab-core/internal/lab"
)

func TestMeshKeyIsStableAndNeverReplacesDamagedIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "wireguard.key")
	if _, err := meshPublicKey(path, false); !os.IsNotExist(err) {
		t.Fatal("reconciliation must not generate a replacement")
	}
	key, err := meshPublicKey(path, true)
	if err != nil || hostmesh.ValidatePublicKey(key) != nil {
		t.Fatalf("create identity: %v", err)
	}
	again, err := meshPublicKey(path, true)
	if err != nil || again != key {
		t.Fatal("identity changed on restart")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := meshPublicKey(path, true); err == nil {
		t.Fatal("accepted world-readable identity")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(make([]byte, 32))+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := meshPublicKey(path, true); err == nil {
		t.Fatal("regenerated or accepted corrupt key")
	}
}

func meshFixture(t *testing.T) ([]lab.Member, []string) {
	t.Helper()
	var members []lab.Member
	var paths []string
	for i, id := range []string{"node-b", "node-a", "node-c"} {
		path := filepath.Join(t.TempDir(), "key")
		pub, err := meshPublicKey(path, true)
		if err != nil {
			t.Fatal(err)
		}
		members = append(members, lab.Member{NodeID: id, WireGuardPublicKey: pub, MeshPrefix: "fd12:3456:789a:7c00::/56", PeerURL: "https://192.0.2." + string('1'+rune(i)) + ":9443", Status: "active"})
		paths = append(paths, path)
	}
	return members, paths
}

func TestMeshTrustWithdrawsInactivePeers(t *testing.T) {
	ms, _ := meshFixture(t)
	local := ms[0]
	for _, state := range []string{"enrolling", "removing", "removed"} {
		ms[2].Status = state
		plan, err := meshPlan(local.NodeID, local.WireGuardPublicKey, ms)
		if err != nil || len(plan.Links) != 1 || plan.Links[0].PublicKey != ms[1].WireGuardPublicKey {
			t.Fatalf("unexpected %s plan: %+v %v", state, plan, err)
		}
		rules := meshRules(plan)
		if strings.Contains(rules, "192.0.2.3") || !strings.Contains(rules, "ip saddr 192.0.2.2 udp dport 51820") || !strings.Contains(rules, "ip6 saddr "+plan.Links[0].Address+" ip6 daddr "+plan.Address+" accept") {
			t.Fatalf("unexpected firewall: %s", rules)
		}
		empty, err := meshPlan(ms[2].NodeID, ms[2].WireGuardPublicKey, ms)
		if err != nil || empty.Address != "" || len(empty.Links) != 0 {
			t.Fatalf("inactive node retained access: %+v %v", empty, err)
		}
	}
	if _, err := meshPlan(local.NodeID, ms[1].WireGuardPublicKey, ms); err == nil {
		t.Fatal("accepted different key")
	}
	ms = []lab.Member{{NodeID: "legacy", Status: "active"}}
	if plan, err := meshPlan("legacy", "", ms); err != nil || plan.Address != "" {
		t.Fatal("legacy node gained a new identity")
	}
}
