package zfsbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Manager's zero value uses ZFS and OpenSSH, the system clock and the
// same per-dataset advisory locks as Floatlab hostd.
type Manager struct {
	Executor Executor
	Clock    func() time.Time
	Lock     func(context.Context, string) (func(), error)
}

func (m Manager) now() time.Time {
	if m.Clock != nil {
		return m.Clock().UTC()
	}
	return time.Now().UTC()
}
func (m Manager) executor() Executor {
	if m.Executor != nil {
		return m.Executor
	}
	return Commands{}
}
func (m Manager) lock(ctx context.Context, dataset string) (func(), error) {
	if err := ValidateDataset(dataset); err != nil {
		return nil, err
	}
	if m.Lock != nil {
		return m.Lock(ctx, dataset)
	}
	return lockTree(ctx, dataset)
}
func (m Manager) run(ctx context.Context, e Endpoint, args ...string) (string, error) {
	return m.executor().Output(ctx, e.Host, args...)
}

// history returns exact-dataset snapshots in transaction order, never children.
func (m Manager) history(ctx context.Context, e Endpoint) ([]BackupSnapshot, error) {
	out, err := m.run(ctx, e, "list", "-H", "-p", "-t", "snapshot", "-o", "name,guid,creation", "-s", "createtxg", "-d", "1", e.Dataset)
	if err != nil {
		return nil, err
	}
	var snaps []BackupSnapshot
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 3 || !strings.HasPrefix(f[0], e.Dataset+"@") {
			return nil, fmt.Errorf("unexpected snapshot listing for %s", e)
		}
		name := strings.TrimPrefix(f[0], e.Dataset+"@")
		created, err := strconv.ParseInt(f[2], 10, 64)
		guid, gerr := strconv.ParseUint(f[1], 10, 64)
		if err != nil || gerr != nil || guid == 0 {
			return nil, fmt.Errorf("invalid snapshot metadata on %s", f[0])
		}
		snaps = append(snaps, BackupSnapshot{Name: name, GUID: f[1], CreatedUnix: created})
	}
	return snaps, nil
}

func (m Manager) List(ctx context.Context, dataset string) ([]SnapshotInfo, error) {
	if err := ValidateDataset(dataset); err != nil {
		return nil, err
	}
	e := Endpoint{Dataset: dataset}
	out, err := m.run(ctx, e, "list", "-H", "-p", "-t", "snapshot", "-o", "name,creation,used,clones,"+HoldTargetsProperty+","+TransferTargetsProperty, "-s", "createtxg", "-d", "1", dataset)
	if err != nil {
		return nil, err
	}
	var result []SnapshotInfo
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 6 || !strings.HasPrefix(f[0], dataset+"@") {
			return nil, fmt.Errorf("invalid listing for %s", dataset)
		}
		created, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			return nil, err
		}
		used, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			return nil, err
		}
		s := SnapshotInfo{Dataset: dataset, Name: strings.TrimPrefix(f[0], dataset+"@"), CreatedAt: time.Unix(created, 0).UTC().Format(time.RFC3339), Used: used, Cloned: f[3] != "-"}
		for i, v := range []*[]string{&s.HoldTargets, &s.TransferTargets} {
			if raw := f[4+i]; raw != "-" {
				if err := json.Unmarshal([]byte(raw), v); err != nil || *v == nil {
					return nil, fmt.Errorf("invalid protection metadata on %s", f[0])
				}
			}
		}
		result = append(result, s)
	}
	names := make([]string, len(result))
	for i, s := range result {
		names[i] = s.Name
	}
	holds, err := m.holds(ctx, e, names)
	if err != nil {
		return nil, err
	}
	for i, s := range result {
		result[i].Holds = holds[s.Name]
	}
	return result, nil
}

func (s SnapshotInfo) Protected() bool {
	return s.Cloned || len(s.Holds)+len(s.HoldTargets)+len(s.TransferTargets) > 0
}

func (m Manager) Snap(ctx context.Context, dataset, label string) (string, error) {
	if label == "" {
		label = "manual"
	}
	if !snapshotName.MatchString(label) {
		return "", errors.New("invalid snapshot label")
	}
	unlock, err := m.lock(ctx, dataset)
	if err != nil {
		return "", err
	}
	defer unlock()
	target := dataset + "@" + manualName(m.now(), label)
	if _, err := m.run(ctx, Endpoint{}, "snapshot", target); err != nil {
		return "", err
	}
	return target, nil
}

func (m Manager) Remove(ctx context.Context, target string) error {
	dataset, name, ok := strings.Cut(target, "@")
	if !ok || !snapshotName.MatchString(name) {
		return errors.New("expected a single dataset@snapshot")
	}
	unlock, err := m.lock(ctx, dataset)
	if err != nil {
		return err
	}
	defer unlock()
	return m.destroy(ctx, target)
}

// Re-read protection immediately before destroying one exact snapshot. ZFS
// itself also rejects active holds and clones without recursive/force flags.
func (m Manager) destroy(ctx context.Context, target string) error {
	if _, err := m.run(ctx, Endpoint{}, "list", "-H", "-t", "snapshot", "-o", "name", target); err != nil {
		return err
	}
	out, err := m.run(ctx, Endpoint{}, "get", "-H", "-p", "-o", "value", "userrefs,clones,"+HoldTargetsProperty+","+TransferTargetsProperty, target)
	if err != nil {
		return err
	}
	f := strings.Split(out, "\n")
	empty := func(v string) bool { return v == "-" || v == "[]" }
	if len(f) != 4 || f[0] != "0" || f[1] != "-" || !empty(f[2]) || !empty(f[3]) {
		return fmt.Errorf("refusing to remove protected snapshot %s", target)
	}
	_, err = m.run(ctx, Endpoint{}, "destroy", target)
	return err
}

func (m Manager) Prune(ctx context.Context, dataset string, tiers []RetentionTier) (int, error) {
	if len(tiers) == 0 {
		return 0, nil
	}
	unlock, err := m.lock(ctx, dataset)
	if err != nil {
		return 0, err
	}
	defer unlock()
	snaps, err := m.List(ctx, dataset)
	if err != nil {
		return 0, err
	}
	candidates, err := PruneCandidates(dataset, snaps, tiers, m.now())
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range candidates {
		if s.Protected() {
			continue
		}
		if err = m.destroy(ctx, dataset+"@"+s.Name); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
