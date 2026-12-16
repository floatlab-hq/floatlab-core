package compose

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// MoveSource promotes the destination and optionally makes the departing primary secondary.
func MoveSource(source, destination, original, networkPool string) (string, error) {
	var project map[string]any
	if err := yaml.Unmarshal([]byte(source), &project); err != nil {
		return "", err
	}
	if project == nil {
		return "", fmt.Errorf("compose: invalid move source")
	}
	_, policy, err := ReadStackExtension(source)
	if err != nil {
		return "", err
	}
	rewriteStackNodes(project, policy, destination, original, false)
	if networkPool != "" {
		project["x-fl-network-pool"] = networkPool
	}
	raw, err := yaml.Marshal(project)
	return string(raw), err
}

func rewriteStackNodes(project map[string]any, policy StackExtension, destination, original string, isolated bool) {
	extension, _ := project[stackExtKey].(map[string]any)
	if extension == nil {
		extension = map[string]any{}
		project[stackExtKey] = extension
	}
	oldPrimary := policy.NodeName("primary")
	nodes := map[string]any{}
	if !isolated {
		for _, role := range []string{"secondary", "backup"} {
			ordered := policy.NodeNames(role)
			if role == "secondary" && original != "" {
				ordered = append([]string{original}, ordered...)
			}
			priority := 0
			for _, name := range ordered {
				if name == destination || nodes[name] != nil {
					continue
				}
				priority++
				nodes[name] = map[string]any{"type": role, "snapshots": policy.Nodes[name].Snapshots, "priority": priority}
			}
		}
	}
	primary, found := policy.Nodes[destination]
	if isolated || !found {
		primary = policy.Nodes[oldPrimary]
	}
	nodes[destination] = map[string]any{"type": "primary", "snapshots": primary.Snapshots}
	extension["nodes"] = nodes
	if isolated {
		delete(extension, "failover")
		delete(extension, "network")
	}
	services, _ := project["services"].(map[string]any)
	for _, raw := range services {
		service, _ := raw.(map[string]any)
		volumes, _ := service["volumes"].([]any)
		for _, raw := range volumes {
			mount, _ := raw.(map[string]any)
			overrides, ok := mount["x-fl-snapshot"].(map[string]any)
			if !ok {
				continue
			}
			if isolated || !found {
				if schedule, exists := overrides[oldPrimary]; exists {
					overrides[destination] = schedule
				}
			}
			for name := range overrides {
				if nodes[name] == nil {
					delete(overrides, name)
				}
			}
		}
	}
}
