package overlay

import (
	"net/netip"
	"path/filepath"
	"sync"
	"testing"

	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/google/uuid"
)

func database(t *testing.T, node string) *rqlite.Client {
	t.Helper()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "local.sqlite"), node)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = rqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err = db.Execute(t.Context(), []rqlite.Statement{{SQL: "CREATE TABLE workload_move_owners(stack_id TEXT PRIMARY KEY,node_id TEXT,generation INTEGER)"}}); err != nil {
		t.Fatal(err)
	}
	return db
}
func TestReservationsAndHandoff(t *testing.T) {
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	lab, local := database(t, "lab"), database(t, "a")
	check(Initialize(ctx, lab, NewLab()))
	read := func() Registry { r, err := Read(ctx, lab); check(err); return r }
	initial := read()
	check(Initialize(ctx, lab, NewLab()))
	r := read()
	if !ValidLab(r.Prefix) || r.Prefix != initial.Prefix || (Host{Node: "a"}).Address(r.Prefix) == (Host{Node: "b"}).Address(r.Prefix) {
		t.Fatal(r)
	}
	check(r.Cache(ctx, local))
	check(Refill(ctx, lab, local, r.Prefix, "a"))
	id := uuid.NewString()
	var wg sync.WaitGroup
	results := make(chan netip.Prefix, 12)
	for range 12 {
		wg.Go(func() {
			p, e := Allocate(ctx, local, "a", id)
			if e != nil {
				t.Error(e)
			}
			results <- p
		})
	}
	wg.Wait()
	close(results)
	p, err := Lookup(ctx, local, id)
	check(err)
	for got := range results {
		if got != p {
			t.Fatal("allocation was not idempotent")
		}
	}
	seen := map[netip.Prefix]bool{p: true}
	for range 31 {
		got, e := Allocate(ctx, local, "a", uuid.NewString())
		check(e)
		if seen[got] || got.Bits() != 80 || got.Addr().As16()[7] < 2 || !r.Prefix.Contains(got.Addr()) {
			t.Fatal(got)
		}
		seen[got] = true
	}
	if _, err := Allocate(ctx, local, "a", uuid.NewString()); err == nil {
		t.Fatal("exhausted reservations reused")
	}
	check(Refill(ctx, lab, local, r.Prefix, "a"))
	check(Bind(ctx, lab, "a", id, p))
	check(Bind(ctx, lab, "a", id, p))
	before := read().Stacks[0]
	publish := func(s Stack) { check(lab.Execute(ctx, []rqlite.Statement{Publication(s, true)})) }
	publish(before)
	if !read().Stacks[0].Ready {
		t.Fatal("missing ready route")
	}
	check(lab.Execute(ctx, []rqlite.Statement{{SQL: "INSERT INTO workload_move_owners VALUES(?,?,1)", Params: []any{id, "b"}}}))
	publish(before)
	moved := read().Stacks[0]
	if moved.Owner != "b" || moved.Ready || moved.Generation != 1 || moved.Prefix != p || moved.Container("web", "1") != before.Container("web", "1") {
		t.Fatal(moved)
	}
	publish(moved)
	check(lab.Execute(ctx, []rqlite.Statement{Publication(before, false)}))
	if !read().Stacks[0].Ready {
		t.Fatal("old owner withdrew an active route")
	}
	check(read().Cache(ctx, local))
	cached, err := Cached(ctx, local)
	check(err)
	if cached.Stacks[0].Prefix != p || cached.Stacks[0].Owner != "b" {
		t.Fatal(cached)
	}
}
