package compose

import (
	"fmt"
	"io"
	"maps"
	"net"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/floatlab/floatlab-core/pkg/store"
	"gopkg.in/yaml.v3"
)

const DefaultHealthTimeout = 2 * time.Minute

var (
	slugPattern    = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	zfsSizePattern = regexp.MustCompile(`^[1-9][0-9]*([KMGTPE]i?B?|[kmgtpe])?$`)
)

type LifecycleSpec struct {
	Extension       StackExtension
	Name            string
	NetworkPool     string
	HealthTimeout   time.Duration
	Alerts          []LifecycleAlert
	Mounts          map[string]Mount
	HasPorts        bool
	Project         *types.Project
	OneShotServices map[string]int
}

type LifecycleAlert struct {
	Name, Metric, Service, Mount, Comparator, Duration, Severity, Message string
	Threshold                                                             float64
}

type Mount struct {
	Dataset, Source, Target, Type, RecordSize, Compression, Quota string
	Snapshots                                                     []store.RetentionTier
	Backups                                                       []BackupTarget
}

type BackupTarget struct {
	Node     string
	Schedule string
}

func Slug(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	name = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(name, "-")
	name = strings.Trim(name, "-")
	if name == "" || len(name) > 63 || !slugPattern.MatchString(name) {
		return "", fmt.Errorf("compose: invalid stack name")
	}
	return name, nil
}

func ParseLifecycle(source, requestedName string) (*LifecycleSpec, error) {
	return ParseLifecycleAt(source, requestedName, filepath.Join("/floatlab", requestedName))
}

// ParseLifecycleAt validates a project while resolving its local references from workingDir.
func ParseLifecycleAt(source, requestedName, workingDir string) (*LifecycleSpec, error) {
	slug, err := Slug(requestedName)
	if err != nil {
		return nil, err
	}
	project, err := loadProjectAt(source, slug, workingDir)
	if err != nil {
		return nil, err
	}
	if project.Name != slug {
		return nil, fmt.Errorf("compose: name must be %q", slug)
	}
	extension, err := decodeStackExtension(project.Extensions[stackExtKey])
	if err != nil {
		return nil, err
	}
	spec := &LifecycleSpec{Extension: extension, Name: slug, HealthTimeout: DefaultHealthTimeout, Mounts: map[string]Mount{}, Project: project}
	if value, ok := project.Extensions["x-fl-network-pool"].(string); ok {
		spec.NetworkPool = value
	}
	if value, ok := project.Extensions["x-fl-health-timeout"].(string); ok && value != "" {
		spec.HealthTimeout, err = time.ParseDuration(value)
		if err != nil || spec.HealthTimeout <= 0 {
			return nil, fmt.Errorf("compose: invalid x-fl-health-timeout")
		}
	}
	if err := decodeExtension(project.Extensions["x-fl-alert-rules"], &spec.Alerts); err != nil {
		return nil, fmt.Errorf("compose: x-fl-alert-rules: %w", err)
	}
	if err := validateAlerts(spec.Alerts); err != nil {
		return nil, err
	}
	spec.OneShotServices, err = oneShotServices(project)
	if err != nil {
		return nil, err
	}
	for serviceName, service := range project.Services {
		if _, present := service.Extensions["x-fl-volumes"]; present {
			return nil, fmt.Errorf("compose: service %s: x-fl-volumes has been removed", serviceName)
		}
		policy, set := service.Extensions[UpgradePolicyKey]
		value, _ := policy.(string)
		if set && !validUpgradePolicy(value) {
			return nil, fmt.Errorf("compose: service %s: %s must be disabled, patch, minor, or major", serviceName, UpgradePolicyKey)
		}
		if service.NetworkMode == "host" {
			return nil, fmt.Errorf("compose: service %s uses forbidden network_mode host", serviceName)
		}
		if len(service.Ports) > 0 {
			spec.HasPorts = true
		}
		for _, volume := range service.Volumes {
			for _, key := range []string{"x-fl-snapshots", "x-fl-backups"} {
				if _, present := volume.Extensions[key]; present {
					return nil, fmt.Errorf("compose: service %s mount %s: %s has been removed", serviceName, volume.Target, key)
				}
			}
			if volume.ReadOnly || volume.Type == "tmpfs" {
				continue
			}
			if volume.Type == "volume" && bool(project.Volumes[volume.Source].External) {
				return nil, fmt.Errorf("compose: service %s uses writable external volume %s", serviceName, volume.Source)
			}
			mount, err := lifecycleMount(slug, workingDir, volume)
			if err == nil {
				err = applyMountPolicy(&mount, volume.Extensions["x-fl-snapshot"], extension)
			}
			if err != nil {
				return nil, fmt.Errorf("compose: service %s mount %s: %w", serviceName, volume.Target, err)
			}
			if prior, exists := spec.Mounts[mount.Dataset]; exists && !reflect.DeepEqual(prior, mount) {
				return nil, fmt.Errorf("compose: conflicting options for shared mount %s", mount.Source)
			}
			spec.Mounts[mount.Dataset] = mount
		}
	}
	return spec, nil
}

