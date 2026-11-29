package compose

import (
	"archive/tar"
	"bufio"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	bzipwriter "github.com/dsnet/compress/bzip2"
	"github.com/klauspost/compress/zstd"
	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"
)

const StackArchiveMetadataFile = "floatlab-meta.toml"

// Archive bounds are checked on expanded data, independently of HTTP upload size.
const MaxStackArchiveBytes int64 = 1 << 40
const maxArchiveConfigBytes = 4 << 20

type StackArchiveMetadata struct {
	FormatVersion int       `toml:"format_version"`
	ExportedAt    time.Time `toml:"exported_at"`
	StackID       string    `toml:"stack_id"`
	StackName     string    `toml:"stack_name"`
	SourceNode    string    `toml:"source_node"`
	SourceDataset string    `toml:"source_dataset"`
	NetworkPool   string    `toml:"network_pool,omitempty"`
	Addresses     []string  `toml:"network_addresses,omitempty"`
}

type archiveContextReader struct {
	context.Context
	io.Reader
}

func (reader archiveContextReader) Read(buffer []byte) (int, error) {
	if err := reader.Context.Err(); err != nil {
		return 0, err
	}
	return reader.Reader.Read(buffer)
}

func StackArchiveCompression(format string) (string, string, error) {
	switch format {
	case "", "gzip":
		return "application/gzip", ".tar.gz", nil
	case "bzip2":
		return "application/x-bzip2", ".tar.bz2", nil
	case "zstd":
		return "application/zstd", ".tar.zst", nil
	default:
		return "", "", fmt.Errorf("compression must be gzip, bzip2, or zstd")
	}
}

// WriteStackArchive excludes FloatLab's private tracking state, but includes project secrets and data.
func WriteStackArchive(ctx context.Context, output io.Writer, directory, source, format string, meta StackArchiveMetadata) error {
	if _, _, err := StackArchiveCompression(format); err != nil {
		return err
	}
	var compressed io.WriteCloser
	var err error
	switch format {
	case "bzip2":
		compressed, err = bzipwriter.NewWriter(output, nil)
	case "zstd":
		compressed, err = zstd.NewWriter(output, zstd.WithEncoderConcurrency(1))
	default:
		compressed = gzip.NewWriter(output)
	}
	if err != nil {
		return err
	}
	writer := tar.NewWriter(compressed)
	finish := func(cause error) error { return errors.Join(cause, writer.Close(), compressed.Close()) }
	meta.FormatVersion = 1
	metadata, err := toml.Marshal(meta)
	if err != nil {
		return finish(err)
	}
	for _, entry := range []struct{ name, data string }{{"docker-compose.yml", source}, {StackArchiveMetadataFile, string(metadata)}} {
		if err := writer.WriteHeader(&tar.Header{Name: entry.name, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(entry.data)), ModTime: meta.ExportedAt, Uid: os.Geteuid(), Gid: os.Getegid()}); err != nil {
			return finish(err)
		}
		if _, err := io.WriteString(writer, entry.data); err != nil {
			return finish(err)
		}
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return finish(err)
	}
	defer root.Close()
	var size int64
	count := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		first, _, _ := strings.Cut(name, "/")
		if first == ProjectStateDir || strings.Contains("/"+name+"/", "/.zfs/") || strings.HasPrefix(first, ".floatlab-") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if name == "docker-compose.yml" || name == StackArchiveMetadataFile {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("archive cannot include symlink or special file %q", name)
		}
		count++
		size += info.Size()
		if size > MaxStackArchiveBytes || count > 1_000_000 {
			return fmt.Errorf("stack archive exceeds expanded data or entry limit")
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = name
		if err := writer.WriteHeader(header); err != nil || entry.IsDir() {
			return err
		}
		file, err := root.Open(name)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(writer, archiveContextReader{ctx, file})
		return errors.Join(copyErr, file.Close())
	})
	return finish(err)
}

