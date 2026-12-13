package lab

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"

	"github.com/floatlab/floatlab-core/internal/hostmesh"
)

func newMeshPrefix() string {
	addr := [16]byte{0xfd}
	rand.Read(addr[1:7]) // RFC 4193 Global ID plus an independent lab byte.
	return netip.PrefixFrom(netip.AddrFrom16(addr), 56).String()
}

// Legacy labs keep all mesh fields empty. A configured key alone must never
// silently renumber an existing lab or replace a previously enrolled identity.
func validateMesh(members, previous []Member, localID, localKey string) error {
	if len(members) == 0 {
		return errors.New("lab membership is empty")
	}
	prefix := members[0].MeshPrefix
	if len(previous) > 0 && previous[0].MeshPrefix != prefix {
		return errors.New("lab mesh prefix changed")
	}
	if prefix == "" {
		for _, m := range members {
			if m.MeshPrefix != "" || m.WireGuardPublicKey != "" {
				return errors.New("incomplete lab mesh membership")
			}
		}
		return nil
	}
	var live []hostmesh.Member
	keys := make(map[string]string, len(members))
	used := make(map[string]bool, len(members))
	for _, m := range members {
		if m.MeshPrefix != prefix || !validID.MatchString(m.NodeID) || keys[m.NodeID] != "" || used[m.WireGuardPublicKey] {
			return errors.New("inconsistent lab mesh prefix or duplicate WireGuard identity")
		}
		switch m.Status {
		case "active", "enrolling":
			live = append(live, hostmesh.Member{NodeID: m.NodeID, PeerURL: m.PeerURL, PublicKey: m.WireGuardPublicKey, Prefix: prefix})
		case "removed", "removing":
			if err := hostmesh.ValidatePublicKey(m.WireGuardPublicKey); err != nil {
				return fmt.Errorf("member %s: %w", m.NodeID, err)
			}
		default:
			return errors.New("invalid mesh member status")
		}
		keys[m.NodeID] = m.WireGuardPublicKey
		used[m.WireGuardPublicKey] = true
	}
	// Check link and port allocation before accepting an invitation, even
	// when the local node itself is being removed.
	if len(live) == 0 {
		return errors.New("no remaining mesh members")
	}
	if _, err := hostmesh.Build(live[0].NodeID, live[0].PublicKey, live); err != nil {
		return err
	}
	if localKey == "" || keys[localID] != localKey {
		return errors.New("local WireGuard key does not match enrollment")
	}
	for _, m := range previous {
		if keys[m.NodeID] != m.WireGuardPublicKey {
			return fmt.Errorf("WireGuard identity changed for %s", m.NodeID)
		}
	}
	return nil
}
