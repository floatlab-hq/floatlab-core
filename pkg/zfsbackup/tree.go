package zfsbackup

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

type datasetHistory struct {
	volume bool
	snaps  []BackupSnapshot
	txgs   map[string]string
}
type sourceTree map[string]*datasetHistory

func (tree sourceTree) paths() []string { return slices.Sorted(maps.Keys(tree)) }

// A fresh root is insufficient if a descendant was added later or its
// snapshot is from another transaction. Reuse only atomic snapshot sets.
func (tree sourceTree) complete(root, name string) bool {
	txg := tree[root].txgs[name]
	for _, h := range tree {
		if txg == "" || h.txgs[name] != txg {
			return false
		}
	}
	return true
}

func (m Manager) sourceTree(ctx context.Context, e Endpoint, recursive bool) (sourceTree, error) {
	args := []string{"list", "-H", "-p", "-t", "filesystem,volume,snapshot", "-o", "name,guid,creation,createtxg,type", "-s", "createtxg"}
	if recursive {
		args = append(args, "-r")
	} else {
		args = append(args, "-d", "1")
	}
	raw, err := m.run(ctx, e, append(args, e.Dataset)...)
	if err != nil {
		return nil, err
	}
	tree := sourceTree{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			return nil, fmt.Errorf("invalid dataset listing on %s", e)
		}
		path, name, snapshot := strings.Cut(f[0], "@")
		if path != e.Dataset {
			if !strings.HasPrefix(path, e.Dataset+"/") {
				return nil, fmt.Errorf("unexpected dataset %q", path)
			}
			if !recursive {
				continue
			}
		}
		if err := ValidateDataset(path); err != nil {
			return nil, err
		}
		if !snapshot {
			if f[4] != "volume" && f[4] != "filesystem" {
				return nil, fmt.Errorf("unexpected dataset type %q", f[4])
			}
			tree[path] = &datasetHistory{volume: f[4] == "volume", txgs: map[string]string{}}
			continue
		}
		if !IsAutomatedSnapshot(name) {
			continue
		}
		h := tree[path]
		created, err := strconv.ParseInt(f[2], 10, 64)
		guid, gerr := strconv.ParseUint(f[1], 10, 64)
		if err != nil || gerr != nil || guid == 0 || h == nil || f[3] == "" {
			return nil, fmt.Errorf("invalid metadata for %s", f[0])
		}
		h.snaps = append(h.snaps, BackupSnapshot{Name: name, GUID: f[1], CreatedUnix: created})
		h.txgs[name] = f[3]
	}
	if tree[e.Dataset] == nil {
		return nil, fmt.Errorf("missing source dataset %s", e)
	}
	return tree, nil
}

// Capture selects one point for a scheduled snapshot and coincident pushes.
// It returns the local datasets covered by the configured retention policy.
func (m Manager) Capture(ctx context.Context, dataset string, recursive bool) (BackupSnapshot, []string, error) {
	unlock, err := m.lock(ctx, dataset)
	if err != nil {
		return BackupSnapshot{}, nil, err
	}
	defer unlock()
	tree, point, err := m.capture(ctx, Endpoint{Dataset: dataset}, recursive, nil)
	return point, tree.paths(), err
}

func (m Manager) capture(ctx context.Context, e Endpoint, recursive bool, point *BackupSnapshot) (sourceTree, BackupSnapshot, error) {
	tree, err := m.sourceTree(ctx, e, recursive)
	if err != nil {
		return nil, BackupSnapshot{}, err
	}
	root := tree[e.Dataset]
	if point != nil {
		if tree.complete(e.Dataset, point.Name) && slices.Contains(root.snaps, *point) {
			return tree, *point, nil
		}
		return nil, BackupSnapshot{}, errors.New("scheduled snapshot no longer matches source tree")
	}
	now := m.now()
	if len(root.snaps) > 0 {
		s := root.snaps[len(root.snaps)-1]
		age := now.Sub(time.Unix(s.CreatedUnix, 0))
		if age < 0 {
			return nil, BackupSnapshot{}, fmt.Errorf("future snapshot on %s, check clocks", e)
		}
		if age <= 2*TimestampResolution && tree.complete(e.Dataset, s.Name) {
			return tree, s, nil
		}
	}
	// A newly added child can invalidate a point in this same three-second tick.
	// Wait for a fresh name rather than extending an existing snapshot set.
	for attempt := 0; attempt < 3; attempt++ {
		name, err := AutomatedSnapshotName(now)
		if err != nil {
			return nil, BackupSnapshot{}, err
		}
		collision := false
		for _, h := range tree {
			if h.txgs[name] != "" {
				collision = true
				break
			}
		}
		if collision {
			select {
			case <-ctx.Done():
				return nil, BackupSnapshot{}, ctx.Err()
			case <-time.After(TimestampResolution):
			}
			now = m.now()
			continue
		}
		args := []string{"snapshot"}
		if recursive {
			args = append(args, "-r")
		}
		if _, err = m.run(ctx, e, append(args, e.Dataset+"@"+name)...); err != nil {
			return nil, BackupSnapshot{}, err
		}
		tree, err = m.sourceTree(ctx, e, recursive)
		if err != nil {
			return nil, BackupSnapshot{}, err
		}
		if tree.complete(e.Dataset, name) {
			for _, s := range tree[e.Dataset].snaps {
				if s.Name == name {
					return tree, s, nil
				}
			}
		}
		return nil, BackupSnapshot{}, fmt.Errorf("incomplete snapshot set %s@%s", e, name)
	}
	return nil, BackupSnapshot{}, fmt.Errorf("snapshot name collision on %s", e)
}