// ReadOneShotServices reads the readiness policy from a rendered Compose file.
func ReadOneShotServices(source string) (map[string]int, error) {
	if source == "" {
		return nil, nil
	}
	project, err := loadProjectAt(source, "floatlab", "/")
	if err != nil {
		return nil, err
	}
	return oneShotServices(project)
}

func oneShotServices(project *types.Project) (map[string]int, error) {
	oneShots := map[string]int{}
	for name, service := range project.Services {
		if raw, present := service.Extensions["x-fl-one-shot"]; present {
			value, ok := raw.(bool)
			if !ok {
				return nil, fmt.Errorf("compose: service %s x-fl-one-shot must be a boolean", name)
			}
			if replicas := service.GetScale(); value && replicas > 0 {
				oneShots[name] = replicas
			}
		}
		for dependencyName, dependency := range service.DependsOn {
			if target, present := project.Services[dependencyName]; present && dependency.Condition == types.ServiceConditionCompletedSuccessfully {
				if replicas := target.GetScale(); replicas > 0 {
					oneShots[dependencyName] = replicas
				}
			}
		}
	}
	return oneShots, nil
}

// RuntimeYAML returns a runtime-only Compose model with managed mountpoints and port bindings.
func RuntimeYAML(source, requestedName, stackIP string) (string, error) {
	spec, err := ParseLifecycle(source, requestedName)
	if err != nil {
		return "", err
	}
	return spec.runtimeYAML(stackIP)
}

func (spec *LifecycleSpec) runtimeYAML(stackIP string) (string, error) {
	if spec.HasPorts && !validateIPv4(stackIP) {
		return "", fmt.Errorf("compose: valid stack IPv4 address is required for published ports")
	}
	project := *spec.Project
	project.Services = maps.Clone(project.Services)

	for name, service := range project.Services {
		service.Extensions = maps.Clone(service.Extensions)
		service.Volumes = slices.Clone(service.Volumes)
		service.Ports = slices.Clone(service.Ports)
		delete(service.Extensions, UpgradePolicyKey)
		delete(service.Extensions, ManagedImageKey)
		for i, volume := range service.Volumes {
			if volume.ReadOnly || volume.Type == "tmpfs" {
				continue
			}
			mount, err := lifecycleMount(spec.Name, filepath.Join("/floatlab", spec.Name), volume)
			if err != nil {
				return "", err
			}
			service.Volumes[i].Type = "bind"
			service.Volumes[i].Source = "/" + mount.Dataset
		}
		if len(service.Ports) > 0 {
			for i := range service.Ports {
				service.Ports[i].HostIP = stackIP
			}
		}
		project.Services[name] = service
	}
	data, err := marshalResolvedProject(&project)
	if err != nil {
		return "", fmt.Errorf("compose: marshal runtime project: %w", err)
	}
	return string(data), nil
}

func CanonicalSource(source, requestedName string) (string, error) {
	slug, err := Slug(requestedName)
	if err != nil {
		return "", err
	}
	var document yaml.Node
	decoder := yaml.NewDecoder(strings.NewReader(source))
	if err := decoder.Decode(&document); err != nil || len(document.Content) == 0 || document.Content[0].Kind != yaml.MappingNode {
		return "", fmt.Errorf("compose: invalid YAML document")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return "", fmt.Errorf("compose: expected exactly one YAML document")
	}
	root := document.Content[0]
	name := mappingValue(root, "name")
	if name == nil {
		root.Content = append([]*yaml.Node{{Kind: yaml.ScalarNode, Value: "name"}, {Kind: yaml.ScalarNode, Value: slug}}, root.Content...)
	} else if name.Value != slug {
		return "", fmt.Errorf("compose: name must be %q", slug)
	} else {
		return source, nil
	}
	data, err := yaml.Marshal(&document)
	return string(data), err
}

