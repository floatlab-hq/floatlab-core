package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/google/uuid"
)

// Store provides CRUD operations for all FloatLab configuration entities,
// backed by rqlite. It also maintains a change watch channel for reactive updates.
type Store struct {
	db           *rqlite.Client
	lab          *rqlite.Client
	mu           sync.RWMutex
	watches      []chan ChangeEvent
	composeMu    sync.Mutex
	readCompose  func(context.Context, *Stack) (string, error)
	writeCompose func(context.Context, *Stack) error
}

func NewStore(db *rqlite.Client) *Store {
	return &Store{db: db}
}

// NewSplitStore reads the committed local cache, but changes lab entities through consensus.
func NewSplitStore(local, lab *rqlite.Client) *Store { return &Store{db: local, lab: lab} }

// NewProjectStore uses the stack dataset for the source of published Compose projects.
func NewProjectStore(local, lab *rqlite.Client, read func(context.Context, *Stack) (string, error), write func(context.Context, *Stack) error) *Store {
	return &Store{db: local, lab: lab, readCompose: read, writeCompose: write}
}

// ProjectComposeEnabled reports whether the store can publish a project source.
func (s *Store) ProjectComposeEnabled() bool { return s.readCompose != nil && s.writeCompose != nil }

func (s *Store) labWriter() *rqlite.Client {
	if s.lab != nil {
		return s.lab
	}
	return s.db
}

// Watch returns a channel that receives a ChangeEvent whenever any entity is
// created, updated, or deleted. The caller must drain the channel.
func (s *Store) Watch() <-chan ChangeEvent {
	ch := make(chan ChangeEvent, 64)
	s.mu.Lock()
	s.watches = append(s.watches, ch)
	s.mu.Unlock()
	return ch
}

func (s *Store) notify(ev ChangeEvent) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, ch := range s.watches {
		select {
		case ch <- ev:
		default:
		}
	}
}

// ---- Nodes ----

func (s *Store) CreateNode(ctx context.Context, n *Node) error {
	if n.ID == "" {
		n.ID = uuid.New().String()
	}
	n.CreatedAt = time.Now().UTC()
	n.UpdatedAt = n.CreatedAt
	if n.Hostname == "" {
		n.Hostname = n.Name
	}
	if n.Role == "" {
		n.Role = "secondary"
	}
	if n.ZFSPool == "" {
		n.ZFSPool = "floatlab"
	}
	if n.Addresses == nil {
		n.Addresses = []NodeAddress{}
	}
	addrsJSON, _ := json.Marshal(n.Addresses)
	err := s.labWriter().Execute(ctx, []rqlite.Statement{{
		SQL:    `INSERT INTO nodes(id, cluster_uuid, name, addresses, created_at, updated_at,hostname,role,zfs_pool) VALUES(?,?,?,?,?,?,?,?,?)`,
		Params: []interface{}{n.ID, n.ClusterUUID, n.Name, string(addrsJSON), n.CreatedAt, n.UpdatedAt, n.Hostname, n.Role, n.ZFSPool},
	}})
	if err != nil {
		return fmt.Errorf("config: create node: %w", err)
	}
	s.notify(ChangeEvent{Entity: "node", Action: "create", ID: n.ID})
	return nil
}

func (s *Store) GetNode(ctx context.Context, id string) (*Node, error) {
	res, err := s.db.Query(ctx, rqlite.Statement{
		SQL:    `SELECT id, cluster_uuid, name, addresses, created_at, updated_at,hostname,role,zfs_pool FROM nodes WHERE id=?`,
		Params: []interface{}{id},
	})
	if err != nil {
		return nil, fmt.Errorf("config: get node: %w", err)
	}
	if len(res.Values) == 0 {
		return nil, fmt.Errorf("config: node %s not found", id)
	}
	return scanNode(res.Values[0])
}

