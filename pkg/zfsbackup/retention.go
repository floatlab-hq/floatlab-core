package zfsbackup

import (
	"fmt"
	"strings"
	"time"
)

const HoldTargetsProperty = "floatlab:hold-targets"
const TransferTargetsProperty = "floatlab:transfer-targets"

// PruneCandidates checks all advertised protections before any deletion.
// Recheck actual holds and clones at deletion time.
func PruneCandidates(dataset string, snaps []SnapshotInfo, tiers []RetentionTier, now time.Time) ([]SnapshotInfo, error) {
	var result []SnapshotInfo
	keep, err := RetainedSnapshots(snaps, tiers, now)
	if err != nil {
		return nil, err
	}
	for _, s := range snaps {
		if s.Dataset != dataset || !IsAutomatedSnapshot(s.Name) {
			continue
		}
		metadata := map[string]bool{}
		for _, node := range s.HoldTargets {
			metadata["floatlab:hold:"+node] = true
		}
		for _, node := range s.TransferTargets {
			metadata["floatlab:transfer:"+node] = true
		}
		actual := map[string]bool{}
		for _, tag := range s.Holds {
			actual[tag] = true
			if (strings.HasPrefix(tag, "floatlab:hold:") || strings.HasPrefix(tag, "floatlab:transfer:")) && !metadata[tag] {
				return nil, fmt.Errorf("snapshot protection requires reconciliation: %s@%s", dataset, s.Name)
			}
		}
		for tag := range metadata {
			if !actual[tag] {
				return nil, fmt.Errorf("snapshot protection requires reconciliation: %s@%s", dataset, s.Name)
			}
		}
		if keep[s.Dataset+"@"+s.Name] {
			continue
		}

		if len(actual) == 0 && len(metadata) == 0 {
			result = append(result, s)
		}
	}
	return result, nil
}
