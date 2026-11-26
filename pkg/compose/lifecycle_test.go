package compose

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOneShotServicesSurviveRuntimeYAML(t *testing.T) {
	source := `name: example
services:
  migration: {image: alpine}
  setup: {image: alpine, x-fl-one-shot: true, scale: 2}
  app:
    image: alpine
    depends_on:
      migration: {condition: service_completed_successfully}
`
	spec, err := ParseLifecycle(source, "example")
	if err != nil {
		t.Fatal(err)
	}
	if spec.OneShotServices["migration"] != 1 || spec.OneShotServices["setup"] != 2 || spec.OneShotServices["app"] != 0 {
		t.Fatalf("one-shot services: %v", spec.OneShotServices)
	}
	runtime, err := RuntimeYAML(source, "example", "")
	if err != nil {
		t.Fatal(err)
	}
	oneShots, err := ReadOneShotServices(runtime)
	if err != nil || oneShots["migration"] != 1 || oneShots["setup"] != 2 || oneShots["app"] != 0 {
		t.Fatalf("runtime one-shot services: %v, %v", oneShots, err)
	}
}

func TestParseLifecycle(t *testing.T) {
	source := `name: demo
x-fl-health-timeout: 30s
services:
  web:
    image: nginx
    ports: ["8080:80"]
    volumes:
      - type: bind
        source: ./data
        target: /data
        x-fl-recordsize: 64K
        x-fl-snapshot: 1h/2 1d/7
`
	spec, err := ParseLifecycle(source, "Demo")
	if err != nil {
		t.Fatal(err)
	}
	if spec.Name != "demo" || !spec.HasPorts || spec.HealthTimeout.String() != "30s" || spec.Mounts["floatlab/demo/data"].RecordSize != "64K" {
		t.Fatalf("unexpected spec: %#v", spec)
	}
}

func TestExtractProjectRejectsTraversal(t *testing.T) {
	var data bytes.Buffer
	w := tar.NewWriter(&data)
	_ = w.WriteHeader(&tar.Header{Name: "../escape", Mode: 0600, Size: 1})
	_, _ = w.Write([]byte("x"))
	_ = w.Close()
	dest := t.TempDir()
	if err := ExtractProject(&data, dest); err == nil {
		t.Fatal("traversal accepted")
	}
	if _, err := os.Stat(filepath.Join(dest, "..", "escape")); !os.IsNotExist(err) {
		t.Fatal("escape file created")
	}
}

func TestProjectStateDirectoryIsReserved(t *testing.T) {
	var data bytes.Buffer
	w := tar.NewWriter(&data)
	if err := w.WriteHeader(&tar.Header{Name: ProjectStateDir + "/state.sqlite", Mode: 0600}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ExtractProject(&data, t.TempDir()); err == nil {
		t.Fatal("project archive can replace FloatLab's state database")
	}
	source := "services:\n  web:\n    image: nginx\n    volumes: [\"./" + ProjectStateDir + ":/data\"]\n"
	if _, err := ParseLifecycle(source, "demo"); err == nil {
		t.Fatal("managed mount can replace FloatLab's state directory")
	}
}

func TestRuntimeYAMLRewritesMountAndPort(t *testing.T) {
	source := "name: demo\nservices:\n  web:\n    image: nginx\n    ports: [\"8080:80\"]\n    volumes: [\"./data:/data\"]\n"
	runtime, err := RuntimeYAML(source, "demo", "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"/floatlab/demo/data", "host_ip: 192.0.2.10"} {
		if !bytes.Contains([]byte(runtime), []byte(wanted)) {
			t.Fatalf("runtime config missing %q:\n%s", wanted, runtime)
		}
	}
}

func TestRuntimeYAMLPreservesServiceNetworking(t *testing.T) {
	source := `name: demo
services:
  web:
    image: caddy:2-alpine
    ports: ["8088:80"]
  probe:
    image: alpine:3.20
`
	runtime, err := RuntimeYAML(source, "demo", "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	project, err := loadProjectAt(runtime, "demo", "/floatlab/demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "probe"} {
		if len(project.Services[name].Networks) != 0 {
			t.Fatalf("%s lost shared default network: %s", name, runtime)
		}
	}
	if project.Services["web"].Ports[0].HostIP != "192.0.2.10" {
		t.Fatal("managed port binding missing")
	}
}

func TestBackupPoliciesAndAliases(t *testing.T) {
	source := `name: demo
x-fl-stack:
  nodes:
    node-a: {type: primary, snapshots: h/24 d/28}
    node-b: {type: secondary, snapshots: h/48 d/90}
    node-c: {type: backup, snapshots: d/365}
services:
  web:
    image: nginx
    volumes:
      - type: bind
        source: ./data
        target: /data
        x-fl-snapshot: {node-a: h/8, node-c: d/42}
      - type: bind
        source: ./other
        target: /other
`
	spec, err := ParseLifecycle(source, "demo")
	if err != nil {
		t.Fatal(err)
	}
	mount := spec.Mounts["floatlab/demo/data"]
	if len(mount.Backups) != 2 || mount.Backups[0].Schedule != "h/48 d/90" || mount.Backups[1] != (BackupTarget{Node: "node-c", Schedule: "d/42"}) || len(mount.Snapshots) != 1 || mount.Snapshots[0].Interval != "1h" || mount.Snapshots[0].Retain != 8 {
		t.Fatalf("unexpected policies: %+v", mount)
	}
	other := spec.Mounts["floatlab/demo/other"]
	if len(other.Snapshots) != 2 || other.Snapshots[0].Retain != 24 || len(other.Backups) != 2 || other.Backups[1].Schedule != "d/365" {
		t.Fatalf("mount did not inherit stack policies: %+v", other)
	}
	for _, bad := range []string{strings.Replace(source, "x-fl-snapshot", "x-fl-snapshots", 1), strings.Replace(source, "node-a: h/8", "unknown: h/8", 1), strings.Replace(source, "node-c", "node-b", 1), strings.Replace(source, "d/365", "invalid", 1), strings.Replace(source, "h/24 d/28", "h/24 h/48", 1)} {
		if _, err := ParseLifecycle(bad, "demo"); err == nil {
			t.Fatal("accepted invalid backup/snapshot policy")
		}
	}
}
