package compose

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// MaxCatalogComposeSize is the input limit for a single catalog template.
const MaxCatalogComposeSize = 1 << 20

// ErrIncompatibleCatalogCompose identifies entries that a catalog importer should skip.
var ErrIncompatibleCatalogCompose = errors.New("incompatible catalog Compose")

// SanitizeCatalogCompose adapts a standalone, image-based Compose template for
// a fresh FloatLab workload. It uses the default project network and turns
// declared volumes into project-local directory binds. Direct references to TZ,
// PGID, and PUID use the process environment. The caller supplies the workload
// name. Incompatible input wraps ErrIncompatibleCatalogCompose and returns no output.
func SanitizeCatalogCompose(name string, source []byte) ([]byte, error) {
	return sanitizeCatalogCompose(name, source, catalogInstall)
}

// SanitizeInternalCatalogCompose keeps target ports available to peer services
// without publishing any of them on the host.
func SanitizeInternalCatalogCompose(name string, source []byte) ([]byte, error) {
	return sanitizeCatalogCompose(name, source, catalogInternal)
}

// SanitizeCatalogTemplate preserves CasaOS metadata and supported environment references.
func SanitizeCatalogTemplate(name string, source []byte) ([]byte, error) {
	return sanitizeCatalogCompose(name, source, catalogPublish)
}

type catalogMode int

const (
	catalogInstall catalogMode = iota
	catalogInternal
	catalogPublish
)

func sanitizeCatalogCompose(name string, source []byte, mode catalogMode) ([]byte, error) {
	result, err := sanitizeCatalogDocument(name, source, mode)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIncompatibleCatalogCompose, err)
	}
	return result, nil
}

func sanitizeCatalogDocument(name string, source []byte, mode catalogMode) ([]byte, error) {
	publish := mode == catalogPublish
	if len(source) > MaxCatalogComposeSize {
		return nil, errors.New("template exceeds 1 MiB")
	}
	slug, err := Slug(name)
	if err != nil {
		return nil, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(source))
	var doc, extra yaml.Node
	if err := decoder.Decode(&doc); err != nil || len(doc.Content) != 1 {
		return nil, errors.New("invalid YAML document")
	}
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("expected a single YAML document")
	}
	if err := checkCatalogYAML(doc.Content[0], 0); err != nil {
		return nil, err
	}
	var root map[string]any
	if err := doc.Decode(&root); err != nil {
		return nil, errors.New("expected a Compose mapping")
	}
	services, err := catalogMapping(root, "services")
	if err != nil {
		return nil, err
	}
	if err := checkCatalogDockerSockets(services); err != nil {
		return nil, err
	}
	if err := catalogFields(root, "name version services volumes x-casaos"); err != nil {
		return nil, err
	}
	namedVolumes, err := catalogMapping(root, "volumes")
	if err != nil {
		return nil, err
	}
	for _, key := range slices.Sorted(maps.Keys(namedVolumes)) {
		raw := namedVolumes[key]
		volume, ok := raw.(map[string]any)
		if !catalogVolumeKey.MatchString(key) || (raw != nil && (!ok || len(volume) != 0)) {
			return nil, fmt.Errorf("volumes.%s: expected an empty local volume declaration", key)
		}
	}
	if len(services) == 0 {
		return nil, errors.New("services: expected at least one service")
	}
	volumes := catalogVolumeNames{bySource: make(map[string]string), usedDirectories: make(map[string]bool)}
	publishedFields := make(map[string]map[string]any)
	for _, key := range slices.Sorted(maps.Keys(services)) {
		service, ok := services[key].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("services.%s: expected a mapping", key)
		}
		if publish {
			fields := make(map[string]any)
			for _, field := range []string{"x-casaos", "environment"} {
				if value, ok := service[field]; ok {
					fields[field] = value
				}
			}
			publishedFields[key] = fields
		}
		if err := sanitizeCatalogService(key, service, namedVolumes, volumes, publish); err != nil {
			return nil, fmt.Errorf("services.%s: %w", key, err)
		}
	}

	template := map[string]any{"name": slug, "services": services}
	result, err := yaml.Marshal(template)
	if err != nil {
		return nil, err
	}
	spec, err := ParseLifecycle(string(result), slug)
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Sorted(maps.Keys(spec.Project.Services)) {
		service := spec.Project.Services[name]
		for _, label := range slices.Sorted(maps.Keys(service.Labels)) {
			if strings.HasPrefix(label, "com.docker.compose.") || strings.HasPrefix(label, "com.floatlab.") {
				return nil, fmt.Errorf("services.%s.labels: reserved label %q", name, label)
			}
		}
		for _, port := range service.Ports {
			if port.HostIP != "" {
				return nil, fmt.Errorf("services.%s.ports: host IP bindings are unsupported", name)
			}
		}
		if mode == catalogInternal && len(service.Ports) > 0 {
			fields := services[name].(map[string]any)
			delete(fields, "ports")
			expose := service.Expose
			for _, port := range service.Ports {
				target := fmt.Sprint(port.Target)
				if port.Protocol != "" && port.Protocol != "tcp" {
					target += "/" + port.Protocol
				}
				if !slices.Contains(expose, target) {
					expose = append(expose, target)
				}
			}
			fields["expose"] = expose
		}
	}
	if mode == catalogInternal && spec.HasPorts {
		return yaml.Marshal(template)
	}
	if !publish {
		return result, nil
	}
	if metadata, ok := root["x-casaos"]; ok {
		template["x-casaos"] = metadata
	}
	for key, fields := range publishedFields {
		maps.Copy(services[key].(map[string]any), fields)
	}
	result, err = yaml.Marshal(template)
	if len(result) > MaxCatalogComposeSize {
		return nil, errors.New("published template exceeds 1 MiB")
	}
	return result, err
}

