package overlay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"

	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/google/uuid"
)

var ErrUninitialized = errors.New("overlay lab not initialized")

// Registry is a consensus snapshot. Leases on the local disk are never copied
// back from the lab: restoring a previously consumed lease would reuse a /80.
type Registry struct {
	Prefix netip.Prefix
	Stacks []Stack
}

func Initialize(ctx context.Context, db *rqlite.Client, prefix netip.Prefix) error {
	if !prefix.IsValid() {
		prefix = NewLab()
	}
	if !ValidLab(prefix) {
		return errors.New("invalid mesh prefix")
	}
	return db.Execute(ctx, []rqlite.Statement{{SQL: "INSERT OR IGNORE INTO overlay_lab VALUES(1,?)", Params: []any{prefix.String()}}})
}

func Read(ctx context.Context, lab *rqlite.Client) (Registry, error) {
	var r Registry
	rows, err := lab.QueryStrong(ctx, rqlite.Statement{SQL: `
 SELECT 'lab',prefix,'',0,'','' FROM overlay_lab
 UNION ALL SELECT 'route',a.stack_id,a.prefix,COALESCE(o.generation,0),COALESCE(o.node_id,a.issued_to),
 CASE WHEN a.generation=COALESCE(o.generation,0) THEN a.ready_node ELSE '' END
 FROM overlay_allocations a LEFT JOIN workload_move_owners o ON o.stack_id=a.stack_id WHERE a.stack_id IS NOT NULL`})
	if err != nil {
		return r, err
	}
	for _, row := range rows.Values {
		switch row[0] {
		case "lab":
			r.Prefix, err = netip.ParsePrefix(fmt.Sprint(row[1]))
		case "route":
			var p netip.Prefix
			p, err = netip.ParsePrefix(fmt.Sprint(row[2]))
			r.Stacks = append(r.Stacks, Stack{ID: fmt.Sprint(row[1]), Prefix: p, Generation: int64(row[3].(float64)), Owner: fmt.Sprint(row[4]), Ready: row[4] == row[5]})
		}
		if err != nil {
			return r, err
		}
	}
	if len(rows.Values) == 0 {
		return r, ErrUninitialized
	}
	if !ValidLab(r.Prefix) {
		return r, errors.New("overlay lab prefix is missing or invalid")
	}
	return r, nil
}

func Cached(ctx context.Context, local *rqlite.Client) (Registry, error) {
	var r Registry
	rows, err := local.Query(ctx, rqlite.Statement{SQL: "SELECT snapshot FROM overlay_cache"})
	if err != nil {
		return r, err
	}
	if len(rows.Values) == 0 {
		return r, errors.New("no cached overlay registry")
	}
	err = json.Unmarshal([]byte(fmt.Sprint(rows.Values[0][0])), &r)
	return r, err
}

func (r Registry) Cache(ctx context.Context, local *rqlite.Client) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	rows, err := local.Query(ctx, rqlite.Statement{SQL: "SELECT snapshot FROM overlay_cache"})
	if err != nil {
		return err
	}
	if len(rows.Values) > 0 && rows.Values[0][0] == string(data) {
		return nil
	}
	// A join is permitted only on an empty appliance. Drop unused standalone
	// reservations at the same time as replacing the standalone lab identity.
	return local.Execute(ctx, []rqlite.Statement{
		{SQL: "DELETE FROM overlay_allocations WHERE stack_id IS NULL AND NOT EXISTS(SELECT 1 FROM overlay_lab WHERE prefix=?)", Params: []any{r.Prefix.String()}},
		{SQL: "INSERT OR REPLACE INTO overlay_lab VALUES(1,?)", Params: []any{r.Prefix.String()}},
		{SQL: "INSERT OR REPLACE INTO overlay_cache VALUES(1,?)", Params: []any{string(data)}},
	})
}

// Refill reserves a random batch in consensus first. A lost response leaks
// reservations safely. A uniqueness conflict rolls back the entire batch.
func Refill(ctx context.Context, lab, local *rqlite.Client, p netip.Prefix, node string) error {
	if !ValidLab(p) {
		return errors.New("invalid lab prefix")
	}
	rows, err := local.Query(ctx, rqlite.Statement{SQL: "SELECT count(*) FROM overlay_allocations WHERE stack_id IS NULL AND issued_to=?", Params: []any{node}})
	if err != nil {
		return err
	}
	if rows.Values[0][0].(float64) >= 8 {
		return nil
	}
	var batch []rqlite.Statement
	for range 32 {
		batch = append(batch, rqlite.Statement{SQL: "INSERT INTO overlay_allocations(prefix,issued_to) VALUES(?,?)", Params: []any{newStack(p).String(), node}})
	}
	if err = lab.Execute(ctx, batch); err != nil {
		return err
	}
	return local.Execute(ctx, batch)
}

func Lookup(ctx context.Context, local *rqlite.Client, id string) (netip.Prefix, error) {
	rows, err := local.Query(ctx, rqlite.Statement{SQL: "SELECT prefix FROM overlay_allocations WHERE stack_id=?", Params: []any{id}})
	if err != nil || len(rows.Values) == 0 {
		return netip.Prefix{}, err
	}
	return netip.ParsePrefix(fmt.Sprint(rows.Values[0][0]))
}

func Allocate(ctx context.Context, local *rqlite.Client, node, id string) (netip.Prefix, error) {
	if uuid.Validate(id) != nil {
		return netip.Prefix{}, errors.New("invalid stack identity")
	}
	if p, err := Lookup(ctx, local, id); err != nil || p.IsValid() {
		return p, err
	}
	err := local.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE overlay_allocations SET stack_id=? WHERE prefix=(
 SELECT prefix FROM overlay_allocations WHERE stack_id IS NULL AND issued_to=? LIMIT 1)
 AND NOT EXISTS(SELECT 1 FROM overlay_allocations WHERE stack_id=?)`, Params: []any{id, node, id}}})
	if err != nil {
		return netip.Prefix{}, err
	}
	p, err := Lookup(ctx, local, id)
	if err == nil && !p.IsValid() {
		err = errors.New("private IPv6 reservations exhausted, waiting for lab quorum")
	}
	return p, err
}

// Bind is idempotent, including after an interrupted local allocation.
func Bind(ctx context.Context, db *rqlite.Client, node, id string, p netip.Prefix) error {
	if err := db.Execute(ctx, []rqlite.Statement{{SQL: "UPDATE overlay_allocations SET stack_id=? WHERE prefix=? AND issued_to=? AND stack_id IS NULL", Params: []any{id, p.String(), node}}}); err != nil {
		return err
	}
	rows, err := db.QueryStrong(ctx, rqlite.Statement{SQL: "SELECT 1 FROM overlay_allocations WHERE prefix=? AND stack_id=?", Params: []any{p.String(), id}})
	if err == nil && len(rows.Values) != 1 {
		return errors.New("private IPv6 reservation conflict")
	}
	return err
}

func Publication(s Stack, ready bool) rqlite.Statement {
	owner := ""
	if ready {
		owner = s.Owner
	}
	return rqlite.Statement{SQL: `UPDATE overlay_allocations SET ready_node=?,generation=?
 WHERE stack_id=? AND prefix=? AND generation<=?
 AND COALESCE((SELECT node_id FROM workload_move_owners WHERE stack_id=?),issued_to)=?
 AND COALESCE((SELECT generation FROM workload_move_owners WHERE stack_id=?),0)=?`,
		Params: []any{owner, s.Generation, s.ID, s.Prefix.String(), s.Generation, s.ID, s.Owner, s.ID, s.Generation}}
}
