package zfsbackup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type mockExecutor struct {
	output func(string, []string) (string, error)
	stream func(Endpoint, []string, Endpoint, []string) (int64, error)
}

func (x mockExecutor) Output(_ context.Context, h string, args ...string) (string, error) {
	return x.output(h, args)
}
func (x mockExecutor) Stream(_ context.Context, s Endpoint, a []string, d Endpoint, b []string) (int64, error) {
	return x.stream(s, a, d, b)
}
func unlocked(context.Context, string) (func(), error) { return func() {}, nil }

func TestFreshnessAndCollision(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	stamp, _ := AutomatedSnapshotName(now)
	for _, tc := range []struct {
		age          int
		create, fail bool
	}{
		{0, false, false}, {5, false, false}, {6, false, false}, {7, true, false}, {-2, false, true}, {100, true, true},
	} {
		t.Run(fmt.Sprint(tc.age), func(t *testing.T) {
			created := false
			ex := mockExecutor{output: func(h string, args []string) (string, error) {
				switch args[0] {
				case "list":
					if created {
						return fmt.Sprintf("tank/data\t100\t1\t1\tfilesystem\ntank/data@%s\t3\t%d\t3\tsnapshot", stamp, now.Unix()), nil
					}
					return fmt.Sprintf("tank/data\t100\t1\t1\tfilesystem\ntank/data@fl-000000\t1\t%d\t2\tsnapshot\ntank/data@user-manual\t2\t%d\t4\tsnapshot", now.Unix()-int64(tc.age), now.Unix()), nil
				case "snapshot":
					created = true
					if tc.fail {
						return "", errors.New("snapshot already exists")
					}
					if args[1] != "tank/data@"+stamp {
						t.Fatal(args)
					}
					return "", nil
				}
				t.Fatal(args)
				return "", nil
			}}
			m := Manager{ex, func() time.Time { return now }, unlocked}
			s, _, err := m.Capture(t.Context(), "tank/data", false)
			if (err != nil) != tc.fail || created != tc.create || err == nil && (!IsAutomatedSnapshot(s.Name) || created != (s.Name == stamp)) {
				t.Fatal(s, err, created)
			}
		})
	}
}

func TestEndpointParsingAndQuoting(t *testing.T) {
	for _, v := range []string{"a:tank/photos", "root@local-alias:tank/snapshots/a:b"} {
		e, err := Remote(v)
		if err != nil || e.String() != v {
			t.Fatal(e, err)
		}
	}
	for _, v := range []string{"-oProxy:tank/a", "host:tank/../a", "user@x;echo:tank/a", "tank/data", "host:tank/a@bad", "host:tank/a\nb"} {
		if _, err := Remote(v); err == nil {
			t.Fatal(v)
		}
	}
	args := sshArgs("x", []string{"a'b", "$var"})
	if !slices.Contains(args, "BatchMode=yes") || !slices.Contains(args, "StrictHostKeyChecking=yes") || args[len(args)-2] != "'a'\\''b'" || args[len(args)-1] != "'$var'" {
		t.Fatal(args)
	}
}

func TestSelectiveIncrementalsAndProtection(t *testing.T) {
	for _, pull := range []bool{false, true} {
		src, dst := Endpoint{Dataset: "tank/data"}, Endpoint{Dataset: "pool/dest"}
		if pull {
			src.Host = "user@source"
		} else {
			dst.Host = "dest"
		}
		var sends, mutations []string
		var received []string
		now := time.Unix(1800000000, 0)
		ex := mockExecutor{
			output: func(host string, args []string) (string, error) {
				last := args[len(args)-1]
				switch args[0] {
				case "list":
					switch last {
					case "tank/data":
						if host != src.Host {
							t.Fatal(host)
						}
						return "tank/data\t100\t1\t1\tfilesystem\ntank/data@fl-000001\t1\t1799999998\t2\tsnapshot\ntank/data@user-skip\t2\t1799999999\t3\tsnapshot\ntank/data@fl-000003\t3\t1800000000\t4\tsnapshot", nil
					case "pool":
						if len(received) == 0 {
							return "pool", nil
						}
						return "pool\npool/dest", nil
					case "pool/dest":
						return strings.Join(received, "\n"), nil
					}
				case "get":
					return "-", nil
				case "holds":
					return "tank/data@fl-000001\tflzfs:hold:foreign\tdate", nil
				case "hold", "release":
					if host != src.Host || strings.Contains(args[1], "foreign") {
						t.Fatal(host, args)
					}
					mutations = append(mutations, args[0]+" "+last)
					return "", nil
				}
				t.Fatal(host, args)
				return "", nil
			},
			stream: func(s Endpoint, a []string, d Endpoint, b []string) (int64, error) {
				if s != src || d != dst || slices.Contains(b, "-F") || slices.Contains(b, "readonly=on") != (len(received) == 0) {
					t.Fatal(s, d, a, b)
				}
				sends = append(sends, strings.Join(a, " "))
				name := strings.Split(a[len(a)-1], "@")[1]
				received = append(received, "pool/dest@"+name+"\t"+name[8:]+"\t1800000000")
				return 123, nil
			},
		}
		m := Manager{ex, func() time.Time { return now }, unlocked}
		res, err := m.Replicate(t.Context(), src, dst, nil)
		if err != nil || res.BytesSent != 246 || res.GUID != "3" || !reflect.DeepEqual(sends, []string{"send tank/data@fl-000001", "send -i tank/data@fl-000001 tank/data@fl-000003"}) {
			t.Fatal(res, err, sends)
		}
		if len(mutations) != 5 || mutations[2] != "hold tank/data@fl-000003" {
			t.Fatal(mutations)
		}
	}
}

