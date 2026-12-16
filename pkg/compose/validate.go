package compose

import (
	"fmt"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/pkg/store"
)

var validCompression = map[string]bool{
	"none": true, "lz4": true, "gzip": true, "zstd": true,
}

func Validate(ps *ParsedStack) error {
	return ps.Extension.validate()
}

func (s StackExtension) validate() error {
	if err := s.Network.validate(); err != nil {
		return err
	}
	primary := 0
	priorities := map[string]map[int]string{"secondary": {}, "backup": {}}
	for name, node := range s.Nodes {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("compose: x-fl-stack.nodes requires nonempty node names")
		}
		switch node.Type {
		case "primary":
			primary++
		case "secondary", "backup":
		default:
			return fmt.Errorf("compose: node %q type must be primary, secondary, or backup", name)
		}
		if node.Priority != nil {
			if node.Type == "primary" || *node.Priority < 1 {
				return fmt.Errorf("compose: node %q priority must be a positive integer on a secondary or backup", name)
			}
			if prior, exists := priorities[node.Type][*node.Priority]; exists {
				return fmt.Errorf("compose: %s nodes %q and %q have the same priority", node.Type, prior, name)
			}
			priorities[node.Type][*node.Priority] = name
		}
		if _, err := store.ParseSnapshotPolicy(node.Snapshots); err != nil {
			return fmt.Errorf("compose: node %q snapshots: %w", name, err)
		}
	}
	if primary != 1 {
		return fmt.Errorf("compose: x-fl-stack.nodes requires one primary")
	}
	if s.Failover.Mode != "" && s.Failover.Mode != "manual" && s.Failover.Mode != "auto" {
		return fmt.Errorf("compose: failover.mode must be manual or auto")
	}
	if s.Failover.AutoTriggerAfter != "" {
		if delay, err := time.ParseDuration(s.Failover.AutoTriggerAfter); err != nil || delay <= 0 {
			return fmt.Errorf("compose: failover.auto_trigger_after must be a positive duration")
		}
	}
	return nil
}

func DatasetPath(pool, stackName string) string {
	return pool + "/" + stackName
}