func lifecycleMount(stack, workingDir string, volume types.ServiceVolumeConfig) (Mount, error) {
	if volume.Type == "volume" {
		if definition, ok := volume.Extensions["external"].(bool); ok && definition {
			return Mount{}, fmt.Errorf("writable external volumes are forbidden")
		}
	} else if volume.Type == "bind" {
		if filepath.IsAbs(volume.Source) {
			relative, err := filepath.Rel(workingDir, volume.Source)
			if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return Mount{}, fmt.Errorf("writable absolute binds are forbidden")
			}
			volume.Source = relative
		}
		clean := filepath.Clean(volume.Source)
		if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return Mount{}, fmt.Errorf("bind source escapes project")
		}
	} else {
		return Mount{}, fmt.Errorf("unsupported writable mount type %q", volume.Type)
	}
	base := filepath.Base(filepath.Clean(volume.Source))
	if base == "." || base == "" || base == string(filepath.Separator) || base == ProjectStateDir {
		return Mount{}, fmt.Errorf("invalid mount source")
	}
	m := Mount{Dataset: "floatlab/" + stack + "/" + base, Source: volume.Source, Target: volume.Target, Type: volume.Type, RecordSize: "32K", Compression: "lz4"}
	if err := decodeString(volume.Extensions, "x-fl-recordsize", &m.RecordSize); err != nil {
		return Mount{}, err
	}
	if err := decodeString(volume.Extensions, "x-fl-compression", &m.Compression); err != nil {
		return Mount{}, err
	}
	if err := decodeString(volume.Extensions, "x-fl-quota", &m.Quota); err != nil {
		return Mount{}, err
	}
	if !validRecordSize(m.RecordSize) || !validCompression[strings.ToLower(m.Compression)] || (m.Quota != "" && m.Quota != "none" && !zfsSizePattern.MatchString(m.Quota)) {
		return Mount{}, fmt.Errorf("invalid ZFS properties")
	}
	return m, nil
}

func applyMountPolicy(mount *Mount, override any, extension StackExtension) error {
	primary := extension.NodeName("primary")
	policies := make(map[string]string, len(extension.Nodes)+1)
	for name, node := range extension.Nodes {
		policies[name] = node.Snapshots
	}
	policies[primary] = extension.Nodes[primary].Snapshots
	switch value := override.(type) {
	case nil:
	case string:
		policies[primary] = value
	case map[string]any:
		for name, raw := range value {
			if _, ok := extension.Nodes[name]; !ok {
				return fmt.Errorf("x-fl-snapshot: unknown node %q", name)
			}
			schedule, ok := raw.(string)
			if !ok {
				return fmt.Errorf("x-fl-snapshot: schedule for %q must be a string", name)
			}
			policies[name] = schedule
		}
	default:
		return fmt.Errorf("x-fl-snapshot must be a schedule string or a mapping of node names to schedules")
	}
	for _, name := range slices.Sorted(maps.Keys(policies)) {
		tiers, err := store.ParseSnapshotPolicy(policies[name])
		if err != nil {
			return fmt.Errorf("x-fl-snapshot for %q: %w", name, err)
		}
		if name == primary {
			mount.Snapshots = tiers
		} else if len(tiers) > 0 {
			mount.Backups = append(mount.Backups, BackupTarget{Node: name, Schedule: policies[name]})
		}
	}
	return nil
}

func validRecordSize(value string) bool {
	value = strings.ToUpper(value)
	for _, allowed := range []string{"4K", "8K", "16K", "32K", "64K", "128K", "256K", "512K", "1M"} {
		if value == allowed {
			return true
		}
	}
	return false
}

func validateAlerts(alerts []LifecycleAlert) error {
	seen := map[string]bool{}
	metrics := map[string]bool{"container_cpu_percent": true, "container_memory_percent": true, "container_restart_count": true, "managed_volume_used_percent": true, "managed_volume_free_bytes": true}
	comparators := map[string]bool{"gt": true, "gte": true, "lt": true, "lte": true, "eq": true}
	for _, alert := range alerts {
		if alert.Name == "" || seen[alert.Name] || !metrics[alert.Metric] || !comparators[alert.Comparator] {
			return fmt.Errorf("compose: invalid or duplicate alert rule %q", alert.Name)
		}
		seen[alert.Name] = true
		if duration, err := time.ParseDuration(alert.Duration); err != nil || duration <= 0 || alert.Severity == "" || alert.Message == "" {
			return fmt.Errorf("compose: invalid alert rule %q", alert.Name)
		}
	}
	return nil
}

func decodeExtension(value any, target any) error {
	if value == nil {
		return nil
	}
	data, err := yaml.Marshal(value)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(data, target)
}

func decodeString(values map[string]any, key string, target *string) error {
	value, ok := values[key]
	if !ok {
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return fmt.Errorf("%s must be a string", key)
	}
	*target = text
	return nil
}

func validateIPv4(value string) bool {
	return net.ParseIP(value) != nil && strings.Contains(value, ".")
}
