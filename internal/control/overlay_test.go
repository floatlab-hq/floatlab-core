package control

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/internal/lab"
	"github.com/floatlab/floatlab-core/internal/overlay"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/google/uuid"
)

func TestOverlayControlLifecycle(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, shared := peerWorkloadServer(t, "lab")
	members := lab.State{Members: []lab.Member{{NodeID: "a", MeshPrefix: "fd12:3456:789a:7c00::/56", Status: "active"}, {NodeID: "b", MeshPrefix: "fd12:3456:789a:7c00::/56", Status: "active"}}}
	type node struct {
		*Server
		plans chan overlay.Plan
	}
	makeNode := func(id string) node {
		s, _ := peerWorkloadServer(t, id)
		s.cfg.LabDB = shared
		s.cfg.Overlay = true
		s.SetOverlayMembers(func() lab.State { return members })
		plans := make(chan overlay.Plan, 1)
		s.hosts = moveTestHosts(t, id, map[string]ipc.Handler{
			"net.overlay.sync": func(_ context.Context, raw json.RawMessage) (any, error) {
				var p overlay.Plan
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				result := overlay.Status{Stacks: map[string]overlay.StackStatus{}}
				for _, a := range p.Stacks {
					if a.Owner == id && a.Ready {
						result.Stacks[a.ID] = overlay.StackStatus{State: "ready"}
					}
				}
				plans <- p
				return result, p.Validate()
			},
		})
		check(s.PrepareOverlay(ctx))
		return node{s, plans}
	}
	a, b := makeNode("a"), makeNode("b")
	sync := func(n node) overlay.Plan {
		check(n.syncOverlay(ctx))
		return <-n.plans
	}
	legacy := uuid.NewString()
	check(a.store.CreateStack(ctx, &config.Stack{ID: legacy, Name: "legacy", PrimaryNodeID: "a", ComposeYAML: "services: {web: {image: nginx, expose: [80]}}"}))
	if len(sync(a).Stacks) != 0 {
		t.Fatal("upgrade enrolled an existing stack")
	}
	check(a.store.DeleteStack(ctx, legacy))
	id, caller := uuid.NewString(), uuid.NewString()
	check(a.reservePrivate(ctx, id))
	check(a.store.CreateStack(ctx, &config.Stack{ID: id, Name: "demo", PrimaryNodeID: "a", ComposeYAML: "x-fl-stack:\n  nodes: {a: {type: primary}}\n  network: {allow_from: [" + caller + "]}\nservices: {web: {image: nginx, expose: [80]}}\n"}))
	idle := sync(a)
	if idle.Prefix.String() != members.Members[0].MeshPrefix || len(idle.Stacks) != 1 || idle.Stacks[0].Ready || len(sync(b).Stacks) != 0 {
		t.Fatal("idle workload advertised")
	}
	check(a.raft.Apply(run.StackStateChanged{StackID: id, NodeID: "a", To: run.StateRunningPrimary, Timestamp: time.Now().UTC()}, time.Second))
	ready := sync(a)
	remote := sync(b)
	if len(remote.Stacks) != 1 || remote.Stacks[0].Prefix != idle.Stacks[0].Prefix || !remote.Stacks[0].Ready || len(ready.Stacks[0].Ports) != 1 || ready.Stacks[0].AllowFrom[0] != caller {
		t.Fatalf("local %+v remote %+v", ready, remote)
	}
	members.Members[0].Status = "removed"
	if p := sync(b); len(p.Peers) != 0 || len(p.Stacks) != 0 {
		t.Fatal("removed member still routed")
	}
	members.Members[0].Status = "active"
	check(a.store.DeleteStack(ctx, id))
	sync(a)
	if p := sync(b); len(p.Stacks) != 0 {
		t.Fatal("deleted stack still routed")
	}
}