func checkCatalogYAML(node *yaml.Node, depth int) error {
	if depth > 32 {
		return errors.New("YAML nesting exceeds 32 levels")
	}
	switch node.Kind {
	case yaml.MappingNode:
		if node.Tag != "!!map" {
			return errors.New("YAML mapping tags are unsupported")
		}
		seen := make(map[string]bool)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || seen[key.Value] {
				return fmt.Errorf("line %d: expected a unique string key", key.Line)
			}
			seen[key.Value] = true
		}
	case yaml.SequenceNode:
		if node.Tag != "!!seq" {
			return errors.New("YAML sequence tags are unsupported")
		}
	case yaml.ScalarNode:
		switch node.Tag {
		case "!!str", "!!bool", "!!int", "!!float", "!!null":
		default:
			return fmt.Errorf("line %d: YAML tag %q is unsupported", node.Line, node.Tag)
		}
	default:
		return fmt.Errorf("line %d: YAML aliases are unsupported", node.Line)
	}
	for _, child := range node.Content {
		if err := checkCatalogYAML(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func sanitizeCatalogService(name string, service, namedVolumes map[string]any, volumes catalogVolumeNames, publish bool) error {
	delete(service, "container_name")
	if service["network_mode"] == "bridge" {
		delete(service, "network_mode")
	}
	if err := catalogFields(service, "image command entrypoint environment labels ports expose volumes depends_on healthcheck restart init read_only shm_size user working_dir stop_grace_period stop_signal deploy x-casaos"); err != nil {
		return err
	}
	image, _ := service["image"].(string)
	ref, err := ParseImageReference(image)
	if err != nil {
		return errors.New("image: expected a literal container image reference")
	}
	delete(service, "x-casaos")
	if raw, present := service["environment"]; present {
		environment, err := resolveCatalogEnvironment(raw, publish)
		if err != nil {
			return fmt.Errorf("environment: %w", err)
		}
		service["environment"] = environment
	}
	if err := checkCatalogServiceOptions(service); err != nil {
		return err
	}

	if raw, present := service["volumes"]; present {
		list, ok := raw.([]any)
		if !ok {
			return errors.New("volumes: expected a sequence")
		}
		targets := make(map[string]bool)
		for i, item := range list {
			mount, err := sanitizeCatalogVolume(name, path.Base(ref.Repository), item, namedVolumes, volumes)
			if err != nil {
				return fmt.Errorf("volumes[%d]: %w", i, err)
			}
			if targets[mount.target] {
				return fmt.Errorf("volumes[%d]: duplicate mount target %q", i, mount.target)
			}
			targets[mount.target] = true
			list[i] = mount.composeBind()
		}
	}
	return checkCatalogLiterals(service)
}

func resolveCatalogEnvironment(raw any, publish bool) (any, error) {
	switch env := raw.(type) {
	case map[string]any:
		resolved := maps.Clone(env)
		for name, value := range env {
			if value == nil {
				return nil, errors.New("every variable needs an explicit value")
			}
			if text, ok := value.(string); ok {
				resolved[name] = catalogEnvironmentValue(name, text, publish)
			}
		}
		return resolved, nil
	case []any:
		resolved := slices.Clone(env)
		for i, value := range env {
			item, _ := value.(string)
			name, text, found := strings.Cut(item, "=")
			if !found || name == "" {
				return nil, errors.New("every variable needs an explicit value")
			}
			resolved[i] = name + "=" + catalogEnvironmentValue(name, text, publish)
		}
		return resolved, nil
	default:
		return raw, nil
	}
}

func catalogEnvironmentValue(name, value string, publish bool) string {
	if (name == "TZ" || name == "PGID" || name == "PUID") && (value == "$"+name || value == "${"+name+"}") {
		if publish {
			// Validate with an empty string before restoring the published reference.
			return ""
		}
		return os.Getenv(name)
	}
	return value
}

func checkCatalogServiceOptions(service map[string]any) error {
	for _, option := range []struct{ key, fields string }{
		{"healthcheck", "test disable interval timeout retries start_period start_interval"},
		{"deploy", "resources"},
	} {
		if err := catalogObjectFields(service, option.key, option.fields); err != nil {
			return err
		}
	}
	if deploy, ok := service["deploy"].(map[string]any); ok {
		if err := catalogObjectFields(deploy, "resources", "limits reservations"); err != nil {
			return fmt.Errorf("deploy: %w", err)
		}
		if resources, ok := deploy["resources"].(map[string]any); ok {
			for _, kind := range []string{"limits", "reservations"} {
				if err := catalogObjectFields(resources, kind, "cpus memory"); err != nil {
					return fmt.Errorf("deploy.resources: %w", err)
				}
			}
		}
	}
	if dependencies, ok := service["depends_on"].(map[string]any); ok {
		for _, name := range slices.Sorted(maps.Keys(dependencies)) {
			if err := catalogObjectFields(dependencies, name, "condition required restart"); err != nil {
				return fmt.Errorf("depends_on: %w", err)
			}
		}
	}
	if ports, ok := service["ports"].([]any); ok {
		for i, item := range ports {
			if fields, ok := item.(map[string]any); ok {
				if err := catalogFields(fields, "target published protocol"); err != nil {
					return fmt.Errorf("ports[%d]: %w", i, err)
				}
			}
		}
	}
	return nil
}

func catalogMapping(parent map[string]any, key string) (map[string]any, error) {
	raw, present := parent[key]
	if !present {
		return nil, nil
	}
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: expected a mapping", key)
	}
	return object, nil
}

func catalogObjectFields(parent map[string]any, key, allowed string) error {
	object, err := catalogMapping(parent, key)
	if err != nil {
		return err
	}
	if err := catalogFields(object, allowed); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

func catalogFields(object map[string]any, allowed string) error {
	fields := strings.Fields(allowed)
	for _, key := range slices.Sorted(maps.Keys(object)) {
		if !slices.Contains(fields, key) {
			return fmt.Errorf("unsupported field %q", key)
		}
	}
	return nil
}

func checkCatalogLiterals(value any) error {
	switch v := value.(type) {
	case string:
		if strings.Contains(v, "$") {
			return errors.New("variable interpolation is unsupported")
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			if strings.Contains(key, "$") {
				return errors.New("variable interpolation in mapping keys is unsupported")
			}
			if err := checkCatalogLiterals(v[key]); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
		}
	case []any:
		for i, item := range v {
			if err := checkCatalogLiterals(item); err != nil {
				return fmt.Errorf("item %d: %w", i, err)
			}
		}
	}
	return nil
}
