package compose

import (
	"bytes"
	"context"
	"errors"
	"path"
	"strings"
	"testing"
)

func TestInternalCatalogPorts(t *testing.T) {
	const source = `services:
  web:
    image: nginx
    ports: ["8080:80", "8081:80"]
    expose: ["443"]
  dns:
    image: dns
    ports: [{target: 53, published: "5353", protocol: udp}]
`
	clean, err := SanitizeInternalCatalogCompose("local", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	spec, err := ParseLifecycle(string(clean), "local")
	if err != nil {
		t.Fatal(err)
	}
	if spec.HasPorts || strings.Join(spec.Project.Services["web"].Expose, ",") != "443,80" || strings.Join(spec.Project.Services["dns"].Expose, ",") != "53/udp" {
		t.Fatalf("unexpected internal service ports:\n%s", clean)
	}
}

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
    network_mode: bridge
    shm_size: 1gb
    labels: {homepage.name: Example, traefik.enable: true}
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
    shm_size: 268435456
    labels: [glance.name=Database, example.enabled]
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
		for _, removed := range []string{"x-casaos", "/DATA/", "container_name", "network_mode"} {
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
		runtime, err := RuntimeYAML(withPlacement, "example-app", "192.0.2.10")
		if err != nil || !strings.Contains(runtime, `shm_size: "1073741824"`) || !strings.Contains(runtime, `shm_size: "268435456"`) {
			t.Fatalf("shared memory sizes did not reach runtime Compose: %v\n%s", err, runtime)
		}
		spec, err := ParseLifecycle(string(clean), "example-app")
		if err != nil {
			t.Fatal(err)
		}
		app := spec.Project.Services["app"]
		if len(app.Volumes) != 5 || len(spec.Mounts) != 5 || !app.Volumes[2].ReadOnly || !spec.HasPorts {
			t.Fatalf("unexpected lifecycle settings: %+v", spec)
		}
		if app.Labels["homepage.name"] != "Example" || app.Labels["traefik.enable"] != "true" || spec.Project.Services["db"].Labels["glance.name"] != "Database" {
			t.Fatalf("service labels did not survive: app=%+v db=%+v", app.Labels, spec.Project.Services["db"].Labels)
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
		{name: "invalid shared memory size", service: "    shm_size: invalid\n", reason: "shm_size"},
		{name: "host namespace", service: "    pid: host\n", reason: "pid"},
		{name: "host network mode", service: "    network_mode: host\n", reason: "network_mode"},
		{name: "disabled network mode", service: "    network_mode: none\n", reason: "network_mode"},
		{name: "shared network mode", service: "    network_mode: service:other\n", reason: "network_mode"},
		{name: "custom network", root: "networks: {custom: {}}\n", reason: "networks"},
		{name: "host IP", service: "    ports: ['127.0.0.1:8080:80']\n", reason: "host IP"},
		{name: "include", root: "include: [/other/compose.yml]\n", reason: "include"},
		{name: "extends", service: "    extends: {file: /other/compose.yml, service: app}\n", reason: "extends"},
		{name: "env file", service: "    env_file: [/other/env]\n", reason: "env_file"},
		{name: "reserved Compose label", service: "    labels: {com.docker.compose.project: system}\n", reason: "reserved label"},
		{name: "reserved FloatLab label", service: "    labels: [com.floatlab.stack_id=system]\n", reason: "reserved label"},
		{name: "label file", service: "    label_file: [/other/labels]\n", reason: "label_file"},
		{name: "unknown extensions", root: "x-fl-stack: {}\n", reason: "x-fl-stack"},
		{name: "implicit environment", service: "    environment: [SECRET]\n", reason: "explicit value"},
		{name: "other environment reference", service: "    environment: {SECRET: $SECRET}\n", reason: "interpolation"},
		{name: "cross-variable environment reference", service: "    environment: [TZ=$PUID]\n", reason: "interpolation"},
		{name: "environment reference with default", service: "    environment: {PGID: '${PGID:-1000}'}\n", reason: "interpolation"},
		{name: "reference in command", service: "    command: 'echo $TZ'\n", reason: "interpolation"},
		{name: "interpolation", service: "    command: '${COMMAND}'\n", reason: "interpolation"},
		{name: "Docker socket source", service: "    volumes: ['/var/run/docker.sock:/socket:ro']\n", reason: "Docker socket"},
		{name: "Docker socket target in another service", service: "  sidecar:\n    image: busybox\n    privileged: true\n    volumes: [{type: bind, source: /DATA/socket, target: /run/docker.sock}]\n", root: "networks: {custom: {}}\n", reason: "services.sidecar.volumes[0]: Docker socket"},
		{name: "Docker Desktop socket", service: "    volumes: ['./docker.sock.raw:/socket']\n", reason: "Docker socket"},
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

func TestCatalogDirectEnvironmentReferences(t *testing.T) {
	t.Setenv("TZ", "Australia/Melbourne")
	t.Setenv("PGID", "")
	t.Setenv("PUID", "1050")
	const source = `
services:
  app:
    image: nginx
    environment:
      TZ: $TZ
      PGID: ${PGID}
  worker:
    image: busybox
    environment: ['PUID=${PUID}', TZ=$TZ, KEEP=literal]
`
	template, err := SanitizeCatalogTemplate("example", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"TZ: $TZ", "PGID: ${PGID}", "PUID=${PUID}", "TZ=$TZ"} {
		if !strings.Contains(string(template), value) {
			t.Errorf("missing %q in published template:\n%s", value, template)
		}
	}
	if strings.Contains(string(template), "Australia/Melbourne") || strings.Contains(string(template), "1050") {
		t.Fatalf("published template captured the generator environment:\n%s", template)
	}
	installed, err := SanitizeCatalogCompose("example", template)
	if err != nil {
		t.Fatal(err)
	}
	project, err := ParseLifecycle(string(installed), "example")
	if err != nil {
		t.Fatal(err)
	}
	for service, variables := range map[string]map[string]string{
		"app":    {"TZ": "Australia/Melbourne", "PGID": ""},
		"worker": {"TZ": "Australia/Melbourne", "PUID": "1050", "KEEP": "literal"},
	} {
		for name, want := range variables {
			if value := project.Project.Services[service].Environment[name]; value == nil || *value != want {
				t.Errorf("%s.%s did not resolve to %q:\n%s", service, name, want, installed)
			}
		}
	}
}

func TestSanitizeCatalogTemplatePreservesMetadata(t *testing.T) {
	const source = `
services:
  app:
    image: nginx
    x-casaos:
      envs: [{container: TOKEN, description: 'Set $TOKEN'}]
x-casaos:
  title: {en_US: Example, en_GB: Example UK}
  description: {en_US: A sample app}
  icon: https://example.com/icon.png
`
	template, err := SanitizeCatalogTemplate("example", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"en_US: Example", "en_GB: Example UK", "A sample app", "https://example.com/icon.png", "Set $TOKEN"} {
		if !strings.Contains(string(template), field) {
			t.Errorf("missing %q in published template:\n%s", field, template)
		}
	}
	installed, err := SanitizeCatalogCompose("example", template)
	if err != nil || strings.Contains(string(installed), "x-casaos") {
		t.Fatalf("unexpected workload Compose: %v\n%s", err, installed)
	}
}

func TestCatalogMountNames(t *testing.T) {
	const source = `
services:
  hugo:
    image: ghcr.io/gohugoio/hugo:v0.161.1
    volumes:
      - /DATA/site:/project
      - /DATA/cache:/cache:ro
      - /DATA/other:/var/cache
      - ./vol-config-0123456789abcdef:/config
      - {type: bind, source: /DATA/output, target: '/local:output'}
  sidecar:
    image: busybox
    volumes:
      - /DATA/site:/project
`
	clean, err := SanitizeCatalogTemplate("hugo", []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	for _, mount := range []string{"- ./hugo-project:/project", "- ./hugo-cache:/cache:ro", "target: /local:output"} {
		if !strings.Contains(string(clean), mount) {
			t.Errorf("missing %q in sanitized Compose:\n%s", mount, clean)
		}
	}
	project, err := ParseLifecycle(string(clean), "hugo")
	if err != nil {
		t.Fatal(err)
	}
	for service, names := range map[string][]string{
		"hugo":    {"hugo-project", "hugo-cache", "hugo-cache-2", "vol-config-0123456789abcdef", "hugo-local-output"},
		"sidecar": {"hugo-project"},
	} {
		mounts := project.Project.Services[service].Volumes
		if len(mounts) != len(names) {
			t.Fatalf("%s got %d mounts, want %d", service, len(mounts), len(names))
		}
		for i, mount := range mounts {
			if path.Base(mount.Source) != names[i] || mount.Bind == nil || !mount.Bind.CreateHostPath || mount.ReadOnly != (mount.Target == "/cache") {
				t.Errorf("%s mount %d: got %+v, want a local bind using %s", service, i, mount, names[i])
			}
		}
	}
	installed, err := SanitizeCatalogCompose("hugo", clean)
	if err != nil || !bytes.Equal(clean, installed) {
		t.Fatalf("published mount names changed on install: %v\n%s", err, installed)
	}
}
