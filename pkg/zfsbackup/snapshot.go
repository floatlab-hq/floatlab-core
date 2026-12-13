package zfsbackup

import (
	"fmt"
	"strings"
	"time"
)

// Snapshot name format constants per the FloatLab naming convention.
const (
	PrefixUser        = "user"
	PrefixScheduled   = "flsnap"
	PrefixReplication = "fsrepl"
)

// SnapshotType classifies a snapshot by its name prefix.
type SnapshotType string

const (
	SnapshotTypeUser        SnapshotType = "user"
	SnapshotTypeScheduled   SnapshotType = "scheduled"
	SnapshotTypeReplication SnapshotType = "replication"
)

// UserSnapshotName returns a name for a user-created snapshot.
// Format: user-YYYYMMDD-HHMMSS-<label>
func UserSnapshotName(label string) string {
	return manualName(time.Now(), label)
}
func manualName(now time.Time, label string) string {
	return fmt.Sprintf("%s-%s-%s", PrefixUser, now.UTC().Format("20060102-150405"), label)
}

// ClassifySnapshot returns the type of snapshot from its name.
func ClassifySnapshot(name string) SnapshotType {
	switch {
	case IsAutomatedSnapshot(name):
		return SnapshotTypeScheduled
	case strings.HasPrefix(name, PrefixUser+"-"):
		return SnapshotTypeUser
	case strings.HasPrefix(name, PrefixScheduled+"-"):
		return SnapshotTypeScheduled
	case strings.HasPrefix(name, PrefixReplication+"-"):
		return SnapshotTypeReplication
	default:
		return SnapshotTypeUser
	}
}

type SnapshotInfo struct {
	Cloned          bool     `json:"-"`
	Purpose         string   `json:"purpose,omitempty"`
	OperationID     string   `json:"operation_id,omitempty"`
	HoldTargets     []string `json:"hold_targets,omitempty"`
	TransferTargets []string `json:"transfer_targets,omitempty"`
	Holds           []string `json:"holds,omitempty"`
	CreateTXG       int64
	Name            string
	Dataset         string
	Used            int64
	CreatedAt       string
}
