package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/pkg/zfsbackup"
)

func configFile(t *testing.T, raw string) string {
	t.Helper()
	p := t.TempDir() + "/config.toml"
	if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestValidate(t *testing.T) {
	for _, s := range []string{
		"dataset='tank/d'\nsource=''\ndest='peer:tank/d'\nfreq='1h'",
		"dataset='tank/d'\nsource='peer:tank/a'\nfreq='1h'\n[b]\ndataset='tank/d/nested'\nsnapshot='h/1'",
		"", "snapshot='m/1'", "dataset='tank/a'",
		"local='tank/a'\nsnapshot='m/1'",
		"dataset='tank/a'\nsnapshot='48/h'",
		"dataset='tank/a'\nsource='host:tank/source'",
		"dataset='tank/a'\nfreq='1h'\nsource='host:tank/source'\ndest='host:tank/dest'",
		"dataset='tank/a'\nfreq='1h'\nsnapshot='h/1'",
		"dataset='tank/a'\nfreq='1/h'\ndest='host:tank/data'",
		"dataset='tank/a'\nfreq='1h'\ndest='tank/data'",
		"dataset='tank/a'\nfreq='1h'\ndest='host:tank/data'\nretention='h/1'",
		"dataset='tank/a'\nsnapshot='h/7'\n[b]\ndataset='tank/a'\nsnapshot='h/9'",
		"dataset='tank/a'\nsnapshot='h/7'\n[b]\ndataset='tank/a'\nsource='host:tank/b'\nfreq='1h'",
		"dataset='tank/a'\ndest='host:tank/b'\nfreq='1h'\n[b]\ndataset='tank/b'\ndest='host:tank/b'\nfreq='1h'",
	} {
		if _, err := loadConfig(configFile(t, "[a]\n"+s)); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestCommands(t *testing.T) {
	for _, args := range [][]string{{"send", "host:tank/s", "tank/d"}, {"recv", "tank/s", "host:tank/d"}, {"list"}, {"snap", "bad host:tank/a"}, {"remove", "tank/a"}, {"send", "tank/a", "-oTest:tank/d"}, {"service", "extra"}, {"snap", "tank/a", "--label", "bad,name"}} {
		cmd := rootCommand(zfsbackup.Manager{})
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if cmd.Execute() == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

type recorder struct {
	calls []string
	block chan struct{}
	fail  bool
}

func (r *recorder) Capture(ctx context.Context, ds string, _ bool) (zfsbackup.BackupSnapshot, []string, error) {
	if r.block != nil {
		select {
		case <-r.block:
		case <-ctx.Done():
			return zfsbackup.BackupSnapshot{}, nil, ctx.Err()
		}
	}
	r.calls = append(r.calls, "capture "+ds)
	return zfsbackup.BackupSnapshot{Name: "fl-000001"}, []string{ds}, nil
}
func (r *recorder) Replicate(_ context.Context, src, dst zfsbackup.Endpoint, p *zfsbackup.BackupSnapshot) (*zfsbackup.TreeResult, error) {
	name := ""
	if p != nil {
		name = "@" + p.Name
	}
	r.calls = append(r.calls, fmt.Sprintf("%s%s -> %s", src, name, dst))
	if r.fail {
		return nil, errors.New("offline")
	}
	local := src.Dataset
	if src.Host != "" {
		local = dst.Dataset
	}
	return &zfsbackup.TreeResult{Datasets: []string{local}}, nil
}
func (r *recorder) Prune(_ context.Context, ds string, _ []zfsbackup.RetentionTier) (int, error) {
	r.calls = append(r.calls, "prune "+ds)
	return 1, nil
}

func TestIndependentSchedulesAndSharedPoint(t *testing.T) {
	groups, err := loadConfig(configFile(t, `[a]
dataset="tank/photos"
snapshot="h/48 d/45 mo/48"
dest="user@a:tank/p"
freq="15m"
[b]
dataset="tank/photos"
dest="b:tank/p"
freq="2h"
[c]
dataset="tank/local"
source="c:tank/offsite"
freq="1h"
snapshot="m/3"
`))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	r := &recorder{}
	s := scheduler{engine: r, log: log.New(&logs, "", 0)}
	tick := func(g *group, h, m int, want string) {
		t.Helper()
		r.calls = nil
		s.tick(t.Context(), []*group{g}, time.Date(2026, 1, 1, h, m, 0, 0, time.UTC))
		s.workers.Wait()
		if got := strings.Join(r.calls, ","); got != want {
			t.Fatalf("%s got %q want %q", logs.String(), got, want)
		}
	}
	tick(groups[0], 0, 0, "capture tank/photos,tank/photos@fl-000001 -> user@a:tank/p,tank/photos@fl-000001 -> b:tank/p,prune tank/photos")
	tick(groups[0], 1, 15, "capture tank/photos,tank/photos@fl-000001 -> user@a:tank/p,prune tank/photos")
	tick(groups[1], 1, 15, "")
	tick(groups[1], 1, 0, "c:tank/offsite -> tank/local,prune tank/local")
	r.fail = true
	tick(groups[1], 2, 0, "c:tank/offsite -> tank/local")
	r.fail = false
	tick(groups[1], 3, 0, "c:tank/offsite -> tank/local,prune tank/local")
}

func TestSkipOverlappingRun(t *testing.T) {
	var logs bytes.Buffer
	r := &recorder{block: make(chan struct{})}
	s := scheduler{engine: r, log: log.New(&logs, "", 0)}
	groups := []*group{{dataset: "tank/x", tiers: []zfsbackup.RetentionTier{{Interval: "1m", Retain: 1}}}}
	s.tick(t.Context(), groups, time.Now())
	s.tick(t.Context(), groups, time.Now().Add(time.Minute))
	close(r.block)
	s.workers.Wait()
	if len(r.calls) != 2 || !strings.Contains(logs.String(), "skipped") {
		t.Fatal(r.calls, logs.String())
	}
}
