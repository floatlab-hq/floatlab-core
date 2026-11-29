package compose

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStackArchiveCodecsRoundTripSecretsAndData(t *testing.T) {
	for _, codec := range []string{"gzip", "bzip2", "zstd"} {
		t.Run(codec, func(t *testing.T) {
			project := t.TempDir()
			if err := os.MkdirAll(filepath.Join(project, "data"), 0750); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(project, ProjectStateDir), 0700); err != nil {
				t.Fatal(err)
			}
			for name, content := range map[string]string{"data/marker": "database-content", ".env": "PASSWORD=private", ".floatlab/internal": "do-not-export"} {
				if err := os.WriteFile(filepath.Join(project, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			meta := StackArchiveMetadata{ExportedAt: time.Now().UTC().Truncate(time.Second), SourceNode: "source", StackName: "old", Addresses: []string{"192.0.2.30"}}
			var output bytes.Buffer
			if err := WriteStackArchive(t.Context(), &output, project, "name: old\nservices:\n  app: {image: alpine}\n", codec, meta); err != nil {
				t.Fatal(err)
			}
			target := t.TempDir()
			decoded, err := ExtractStackArchive(t.Context(), bytes.NewReader(output.Bytes()), target)
			if err != nil {
				t.Fatal(err)
			}
			if decoded.SourceNode != meta.SourceNode || !decoded.ExportedAt.Equal(meta.ExportedAt) || decoded.FormatVersion != 1 {
				t.Fatalf("metadata: %+v", decoded)
			}
			for name, content := range map[string]string{"data/marker": "database-content", ".env": "PASSWORD=private"} {
				data, err := os.ReadFile(filepath.Join(target, name))
				if err != nil || string(data) != content {
					t.Fatalf("%s: %s %v", name, data, err)
				}
			}
			if _, err := os.Stat(filepath.Join(target, ProjectStateDir)); !os.IsNotExist(err) {
				t.Fatal("private FloatLab state exported")
			}
			info, _ := os.Stat(filepath.Join(target, "data"))
			if info.Mode().Perm() != 0750 {
				t.Fatalf("directory permissions lost: %v", info.Mode())
			}
		})
	}
}

func compressedTar(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var output bytes.Buffer
	gzipWriter := gzip.NewWriter(&output)
	writer := tar.NewWriter(gzipWriter)
	for _, header := range entries {
		if err := writer.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if header.Size > 0 {
			if _, err := io.CopyN(writer, strings.NewReader(strings.Repeat("x", int(header.Size))), header.Size); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestStackArchiveRejectsUnsafeEntriesAndWrongOrder(t *testing.T) {
	first := tar.Header{Name: "docker-compose.yml", Typeflag: tar.TypeReg, Mode: 0600}
	for _, header := range []tar.Header{
		{Name: "../escape", Typeflag: tar.TypeReg}, {Name: "/etc/passwd", Typeflag: tar.TypeReg},
		{Name: "a/../../escape", Typeflag: tar.TypeReg}, {Name: ".floatlab/owner", Typeflag: tar.TypeReg},
		{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc"}, {Name: "hard", Typeflag: tar.TypeLink, Linkname: "docker-compose.yml"},
		{Name: "device", Typeflag: tar.TypeChar}, first,
	} {
		t.Run(header.Name+string(header.Typeflag), func(t *testing.T) {
			if _, err := ExtractStackArchive(t.Context(), bytes.NewReader(compressedTar(t, first, header)), t.TempDir()); err == nil {
				t.Fatal("unsafe entry accepted")
			}
		})
	}
	if _, err := ExtractStackArchive(t.Context(), bytes.NewReader(compressedTar(t, tar.Header{Name: "data", Typeflag: tar.TypeDir}, first)), t.TempDir()); err == nil {
		t.Fatal("Compose not first accepted")
	}
	if _, err := ExtractStackArchive(t.Context(), bytes.NewReader(compressedTar(t, first)), t.TempDir()); err == nil {
		t.Fatal("missing metadata accepted")
	}
}

func TestStackArchiveRejectsCorruptCompressionAndLinksOnExport(t *testing.T) {
	var output bytes.Buffer
	if err := WriteStackArchive(t.Context(), &output, t.TempDir(), "services: {}", "gzip", StackArchiveMetadata{}); err != nil {
		t.Fatal(err)
	}
	data := output.Bytes()
	data[len(data)-1] ^= 0xff
	if _, err := ExtractStackArchive(t.Context(), bytes.NewReader(data), t.TempDir()); err == nil {
		t.Fatal("invalid gzip checksum accepted")
	}
	dir := t.TempDir()
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "escaped")); err != nil {
		t.Fatal(err)
	}
	if err := WriteStackArchive(t.Context(), io.Discard, dir, "services: {}", "gzip", StackArchiveMetadata{}); err == nil {
		t.Fatal("export followed symlink")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := WriteStackArchive(ctx, io.Discard, dir, "services: {}", "gzip", StackArchiveMetadata{}); err == nil {
		t.Fatal("cancelled export succeeded")
	}
}

func TestRemapArchiveMountsAndNetworkIdentity(t *testing.T) {
	const source = `name: old
x-fl-network-pool: source-pool
x-fl-stack: {nodes: {source-node: {type: primary, snapshots: h/8}, backup-node: {type: secondary, snapshots: h/48}}}
services:
  app:
    image: alpine
    container_name: original
    volumes:
      - database:/data
      - /old/path/config:/config:ro
      - type: bind
        source: ./nested/cache
        target: /cache
        x-fl-snapshot: {source-node: h/24, backup-node: h/48}
    networks:
      appnet: {ipv4_address: 192.0.2.12}
volumes: {database: {external: true}}
networks: {appnet: {external: true, name: old}}
`
	mapped, err := RemapArchiveSource(source, "new", "target", "new-pool")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"192.0.2.12", "source-pool", "source-node", "backup-node", "container_name", "external:", "/old/path"} {
		if strings.Contains(mapped, bad) {
			t.Fatalf("preserved source identity %s: %s", bad, mapped)
		}
	}
	spec, err := ParseLifecycleAt(mapped, "new", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if spec.NetworkPool != "new-pool" {
		t.Fatal("destination pool not selected")
	}
	for _, service := range spec.Project.Services {
		for _, volume := range service.Volumes {
			if volume.Type != "bind" || !strings.HasPrefix(volume.Source, "/") {
				t.Fatalf("volume not local bind: %+v", volume)
			}
		}
	}
}

func TestArchiveAssetsCannotReadHostFiles(t *testing.T) {
	for _, asset := range []string{"env_file: /etc/passwd", "env_file: ../credentials", "env_file: '${FILE:-/etc/passwd}'", "build: {context: /etc}", "extends: {file: ../source.yml, service: app}"} {
		source := "services:\n  app:\n    image: alpine\n    " + asset + "\n"
		if _, err := RemapArchiveSource(source, "new", "node", ""); err == nil {
			t.Fatalf("host asset allowed: %s", asset)
		}
	}
	for _, mount := range []string{"volumes: [{type: bind, source: '${REVIEW_SOURCE:-..}', target: /escape, read_only: true}]", "volumes_from: ['container:unrelated:ro']"} {
		source := "services:\n  app:\n    image: alpine\n    " + mount + "\n"
		if _, err := RemapArchiveSource(source, "new", "node", ""); err == nil {
			t.Fatalf("mount bypass accepted: %s", mount)
		}
	}
}

func TestPortableArchivePreservesResolvedLiteralDollars(t *testing.T) {
	const source = `name: old
services:
  app:
    image: alpine
    environment: {PASSWORD: 'p$$word'}
    command: [sh, -c, 'echo $$PASSWORD']
    healthcheck: {test: [CMD-SHELL, 'test "$$PASSWORD" = "p$$word"']}
    labels: {'literal$key': 'v$$alue'}
`
	before, err := ParseLifecycle(source, "old")
	if err != nil {
		t.Fatal(err)
	}
	portable, err := PortableArchiveSource(source, "old")
	if err != nil {
		t.Fatal(err)
	}
	imported, err := RemapArchiveSource(portable, "new", "node", "")
	if err != nil {
		t.Fatal(err)
	}
	after, err := ParseLifecycle(imported, "new")
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := RuntimeYAML(imported, "new", "")
	if err != nil {
		t.Fatal(err)
	}
	after, err = ParseLifecycle(runtime, "new")
	if err != nil {
		t.Fatal(err)
	}
	original, restored := before.Project.Services["app"], after.Project.Services["app"]
	if *restored.Environment["PASSWORD"] != *original.Environment["PASSWORD"] || strings.Join(restored.Command, "|") != strings.Join(original.Command, "|") || strings.Join(restored.HealthCheck.Test, "|") != strings.Join(original.HealthCheck.Test, "|") {
		t.Fatalf("literal dollars changed: before=%+v after=%+v", original, restored)
	}
	if restored.Labels["literal$key"] != original.Labels["literal$key"] || len(restored.Labels) != len(original.Labels) {
		t.Fatalf("literal label key/value changed: %v to %v", original.Labels, restored.Labels)
	}
}

func TestProjectCopyPreservesFileAndDirectoryPermissions(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	if err := os.Chmod(source, 0770); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "group-writable"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(source, "group-writable"), 0660); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "group-writable"), []byte("old-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CopyProject(source, target); err != nil {
		t.Fatal(err)
	}
	file, err := os.Stat(filepath.Join(target, "group-writable"))
	if err != nil || file.Mode().Perm() != 0660 {
		t.Fatalf("file permissions changed: %v %v", file, err)
	}
	dir, err := os.Stat(target)
	if err != nil || dir.Mode().Perm() != 0770 {
		t.Fatalf("directory permissions changed: %v %v", dir, err)
	}
}
