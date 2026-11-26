package compose

import (
	"strings"
	"testing"
)

func TestStackNodePolicyValidation(t *testing.T) {
	const valid = "x-fl-stack:\n  nodes:\n    alpha: {type: primary, snapshots: h/8}\n    server2: {type: secondary, snapshots: h/48}\n    archive: {type: backup, snapshots: 'h/48 d/60 2w/26'}\nservices: {}"
	for name, source := range map[string]string{
		"legacy placement":    "x-fl-stack: {primary_node: alpha}\nservices: {}",
		"legacy storage":      strings.Replace(valid, "  nodes:", "  storage: {block_size: 32k}\n  nodes:", 1),
		"legacy backup":       strings.Replace(valid, "  nodes:", "  backup: {enabled: true}\n  nodes:", 1),
		"missing primary":     strings.Replace(valid, "type: primary", "type: backup", 1),
		"duplicate primary":   strings.Replace(valid, "type: secondary", "type: primary", 1),
		"duplicate secondary": strings.Replace(valid, "type: backup", "type: secondary", 1),
		"duplicate node name": strings.Replace(valid, "server2:", "alpha:", 1),
		"invalid role":        strings.Replace(valid, "type: backup", "type: spare", 1),
		"invalid schedule":    strings.Replace(valid, "h/8", "h/0", 1),
		"invalid failover":    strings.Replace(valid, "  nodes:", "  failover: {mode: instant}\n  nodes:", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseLifecycle(source, "demo"); err == nil {
				t.Fatal("accepted invalid Compose policy")
			}
		})
	}
	if _, err := ParseLifecycle(valid, "demo"); err != nil {
		t.Fatal(err)
	}
}

func TestDatasetPath(t *testing.T) {
	got := DatasetPath("floatlab", "my-app")
	want := "floatlab/my-app"
	if got != want {
		t.Errorf("DatasetPath = %q, want %q", got, want)
	}
}
