//go:build integration

// Adapted from moddengine/modd-zfs-backup integration_test.go (017f918).
// Run exclusively inside the disposable guest created by e2e.sh.
package zfsbackup_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	zfs       = "/usr/sbin/zfs"
	fl        = "/usr/local/bin/flzfs"
	faultPath = "/run/flzfs-test/fault"
	remote    = "flsource@127.0.0.1:"
	destHost  = "127.0.0.1:"
)

func run(t *testing.T, exe string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", exe, args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func fail(t *testing.T, args ...string) {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), fl, args...).CombinedOutput()
	if err == nil {
		t.Fatalf("unexpected success %v: %s", args, out)
	}
	t.Logf("expected failure: %s", out)
}
func fault(t *testing.T, value string) {
	t.Helper()
	if err := os.WriteFile(faultPath, []byte(value), 0644); err != nil {
		t.Fatal(err)
	}
}
func setup(t *testing.T, name string) (string, string) {
	t.Helper()
	if os.Getenv("FLZFS_INTEGRATION") != "1" {
		t.Skip("use tests/zfsbackup/e2e.sh")
	}
	if _, err := os.Stat("/run/flzfs-test"); err != nil || os.Geteuid() != 0 {
		t.Fatal("missing disposable guest fixture")
	}
	fault(t, "")
	t.Cleanup(func() { fault(t, "") })
	name += fmt.Sprintf("-%d", time.Now().UnixNano())
	src, dst := "flsource/"+name, "flbackup/"+name
	run(t, zfs, "create", "-o", "mountpoint=/mnt/"+name, src)
	return src, dst
}
func get(t *testing.T, ds, prop string) string {
	return run(t, zfs, "get", "-H", "-p", "-o", "value", prop, ds)
}
func names(t *testing.T, ds string) string {
	return run(t, zfs, "list", "-H", "-t", "snapshot", "-o", "name", "-s", "createtxg", "-d", "1", ds)
}
func same(t *testing.T, src, dst, point string) {
	t.Helper()
	if get(t, src+"@"+point, "guid") != get(t, dst+"@"+point, "guid") {
		t.Fatal("snapshot GUID differs", point)
	}
}

func TestManual(t *testing.T) {
	src, _ := setup(t, "manual")
	target := run(t, fl, "snap", src, "--label", "before")
	if !strings.HasPrefix(target, src+"@user-") || !strings.Contains(run(t, fl, "list", src), target) {
		t.Fatal(target)
	}
	run(t, zfs, "hold", "outside", target)
	fail(t, "remove", target)
	run(t, zfs, "release", "outside", target)
	run(t, fl, "remove", target)
	if names(t, src) != "" {
		t.Fatal("manual snapshot remains")
	}
}

