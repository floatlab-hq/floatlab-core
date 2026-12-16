package compose

import (
	"cmp"
	"slices"
)

// StackExtension holds the x-fl-stack top-level Compose extension.
type StackExtension struct {
	Network  PrivateNetwork        `json:"network,omitempty"`
	Nodes    map[string]NodePolicy `json:"nodes"`
	Failover FailoverConfig        `json:"failover"`
	Storage  StorageConfig         `json:"storage"`
}

type NodePolicy struct {
	Type      string `json:"type"`
	Snapshots string `json:"snapshots,omitempty"`
	Priority  *int   `json:"priority,omitempty"`
}

func (s StackExtension) NodeName(role string) string {
	names := s.NodeNames(role)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// NodeNames orders explicit priorities first, with name order for legacy entries.
func (s StackExtension) NodeNames(role string) []string {
	var names []string
	for name, node := range s.Nodes {
		if node.Type == role {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		left, right := s.Nodes[a].Priority, s.Nodes[b].Priority
		switch {
		case left == nil && right != nil:
			return 1
		case left != nil && right == nil:
			return -1
		case left != nil && right != nil && *left != *right:
			return cmp.Compare(*left, *right)
		default:
			return cmp.Compare(a, b)
		}
	})
	return names
}

type FailoverConfig struct {
	Mode             string `json:"mode"`
	AutoTriggerAfter string `json:"auto_trigger_after,omitempty"`
}

type StorageConfig struct {
	Pool string `json:"pool"`
}

type ParsedStack struct {
	Extension   StackExtension
	ProjectName string
}
