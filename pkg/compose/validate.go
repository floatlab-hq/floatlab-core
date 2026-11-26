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
	primary, secondary := 0, 0
	for name, node := range s.Nodes {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("compose: x-fl-stack.nodes requires nonempty node names")
		}
		switch node.Type {
		case "primary":
			primary++
		case "secondary":
			secondary++
		case "backup":
		default:
			return fmt.Errorf("compose: node %q type must be primary, secondary, or backup", name)
		}
		if _, err := store.ParseSnapshotPolicy(node.Snapshots); err != nil {
			return fmt.Errorf("compose: node %q snapshots: %w", name, err)
		}
	}
	if primary != 1 || secondary > 1 {
		return fmt.Errorf("compose: x-fl-stack.nodes requires one primary and at most one secondary")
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
