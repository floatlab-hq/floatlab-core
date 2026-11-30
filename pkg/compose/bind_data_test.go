package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFailedBindCreationRecoversStagedData(t *testing.T) {
	for _, mounted := range []bool{false, true} {
		name := "before dataset creation"
		if mounted {
			name = "after destination exists"
		}
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			source := filepath.Join(project, "data")
			mount := Mount{Type: "bind", Source: "./data", Dataset: "floatlab/app/data"}
			if err := os.Mkdir(source, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, "input"), []byte("app data"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := stageBindData(project, map[string]Mount{mount.Dataset: mount}); err != nil {
				t.Fatal(err)
			}
			staged := filepath.Join(project, ".floatlab-import-data")
			preserved := source
			if mounted {
				if err := os.Mkdir(source, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(source, "input"), []byte("retained data"), 0600); err != nil {
					t.Fatal(err)
				}
				preserved = staged
			}
			err := restoreUncreatedBindData(project, mount)
			if mounted {
				if err == nil || !strings.Contains(err.Error(), staged) {
					t.Fatalf("expected the recovery location for the existing destination, got %v", err)
				}
				unchanged, err := os.ReadFile(filepath.Join(source, "input"))
				if err != nil || string(unchanged) != "retained data" {
					t.Fatalf("retained destination changed: %q, %v", unchanged, err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(staged); !os.IsNotExist(err) {
					t.Fatalf("unexpected staging directory after recovery: %v", err)
				}
			}
			data, err := os.ReadFile(filepath.Join(preserved, "input"))
			if err != nil || string(data) != "app data" {
				t.Fatalf("staged app data lost: %q, %v", data, err)
			}
		})
	}
}
