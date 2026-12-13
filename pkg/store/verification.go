package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

type ReplicaProperties struct {
	DestGUID     string `json:"dest_guid"`
	Readonly     bool   `json:"readonly"`
	Mountpoint   string `json:"mountpoint"`
	BackupSource string `json:"backup_source"`
}

func validVerificationDataset(dataset string) bool {
	parts := strings.Split(dataset, "/")
	return len(parts) == 3 && parts[0] == "floatlab" && parts[1] != "system" && parts[1] != "backups" && parts[1] != "restores" && validBackupDataset(dataset)
}

// HeldSnapshot checks actual ZFS holds, independent of the descriptive metadata.
func HeldSnapshot(ctx context.Context, dataset, dest string) (BackupSnapshot, error) {
	if !validVerificationDataset(dataset) || !backupID.MatchString(dest) {
		return BackupSnapshot{}, errors.New("invalid backup target")
	}
	unlock, err := lockBackupDatasetContext(ctx, dataset)
	if err != nil {
		return BackupSnapshot{}, err
	}
	defer unlock()
	return heldSnapshotLocked(ctx, dataset, dest)
}

func heldSnapshotLocked(ctx context.Context, dataset, dest string) (BackupSnapshot, error) {
	listing, err := run(ctx, "zfs", "list", "-H", "-p", "-t", "snapshot", "-o", "name,guid,userrefs", "-S", "createtxg", "-d", "1", dataset)
	if err != nil {
		return BackupSnapshot{}, err
	}
	for _, line := range strings.Split(listing, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] == "0" || !strings.HasPrefix(f[0], dataset+"@") {
			continue
		}
		name := strings.TrimPrefix(f[0], dataset+"@")
		if !IsAutomatedSnapshot(name) {
			continue
		}
		tags, err := snapshotHolds(ctx, f[0])
		if err != nil {
			return BackupSnapshot{}, err
		}
		if tags["floatlab:hold:"+dest] {
			if _, err := strconv.ParseUint(f[1], 10, 64); err != nil {
				return BackupSnapshot{}, err
			}
			return BackupSnapshot{Name: name, GUID: f[1]}, nil
		}
	}
	return BackupSnapshot{}, nil
}

// InspectReplica derives the only permitted destination from the source identity.
func InspectReplica(ctx context.Context, source, dataset, snapshot string) (ReplicaProperties, error) {
	if !validVerificationDataset(dataset) || !backupID.MatchString(source) || !IsAutomatedSnapshot(snapshot) {
		return ReplicaProperties{}, errors.New("invalid backup identity")
	}
	backup := BackupDataset(source, dataset)
	unlock, err := lockBackupDatasetContext(ctx, backup)
	if err != nil {
		return ReplicaProperties{}, err
	}
	defer unlock()
	return inspectReplicaLocked(ctx, backup, snapshot)
}

func inspectReplicaLocked(ctx context.Context, backup, snapshot string) (ReplicaProperties, error) {
	var result ReplicaProperties
	properties, err := run(ctx, "zfs", "get", "-H", "-o", "property,value,source", "readonly,mountpoint,floatlab:backup-source", backup)
	if err != nil {
		return result, err
	}
	for _, line := range strings.Split(properties, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			continue
		}
		switch fields[0] {
		case "readonly":
			result.Readonly = fields[1] == "on"
		case "mountpoint":
			result.Mountpoint = fields[1]
		case "floatlab:backup-source":
			if fields[2] == "local" && backupID.MatchString(fields[1]) {
				result.BackupSource = fields[1]
			}
		}
	}
	snaps, err := readBackupSnapshots(ctx, backup)
	if err != nil {
		return result, err
	}
	for _, snap := range snaps {
		if snap.Name == snapshot {
			result.DestGUID = snap.GUID
			break
		}
	}
	return result, nil
}
