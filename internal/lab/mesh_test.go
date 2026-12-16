package lab

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

func meshKey(t *testing.T) string {
	t.Helper()
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
}

func TestMeshEnrollmentPinsKeysAndPrefix(t *testing.T) {
	ctx := context.Background()
	s, _ := testLabWithKey(t, meshKey(t))
	owner := s.Snapshot().Members[0]
	p, err := netip.ParsePrefix(owner.MeshPrefix)
	if err != nil || p.Bits() != 56 || p.Addr().As16()[0] != 0xfd || p != p.Masked() {
		t.Fatal("invalid lab prefix", owner.MeshPrefix)
	}
	expected, err := hostmesh.Address(owner.MeshPrefix, owner.NodeID)
	if err != nil || owner.MeshAddress != expected || s.snapshot().Members[0].MeshAddress != "" {
		t.Fatal("mesh address should only be derived in the public snapshot")
	}
	inv, err := s.CreateInvitation(ctx)
	if err != nil {
		t.Fatal(err)
	}
	key, csr, err := keyAndCSR("second")
	if err != nil {
		t.Fatal(err)
	}
	req := enrollmentRequest{Token: inv.Token, NodeID: "second", CSR: string(csr), PeerURL: "https://192.0.2.2:9443", RaftAddress: "192.0.2.2:4002", RQLiteAddress: "192.0.2.2:4001"}
	sign := func(public string) {
		t.Helper()
		req.WireGuardPublicKey = public
		if err := signEnrollmentRetry(&req, key, time.Now().Unix()); err != nil {
			t.Fatal(err)
		}
	}
	reject := func() {
		t.Helper()
		if _, err := s.enroll(ctx, req); err == nil {
			t.Fatal("accepted invalid enrollment")
		}
	}
	for _, bad := range []string{"", "malformed", owner.WireGuardPublicKey} {
		sign(bad)
		reject()
	}
	peerKey := meshKey(t)
	sign(peerKey)
	req.WireGuardPublicKey = meshKey(t)
	reject()
	sign(peerKey)
	for range 2 {
		if _, err := s.enroll(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	sign(meshKey(t))
	reject()
	if s.Snapshot().Members[1].WireGuardPublicKey != peerKey {
		t.Fatal("replay replaced enrolled key")
	}
	cfg := s.cfg
	for _, wrong := range []string{"", meshKey(t)} {
		cfg.WireGuardPublicKey = wrong
		if _, err := Open(ctx, cfg); err == nil {
			t.Fatal("reopened with a different WireGuard identity")
		}
	}
	s.cfg.Rotate = func(context.Context, JoinBundle) error { return nil }
	if _, err = s.RotateIdentity(ctx, RotationRequest{OperationID: "rotate"}); err != nil {
		t.Fatal(err)
	}
	rotated := s.Snapshot().Members[0]
	if rotated.MeshPrefix != owner.MeshPrefix || rotated.WireGuardPublicKey != owner.WireGuardPublicKey || rotated.CertificateFingerprint == owner.CertificateFingerprint {
		t.Fatal("rotation lost mesh identity")
	}
	s.cfg.ApplyTrust = func(context.Context, []Member) error { t.Fatal("applied invalid mesh"); return nil }
	peer := s.Snapshot().Members[1]
	for _, change := range []func(*Member){
		func(m *Member) { m.WireGuardPublicKey = meshKey(t) },
		func(m *Member) { m.MeshPrefix = newMeshPrefix() },
		func(m *Member) { m.MeshPrefix = ""; m.WireGuardPublicKey = "" },
	} {
		bad := peer
		change(&bad)
		if err := s.putMember(ctx, bad); err != nil {
			t.Fatal(err)
		}
		if err := s.RefreshTrust(ctx); err == nil {
			t.Fatal("accepted conflicting mesh membership")
		}
	}
}

func TestLegacyLabKeepsEmptyMesh(t *testing.T) {
	s, _ := testLab(t)
	cfg := s.cfg
	cfg.WireGuardPublicKey = meshKey(t)
	reopened, err := Open(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if m := reopened.Snapshot().Members[0]; m.MeshPrefix != "" || m.WireGuardPublicKey != "" {
		t.Fatal("legacy lab was renumbered")
	}
}

func TestMeshRecoveryRetainsAllocationAndQuarantinesPeer(t *testing.T) {
	s, _, cfg, req := recoveryFixtureWithKey(t, meshKey(t))
	before := s.Snapshot().Members
	ctx := context.Background()
	if _, err := RecoverLab(ctx, cfg, req); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	after := reopened.Snapshot().Members
	if len(after) != 2 || after[1].Status != "removed" {
		t.Fatal("lost peer tombstone")
	}
	for i, m := range before {
		if after[i].WireGuardPublicKey != m.WireGuardPublicKey || after[i].MeshAddress != m.MeshAddress || after[i].MeshPrefix != m.MeshPrefix {
			t.Fatal("recovery changed mesh allocation")
		}
	}
	replacement := after[1]
	replacement.NodeID = "third"
	replacement.Status = "active"
	if err := reopened.writeMember(ctx, replacement, true); err == nil {
		t.Fatal("reassigned a revoked key")
	}
}

func TestFirstMeshPreservesStandalonePrefix(t *testing.T) {
	dir := t.TempDir()
	db, err := rqlite.OpenLocal(filepath.Join(dir, "lab.sqlite"), "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	prefix := "fd12:3456:789a:7c00::/56"
	s, err := Open(t.Context(), Config{NodeID: "owner", WireGuardPublicKey: meshKey(t), InitialMeshPrefix: prefix, PeerURL: "https://192.0.2.1:9443", RaftAddress: "192.0.2.1:4002", RQLiteAddress: "192.0.2.1:4001", DataDir: filepath.Join(dir, "identity"), DB: db})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot().Members[0].MeshPrefix; got != prefix {
		t.Fatalf("standalone lab renumbered to %s", got)
	}
}
