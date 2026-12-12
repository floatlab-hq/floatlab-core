package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDatasetListAccounting(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
[ "$*" = "list -H -p -t filesystem,volume -o name,used,avail,quota,mountpoint,creation,recordsize,compression,usedbydataset,usedbysnapshots -r tank" ] || exit 1
printf 'tank\t700\t300\tnone\t/tank/Movie  library\t1700000000\t131072\tlz4\t500\t0\n'
printf 'tank/media\t99\t300\t500\t/tank/media\t1700000000\t131072\tlz4\t-\t90\n'
printf 'tank/missing\t50\t300\tnone\tnone\t1700000000\t131072\toff\n'
printf 'tank/invalid\t100\t300\tnone\tnone\t1700000000\t131072\toff\t25B\t-2\n'
printf 'tank/partial\t0\t300\tnone\tnone\t1700000000\t131072\toff\t0\n'
`
	if err := os.WriteFile(filepath.Join(dir, "zfs"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	datasets, err := New().DatasetList(t.Context(), "tank")
	if err != nil {
		t.Fatal(err)
	}
	if len(datasets) != 5 {
		t.Fatalf("expected 5 datasets, got %v", datasets)
	}
	root := datasets[0]
	if root.Used != 700 || root.Mountpoint != "/tank/Movie  library" || root.CreatedAt != "2023-11-14T22:13:20Z" ||
		root.RecordSize != "131072" || root.Compression != "lz4" {
		t.Fatalf("incorrect dataset metadata: %+v", root)
	}
	for i, want := range [][2]int64{{500, 0}, {-1, 90}, {-1, -1}, {-1, -1}, {0, -1}} {
		ds := datasets[i]
		for j, got := range []*int64{ds.UsedByDataset, ds.UsedBySnapshots} {
			if want[j] == -1 {
				if got != nil {
					t.Errorf("%s counter %d = %d, want unavailable", ds.Name, j, *got)
				}
			} else if got == nil || *got != want[j] {
				t.Errorf("%s counter %d missing or incorrect, want %d", ds.Name, j, want[j])
			}
		}
	}
}

func TestPoolScrubStatus(t *testing.T) {
	for _, test := range []struct {
		name, scan, wantState string
	}{
		{"no scan", `{}`, ""},
		{"resilver", `{"function":"RESILVER","state":"SCANNING"}`, ""},
		{"running", `{"function":"SCRUB","state":"SCANNING","start_time":1700000000,"issued":25,"to_examine":100}`, "running"},
		{"paused", `{"function":"SCRUB","state":"SCANNING","scrub_pause":1700000001}`, "paused"},
		{"completed with errors", `{"function":"SCRUB","state":"FINISHED","end_time":1700000002,"processed":4096,"errors":2}`, "completed"},
		{"canceled", `{"function":"SCRUB","state":"CANCELED"}`, "canceled"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, err := parsePoolStatusJSON(`{"pools":{"floatlab":{"state":"ONLINE","error_count":0,"scan_stats":`+test.scan+`}}}`, "floatlab")
			if err != nil {
				t.Fatal(err)
			}
			if status.Health != "ONLINE" || status.Errors != "No known data errors" {
				t.Fatalf("unexpected pool health: %+v", status)
			}
			scrub := status.Scrub
			if test.wantState == "" {
				if scrub != nil {
					t.Fatalf("expected no scrub, got %+v", scrub)
				}
				return
			}
			if scrub == nil || scrub.State != test.wantState {
				t.Fatalf("expected scrub state %q, got %+v", test.wantState, scrub)
			}
			switch scrub.State {
			case "running":
				if scrub.StartedAt == nil || scrub.StartedAt.Unix() != 1700000000 ||
					scrub.CompletedAt != nil || scrub.ProgressPct == nil || *scrub.ProgressPct != 25 {
					t.Fatalf("unexpected running scrub: %+v", scrub)
				}
			case "completed":
				if scrub.CompletedAt == nil || scrub.CompletedAt.Unix() != 1700000002 ||
					scrub.ProgressPct != nil || scrub.RepairedBytes != 4096 || scrub.Errors != 2 {
					t.Fatalf("unexpected completed scrub: %+v", scrub)
				}
			}
		})
	}
}