// ExtractStackArchive accepts only a complete portable archive into a new private staging directory.
func ExtractStackArchive(ctx context.Context, input io.Reader, directory string) (StackArchiveMetadata, error) {
	var meta StackArchiveMetadata
	buffer := bufio.NewReader(input)
	magic, err := buffer.Peek(4)
	if err != nil {
		return meta, fmt.Errorf("read compressed archive: %w", err)
	}
	var stream io.Reader
	var closeStream func() error
	switch {
	case magic[0] == 0x1f && magic[1] == 0x8b:
		reader, err := gzip.NewReader(buffer)
		if err != nil {
			return meta, err
		}
		stream, closeStream = reader, reader.Close
	case string(magic[:3]) == "BZh":
		stream = bzip2.NewReader(buffer)
	case string(magic) == "\x28\xb5\x2f\xfd":
		reader, err := zstd.NewReader(buffer, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return meta, err
		}
		stream = reader
		closeStream = func() error { reader.Close(); return nil }
	default:
		return meta, fmt.Errorf("expected tar.gz, tar.bz2, or tar.zst archive")
	}
	if closeStream != nil {
		defer closeStream()
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return meta, err
	}
	defer root.Close()
	limited := &io.LimitedReader{R: archiveContextReader{ctx, stream}, N: MaxStackArchiveBytes + 1}
	reader := tar.NewReader(limited)
	seen := map[string]bool{}
	directories := map[string]tar.Header{}
	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return meta, err
		}
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return meta, fmt.Errorf("read tar archive: %w", err)
		}
		name := strings.TrimSuffix(header.Name, "/")
		if name == "." || name == "" || path.IsAbs(name) || path.Clean(name) != name || strings.Contains(name, "\\") || strings.HasPrefix(name, "../") || name == ".." {
			return meta, fmt.Errorf("unsafe archive path %q", header.Name)
		}
		first, _, _ := strings.Cut(name, "/")
		if first == ProjectStateDir || first == ".zfs" || strings.HasPrefix(first, ".floatlab-") || seen[name] {
			return meta, fmt.Errorf("duplicate or reserved archive path %q", name)
		}
		if count == 0 && (name != "docker-compose.yml" || header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA) {
			return meta, fmt.Errorf("docker-compose.yml must be the first archive entry")
		}
		count++
		seen[name] = true
		if count > 1_000_000 || header.Size < 0 || header.Size > limited.N || (name == "docker-compose.yml" || name == StackArchiveMetadataFile) && header.Size > maxArchiveConfigBytes {
			return meta, fmt.Errorf("stack archive exceeds expanded data or entry limit")
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0700); err != nil {
				return meta, err
			}
			directories[name] = *header
		case tar.TypeReg, tar.TypeRegA:
			if err := root.MkdirAll(path.Dir(name), 0700); err != nil {
				return meta, err
			}
			file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return meta, err
			}
			_, copyErr := io.Copy(file, reader)
			if copyErr == nil && os.Geteuid() == 0 {
				copyErr = file.Chown(header.Uid, header.Gid)
			}
			if copyErr == nil {
				copyErr = file.Chmod(os.FileMode(header.Mode) & 0777)
			}
			if err := errors.Join(copyErr, file.Close()); err != nil {
				return meta, err
			}
		default:
			return meta, fmt.Errorf("unsupported archive entry %q", name)
		}
	}
	// Drain the decoder to verify its checksum/trailer; tar EOF alone does not validate compression.
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return meta, err
	}
	if limited.N <= 0 {
		return meta, fmt.Errorf("stack archive exceeds expanded data limit")
	}
	names := make([]string, 0, len(directories))
	for name := range directories {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	for _, name := range names {
		header := directories[name]
		if os.Geteuid() == 0 {
			if err := root.Chown(name, header.Uid, header.Gid); err != nil {
				return meta, err
			}
		}
		if err := root.Chmod(name, os.FileMode(header.Mode)&0777); err != nil {
			return meta, err
		}
	}
	if !seen["docker-compose.yml"] || !seen[StackArchiveMetadataFile] {
		return meta, fmt.Errorf("archive requires docker-compose.yml and floatlab-meta.toml")
	}
	metadata, err := root.ReadFile(StackArchiveMetadataFile)
	if err != nil {
		return meta, err
	}
	if err := toml.Unmarshal(metadata, &meta); err != nil || meta.FormatVersion != 1 {
		return meta, fmt.Errorf("unsupported or invalid floatlab-meta.toml")
	}
	return meta, nil
}

