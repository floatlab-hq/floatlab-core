package zfsbackup

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type SendResult struct {
	JobID               string `json:"job_id"`
	BytesSent           int64  `json:"bytes_sent"`
	PruneError          string `json:"prune_error,omitempty"`
	Snapshot            string `json:"snapshot,omitempty"`
	GUID                string `json:"guid,omitempty"`
	SnapshotCreatedUnix int64  `json:"snapshot_created_unix,omitempty"`
}

type ReplicationRequest struct {
	Generation                                                                        int64
	Dataset, Snapshot, SourceNodeID, DestNodeID, DestDataset, DestHost, Policy, JobID string
	DestPort                                                                          int
	IdentityFile, KnownHostsFile                                                      string
}
type BackupSnapshot struct {
	Name        string
	GUID        string
	CreatedUnix int64 `json:"created_unix,omitempty"`
}
type BackupState struct {
	Snapshots   []BackupSnapshot
	ResumeToken string
}

// BackupTransport keeps stream handling separate from deterministic recovery decisions.
type BackupTransport interface {
	Source(context.Context, string) ([]BackupSnapshot, error)
	State(context.Context) (BackupState, error)
	Send(context.Context, []string) (int64, error)
	Abort(context.Context) error
	ValidateToken(context.Context, string) error
	Protect(context.Context, string, string, string, bool) error
	Prune(context.Context) error
}

// ReplicateBackup resumes the original stream before catching up to the requested point.
// Recovery follows modd-zfs-backup: inspect tokens first, match GUIDs, verify receipt, then advance holds.
func ReplicateBackup(ctx context.Context, r ReplicationRequest, t BackupTransport) (result *SendResult, err error) {
	return replicate(ctx, r, t, false)
}
func replicate(ctx context.Context, r ReplicationRequest, t BackupTransport, selective bool) (result *SendResult, err error) {
	source, err := t.Source(ctx, r.Dataset)
	if err != nil {
		return nil, err
	}
	target := -1
	for i, s := range source {
		if s.Name == r.Snapshot {
			target = i
		}
	}
	if target < 0 {
		return nil, errors.New("requested replication snapshot is missing")
	}
	state, err := t.State(ctx)
	if err != nil {
		return nil, err
	}
	protected := map[string]bool{}
	failedSend := false
	defer func() {
		if !failedSend || err == nil || ctx.Err() != nil || len(protected) == 0 {
			return
		}
		reconcile, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		current, e := t.State(reconcile)
		if e != nil || current.ResumeToken != "" {
			return
		}
		// A completed full seed may be the only common point after the next stream fails.
		base := newestCommonSnapshot(source, current.Snapshots)
		if len(current.Snapshots) > 0 && base < 0 {
			return
		}
		if base >= 0 {
			if e = t.Protect(reconcile, source[base].Name, r.DestNodeID, "hold", true); e != nil {
				err = errors.Join(err, e)
				return
			}
			for i, s := range source {
				if i != base {
					if e = t.Protect(reconcile, s.Name, r.DestNodeID, "hold", false); e != nil {
						err = errors.Join(err, e)
						return
					}
				}
			}
		}
		for snapshot := range protected {
			if e = t.Protect(reconcile, snapshot, r.DestNodeID, "transfer", false); e != nil {
				err = errors.Join(err, e)
				return
			}
		}
	}()
	result = &SendResult{JobID: r.JobID}
	if state.ResumeToken != "" {
		for _, s := range source {
			protected[s.Name] = true
		}
		if err = t.ValidateToken(ctx, state.ResumeToken); err != nil {
			// Abort only after source inspection succeeded; a transport failure must not retire receive state.
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !errors.Is(err, ErrInvalidResumeToken) {
				return nil, err
			}
			if err = t.Abort(ctx); err != nil {
				return nil, err
			}
		} else {
			n, e := t.Send(ctx, []string{"send", "-t", state.ResumeToken})
			result.BytesSent += n
			if e != nil {
				failedSend = true
				return nil, e
			}
		}
		state, err = t.State(ctx)
		if err != nil {
			return nil, err
		}
		if state.ResumeToken != "" {
			return nil, errors.New("receive remains incomplete")
		}
	}
	base := newestCommonSnapshot(source, state.Snapshots)
	if len(state.Snapshots) > 0 && base < 0 {
		return nil, errors.New("backup has no common source snapshot; preserving destination history")
	}
	// A delayed retry must never move a destination recovery point backward.
	stale := base > target
	if stale {
		target = base
		r.Snapshot = source[target].Name
	}
	source = source[:target+1]
	start := base
	if start < 0 {
		start = 0
	}
	for _, s := range source[start:] {
		protected[s.Name] = true
		if err = t.Protect(ctx, s.Name, r.DestNodeID, "transfer", true); err != nil {
			return nil, err
		}
	}
	if base < target {
		if base < 0 {
			n, e := t.Send(ctx, []string{"send", r.Dataset + "@" + source[0].Name})
			result.BytesSent += n
			if e != nil {
				failedSend = true
				return nil, e
			}
			base = 0
		}
		for base < target {
			// Inclusive sends also include non-managed snapshots. Walk the
			// selected chain explicitly on standalone endpoints.
			flag, next := "-I", target
			if selective {
				flag, next = "-i", base+1
			}
			n, e := t.Send(ctx, []string{"send", flag, r.Dataset + "@" + source[base].Name, r.Dataset + "@" + source[next].Name})
			base = next
			result.BytesSent += n
			if e != nil {
				failedSend = true
				return nil, e
			}
		}
	}
	state, err = t.State(ctx)
	if err != nil {
		return nil, err
	}
	if state.ResumeToken != "" {
		return nil, errors.New("receive verification found pending resume state")
	}
	received := map[string]bool{}
	for _, s := range state.Snapshots {
		received[s.GUID] = true
	}
	for _, s := range source[start:] {
		if !received[s.GUID] {
			return nil, fmt.Errorf("destination snapshot GUID verification failed: %s", s.Name)
		}
	}
	result.Snapshot = source[target].Name
	result.GUID = source[target].GUID
	result.SnapshotCreatedUnix = source[target].CreatedUnix
	if err = t.Protect(ctx, r.Snapshot, r.DestNodeID, "hold", true); err != nil {
		return nil, err
	}
	for _, s := range source {
		if s.Name != r.Snapshot {
			if err = t.Protect(ctx, s.Name, r.DestNodeID, "hold", false); err != nil {
				return nil, err
			}
		}
		if err = t.Protect(ctx, s.Name, r.DestNodeID, "transfer", false); err != nil {
			return nil, err
		}
	}
	if !stale {
		if err = t.Prune(ctx); err != nil {
			result.PruneError = err.Error()
		}
	}
	return result, nil
}

func newestCommonSnapshot(source, received []BackupSnapshot) int {
	base := -1
	for i, s := range source {
		for _, d := range received {
			if s.GUID == d.GUID {
				base = i
			}
		}
	}
	return base
}

var ErrInvalidResumeToken = errors.New("invalid resume token")