func TestTransfers(t *testing.T) {
	for _, mode := range []string{"send", "recv"} {
		t.Run(mode, func(t *testing.T) {
			src, dst := setup(t, mode)
			args := []string{"send", src, destHost + dst}
			if mode == "recv" {
				args = []string{"recv", remote + src, dst}
			}
			run(t, zfs, "snapshot", src+"@fl-000001")
			manual := run(t, fl, "snap", src)
			run(t, zfs, "snapshot", src+"@fl-000002")
			run(t, fl, args...)
			for _, name := range []string{"fl-000001", "fl-000002"} {
				same(t, src, dst, name)
			}
			if strings.Contains(names(t, dst), "user-") || get(t, dst, "readonly") != "on" || get(t, dst, "mounted") != "no" {
				t.Fatal("invalid backup properties or intermediate history")
			}
			if err := os.WriteFile("/mnt/"+strings.TrimPrefix(src, "flsource/")+"/payload", []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
			run(t, zfs, "snapshot", src+"@fl-000003")
			run(t, fl, args...)
			same(t, src, dst, "fl-000003")
			if !strings.Contains(names(t, src), manual) {
				t.Fatal("manual point lost")
			}
			if mode == "send" {
				run(t, fl, "send", src, destHost+dst+"2")
				same(t, src, dst+"2", "fl-000003")
				if get(t, src+"@fl-000003", "userrefs") != "2" {
					t.Fatal("missing independent holds")
				}
			}
			run(t, zfs, "snapshot", dst+"@foreign")
			fail(t, args...)
			if !strings.Contains(names(t, dst), "@foreign") {
				t.Fatal("destination diverged and was replaced")
			}
		})
	}
}

func TestExistingAndUnrelated(t *testing.T) {
	src, dst := setup(t, "existing")
	run(t, zfs, "create", dst)
	run(t, zfs, "snapshot", dst+"@fl-000010")
	run(t, zfs, "snapshot", src+"@fl-000010")
	fail(t, "recv", remote+src, dst)
	if get(t, dst+"@fl-000010", "guid") == get(t, src+"@fl-000010", "guid") {
		t.Fatal("destination replaced")
	}
	dst += "matching"
	run(t, "bash", "-o", "pipefail", "-c", fmt.Sprintf("%s send %s@fl-000010 | %s receive -u -o canmount=noauto -o readonly=off %s", zfs, src, zfs, dst))
	run(t, zfs, "snapshot", src+"@fl-000011")
	run(t, fl, "recv", remote+src, dst)
	same(t, src, dst, "fl-000011")
	if get(t, dst, "readonly") != "off" || get(t, dst, "canmount") != "noauto" {
		t.Fatal("matching dataset properties changed")
	}
}

func TestRecovery(t *testing.T) {
	for _, tc := range []string{"interrupt", "disconnect"} {
		t.Run(tc, func(t *testing.T) {
			src, dst := setup(t, tc)
			fault(t, "deny")
			fail(t, "recv", remote+src, dst)
			if names(t, src) != "" {
				t.Fatal("unexpected snapshot")
			}
			run(t, "dd", "if=/dev/urandom", "of=/mnt/"+strings.TrimPrefix(src, "flsource/")+"/payload", "bs=1M", "count=8", "status=none")
			fault(t, tc)
			fail(t, "recv", remote+src, dst)
			if get(t, dst, "receive_resume_token") == "-" {
				t.Fatal("missing receive token")
			}
			fault(t, "")
			run(t, fl, "recv", remote+src, dst)
			if get(t, dst, "readonly") != "on" || get(t, dst, "mounted") != "no" {
				t.Fatal("resumed backup not protected")
			}
			if get(t, dst, "receive_resume_token") != "-" {
				t.Fatal("receive incomplete")
			}
			for _, p := range strings.Fields(names(t, src)) {
				same(t, src, dst, strings.Split(p, "@")[1])
			}
		})
	}
}

func TestService(t *testing.T) {
	push, pushed := setup(t, "push")
	pull, pulled := setup(t, "pull")
	local, _ := setup(t, "local")
	manual := run(t, fl, "snap", local)
	for _, ds := range []string{push, pull} {
		run(t, zfs, "create", ds+"/child")
	}
	for _, ds := range []string{push, pull, local} {
		for _, s := range []string{"fl-000001", "fl-000002", "fl-000003"} {
			run(t, zfs, "snapshot", "-r", ds+"@"+s)
		}
	}
	path := t.TempDir() + "/test.toml"
	config := fmt.Sprintf(`[push]
dataset="%s"
dest="%s%s"
freq="1m"
snapshot="m/1"
[pull]
dataset="%s"
source="%s%s"
freq="1m"
snapshot="m/1"
[local]
dataset="%s"
snapshot="m/1"
`, push, destHost, pushed, pulled, remote, pull, local)
	if err := os.WriteFile(path, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	start := func() *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), fl, "service", "--config", path)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	stop := func(cmd *exec.Cmd) {
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	cmd := start()
	time.Sleep(300 * time.Millisecond)
	stop(cmd)
	cmd = start()
	defer stop(cmd)
	deadline := time.Now().Add(140 * time.Second)
	for {
		if err := exec.Command(zfs, "list", "-H", pulled+"/child", pushed+"/child").Run(); err == nil {
			ready := true
			for _, ds := range []string{push, pulled, local, push + "/child", pulled + "/child"} {
				values := names(t, ds)
				if !strings.Contains(values, "@fl-") || strings.Contains(values, "@fl-000002") {
					ready = false
				}
			}
			if ready && strings.Count(names(t, pushed), "@fl-") >= 3 && len(strings.Fields(names(t, pulled))) > 0 {
				// A partially seeded pull may contain only its first point. Require the exact
				// newest source GUID and pruning of the middle point before shutdown.
				parts := strings.Fields(names(t, pull))
				latest := strings.Split(parts[len(parts)-1], "@")[1]
				if !strings.Contains(names(t, pulled), "@"+latest) {
					time.Sleep(time.Second)
					continue
				}
				same(t, pull, pulled, latest)
				if !strings.Contains(names(t, pulled+"/child"), "@"+latest) {
					time.Sleep(time.Second)
					continue
				}
				same(t, pull+"/child", pulled+"/child", latest)
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduled captures, transfers or pruning did not complete")
		}
		time.Sleep(time.Second)
	}
	if !strings.Contains(names(t, local), manual) {
		t.Fatal("pruned manual snapshot")
	}
	for _, ds := range []string{pushed, pull, pushed + "/child", pull + "/child"} {
		if !strings.Contains(names(t, ds), "@fl-000002") {
			t.Fatalf("pruned remote history %s", ds)
		}
	}
	for _, p := range strings.Fields(names(t, pulled)) {
		same(t, pull, pulled, strings.Split(p, "@")[1])
	}
}

func TestRecursive(t *testing.T) {
	for _, mode := range []string{"send", "recv"} {
		t.Run(mode, func(t *testing.T) {
			src, dst := setup(t, "tree"+mode)
			args := []string{"send", src, destHost + dst}
			if mode == "recv" {
				args = []string{"recv", remote + src, dst}
			}
			run(t, zfs, "create", "-p", src+"/child/data")
			run(t, zfs, "create", "-V", "4M", src+"/volume")
			run(t, zfs, "snapshot", "-r", src+"@fl-000031")
			run(t, zfs, "snapshot", src+"/child@user-ignore")
			run(t, zfs, "snapshot", "-r", src+"@fl-000032")
			run(t, fl, args...)
			for _, suffix := range []string{"", "/child", "/child/data", "/volume"} {
				for _, p := range []string{"fl-000031", "fl-000032"} {
					same(t, src+suffix, dst+suffix, p)
				}
			}
			if get(t, dst+"/volume", "readonly") != "on" || get(t, dst+"/volume", "volmode") != "none" {
				t.Fatal("received volume not protected")
			}
			if strings.Contains(names(t, dst+"/child"), "user-") {
				t.Fatal("included manual child snapshot")
			}
			run(t, zfs, "create", dst+"/unrelated")
			run(t, zfs, "snapshot", dst+"/unrelated@keep")
			// The previous root point no longer covers the whole tree.
			run(t, zfs, "create", src+"/new")
			run(t, fl, args...)
			points := strings.Fields(names(t, src))
			latest := strings.Split(points[len(points)-1], "@")[1]
			for _, suffix := range []string{"", "/child", "/child/data", "/volume", "/new"} {
				same(t, src+suffix, dst+suffix, latest)
			}
			if !strings.Contains(names(t, dst+"/unrelated"), "@keep") {
				t.Fatal("lost unrelated backup child")
			}
			run(t, zfs, "snapshot", dst+"/child@foreign")
			run(t, zfs, "snapshot", "-r", src+"@fl-000033")
			fail(t, args...)
			if strings.Contains(names(t, dst), "@fl-000033") {
				t.Fatal("advanced root despite child conflict")
			}
		})
	}
}

func TestInterruptedChild(t *testing.T) {
	src, dst := setup(t, "childresume")
	run(t, zfs, "create", src+"/child")
	run(t, "dd", "if=/dev/urandom", "of=/mnt/"+strings.TrimPrefix(src, "flsource/")+"/child/data", "bs=1M", "count=8", "status=none")
	fault(t, "child")
	fail(t, "recv", remote+src, dst)
	if get(t, dst+"/child", "receive_resume_token") == "-" {
		t.Fatal("missing child receive token")
	}
	fault(t, "")
	run(t, fl, "recv", remote+src, dst)
	for _, p := range strings.Fields(names(t, src)) {
		s := strings.Split(p, "@")[1]
		same(t, src, dst, s)
		same(t, src+"/child", dst+"/child", s)
	}
}
