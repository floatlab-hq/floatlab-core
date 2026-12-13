package store

import (
	"fmt"
	"time"

	"github.com/floatlab/floatlab-core/pkg/zfsbackup"
)

type SnapshotType = zfsbackup.SnapshotType
type SnapshotInfo = zfsbackup.SnapshotInfo
type RetentionTier = zfsbackup.RetentionTier

const (
	PrefixUser              = zfsbackup.PrefixUser
	PrefixScheduled         = zfsbackup.PrefixScheduled
	PrefixReplication       = zfsbackup.PrefixReplication
	SnapshotTypeUser        = zfsbackup.SnapshotTypeUser
	SnapshotTypeScheduled   = zfsbackup.SnapshotTypeScheduled
	SnapshotTypeReplication = zfsbackup.SnapshotTypeReplication
)

func UserSnapshotName(label string) string              { return zfsbackup.UserSnapshotName(label) }
func ClassifySnapshot(name string) SnapshotType         { return zfsbackup.ClassifySnapshot(name) }
func IsAutomatedSnapshot(name string) bool              { return zfsbackup.IsAutomatedSnapshot(name) }
func AutomatedSnapshotName(t time.Time) (string, error) { return zfsbackup.AutomatedSnapshotName(t) }
func EncodeSnapshotTimestamp(t time.Time) (string, error) {
	return zfsbackup.EncodeSnapshotTimestamp(t)
}
func DecodeSnapshotTimestamp(s string) (time.Time, error) {
	return zfsbackup.DecodeSnapshotTimestamp(s)
}
func ParseSnapshotPolicy(policy string) ([]RetentionTier, error) {
	return zfsbackup.ParseSnapshotPolicy(policy)
}
func SnapshotDue(now time.Time, interval string) bool { return zfsbackup.SnapshotDue(now, interval) }
func RetainedSnapshots(snaps []SnapshotInfo, tiers []RetentionTier, now time.Time) (map[string]bool, error) {
	return zfsbackup.RetainedSnapshots(snaps, tiers, now)
}

// DatasetPath returns the canonical ZFS dataset path for a stack.
// Volume structure: floatlab/<stack-name>/<service>/<volume-name>
func DatasetPath(pool, stackName string) string {
	return fmt.Sprintf("%s/%s", pool, stackName)
}

func VolumeDatasetPath(pool, stackName, service, volume string) string {
	return fmt.Sprintf("%s/%s/%s/%s", pool, stackName, service, volume)
}
