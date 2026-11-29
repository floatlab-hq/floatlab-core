package compose

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

var catalogVolumeKey = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
var catalogVolumeName = regexp.MustCompile(`^vol-[a-z0-9][a-z0-9-]{0,62}-[a-f0-9]{16}$`)

type catalogVolume struct {
	kind, source, target string
	readOnly             bool
}

func sanitizeCatalogVolume(service string, raw any, namedVolumes map[string]any, volumes map[string]string) (map[string]any, error) {
	volume, err := parseCatalogVolume(raw)
	if err != nil {
		return nil, err
	}
	if !path.IsAbs(volume.target) || invalidCatalogPath(volume.target) {
		return nil, errors.New("expected a literal, absolute container mount target")
	}
	target := path.Clean(volume.target)
	if reservedCatalogPath(target, "/proc", "/sys", "/dev") {
		return nil, errors.New("system and socket mount targets are unsupported")
	}

	var identity, label, local string
	switch {
	case volume.kind == "volume" && volume.source == "":
		identity = "anonymous:" + service + ":" + target
		label = path.Base(target)
	case volume.kind == "volume":
		if _, declared := namedVolumes[volume.source]; !declared {
			return nil, errors.New("named volume must have an empty local declaration")
		}
		identity = "named:" + volume.source
		label = volume.source
	default:
		source := catalogAppDataPath(volume.source)
		if (!path.IsAbs(source) && !strings.HasPrefix(source, "./")) || invalidCatalogPath(source) {
			return nil, errors.New("expected a literal absolute path or a project-relative bind source")
		}
		clean := path.Clean(source)
		if reservedCatalogPath(clean, "/proc", "/sys", "/dev", "/run", "/var/run", "/etc", "/boot", "/usr", "/var/lib/docker", "/var/lib/containerd") {
			return nil, errors.New("system and socket bind sources are unsupported")
		}
		if strings.HasPrefix(source, "./") && catalogVolumeName.MatchString(clean) {
			local = clean
		}
		identity = "bind:" + clean
		label = path.Base(clean)
	}
	if local == "" {
		slug, err := Slug(label)
		if err != nil {
			slug = "data"
		}
		digest := sha256.Sum256([]byte(identity))
		local = fmt.Sprintf("vol-%s-%x", slug, digest[:8])
	}
	if previous, found := volumes[local]; found && previous != identity {
		return nil, errors.New("mount sources resolve to the same project directory")
	}
	volumes[local] = identity
	result := map[string]any{
		"type": "bind", "source": "./" + local, "target": target,
		"bind": map[string]any{"create_host_path": true},
	}
	if volume.readOnly {
		result["read_only"] = true
	}
	return result, nil
}

func parseCatalogVolume(raw any) (catalogVolume, error) {
	switch value := raw.(type) {
	case string:
		parts := strings.Split(value, ":")
		if len(parts) == 1 {
			return catalogVolume{kind: "volume", target: parts[0]}, nil
		}
		if len(parts) > 3 || parts[0] == "" {
			return catalogVolume{}, errors.New("invalid short mount syntax")
		}
		volume := catalogVolume{kind: "volume", source: parts[0], target: parts[1]}
		if strings.HasPrefix(volume.source, "/") || strings.HasPrefix(volume.source, ".") {
			volume.kind = "bind"
		}
		if len(parts) == 3 {
			switch parts[2] {
			case "rw":
			case "ro":
				volume.readOnly = true
			default:
				return catalogVolume{}, errors.New("short mount options must be ro or rw")
			}
		}
		return volume, nil
	case map[string]any:
		if err := catalogFields(value, "type source target read_only bind volume"); err != nil {
			return catalogVolume{}, err
		}
		volume := catalogVolume{}
		volume.kind, _ = value["type"].(string)
		volume.target, _ = value["target"].(string)
		if raw, present := value["source"]; present {
			var ok bool
			if volume.source, ok = raw.(string); !ok || volume.source == "" {
				return catalogVolume{}, errors.New("source: expected a nonempty string")
			}
		}
		if raw, present := value["read_only"]; present {
			var ok bool
			if volume.readOnly, ok = raw.(bool); !ok {
				return catalogVolume{}, errors.New("read_only: expected a boolean")
			}
		}
		switch volume.kind {
		case "bind":
			if _, present := value["volume"]; present {
				return catalogVolume{}, errors.New("volume options are unsupported on a bind")
			}
			if err := catalogObjectFields(value, "bind", "create_host_path"); err != nil {
				return catalogVolume{}, err
			}
			if options, ok := value["bind"].(map[string]any); ok {
				if create, present := options["create_host_path"]; present && create != true {
					return catalogVolume{}, errors.New("bind.create_host_path must be true for a fresh workload")
				}
			}
		case "volume":
			if _, present := value["bind"]; present {
				return catalogVolume{}, errors.New("bind options are unsupported on a named volume")
			}
			if err := catalogObjectFields(value, "volume", "nocopy"); err != nil {
				return catalogVolume{}, err
			}
			if options, ok := value["volume"].(map[string]any); ok {
				if nocopy, present := options["nocopy"]; present && nocopy != true {
					return catalogVolume{}, errors.New("volume.nocopy must be true when specified")
				}
			}
		default:
			return catalogVolume{}, errors.New("mount type must be bind or volume")
		}
		return volume, nil
	default:
		return catalogVolume{}, errors.New("expected a mount string or mapping")
	}
}

func catalogAppDataPath(source string) string {
	for _, appID := range []string{"/DATA/AppData/$AppID", "/DATA/AppData/${AppID}"} {
		if source == appID || strings.HasPrefix(source, appID+"/") {
			return "/DATA/AppData/catalog-app" + strings.TrimPrefix(source, appID)
		}
	}
	return source
}

func invalidCatalogPath(value string) bool {
	return path.Clean(value) == "." || path.Clean(value) == "/" ||
		strings.ContainsAny(value, "$\\\x00\r\n") || slices.Contains(strings.Split(value, "/"), "..")
}

func reservedCatalogPath(value string, roots ...string) bool {
	if strings.HasSuffix(strings.ToLower(path.Base(value)), ".sock") {
		return true
	}
	for _, root := range roots {
		if value == root || strings.HasPrefix(value, root+"/") {
			return true
		}
	}
	return false
}
