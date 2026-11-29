package hostd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/pkg/ipc"
)

func TestArchiveDatasetCreateAtomicallyOwnsAndResumesLostReply(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$ARCHIVE_LOG"
case "$1" in
list) test -f "$ARCHIVE_OWNER" ;;
get)
  case "$5" in
  floatlab:archive-import) cat "$ARCHIVE_OWNER" ;;
  mountpoint) echo "/$ARCHIVE_DATASET" ;;
  mounted) echo yes ;;
  *) exit 1 ;;
  esac ;;
create)
  for arg in "$@"; do
    case "$arg" in floatlab:archive-import=*) printf '%s' "${arg#*=}" > "$ARCHIVE_OWNER" ;; esac
  done
  if [ "$ARCHIVE_LOST_REPLY" = 1 ]; then exit 70; fi ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "zfs"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("ARCHIVE_LOG", filepath.Join(dir, "commands"))
	t.Setenv("ARCHIVE_OWNER", filepath.Join(dir, "owner"))
	t.Setenv("ARCHIVE_DATASET", "floatlab/archive-import-unit-test")
	t.Setenv("ARCHIVE_LOST_REPLY", "1")
	payload := ipc.DatasetCreatePayload{Dataset: "floatlab/archive-import-unit-test", ArchiveImportID: "import-op"}
	raw, _ := json.Marshal(payload)
	d := &Dispatcher{}
	if _, err := d.datasetCreate(t.Context(), raw); err == nil {
		t.Fatal("lost creation reply did not interrupt")
	}
	owner, err := os.ReadFile(filepath.Join(dir, "owner"))
	if err != nil || string(owner) != "import-op" {
		t.Fatal("ownership was not atomic with create", err)
	}
	t.Setenv("ARCHIVE_LOST_REPLY", "0")
	if _, err := d.datasetCreate(t.Context(), raw); err != nil {
		t.Fatal("retry rejected owned dataset", err)
	}
	payload.ArchiveImportID = "other-op"
	raw, _ = json.Marshal(payload)
	if _, err := d.datasetCreate(t.Context(), raw); err == nil {
		t.Fatal("retry adopted another operation's dataset")
	}
	commands, _ := os.ReadFile(filepath.Join(dir, "commands"))
	if strings.Count(string(commands), "create -o") != 1 || !strings.Contains(string(commands), "-o floatlab:archive-import=import-op") {
		t.Fatalf("creation/ownership commands wrong: %s", commands)
	}
}
