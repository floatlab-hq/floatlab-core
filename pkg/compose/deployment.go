package compose

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/docker/go-connections/nat"
	"gopkg.in/yaml.v3"
)

// ValidateSingleFile rejects dependencies that would load another Compose document.
func ValidateSingleFile(source string) error {
	var project struct {
		Include  any `yaml:"include"`
		Services map[string]struct {
			Extends any `yaml:"extends"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(source), &project); err != nil {
		return fmt.Errorf("compose: %w", err)
	}
	if project.Include != nil {
		return fmt.Errorf("compose: include requires additional Compose files")
	}
	for name, service := range project.Services {
		if fields, ok := service.Extends.(map[string]any); ok && fields["file"] != nil {
			return fmt.Errorf("compose: service %s extends an external Compose file", name)
		}
	}
	return nil
}

// ValidateDeployment checks the rendered model without changing host resources.
func (spec *LifecycleSpec) ValidateDeployment() error {
	switch spec.Name {
	case "system", "backups", "restores", "os":
		return fmt.Errorf("compose: stack name %q is reserved by FloatLab", spec.Name)
	}
	if len(spec.Project.Services) == 0 {
		return fmt.Errorf("compose: at least one service must be enabled")
	}
	if pool := spec.Extension.Storage.Pool; pool != "" && pool != "floatlab" {
		return fmt.Errorf("compose: managed workloads require storage pool floatlab")
	}
	published := map[string]string{}
	for name, service := range spec.Project.Services {
		for _, port := range service.Ports {
			if port.Target < 1 || port.Target > 65535 {
				return fmt.Errorf("compose: service %s has an invalid target port %d", name, port.Target)
			}
			protocol := strings.ToLower(port.Protocol)
			if protocol == "" {
				protocol = "tcp"
			}
			if protocol != "tcp" && protocol != "udp" && protocol != "sctp" {
				return fmt.Errorf("compose: service %s uses invalid port protocol %q", name, port.Protocol)
			}
			if port.Published == "" {
				continue
			}
			start, end, err := nat.ParsePortRange(port.Published)
			if err != nil {
				return fmt.Errorf("compose: service %s published port: %w", name, err)
			}
			// Ranges let Docker pick an available port. Zero requests an ephemeral port.
			if start != end || start == 0 {
				continue
			}
			key := fmt.Sprintf("%d/%s", start, protocol)
			if prior, exists := published[key]; exists {
				return fmt.Errorf("compose: services %s and %s publish %s on the same stack address", prior, name, key)
			}
			published[key] = name
		}
	}
	if _, err := spec.PrivatePorts(); err != nil {
		return err
	}
	source, err := spec.runtimeYAML("192.0.2.1")
	if err != nil {
		return err
	}
	_, err = loadProject(source, spec.Name, filepath.Join("/floatlab", spec.Name), true)
	return err
}