func (s *Store) ListNodes(ctx context.Context) ([]*Node, error) {
	res, err := s.db.Query(ctx, rqlite.Statement{
		SQL: `SELECT id, cluster_uuid, name, addresses, created_at, updated_at,hostname,role,zfs_pool FROM nodes ORDER BY name`,
	})
	if err != nil {
		return nil, fmt.Errorf("config: list nodes: %w", err)
	}
	nodes := make([]*Node, 0, len(res.Values))
	for _, row := range res.Values {
		n, err := scanNode(row)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, nil
}

func (s *Store) UpdateNode(ctx context.Context, n *Node) error {
	n.UpdatedAt = time.Now().UTC()
	addrsJSON, _ := json.Marshal(n.Addresses)
	err := s.labWriter().Execute(ctx, []rqlite.Statement{{
		SQL:    `UPDATE nodes SET cluster_uuid=?, name=?, addresses=?, updated_at=?,hostname=?,role=?,zfs_pool=? WHERE id=?`,
		Params: []interface{}{n.ClusterUUID, n.Name, string(addrsJSON), n.UpdatedAt, n.Hostname, n.Role, n.ZFSPool, n.ID},
	}})
	if err != nil {
		return fmt.Errorf("config: update node: %w", err)
	}
	s.notify(ChangeEvent{Entity: "node", Action: "update", ID: n.ID})
	return nil
}

func (s *Store) DeleteNode(ctx context.Context, id string) error {
	if err := s.DisableBackupNode(ctx, id); err != nil {
		return fmt.Errorf("config: disable node backups: %w", err)
	}
	err := s.labWriter().Execute(ctx, []rqlite.Statement{{
		SQL:    `DELETE FROM nodes WHERE id=?`,
		Params: []interface{}{id},
	}})
	if err != nil {
		return fmt.Errorf("config: delete node: %w", err)
	}
	s.notify(ChangeEvent{Entity: "node", Action: "delete", ID: id})
	return nil
}

// ---- Stacks ----

var ErrStackNotFound = errors.New("stack not found")

func (s *Store) CreateStack(ctx context.Context, stack *Stack) error {
	if stack.ID == "" {
		stack.ID = uuid.New().String()
	}
	stack.CreatedAt = time.Now().UTC()
	stack.UpdatedAt = stack.CreatedAt
	if err := s.db.Execute(ctx, []rqlite.Statement{StackInsert(stack)}); err != nil {
		return fmt.Errorf("config: create stack: %w", err)
	}
	if err := s.SyncBackupTargets(ctx, stack); err != nil {
		return err
	}
	s.notify(ChangeEvent{Entity: "stack", Action: "create", ID: stack.ID})
	return nil
}

func StackInsert(stack *Stack) rqlite.Statement {
	return rqlite.Statement{
		SQL: `INSERT INTO stacks(id, name, icon, primary_node_id, backup_node_id, compose_yaml,
		      zfs_dataset, failover_mode, auto_trigger_after, created_at, updated_at)
		      VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		Params: []interface{}{
			stack.ID, stack.Name, stack.Icon, stack.PrimaryNodeID, stack.BackupNodeID,
			stack.ComposeYAML, stack.ZFSDataset,
			stack.FailoverMode, stack.AutoTriggerAfter,
			stack.CreatedAt, stack.UpdatedAt,
		},
	}
}

func (s *Store) GetStack(ctx context.Context, id string) (*Stack, error) {
	stack, err := s.CatalogStack(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.loadStackCompose(ctx, stack); err != nil {
		return nil, err
	}
	return stack, nil
}

const catalogStackColumns = `id, name, icon, primary_node_id, backup_node_id, compose_yaml,
	zfs_dataset, snapshot_schedule, replication_schedule, backup_schedule, backup_target,
	failover_mode, auto_trigger_after, created_at, updated_at`

func (s *Store) stackColumns() string {
	if s.readCompose != nil {
		return catalogStackColumns + ", compose_file"
	}
	return catalogStackColumns
}

// CatalogStack reads the placement and operation metadata without opening the project file.
func (s *Store) CatalogStack(ctx context.Context, id string) (*Stack, error) {
	res, err := s.db.Query(ctx, rqlite.Statement{
		SQL:    `SELECT ` + s.stackColumns() + ` FROM stacks WHERE id=?`,
		Params: []interface{}{id},
	})
	if err != nil {
		return nil, fmt.Errorf("config: get stack: %w", err)
	}
	if len(res.Values) == 0 {
		return nil, fmt.Errorf("config: %w: %s", ErrStackNotFound, id)
	}
	return scanStack(res.Values[0])
}

func (s *Store) ListStacks(ctx context.Context) ([]*Stack, error) {
	stacks, err := s.ListStackCatalog(ctx)
	if err != nil {
		return nil, err
	}
	for _, stack := range stacks {
		if err := s.loadStackCompose(ctx, stack); err != nil {
			return nil, err
		}
	}
	return stacks, nil
}

// ListStackCatalog reads stack identities and placement without opening project files.
func (s *Store) ListStackCatalog(ctx context.Context) ([]*Stack, error) {
	return s.listStackCatalog(ctx, "")
}

// PendingStackCompose lists migration and provisioning sources held until the project exists.
func (s *Store) PendingStackCompose(ctx context.Context) ([]*Stack, error) {
	if s.readCompose == nil {
		return nil, errors.New("config: project Compose is disabled")
	}
	return s.listStackCatalog(ctx, ` WHERE compose_file=0`)
}

func (s *Store) listStackCatalog(ctx context.Context, filter string) ([]*Stack, error) {
	res, err := s.db.Query(ctx, rqlite.Statement{SQL: `SELECT ` + s.stackColumns() + ` FROM stacks` + filter + ` ORDER BY name`})
	if err != nil {
		return nil, fmt.Errorf("config: list stacks: %w", err)
	}
	stacks := make([]*Stack, 0, len(res.Values))
	for _, row := range res.Values {
		st, err := scanStack(row)
		if err != nil {
			return nil, err
		}
		stacks = append(stacks, st)
	}
	return stacks, nil
}

func (s *Store) UpdateStackCompose(ctx context.Context, id, composeYAML string) error {
	return s.updateStackCompose(ctx, id, composeYAML, nil)
}

// UpdateAppliedStackCompose publishes an apply or rollback, retaining superseded replicas.
func (s *Store) UpdateAppliedStackCompose(ctx context.Context, id, source, expected string) error {
	return s.updateStackCompose(ctx, id, source, &expected)
}

func (s *Store) updateStackCompose(ctx context.Context, id, composeYAML string, expected *string) error {
	if s.readCompose != nil && !s.ProjectComposeEnabled() {
		return errors.New("config: project Compose is read-only")
	}
	s.composeMu.Lock()
	defer s.composeMu.Unlock()
	stack, err := s.CatalogStack(ctx, id)
	if err != nil {
		return err
	}
	if expected != nil {
		current, err := s.readStackCompose(ctx, stack)
		if err != nil {
			return err
		}
		if current != *expected && current != composeYAML {
			return errors.New("config: saved Compose changed during apply")
		}
	}
	stack.ComposeYAML = composeYAML
	if stack.ComposeFile {
		return s.publishStackCompose(ctx, stack, true, expected != nil)
	}
	if err := s.db.Execute(ctx, []rqlite.Statement{{
		SQL:    `UPDATE stacks SET compose_yaml=?, updated_at=? WHERE id=?`,
		Params: []interface{}{composeYAML, time.Now().UTC(), id},
	}}); err != nil {
		return fmt.Errorf("config: update stack compose: %w", err)
	}
	return s.stackComposeUpdated(ctx, id, expected != nil)
}

func (s *Store) UpdateStackComposeAndSecondary(ctx context.Context, id, source, secondary string) error {
	s.composeMu.Lock()
	defer s.composeMu.Unlock()
	stack, err := s.CatalogStack(ctx, id)
	if err != nil {
		return err
	}
	stmt := rqlite.Statement{
		SQL:    `UPDATE stacks SET compose_yaml=?,backup_node_id=?,updated_at=? WHERE id=? AND COALESCE(backup_node_id,'') IN ('',?)`,
		Params: []any{source, secondary, time.Now().UTC(), id, secondary},
	}
	if stack.ComposeFile {
		stack.ComposeYAML, stack.BackupNodeID = source, secondary
		if err := s.readComposePolicy(ctx, stack); err != nil {
			return err
		}
		// Reserve placement before publishing so the old file is still readable after interruption.
		stmt = rqlite.Statement{
			SQL:    `UPDATE stacks SET backup_node_id=? WHERE id=? AND COALESCE(backup_node_id,'') IN ('',?)`,
			Params: []any{secondary, id, secondary},
		}
	}
	result, err := s.db.Request(ctx, stmt)
	if err != nil {
		return fmt.Errorf("config: update stack secondary: %w", err)
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("config: stack secondary assignment changed")
	}
	if stack.ComposeFile {
		return s.publishStackCompose(ctx, stack, true, false)
	}
	return s.stackComposeUpdated(ctx, id, false)
}

func (s *Store) stackComposeUpdated(ctx context.Context, id string, retainReplicas bool) error {
	if st, err := s.GetStack(ctx, id); err != nil {
		return err
	} else if err = s.syncBackupTargets(ctx, st, retainReplicas); err != nil {
		return err
	}
	s.notify(ChangeEvent{Entity: "stack", Action: "update", ID: id})
	return nil
}

func (s *Store) DeleteStack(ctx context.Context, id string) error {
	err := s.db.Execute(ctx, []rqlite.Statement{{
		SQL:    `DELETE FROM stacks WHERE id=?`,
		Params: []interface{}{id},
	}})
	if err != nil {
		return fmt.Errorf("config: delete stack: %w", err)
	}
	s.notify(ChangeEvent{Entity: "stack", Action: "delete", ID: id})
	return nil
}

// ---- Scanner helpers ----

func scanNode(row []interface{}) (*Node, error) {
	n := &Node{}
	if len(row) < 6 {
		return nil, fmt.Errorf("config: scanNode: short row")
	}
	n.ID, _ = row[0].(string)
	n.ClusterUUID, _ = row[1].(string)
	n.Name, _ = row[2].(string)
	if addrsStr, ok := row[3].(string); ok {
		_ = json.Unmarshal([]byte(addrsStr), &n.Addresses)
	}
	if t, ok := row[4].(string); ok {
		n.CreatedAt, _ = time.Parse(time.RFC3339, t)
	}
	if t, ok := row[5].(string); ok {
		n.UpdatedAt, _ = time.Parse(time.RFC3339, t)
	}
	if len(row) > 8 {
		n.Hostname, _ = row[6].(string)
		n.Role, _ = row[7].(string)
		n.ZFSPool, _ = row[8].(string)
	}
	if n.Hostname == "" {
		n.Hostname = n.Name
	}
	n.Status = "unknown"
	if n.Addresses == nil {
		n.Addresses = []NodeAddress{}
	}
	return n, nil
}

func scanStack(row []interface{}) (*Stack, error) {
	if len(row) < 15 {
		return nil, fmt.Errorf("config: scanStack: short row")
	}
	st := &Stack{}
	st.ID, _ = row[0].(string)
	st.Name, _ = row[1].(string)
	st.Icon, _ = row[2].(string)
	st.PrimaryNodeID, _ = row[3].(string)
	st.BackupNodeID, _ = row[4].(string)
	st.ComposeYAML, _ = row[5].(string)
	st.ZFSDataset, _ = row[6].(string)
	st.FailoverMode, _ = row[11].(string)
	st.AutoTriggerAfter, _ = row[12].(string)
	if t, ok := row[13].(string); ok {
		st.CreatedAt, _ = time.Parse(time.RFC3339, t)
	}
	if t, ok := row[14].(string); ok {
		st.UpdatedAt, _ = time.Parse(time.RFC3339, t)
	}
	if len(row) > 15 {
		st.ComposeFile = fmt.Sprint(row[15]) == "1"
	}
	return st, nil
}

// ---- Networks ----

func (s *Store) CreateNetwork(ctx context.Context, n *Network) error {
	if n.ID == "" {
		n.ID = uuid.New().String()
	}
	err := s.db.Execute(ctx, []rqlite.Statement{{
		SQL:    `INSERT INTO networks(id, name, prefix, reserved_min, reserved_max) VALUES(?,?,?,?,?)`,
		Params: []interface{}{n.ID, n.Name, n.Prefix, n.ReservedMin, n.ReservedMax},
	}})
	if err != nil {
		return fmt.Errorf("config: create network: %w", err)
	}
	s.notify(ChangeEvent{Entity: "network", Action: "create", ID: n.ID})
	return nil
}

func (s *Store) GetNetwork(ctx context.Context, id string) (*Network, error) {
	res, err := s.db.Query(ctx, rqlite.Statement{
		SQL:    `SELECT id, name, prefix, reserved_min, reserved_max FROM networks WHERE id=?`,
		Params: []interface{}{id},
	})
	if err != nil {
		return nil, fmt.Errorf("config: get network: %w", err)
	}
	if len(res.Values) == 0 {
		return nil, fmt.Errorf("config: network %s not found", id)
	}
	return scanNetwork(res.Values[0])
}

func (s *Store) ListNetworks(ctx context.Context) ([]*Network, error) {
	res, err := s.db.Query(ctx, rqlite.Statement{
		SQL: `SELECT id, name, prefix, reserved_min, reserved_max FROM networks ORDER BY name`,
	})
	if err != nil {
		return nil, fmt.Errorf("config: list networks: %w", err)
	}
	nets := make([]*Network, 0, len(res.Values))
	for _, row := range res.Values {
		n, err := scanNetwork(row)
		if err != nil {
			return nil, err
		}
		nets = append(nets, n)
	}
	return nets, nil
}

func (s *Store) DeleteNetwork(ctx context.Context, id string) error {
	err := s.db.Execute(ctx, []rqlite.Statement{{
		SQL:    `DELETE FROM networks WHERE id=?`,
		Params: []interface{}{id},
	}})
	if err != nil {
		return fmt.Errorf("config: delete network: %w", err)
	}
	s.notify(ChangeEvent{Entity: "network", Action: "delete", ID: id})
	return nil
}

func scanNetwork(row []interface{}) (*Network, error) {
	if len(row) < 5 {
		return nil, fmt.Errorf("config: scanNetwork: short row")
	}
	n := &Network{}
	n.ID, _ = row[0].(string)
	n.Name, _ = row[1].(string)
	n.Prefix, _ = row[2].(string)
	n.ReservedMin, _ = row[3].(string)
	n.ReservedMax, _ = row[4].(string)
	return n, nil
}
