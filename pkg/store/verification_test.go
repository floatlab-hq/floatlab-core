package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyReplicaChecksActualHoldAndLocalProperties(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	script := `#!/bin/sh
case "$*" in
 "list -H -p -t snapshot -o name,guid,userrefs -S createtxg -d 1 floatlab/demo/data")
 printf 'floatlab/demo/data@fl-000003\t13\t0\nfloatlab/demo/data@fl-000002\t12\t1\nfloatlab/demo/data@fl-000001\t18446744073709551615\t1\n';;
 "holds -H floatlab/demo/data@fl-000002")
 printf 'floatlab/demo/data@fl-000002\tfloatlab:transfer:backup\tdate\n';;
 "holds -H floatlab/demo/data@fl-000001")
 printf 'floatlab/demo/data@fl-000001\tfloatlab:hold:backup\tdate\n';;
 "get -H -o property,value,source readonly,mountpoint,floatlab:backup-source floatlab/backups/source/floatlab/demo/data")
 printf 'readonly\ton\tlocal\nmountpoint\tnone\tlocal\nfloatlab:backup-source\tsource\t%s\n' "$ORIGIN";;
 "list -H -p -t snapshot -o name,guid -s createtxg -d 1 floatlab/backups/source/floatlab/demo/data")
 printf 'floatlab/backups/source/floatlab/demo/data@fl-000001\t18446744073709551615\n';;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "zfs"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	held, err := heldSnapshotLocked(ctx, "floatlab/demo/data", "backup")
	if err != nil || held.Name != "fl-000001" || held.GUID != "18446744073709551615" {
		t.Fatalf("held %+v %v", held, err)
	}
	absent, err := heldSnapshotLocked(ctx, "floatlab/demo/data", "another")
	if err != nil || absent.Name != "" {
		t.Fatalf("absent %+v %v", absent, err)
	}
	t.Setenv("ORIGIN", "local")
	backup := BackupDataset("source", "floatlab/demo/data")
	dest, err := inspectReplicaLocked(ctx, backup, held.Name)
	if err != nil || dest.DestGUID != held.GUID || !dest.Readonly || dest.Mountpoint != "none" || dest.BackupSource != "source" {
		t.Fatalf("destination %+v %v", dest, err)
	}
	t.Setenv("ORIGIN", "inherited from floatlab")
	dest, err = inspectReplicaLocked(ctx, backup, "fl-000002")
	if err != nil || dest.DestGUID != "" || dest.BackupSource != "" {
		t.Fatalf("missing %+v %v", dest, err)
	}
	for _, dataset := range []string{"floatlab/system/data", "floatlab/../data", "floatlab/demo/data@fl-000001", "-r", "floatlab/backups/data"} {
		if validVerificationDataset(dataset) {
			t.Fatalf("accepted %s", dataset)
		}
	}
}
