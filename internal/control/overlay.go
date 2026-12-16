package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/floatlab/floatlab-core/internal/lab"
	"github.com/floatlab/floatlab-core/internal/overlay"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

func (s *Server) SetOverlayMembers(snapshot func() lab.State) { s.overlayMembers = snapshot }

func (s *Server) reservePrivate(ctx context.Context, id string) error {
	if s.cfg == nil || !s.cfg.Overlay {
		return nil
	}
	_, err := overlay.Allocate(ctx, s.db, s.cfg.LocalNodeID, id)
	return err
}

// RunOverlay is run inside the activation fence, never during preflight.
func (s *Server) RunOverlay(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		timeout, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := s.syncOverlay(timeout)
		cancel()
		if err != nil && ctx.Err() == nil {
			s.log.Warn("private network reconciliation deferred", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// A lab with enrolled WireGuard identities already owns a /56. Standalone
// installations and legacy labs without mesh metadata support local access.
func (s *Server) registry(ctx context.Context, members []lab.Member) (overlay.Registry, bool, error) {
	db := s.cfg.LabDB
	var prefix netip.Prefix
	if len(members) > 0 && members[0].MeshPrefix != "" {
		var err error
		prefix, err = netip.ParsePrefix(members[0].MeshPrefix)
		if err != nil {
			return overlay.Registry{}, false, err
		}
	}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	r, err := overlay.Read(probe, db)
	if errors.Is(err, overlay.ErrUninitialized) {
		if err = overlay.Initialize(probe, db, prefix); err == nil {
			r, err = overlay.Read(probe, db)
		}
	}
	online := err == nil
	if !online {
		r, err = overlay.Cached(ctx, s.db)
	}
	if err != nil {
		return r, false, err
	}
	if prefix.IsValid() && prefix != r.Prefix {
		return r, false, errors.New("private network prefix differs from enrolled mesh")
	}
	if !online {
		return r, false, nil
	}
	if err = r.Cache(ctx, s.db); err != nil {
		return r, false, err
	}
	if err = overlay.Refill(probe, db, s.db, r.Prefix, s.cfg.LocalNodeID); err != nil {
		s.log.Warn("private IPv6 refill deferred", zap.Error(err))
	}
	return r, true, nil
}

func (s *Server) privateMembers() []lab.Member {
	if s.overlayMembers == nil {
		return nil
	}
	return s.overlayMembers().Members
}

// PrepareOverlay binds an empty joining node to its new lab before it accepts
// creates. Cached standalone reservations never cross the join boundary.
func (s *Server) PrepareOverlay(ctx context.Context) error {
	s.overlayMu.Lock()
	defer s.overlayMu.Unlock()
	_, online, err := s.registry(ctx, s.privateMembers())
	if err == nil && !online {
		err = errors.New("lab quorum required to initialize private networking")
	}
	return err
}
func (s *Server) syncOverlay(ctx context.Context) error {
	s.overlayMu.Lock()
	defer s.overlayMu.Unlock()
	if s.joinPending != nil && s.joinPending() {
		return nil
	}
	node := s.cfg.LocalNodeID
	snapshot := s.privateMembers()
	r, online, err := s.registry(ctx, snapshot)
	if err != nil {
		return err
	}
	p := overlay.Plan{Prefix: r.Prefix, Revision: time.Now().UnixMicro()}
	p.Self = overlay.Host{Node: node}
	p.LocalOnly = len(snapshot) == 0 || snapshot[0].MeshPrefix == ""
	members := map[string]bool{}
	for _, m := range snapshot {
		if m.Status != "active" {
			continue
		}
		if m.NodeID == node {
			members[node] = true
			continue
		}
		if m.MeshPrefix == r.Prefix.String() {
			members[m.NodeID] = true
			p.Peers = append(p.Peers, overlay.Host{Node: m.NodeID})
		}
	}
	if s.overlayMembers != nil && !members[node] {
		p.Peers = nil
		if _, err = s.hosts.Execute(ctx, node, "net.overlay.sync", p); err != nil {
			return err
		}
		return errors.New("local host is not an active member")
	}
	known := map[string]overlay.Stack{}
	for _, a := range r.Stacks {
		known[a.ID] = a
		if a.Owner != node && members[a.Owner] && a.Ready {
			p.Stacks = append(p.Stacks, a)
		}
	}
	catalog, err := s.store.ListStackCatalog(ctx)
	if err != nil {
		return err
	}
	local := map[string]bool{}
	for _, st := range catalog {
		if st.PrimaryNodeID != node {
			continue
		}
		a, exists := known[st.ID]
		if exists && a.Owner != node {
			continue
		}
		generation, owner, err := stackMoveOwner(ctx, s.db, st.ID)
		if err != nil {
			return err
		}
		if owner != "" && (owner != node || !exists || a.Generation != generation) {
			continue
		}
		if !exists {
			prefix, err := overlay.Lookup(ctx, s.db, st.ID)
			if err != nil {
				return err
			}
			// Only creation enrolls a stack. Never expose existing listeners on upgrade.
			if !prefix.IsValid() {
				continue
			}
			a = overlay.Stack{ID: st.ID, Owner: node, Prefix: prefix}
			if online {
				if err = overlay.Bind(ctx, s.cfg.LabDB, node, a.ID, a.Prefix); err != nil {
					return err
				}
				known[a.ID] = a
			}
		} else if old, err := overlay.Lookup(ctx, s.db, st.ID); err != nil {
			return err
		} else if !old.IsValid() {
			if err = s.db.Execute(ctx, []rqlite.Statement{{SQL: "INSERT INTO overlay_allocations(prefix,issued_to,stack_id) VALUES(?,?,?)", Params: []any{a.Prefix.String(), node, a.ID}}}); err != nil {
				return err
			}
		} else if old != a.Prefix {
			return fmt.Errorf("conflicting private prefix for %s", a.ID)
		}
		a.Ready = false
		state, ok := s.raft.FSM().State(a.ID)
		if ok && state.State == run.StateRunningPrimary && s.CheckWorkloadStart(ctx, a.ID) == nil {
			source, e := s.store.ReadStackCompose(ctx, a.ID)
			if e == nil {
				var spec *compose.LifecycleSpec
				spec, e = compose.ParseLifecycle(source, st.Name)
				if e == nil {
					a.Ports, e = spec.PrivatePorts()
					a.AllowFrom = spec.Extension.Network.AllowFrom
				}
			}
			if e != nil {
				s.log.Warn("private stack policy unavailable", zap.String("stack", a.ID), zap.Error(e))
			} else {
				a.Ready = true
			}
		}
		local[a.ID] = a.Ready
		p.Stacks = append(p.Stacks, a)
	}
	if err = p.Validate(); err != nil {
		return err
	}
	raw, err := s.hosts.Execute(ctx, node, "net.overlay.sync", p)
	if err != nil || !online {
		return err
	}
	var result overlay.Status
	if err = json.Unmarshal(raw, &result); err != nil {
		return err
	}
	var updates []rqlite.Statement
	for id, a := range known {
		if a.Owner != node {
			continue
		}
		ready := local[id] && result.Stacks[id].State == "ready"
		if ready != a.Ready {
			updates = append(updates, overlay.Publication(a, ready))
		}
	}
	return s.cfg.LabDB.Execute(ctx, updates)
}

func (s *Server) privateStatus(ctx context.Context, id string) overlay.StackStatus {
	out := overlay.StackStatus{State: "pending", Ports: []compose.PrivatePort{}}
	p, err := overlay.Lookup(ctx, s.db, id)
	if err != nil {
		out.State = "unavailable"
		out.Error = err.Error()
		return out
	}
	if !p.IsValid() {
		return overlay.StackStatus{}
	}
	out.Prefix = p
	out.Address = p.Addr().Next()
	data, err := s.hosts.Execute(ctx, s.cfg.LocalNodeID, "net.overlay.status", nil)
	var status overlay.Status
	if err != nil || json.Unmarshal(data, &status) != nil {
		out.State = "unavailable"
		return out
	}
	if item, ok := status.Stacks[id]; ok {
		out = item
	}
	if status.Error != "" {
		out.State = "unavailable"
		out.Error = status.Error
	}
	return out
}