func TestProtectedAndUnsafeRemoval(t *testing.T) {
	for _, props := range []string{"0\n-\n-\n-", "1\n-\n-\n-", "0\ntank/clone\n-\n-", "0\n-\n[\"peer\"]\n-", "0\n-\n-\n[\"peer\"]", ""} {
		destroyed := false
		ex := mockExecutor{output: func(_ string, args []string) (string, error) {
			if args[0] == "destroy" {
				destroyed = true
			}
			return props, nil
		}}
		m := Manager{Executor: ex, Lock: unlocked}
		for _, v := range []string{"tank/data", "tank/data@s1,s2", "tank/data@a%b", "tank/data@a@b"} {
			if m.Remove(t.Context(), v) == nil || destroyed {
				t.Fatal(v)
			}
		}
		err := m.Remove(t.Context(), "tank/data@fl-000002")
		if destroyed != (props == "0\n-\n-\n-") || destroyed != (err == nil) {
			t.Fatal(props, err)
		}
	}
}

func TestTokenIdentity(t *testing.T) {
	for _, tc := range []struct {
		target string
		valid  bool
	}{
		{"tank/a@fl-000001", true}, {"tank/b@fl-000001", false}, {"tank/a@user-manual", false}, {"unknown", false},
	} {
		ex := mockExecutor{output: func(string, []string) (string, error) { return "toname = " + tc.target + "\ntoguid = 0x1a", nil }}
		tr := transport{Manager: Manager{Executor: ex}, src: Endpoint{Dataset: "tank/a"}, historyPoints: []BackupSnapshot{{Name: "fl-000001", GUID: "26"}}}
		if err := tr.ValidateToken(t.Context(), "token"); (err == nil) != tc.valid {
			t.Fatal(tc, err)
		}
	}
}

func TestPipelineAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		send, recv string
		ok         bool
	}{
		{"printf payload", "cat >/dev/null", true}, {"exit 1", "exec sleep 15", false}, {"exec sleep 15", "exit 1", false}, {"exec sleep 15", "exec sleep 15", false},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		n, err := Pipe(ctx, cancel, exec.CommandContext(ctx, "sh", "-c", tc.send), exec.CommandContext(ctx, "sh", "-c", tc.recv))
		cancel()
		if (err == nil) != tc.ok || tc.ok && n != 7 {
			t.Fatal(tc, n, err)
		}
	}
	var d diagnostics
	p := make([]byte, 100000)
	if n, _ := d.Write(p); n != len(p) || len(d.String()) != 65536 {
		t.Fatal(n)
	}
}