// RemapArchiveSource makes every persistent mount local and lets the destination allocate fresh networking.
func RemapArchiveSource(source, name, nodeName, networkPool string) (string, error) {
	var project map[string]any
	if err := yaml.Unmarshal([]byte(source), &project); err != nil || project == nil {
		return "", fmt.Errorf("invalid Compose source")
	}
	if _, exists := project["include"]; exists {
		return "", fmt.Errorf("archive Compose must be a single project without include")
	}
	if err := validateArchiveAssets(project); err != nil {
		return "", err
	}
	services, ok := project["services"].(map[string]any)
	if !ok || len(services) == 0 {
		return "", fmt.Errorf("archive Compose requires services")
	}
	for serviceName, raw := range services {
		service, ok := raw.(map[string]any)
		if !ok {
			return "", fmt.Errorf("invalid service %s", serviceName)
		}
		delete(service, "container_name")
		if _, exists := service["volumes_from"]; exists {
			return "", fmt.Errorf("archive cannot preserve volumes_from; declare each local mount explicitly")
		}
		delete(service, "mac_address")
		if mode, _ := service["network_mode"].(string); strings.HasPrefix(mode, "container:") {
			return "", fmt.Errorf("archive cannot reuse an existing container network namespace")
		}
		if ports, ok := service["ports"].([]any); ok {
			for _, raw := range ports {
				if port, ok := raw.(map[string]any); ok {
					delete(port, "host_ip")
				}
			}
		}
		volumes, _ := service["volumes"].([]any)
		for index, raw := range volumes {
			var volume map[string]any
			switch value := raw.(type) {
			case string:
				parts := strings.Split(value, ":")
				if len(parts) > 3 {
					return "", fmt.Errorf("invalid mount for service %s", serviceName)
				}
				volume = map[string]any{}
				if len(parts) == 1 {
					volume["target"] = parts[0]
				} else {
					volume["source"], volume["target"] = parts[0], parts[1]
				}
				if len(parts) == 3 {
					for _, option := range strings.Split(parts[2], ",") {
						if option == "ro" {
							volume["read_only"] = true
						}
					}
				}
			case map[string]any:
				volume = value
			default:
				return "", fmt.Errorf("invalid mount for service %s", serviceName)
			}
			if volume["type"] == "tmpfs" {
				continue
			}
			if kind, _ := volume["type"].(string); kind != "" && kind != "bind" && kind != "volume" {
				return "", fmt.Errorf("unsupported persistent mount type %s", kind)
			}
			source, _ := volume["source"].(string)
			if strings.ContainsAny(source, "$\x00") {
				return "", fmt.Errorf("archive volume sources cannot use interpolation")
			}
			if source == "" {
				source = fmt.Sprintf("volume-%s-%d", serviceName, index)
			}
			if filepath.IsAbs(source) {
				source = filepath.Base(source)
			}
			source = filepath.ToSlash(filepath.Clean(source))
			if source == "." || source == ".." || strings.HasPrefix(source, "../") || strings.Contains(source, "\\") || strings.HasPrefix(source, ".floatlab") || source == "docker-compose.yml" || source == StackArchiveMetadataFile {
				return "", fmt.Errorf("unsafe volume source")
			}
			volume["type"], volume["source"] = "bind", "./"+source
			delete(volume, "volume")
			delete(volume, "bind")
			volumes[index] = volume
		}
		service["volumes"] = volumes
		if networks, ok := service["networks"].(map[string]any); ok {
			for _, raw := range networks {
				if network, ok := raw.(map[string]any); ok {
					delete(network, "ipv4_address")
					delete(network, "ipv6_address")
					delete(network, "mac_address")
				}
			}
		}
	}
	delete(project, "volumes")
	if networks, ok := project["networks"].(map[string]any); ok {
		for _, raw := range networks {
			if network, ok := raw.(map[string]any); ok {
				delete(network, "external")
				delete(network, "name")
				delete(network, "ipam")
			}
		}
	}
	project["name"] = name
	_, policy, err := ReadStackExtension(source)
	if err != nil {
		return "", err
	}
	rewriteStackNodes(project, policy, nodeName, "", true)
	delete(project[stackExtKey].(map[string]any), "storage")
	delete(project, "x-fl-network-pool")
	if networkPool != "" {
		project["x-fl-network-pool"] = networkPool
	}
	data, err := yaml.Marshal(project)
	return string(data), err
}

