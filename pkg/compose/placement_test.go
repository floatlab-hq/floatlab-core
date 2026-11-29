package compose

import (
	"reflect"
	"strings"
	"testing"
)

func TestComposePlacementOrdersSecondaryAndBackupNodes(t *testing.T) {
	source := `services:
  web:
    image: nginx
    volumes:
      - web:/usr/share/nginx/html
volumes: {web: {}}
x-fl-stack:
  nodes:
    primary: {type: primary}
    a-legacy: {type: secondary, snapshots: h/24}
    b-second: {type: secondary, priority: 2, snapshots: h/24}
    c-first: {type: secondary, priority: 1, snapshots: h/24}
    d-backup: {type: backup, priority: 1, snapshots: h/24 d/60}
`
	spec, err := ParseLifecycle(source, "web")
	if err != nil {
		t.Fatal(err)
	}
	if actual, expected := spec.Extension.NodeNames("secondary"), []string{"c-first", "b-second", "a-legacy"}; !reflect.DeepEqual(actual, expected) {
		t.Fatalf("secondary order = %v, want %v", actual, expected)
	}
	if targets := spec.Mounts["floatlab/web/web"].Backups; len(targets) != 4 {
		t.Fatalf("replication targets = %#v, want all standbys and backups", targets)
	}
	for _, malformed := range []string{
		strings.Replace(source, "priority: 2", "priority: 1", 1),
		strings.Replace(source, "priority: 2", "priority: 0", 1),
		strings.Replace(source, "primary: {type: primary}", "primary: {type: primary, priority: 1}", 1),
	} {
		if _, err := ParseLifecycle(malformed, "web"); err == nil {
			t.Fatal("invalid placement priority was accepted")
		}
	}
}
