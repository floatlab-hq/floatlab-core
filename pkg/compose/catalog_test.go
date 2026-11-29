package compose

import (
	"bytes"
	"context"
	"errors"
	"path"
	"strings"
	"testing"
)

func TestSanitizeCatalogCompose(t *testing.T) {
	t.Run("adapts catalog mounts and removes fixed container names", func(t *testing.T) {
		const source = `
name: original-name
x-casaos:
  title: Example
  icon: https://example.com/icon.png
services:
  app:
    image: nginx:1.28
    container_name: example-web
    ports: ["8080:80"]
    depends_on: [db]
    environment: {TZ: Etc/UTC}
    deploy:
      resources:
        reservations: {memory: 128M}
    x-casaos: {main: app}
    volumes:
      - /DATA/AppData/$AppID/config:/config
      - ./other/config:/other
      - {type: bind, source: /DATA/Media, target: /media, read_only: true}
      - cache:/cache
      - /tmp-app
  db:
    image: postgres:17
    container_name: example-db
    volumes:
      - {type: volume, source: db-data, target: /var/lib/postgresql/data}
volumes:
  cache: {}
  db-data:
`
		clean, err := SanitizeCatalogCompose("Example App", []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		for _, removed := range []string{"x-casaos", "/DATA/", "container_name"} {
			if strings.Contains(string(clean), removed) {
				t.Fatalf("%q survived catalog sanitization:\n%s", removed, clean)
			}
		}
		roundTrip, err := SanitizeCatalogCompose("Example App", clean)
		if err != nil || !bytes.Equal(clean, roundTrip) {
			t.Fatalf("sanitizing twice changed output: %v\n%s", err, roundTrip)
		}
		withPlacement := string(clean) + "x-fl-stack:\n  nodes: {test-node: {type: primary}}\n  storage: {pool: floatlab}\n"
		if _, err := ParseAndValidate(context.Background(), withPlacement, "example-app"); err != nil {
			t.Fatal(err)
		}
		if _, err := RuntimeYAML(withPlacement, "example-app", "192.0.2.10"); err != nil {
			t.Fatal(err)
		}
		spec, err := ParseLifecycle(string(clean), "example-app")
		if err != nil {
			t.Fatal(err)
		}
		app := spec.Project.Services["app"]
		if len(app.Volumes) != 5 || len(spec.Mounts) != 5 || !app.Volumes[2].ReadOnly || !spec.HasPorts {
			t.Fatalf("unexpected lifecycle settings: %+v", spec)
		}
		seen := map[string]bool{}
		for _, service := range spec.Project.Services {
			for _, mount := range service.Volumes {
				leaf := path.Base(mount.Source)
				if mount.Type != "bind" || !catalogVolumeName.MatchString(leaf) || seen[leaf] {
					t.Fatalf("unexpected mount: %+v", mount)
				}
				seen[leaf] = true
			}
		}
	})

	for _, test := range []struct{ name, service, root, reason string }{
		{name: "privileged", service: "    privileged: true\n", reason: "privileged"},
		{name: "capabilities", service: "    cap_add: [SYS_ADMIN]\n", reason: "cap_add"},
		{name: "security options", service: "    security_opt: [seccomp=unconfined]\n", reason: "security_opt"},
		{name: "device reservations", service: "    deploy: {resources: {reservations: {devices: []}}}\n", reason: "devices"},
		{name: "host namespace", service: "    pid: host\n", reason: "pid"},
		{name: "network mode", service: "    network_mode: host\n", reason: "network_mode"},
		{name: "custom network", root: "networks: {custom: {}}\n", reason: "networks"},
		{name: "host IP", service: "    ports: ['127.0.0.1:8080:80']\n", reason: "host IP"},
		{name: "include", root: "include: [/other/compose.yml]\n", reason: "include"},
		{name: "extends", service: "    extends: {file: /other/compose.yml, service: app}\n", reason: "extends"},
		{name: "env file", service: "    env_file: [/other/env]\n", reason: "env_file"},
		{name: "unknown extensions", root: "x-fl-stack: {}\n", reason: "x-fl-stack"},
		{name: "implicit environment", service: "    environment: [SECRET]\n", reason: "explicit value"},
		{name: "interpolation", service: "    command: '${COMMAND}'\n", reason: "interpolation"},
		{name: "docker socket", service: "    volumes: ['/var/run/docker.sock:/socket']\n", reason: "socket"},
		{name: "parent traversal", service: "    volumes: ['../config:/config']\n", reason: "project-relative"},
		{name: "propagation", service: "    volumes: ['./config:/config:rshared']\n", reason: "ro or rw"},
		{name: "external volume", root: "volumes: {data: {external: true}}\n", reason: "volumes.data"},
		{name: "volume driver", root: "volumes: {data: {driver_opts: {device: /etc}}}\n", reason: "volumes.data"},
		{name: "duplicate field", service: "    image: nginx\n", reason: "unique string key"},
		{name: "merge key", service: "    <<: {privileged: true}\n", reason: "unique string key"},
		{name: "alias", service: "    command: &cmd [echo, hi]\n    entrypoint: *cmd\n", reason: "aliases"},
		{name: "multiple documents", root: "---\nservices: {}\n", reason: "single YAML document"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := "services:\n  app:\n    image: nginx:1.28\n" + test.service + test.root
			clean, err := SanitizeCatalogCompose("app", []byte(source))
			if clean != nil || !errors.Is(err, ErrIncompatibleCatalogCompose) || !strings.Contains(err.Error(), test.reason) {
				t.Fatalf("expected incompatibility mentioning %q, got %q, %v", test.reason, clean, err)
			}
		})
	}
}