// PortableArchiveSource maps managed named volumes to their actual project-local data directories.
func PortableArchiveSource(source, name string) (string, error) {
	spec, err := ParseLifecycle(source, name)
	if err != nil {
		return "", err
	}
	root := filepath.Join("/floatlab", name)
	for serviceName, service := range spec.Project.Services {
		for index, volume := range service.Volumes {
			if volume.Type == "tmpfs" {
				continue
			}
			if volume.ReadOnly {
				if volume.Type != "bind" || !withinProject(root, volume.Source) {
					return "", fmt.Errorf("service %s has an unexportable read-only mount outside its project", serviceName)
				}
				relative, _ := filepath.Rel(root, volume.Source)
				volume.Source = "./" + filepath.ToSlash(relative)
			} else {
				mount, err := lifecycleMount(name, root, volume)
				if err != nil {
					return "", err
				}
				volume.Type, volume.Source = "bind", "./"+filepath.Base(mount.Dataset)
			}
			volume.Volume = nil
			service.Volumes[index] = volume
		}
		for _, env := range service.EnvFiles {
			if !withinProject(root, env.Path) {
				return "", fmt.Errorf("service %s env_file escapes project", serviceName)
			}
		}
		service.EnvFiles = nil // The loaded environment is embedded in the portable Compose file.
		if service.Build != nil {
			if !withinProject(root, service.Build.Context) {
				return "", fmt.Errorf("service %s build context escapes project", serviceName)
			}
			relative, _ := filepath.Rel(root, service.Build.Context)
			service.Build.Context = "./" + filepath.ToSlash(relative)
		}
		spec.Project.Services[serviceName] = service
	}
	for name, definition := range spec.Project.Configs {
		if definition.External {
			return "", fmt.Errorf("external config %s cannot be exported", name)
		}
		if definition.File != "" {
			if !withinProject(root, definition.File) {
				return "", fmt.Errorf("config %s escapes project", name)
			}
			relative, _ := filepath.Rel(root, definition.File)
			definition.File = "./" + filepath.ToSlash(relative)
			spec.Project.Configs[name] = definition
		}
	}
	for name, definition := range spec.Project.Secrets {
		if definition.External {
			return "", fmt.Errorf("external secret %s cannot be exported", name)
		}
		if definition.File != "" {
			if !withinProject(root, definition.File) {
				return "", fmt.Errorf("secret %s escapes project", name)
			}
			relative, _ := filepath.Rel(root, definition.File)
			definition.File = "./" + filepath.ToSlash(relative)
			spec.Project.Secrets[name] = definition
		}
	}
	for _, network := range spec.Project.Networks {
		if network.External {
			return "", fmt.Errorf("external networks cannot be exported")
		}
	}
	spec.Project.Volumes = nil
	data, err := marshalResolvedProject(spec.Project)
	if err == nil {
		var portable map[string]any
		err = yaml.Unmarshal(data, &portable)
		if err == nil {
			err = validateArchiveAssets(portable)
		}
	}
	return string(data), err
}

func validateArchiveAssets(project map[string]any) error {
	local := func(value any) error {
		if value == nil {
			return nil
		}
		name, ok := value.(string)
		clean := filepath.ToSlash(filepath.Clean(name))
		if !ok || name == "" || filepath.IsAbs(name) || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(name, "$\\") || strings.Contains(name, "://") {
			return fmt.Errorf("archive project assets must use local relative paths")
		}
		return nil
	}
	services, _ := project["services"].(map[string]any)
	for _, raw := range services {
		service, _ := raw.(map[string]any)
		for _, key := range []string{"env_file", "label_file"} {
			values := []any{service[key]}
			if list, ok := service[key].([]any); ok {
				values = list
			}
			for _, value := range values {
				if object, ok := value.(map[string]any); ok {
					value = object["path"]
				}
				if err := local(value); err != nil {
					return err
				}
			}
		}
		if extends, ok := service["extends"].(map[string]any); ok && extends["file"] != nil {
			return fmt.Errorf("archive Compose must resolve extends files before exporting")
		}
		switch build := service["build"].(type) {
		case string:
			if err := local(build); err != nil {
				return err
			}
		case map[string]any:
			if err := local(build["context"]); err != nil {
				return err
			}
			if err := local(build["dockerfile"]); err != nil {
				return err
			}
			if build["additional_contexts"] != nil {
				return fmt.Errorf("archive build additional_contexts must be resolved before exporting")
			}
		}
	}
	for _, key := range []string{"configs", "secrets"} {
		definitions, _ := project[key].(map[string]any)
		for _, raw := range definitions {
			definition, _ := raw.(map[string]any)
			if external, _ := definition["external"].(bool); external {
				return fmt.Errorf("external %s cannot be imported from an archive", key)
			}
			if err := local(definition["file"]); err != nil {
				return err
			}
		}
	}
	return nil
}

// PreserveArchiveOwnership restores numeric ownership when project files cross into their ZFS mounts.
func PreserveArchiveOwnership(source, target string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if ok && os.Geteuid() == 0 {
		return os.Chown(target, int(stat.Uid), int(stat.Gid))
	}
	return nil
}
