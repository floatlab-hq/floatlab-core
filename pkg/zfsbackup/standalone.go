package zfsbackup

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
)

type transport struct {
	Manager
	src, dst      Endpoint
	historyPoints []BackupSnapshot
	tags          map[string][]string
	initial       bool
	volume        bool
}

// TreeResult returns the verified root point, total byte count and the exact
// local datasets in this transfer (excluding destination-only descendants).
type TreeResult struct {
	SendResult
	Datasets []string
}

// Replicate snapshots the whole source tree, then walks parents before
// children. Each stream has its own GUID chain and resumable receive state.
func (m Manager) Replicate(ctx context.Context, src, dst Endpoint, point *BackupSnapshot) (*TreeResult, error) {
	if (src.Host == "") == (dst.Host == "") {
		return nil, errors.New("expected one local and one remote dataset")
	}
	local, remote := src, dst
	if src.Host != "" {
		local, remote = dst, src
	}
	if !hostName.MatchString(remote.Host) {
		return nil, errors.New("invalid SSH host")
	}
	if err := ValidateDataset(remote.Dataset); err != nil {
		return nil, err
	}
	unlock, err := m.lock(ctx, local.Dataset)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if m.Lock == nil {
		release, err := lockTree(ctx, "ssh:"+remote.String())
		if err != nil {
			return nil, err
		}
		defer release()
	}

	tree, target, err := m.capture(ctx, src, true, point)
	if err != nil {
		return nil, err
	}
	result := &TreeResult{}
	var members []*transport
	missing := map[string]bool{}
	for _, path := range tree.paths() {
		suffix := strings.TrimPrefix(path, src.Dataset)
		from, to := src, dst
		from.Dataset += suffix
		to.Dataset += suffix
		if err := ValidateDataset(to.Dataset); err != nil {
			return nil, err
		}
		t := &transport{Manager: m, src: from, dst: to, historyPoints: tree[path].snaps, volume: tree[path].volume}
		// Inspect existing children before changing the root. Descendants of a
		// missing parent are necessarily new. Recheck on each actual transfer.
		parent := ""
		if slash := strings.LastIndexByte(to.Dataset, '/'); slash >= 0 {
			parent = to.Dataset[:slash]
		}
		if missing[parent] {
			missing[to.Dataset] = true
		} else if len(tree) > 1 {
			state, err := t.State(ctx)
			if err != nil {
				return nil, err
			}
			if state.ResumeToken != "" {
				if err = t.ValidateToken(ctx, state.ResumeToken); err != nil {
					return nil, err
				}
			}
			missing[to.Dataset] = t.initial
		}
		members = append(members, t)
		result.Datasets = append(result.Datasets, local.Dataset+suffix)
	}
	for i, t := range members {
		res, err := t.transfer(ctx, target.Name)
		if err != nil {
			return nil, fmt.Errorf("%s -> %s: %w", t.src, t.dst, err)
		}
		if i == 0 {
			result.SendResult = *res
		} else {
			result.BytesSent += res.BytesSent
		}
	}
	return result, nil
}

func (t *transport) transfer(ctx context.Context, name string) (*SendResult, error) {
	src, dst := t.src, t.dst
	var err error
	names := make([]string, len(t.historyPoints))
	for i, s := range t.historyPoints {
		names[i] = s.Name
	}
	t.tags, err = t.holds(ctx, src, names)
	if err != nil {
		return nil, err
	}
	// A remote source may serve multiple machines with the same dataset name.
	identity := dst.String()
	if dst.Host == "" {
		host, err := os.Hostname()
		if err != nil {
			return nil, err
		}
		identity = host + ":" + dst.Dataset
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
	return replicate(ctx, ReplicationRequest{Dataset: src.Dataset, Snapshot: name, DestNodeID: id}, t, true)
}

func (t *transport) Source(context.Context, string) ([]BackupSnapshot, error) {
	return t.historyPoints, nil
}

// Determine absence from a successful parent listing, never from a failed
// lookup. Existing datasets must have a matching tip or a valid partial receive.
func (t *transport) State(ctx context.Context) (BackupState, error) {
	var state BackupState
	e := t.dst
	if slash := strings.LastIndexByte(e.Dataset, '/'); slash >= 0 {
		out, err := t.run(ctx, e, "list", "-H", "-o", "name", "-d", "1", e.Dataset[:slash])
		if err != nil {
			return state, err
		}
		if !strings.Contains("\n"+out+"\n", "\n"+e.Dataset+"\n") {
			t.initial = true
			return state, nil
		}
	}
	t.initial = false
	token, err := t.run(ctx, e, "get", "-H", "-o", "value", "receive_resume_token", e.Dataset)
	if err != nil {
		return state, err
	}
	if token == "" {
		return state, errors.New("empty receive state")
	}
	if token != "-" {
		state.ResumeToken = token
		return state, nil
	}
	state.Snapshots, err = t.history(ctx, e)
	if err != nil {
		return state, err
	}
	base := newestCommonSnapshot(t.historyPoints, state.Snapshots)
	if base < 0 || t.historyPoints[base].GUID != state.Snapshots[len(state.Snapshots)-1].GUID {
		return state, fmt.Errorf("refusing existing destination %s without a matching latest snapshot GUID", e)
	}
	return state, nil
}

func (t *transport) ValidateToken(ctx context.Context, token string) error {
	if strings.ContainsAny(token, "\x00\r\n") {
		return ErrInvalidResumeToken
	}
	out, err := t.run(ctx, t.src, "send", "-nvt", token)
	if err != nil {
		return err
	}
	dataset, name, guid, err := ResumeTarget(out)
	if err != nil {
		return err
	}
	for _, s := range t.historyPoints {
		if dataset == t.src.Dataset && s.Name == name && s.GUID == guid {
			return nil
		}
	}
	return ErrInvalidResumeToken
}

// Only Floatlab's owned receiver may discard a partial stream automatically.
func (t *transport) Abort(context.Context) error {
	return fmt.Errorf("%w: preserving partial receive on %s", ErrInvalidResumeToken, t.dst)
}

// Standalone retention is always local and scheduled separately.
func (t *transport) Prune(context.Context) error { return nil }

func (t *transport) Send(ctx context.Context, args []string) (int64, error) {
	recv := []string{"receive", "-u", "-s"}
	if t.initial {
		recv = append(recv, "-o", "readonly=on")
		if t.volume {
			recv = append(recv, "-o", "volmode=none")
		} else {
			recv = append(recv, "-o", "mountpoint=none", "-o", "canmount=off")
		}
	}
	recv = append(recv, t.dst.Dataset)
	n, err := t.executor().Stream(ctx, t.src, args, t.dst, recv)
	if err == nil {
		t.initial = false
	}
	return n, err
}
