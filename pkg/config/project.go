package config

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

func (s *Store) loadStackCompose(ctx context.Context, stack *Stack) error {
	if !stack.ComposeFile {
		return nil
	}
	source, err := s.readStackCompose(ctx, stack)
	if err != nil {
		return err
	}
	stack.ComposeYAML = source
	return s.readComposePolicy(ctx, stack)
}

// ReadStackCompose returns the source as recorded, including invalid edits an operator may need to repair.
func (s *Store) ReadStackCompose(ctx context.Context, id string) (string, error) {
	stack, err := s.CatalogStack(ctx, id)
	if err != nil {
		return "", err
	}
	return s.readStackCompose(ctx, stack)
}

func (s *Store) readStackCompose(ctx context.Context, stack *Stack) (string, error) {
	if !stack.ComposeFile {
		return stack.ComposeYAML, nil
	}
	source, err := s.readCompose(ctx, stack)
	if err != nil {
		return "", fmt.Errorf("config: read Compose for %s: %w", stack.ZFSDataset, err)
	}
	return source, nil
}

// PublishStackCompose installs the current draft into its mounted project before discarding it from the catalog.
func (s *Store) PublishStackCompose(ctx context.Context, stack *Stack) error {
	if !s.ProjectComposeEnabled() {
		return errors.New("config: project Compose is disabled")
	}
	s.composeMu.Lock()
	defer s.composeMu.Unlock()
	current, err := s.CatalogStack(ctx, stack.ID)
	if err != nil {
		return err
	}
	if current.Name != stack.Name || current.ZFSDataset != stack.ZFSDataset || current.PrimaryNodeID != stack.PrimaryNodeID || current.BackupNodeID != stack.BackupNodeID {
		return fmt.Errorf("config: stack placement changed before Compose publication: %s", stack.ID)
	}
	if !current.ComposeFile && current.ComposeYAML != stack.ComposeYAML {
		return fmt.Errorf("config: Compose draft changed before publication: %s", stack.ID)
	}
	stack.UpdatedAt = current.UpdatedAt
	return s.publishStackCompose(ctx, stack, current.ComposeFile, false)
}

func (s *Store) publishStackCompose(ctx context.Context, stack *Stack, reconcileTargets, retainReplicas bool) error {
	if err := s.readComposePolicy(ctx, stack); err != nil {
		return err
	}
	if err := s.writeCompose(ctx, stack); err != nil {
		return fmt.Errorf("config: publish Compose for %s: %w", stack.ZFSDataset, err)
	}
	if reconcileTargets {
		stack.UpdatedAt = time.Now().UTC()
	}
	statements := []rqlite.Statement{{
		SQL: `UPDATE stacks SET compose_file=1, compose_yaml='', updated_at=?
		      WHERE id=? AND primary_node_id=? AND zfs_dataset=?`,
		Params: []interface{}{stack.UpdatedAt, stack.ID, stack.PrimaryNodeID, stack.ZFSDataset},
	}}
	if s.db.LocalPath() != "" {
		// Older managers cannot use a catalog whose Compose drafts have been discarded.
		statements = append(statements, rqlite.Statement{SQL: fmt.Sprintf("PRAGMA user_version=%d", rqlite.ProjectLocalSchemaVersion)})
	}
	if err := s.db.Execute(ctx, statements); err != nil {
		return fmt.Errorf("config: record Compose publication: %w", err)
	}
	current, err := s.CatalogStack(ctx, stack.ID)
	if err != nil {
		return err
	}
	if !current.ComposeFile || current.PrimaryNodeID != stack.PrimaryNodeID || current.ZFSDataset != stack.ZFSDataset {
		return fmt.Errorf("config: stack changed during Compose publication: %s", stack.ID)
	}
	stack.ComposeFile = true
	if reconcileTargets {
		if err := s.syncBackupTargets(ctx, stack, retainReplicas); err != nil {
			return err
		}
	}
	s.notify(ChangeEvent{Entity: "stack", Action: "update", ID: stack.ID})
	return nil
}

// ComposeNodes resolves the names in a Compose policy to stable catalog identities.
func (s *Store) ComposeNodes(ctx context.Context, names map[string]compose.NodePolicy) (map[string]*Node, error) {
	resolved := make(map[string]*Node, len(names))
	if len(names) == 0 {
		return resolved, nil
	}
	nodes, err := s.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		if _, wanted := names[node.Name]; wanted {
			if resolved[node.Name] != nil {
				return nil, fmt.Errorf("compose: node name %q is ambiguous", node.Name)
			}
			resolved[node.Name] = node
		}
	}
	for name := range names {
		if resolved[name] == nil {
			return nil, fmt.Errorf("compose: unknown node %q", name)
		}
	}
	return resolved, nil
}

func (s *Store) readComposePolicy(ctx context.Context, stack *Stack) error {
	if stack.ComposeYAML == "" {
		return fmt.Errorf("config: empty Compose for %s", stack.ZFSDataset)
	}
	name, policy, err := compose.ReadStackExtension(stack.ComposeYAML)
	if err != nil {
		return fmt.Errorf("config: invalid Compose for %s: %w", stack.ZFSDataset, err)
	}
	if name != "" && name != stack.Name {
		return fmt.Errorf("config: Compose name %q does not match stack name %q", name, stack.Name)
	}
	stack.FailoverMode, stack.AutoTriggerAfter = "manual", ""
	if len(policy.Nodes) == 0 {
		return nil
	}
	placement := map[string]compose.NodePolicy{}
	for name, node := range policy.Nodes {
		if node.Type != "backup" {
			placement[name] = node
		}
	}
	nodes, err := s.ComposeNodes(ctx, placement)
	if err != nil {
		return err
	}
	primary, secondary := nodes[policy.NodeName("primary")], nodes[policy.NodeName("secondary")]
	if primary.ID != stack.PrimaryNodeID || (secondary != nil && secondary.ID != stack.BackupNodeID) {
		return fmt.Errorf("config: Compose cannot change stack placement for %s", stack.Name)
	}
	if policy.Failover.Mode != "" {
		stack.FailoverMode = policy.Failover.Mode
	}
	stack.AutoTriggerAfter = policy.Failover.AutoTriggerAfter
	if stack.AutoTriggerAfter == "" {
		stack.AutoTriggerAfter = "120s"
	}
	return nil
}
