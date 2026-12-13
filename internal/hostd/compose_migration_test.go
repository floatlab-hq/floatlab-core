package hostd

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/floatlab/floatlab-core/pkg/ipc"
)

func TestComposeMigrationBacksUpExactRevision(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docker-compose.yml")
	const old = "original\n"
	if err := os.WriteFile(path, []byte(old), 0640); err != nil {
		t.Fatal(err)
	}
	p := ipc.ComposeMigrationPayload{ComposeSourcePayload: ipc.ComposeSourcePayload{StackID: "test", ComposeFile: "new"}, OriginalSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(old)))}
	result, err := migrateComposeSource(t.Context(), path, p)
	if err != nil {
		t.Fatal(err)
	}
	p.ComposeFile = "other"
	if _, err := migrateComposeSource(t.Context(), path, p); err == nil {
		t.Fatal("stale write accepted")
	}
	for file, expected := range map[string]string{result.BackupPath: old, path: "new"} {
		data, err := os.ReadFile(file)
		if err != nil || string(data) != expected {
			t.Fatalf("%s: %q %v", file, data, err)
		}
		info, err := os.Stat(file)
		if err != nil || file == result.BackupPath && info.Mode().Perm() != 0600 || file == path && info.Mode().Perm() != 0640 {
			t.Fatalf("permissions %v %v", info, err)
		}
	}
}
