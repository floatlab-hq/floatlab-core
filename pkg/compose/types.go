package compose

// StackExtension holds the x-fl-stack top-level Compose extension.
type StackExtension struct {
	Nodes    map[string]NodePolicy `json:"nodes"`
	Failover FailoverConfig        `json:"failover"`
	Storage  StorageConfig         `json:"storage"`
}

type NodePolicy struct {
	Type      string `json:"type"`
	Snapshots string `json:"snapshots,omitempty"`
}

func (s StackExtension) NodeName(role string) string {
	for name, node := range s.Nodes {
		if node.Type == role {
			return name
		}
	}
	return ""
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