func TestLockWaitCancellation(t *testing.T) {
	name := t.TempDir() + "/lock"
	a, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err = AcquireFileLock(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err = AcquireFileLock(ctx, b); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestRecursiveFreshnessRequiresCompleteTransaction(t *testing.T) {
	now := time.Date(2026, 2, 13, 10, 30, 0, 0, time.UTC)
	stamp, _ := AutomatedSnapshotName(now)
	for _, tc := range []struct {
		childTXG   string
		wantCreate bool
	}{{"", true}, {"3", true}, {"2", false}} {
		t.Run("child-"+tc.childTXG, func(t *testing.T) {
			created := false
			m := Manager{Clock: func() time.Time { return now }, Lock: unlocked, Executor: mockExecutor{output: func(_ string, args []string) (string, error) {
				switch args[0] {
				case "list":
					if !slices.Contains(args, "-r") {
						t.Fatal("missing recursive discovery")
					}
					rows := fmt.Sprintf("tank/a\t1\t1\t1\tfilesystem\ntank/a/sub\t2\t1\t1\tfilesystem\ntank/a@fl-000001\t3\t%d\t2\tsnapshot", now.Unix())
					if tc.childTXG != "" {
						rows += fmt.Sprintf("\ntank/a/sub@fl-000001\t4\t%d\t%s\tsnapshot", now.Unix(), tc.childTXG)
					}
					if created {
						rows += fmt.Sprintf("\ntank/a@%s\t5\t%d\t4\tsnapshot\ntank/a/sub@%s\t6\t%d\t4\tsnapshot", stamp, now.Unix(), stamp, now.Unix())
					}
					return rows, nil
				case "snapshot":
					if !slices.Equal(args, []string{"snapshot", "-r", "tank/a@" + stamp}) {
						t.Fatal(args)
					}
					created = true
					return "", nil
				}
				t.Fatal(args)
				return "", nil
			}}}
			point, paths, err := m.Capture(t.Context(), "tank/a", true)
			if err != nil || created != tc.wantCreate || !slices.Equal(paths, []string{"tank/a", "tank/a/sub"}) || created != (point.Name == stamp) {
				t.Fatal(point, paths, err)
			}
		})
	}
}

func TestPreserveUnverifiableReceive(t *testing.T) {
	for _, scenario := range []string{"temporary", "wrong-guid", "corrupt"} {
		t.Run(scenario, func(t *testing.T) {
			inspection := errors.New("temporary SSH failure")
			ex := mockExecutor{output: func(host string, args []string) (string, error) {
				switch args[0] {
				case "list":
					return "pool\npool/dst", nil
				case "get":
					return "token", nil
				case "holds":
					return "", nil
				case "send":
					if !slices.Equal(args, []string{"send", "-nvt", "token"}) {
						t.Fatal(args)
					}
					switch scenario {
					case "temporary":
						return "", inspection
					case "wrong-guid":
						return "toname = tank/a@fl-000001\ntoguid = 5", nil
					default:
						return "invalid token", nil
					}
				default:
					t.Fatal("unexpected mutation", args)
					return "", nil
				}
			}}
			tr := transport{Manager: Manager{Executor: ex}, src: Endpoint{Host: "remote", Dataset: "tank/a"}, dst: Endpoint{Dataset: "pool/dst"}, historyPoints: []BackupSnapshot{{Name: "fl-000001", GUID: "3"}}}
			_, err := tr.transfer(t.Context(), "fl-000001")
			if err == nil || scenario == "temporary" && !errors.Is(err, inspection) {
				t.Fatal(err)
			}
		})
	}
}

func TestRetentionProtectsClonesAndHolds(t *testing.T) {
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	var actions []string
	ex := mockExecutor{output: func(_ string, args []string) (string, error) {
		switch args[0] {
		case "list":
			if strings.Contains(args[len(args)-1], "@") {
				return args[len(args)-1], nil
			}
			return strings.Join([]string{
				"tank/a@fl-000001\t1\t1\t-\t-\t-",
				"tank/a@fl-000002\t2\t1\ttank/clone\t-\t-",
				"tank/a@fl-000003\t3\t1\t-\t-\t-",
				"tank/a@user-keep\t4\t1\t-\t-\t-",
				"tank/a@fl-000005\t5\t1\t-\t-\t-",
			}, "\n"), nil
		case "holds":
			return "tank/a@fl-000001\tother\tdate", nil
		case "get":
			return "0\n-\n-\n-", nil
		case "destroy":
			actions = append(actions, args[1])
			return "", nil
		}
		t.Fatal(args)
		return "", nil
	}}
	m := Manager{ex, func() time.Time { return now }, unlocked}
	n, err := m.Prune(t.Context(), "tank/a", []RetentionTier{{Interval: "1h", Retain: 1}})
	if err != nil || n != 1 || !slices.Equal(actions, []string{"tank/a@fl-000003"}) {
		t.Fatal(actions, err)
	}
}
