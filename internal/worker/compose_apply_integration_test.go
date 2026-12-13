//go:build integrationcoverage

package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/operation"
	"github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Run a second, isolated worker against the appliance daemon. The local catalog
// keeps interrupted operations and damaged project metadata out of the live queue.
func TestWorkerIntegration(t *testing.T) {
	if os.Getenv("FLOATLAB_WORKER_INTEGRATION") != "1" {
		t.Skip("requires the disposable integration appliance")
	}
	ctx := t.Context()
	const node = "local"
	name := "apply-" + uuid.NewString()
	dataset := "floatlab/" + name
	root := "/" + dataset
	zfs := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("zfs", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("zfs %v: %s: %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	zfs("create", "-o", "mountpoint="+root, "-o", "floatlab:test="+name, dataset)
	t.Cleanup(func() {
		if zfs("get", "-H", "-o", "value", "floatlab:test", dataset) != name {
			t.Fatal("refusing to remove a dataset with a changed owner")
		}
		zfs("destroy", "-r", dataset)
	})

	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "queue.sqlite"), node)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(rqlite.Migrate(ctx, db))
	check(config.Migrate(ctx, db))
	catalog := config.NewStore(db)
	const original = "services:\n  app:\n    image: alpine:3.20\n"
	const edited = original + "    command: [sleep, '60']\n"
	stack := &config.Stack{Name: name, PrimaryNodeID: node, ZFSDataset: dataset, ComposeYAML: original}
	check(catalog.CreateStack(ctx, stack))
	lifecycle, err := raft.NewLocalNode(ctx, db, node, zap.NewNop())
	check(err)
	generation := time.Now().UTC()
	check(lifecycle.Apply(run.StackStateChanged{StackID: stack.ID, NodeID: node, To: run.StateIdle, Timestamp: generation}, time.Second))
	hosts := hostclient.NewPool(zap.NewNop())
	defer hosts.Close()
	hosts.Register(node, "/run/floatlab/hostd.sock")
	ops := operation.NewStore(db)
	job := StackApplyPayload{StackID: stack.ID, NodeID: node, DatasetPath: dataset, Previous: original, Candidate: edited, ExpectedState: run.StateIdle, ExpectedUpdatedAt: generation}

	// Each worker starts with only the durable task, catalog and lifecycle state.
	dispatch := func(p StackApplyPayload, checkpoint, reason string) {
		t.Helper()
		p.OperationID = uuid.NewString()
		check(ops.Create(ctx, operation.Operation{ID: p.OperationID, StackID: stack.ID, Action: "apply", State: "pending"}))
		check(EnqueueTask(ctx, db, "apply-"+p.OperationID, TaskStackApply, stack.ID, p))
		restarted, err := raft.NewLocalNode(ctx, db, node, zap.NewNop())
		check(err)
		check(New(db, catalog, hosts, restarted, zap.NewNop()).poll(ctx))
		op, err := ops.Get(ctx, p.OperationID)
		check(err)
		wantState := "failed"
		if checkpoint == applyDone {
			wantState = "succeeded"
		}
		if op.State != wantState || op.Checkpoint != checkpoint || !strings.Contains(op.Error, reason) {
			t.Fatalf("want %s (%s), got %+v", checkpoint, reason, op)
		}
	}
	assertSource := func(want string) {
		t.Helper()
		got, err := catalog.ReadStackCompose(ctx, stack.ID)
		check(err)
		path, err := compose.ProjectSourcePath(dataset)
		check(err)
		published, err := compose.ReadProjectSource(path)
		check(err)
		if got != want || published != want {
			t.Fatalf("catalog=%q project=%q want=%q", got, published, want)
		}
	}

	// Replay an interrupted commit, then a terminal checkpoint whose operation
	// has not yet been marked complete. Neither needs to start a workload.
	p := job
	p.Phase = applyCommit
	dispatch(p, applyDone, "")
	assertSource(edited)
	p.Phase = applyDone
	dispatch(p, applyDone, "")
	assertSource(edited)
	p.Phase = applyUndoSave
	p.Failure = "interrupted publication"
	dispatch(p, "rolled-back", p.Failure)
	assertSource(original)

	// A newer edit wins even if a task already passed preflight. During
	// publication the worker also refuses to overwrite it with the old source.
	p = job
	p.Previous = original + "# previous revision\n"
	dispatch(p, "preflight", "saved Compose configuration changed")
	p.Phase = applyChanging
	dispatch(p, "rolled-back", "saved Compose configuration changed")
	p.Phase = applyCommit
	dispatch(p, "rollback-failed", "saved Compose configuration changed")
	assertSource(original)

	p = job
	p.NodeID = "former-owner"
	dispatch(p, "stale", "placement changed")
	p = job
	p.ExpectedUpdatedAt = generation.Add(-time.Minute)
	dispatch(p, "preflight", "state changed")
	p.Phase = applyPreparing
	p.ExpectedState = run.StateRunningPrimary
	p.Lifecycle = run.StackStateChanged{StackID: stack.ID, NodeID: node, From: p.ExpectedState, To: run.StateUpdating, ExpectedUpdatedAt: p.ExpectedUpdatedAt, Timestamp: generation, Event: run.EventUpdateStack}
	dispatch(p, "stale", "state changed")

	// Fail before starting any containers: an unavailable registry and a bind
	// source that would shadow a regular file must both preserve the project.
	p = job
	p.Candidate = edited + "    networks: [missing]\nnetworks:\n  missing: {external: true, name: " + name + "}\n"
	dispatch(p, "preflight", "external network")
	p.Candidate = "services:\n  app:\n    image: 127.0.0.1:1/unavailable:1.0\n"
	dispatch(p, "preflight", "prepare changed images")
	check(os.WriteFile(filepath.Join(root, "data"), []byte("original bytes"), 0600))
	p.Candidate = edited + "    volumes: ['./data:/data']\n"
	dispatch(p, "rolled-back", "must be a directory")
	data, err := os.ReadFile(filepath.Join(root, "data"))
	check(err)
	if string(data) != "original bytes" {
		t.Fatalf("bind source changed: %q", data)
	}
	assertSource(original)

	// A project metadata directory with unsafe permissions prevents both
	// publication and rollback. The catalog must still revert its own write.
	state := filepath.Join(root, compose.ProjectStateDir)
	check(os.Chmod(state, 0755))
	dispatch(job, "rollback-failed", "private directory")
	check(os.Chmod(state, 0700))
	assertSource(original)
	dispatch(job, applyDone, "")
	assertSource(edited)
}
