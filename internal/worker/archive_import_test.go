package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/operation"
	floatraft "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
	"go.uber.org/zap"
)

func archiveImportFixture(t *testing.T) (*Worker, StackArchiveImportPayload, string) {
	t.Helper()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "state.sqlite"), "node")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := rqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	store := config.NewStore(db)
	if err := store.CreateStack(t.Context(), &config.Stack{ID: "stack", Name: "new", PrimaryNodeID: "node", ZFSDataset: "floatlab/new", ComposeYAML: "name: new\nservices:\n  app: {image: alpine}\n"}); err != nil {
		t.Fatal(err)
	}
	node, err := floatraft.NewLocalNode(t.Context(), db, "node", zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	p := StackArchiveImportPayload{OperationID: "import-op", StackID: "stack", NodeID: "node", Dataset: "floatlab/new", Staging: t.TempDir()}
	if err := operation.NewStore(db).Create(t.Context(), operation.Operation{ID: p.OperationID, StackID: p.StackID, Action: "create", State: "running", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p.Staging, "data"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Staging, "data", "marker"), []byte("original-data"), 0640); err != nil {
		t.Fatal(err)
	}
	pool := hostclient.NewPool(zap.NewNop())
	t.Cleanup(pool.Close)
	root := filepath.Join(t.TempDir(), "root")
	socketDir, err := os.MkdirTemp("/tmp", "archive-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "host.sock")
	daemon := ipc.NewServer(socket, zap.NewNop())
	daemon.Handle("fs.dataset.create", func(_ context.Context, raw json.RawMessage) (any, error) {
		var payload ipc.DatasetCreatePayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
		if payload.Dataset != p.Dataset || payload.ArchiveImportID != p.OperationID {
			return nil, fmt.Errorf("ownership missing from atomic create")
		}
		acknowledged := p.OperationID
		if data, err := os.ReadFile(filepath.Join(filepath.Dir(root), "reply-owner")); err == nil {
			acknowledged = string(data)
		}
		marker := filepath.Join(root, compose.ProjectStateDir, "archive-import")
		owner, err := os.ReadFile(marker)
		if err == nil {
			if string(owner) != p.OperationID {
				return nil, fmt.Errorf("wrong owner")
			}
			return map[string]string{"archive_import_id": acknowledged}, nil
		}
		if _, err := os.Stat(root); err == nil {
			return nil, fmt.Errorf("unowned destination")
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(root), "host-failure")); err == nil {
			return nil, fmt.Errorf("ZFS create failed")
		}
		if err := os.MkdirAll(filepath.Dir(marker), 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(marker, []byte(p.OperationID), 0600); err != nil {
			return nil, err
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(root), "lose-reply")); err == nil {
			return nil, fmt.Errorf("lost create reply")
		}
		return map[string]string{"archive_import_id": acknowledged}, nil
	})
	daemonCtx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- daemon.Run(daemonCtx) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("test IPC did not start")
		}
		time.Sleep(time.Millisecond)
	}
	pool.Register("node", socket)
	return New(db, store, pool, node, zap.NewNop()), p, root
}

func ownArchiveDestination(t *testing.T, p StackArchiveImportPayload, root string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, compose.ProjectStateDir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, compose.ProjectStateDir, "archive-import"), []byte(p.OperationID), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveImportResumesCopyAndHandsOffOnce(t *testing.T) {
	w, p, root := archiveImportFixture(t)
	ownArchiveDestination(t, p, root)
	if err := w.db.Execute(t.Context(), []rqlite.Statement{{SQL: `CREATE TRIGGER interrupt_archive BEFORE UPDATE OF checkpoint ON operations WHEN NEW.checkpoint='archive-provisioning' BEGIN SELECT RAISE(ABORT,'interrupted'); END`}}); err != nil {
		t.Fatal(err)
	}
	if err := w.importArchiveProject(t.Context(), p, root); err == nil {
		t.Fatal("injected failure did not interrupt")
	}
	if _, err := os.Stat(p.Staging); err != nil {
		t.Fatal("resumable staging deleted", err)
	}
	if _, ok := w.raft.FSM().State(p.StackID); ok {
		t.Fatal("provisioning started before data copy completed")
	}
	if err := w.db.Execute(t.Context(), []rqlite.Statement{{SQL: `DROP TRIGGER interrupt_archive`}}); err != nil {
		t.Fatal(err)
	}
	if err := w.importArchiveProject(t.Context(), p, root); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "data", "marker"))
	if err != nil || string(data) != "original-data" {
		t.Fatal("restored data differs", err)
	}
	state, ok := w.raft.FSM().State(p.StackID)
	if !ok || state.State != run.StateProvisioning {
		t.Fatalf("not handed to provisioner: %+v", state)
	}
	if _, err := os.Stat(p.Staging); !os.IsNotExist(err) {
		t.Fatal("completed staging retained")
	}
	if err := os.WriteFile(filepath.Join(root, "data", "marker"), []byte("provisioner-data"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := w.importArchiveProject(t.Context(), p, root); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(filepath.Join(root, "data", "marker"))
	if string(data) != "provisioner-data" {
		t.Fatal("completion retry overwrote provisioner data")
	}
}

func TestArchiveImportRefusesUnownedDestinationAndHostFailure(t *testing.T) {
	for _, kind := range []string{"unowned", "wrong-owner", "host-failure"} {
		t.Run(kind, func(t *testing.T) {
			w, p, root := archiveImportFixture(t)
			if kind == "unowned" {
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "unrelated"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "wrong-owner" {
				wrong := p
				wrong.OperationID = "other"
				ownArchiveDestination(t, wrong, root)
			}
			if kind == "host-failure" {
				if err := os.WriteFile(filepath.Join(filepath.Dir(root), "host-failure"), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.importArchiveProject(t.Context(), p, root); err == nil {
				t.Fatal("unsafe import succeeded")
			}
			if _, ok := w.raft.FSM().State(p.StackID); ok {
				t.Fatal("unsafe import entered provisioning")
			}
			if _, err := os.Stat(p.Staging); err != nil {
				t.Fatal("failure discarded retry source")
			}
			if kind == "unowned" {
				data, _ := os.ReadFile(filepath.Join(root, "unrelated"))
				if string(data) != "keep" {
					t.Fatal("unrelated data changed")
				}
			}
		})
	}
	if err := cleanupArchiveStaging(t.TempDir()); err == nil {
		t.Fatal("cleanup accepted arbitrary directory")
	}
}

func TestArchiveImportRetriesAfterDatasetCreationReplyIsLost(t *testing.T) {
	w, p, root := archiveImportFixture(t)
	flag := filepath.Join(filepath.Dir(root), "lose-reply")
	if err := os.WriteFile(flag, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.importArchiveProject(t.Context(), p, root); err == nil {
		t.Fatal("lost reply did not interrupt import")
	}
	if _, err := os.Stat(filepath.Join(root, compose.ProjectStateDir, "archive-import")); err != nil {
		t.Fatal("atomic ownership lost", err)
	}
	if _, ok := w.raft.FSM().State(p.StackID); ok {
		t.Fatal("unacknowledged creation entered provisioning")
	}
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	if err := w.importArchiveProject(t.Context(), p, root); err != nil {
		t.Fatal("retry rejected its own created dataset", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "data", "marker"))
	if err != nil || string(data) != "original-data" {
		t.Fatal("replayed import data differs", err)
	}
}

func TestArchiveImportRequiresMatchingHostOwnershipAcknowledgement(t *testing.T) {
	for _, ack := range []string{"", "other-operation"} {
		t.Run("ack-"+ack, func(t *testing.T) {
			w, p, root := archiveImportFixture(t)
			if err := os.WriteFile(filepath.Join(filepath.Dir(root), "reply-owner"), []byte(ack), 0600); err != nil {
				t.Fatal(err)
			}
			if err := w.importArchiveProject(t.Context(), p, root); err == nil {
				t.Fatal("missing or mismatched host ownership acknowledgement accepted")
			}
			if _, exists := w.raft.FSM().State(p.StackID); exists {
				t.Fatal("unconfirmed host entered provisioning")
			}
			if _, err := os.Stat(filepath.Join(root, "data", "marker")); !os.IsNotExist(err) {
				t.Fatal("data copied without host ownership acknowledgement")
			}
			if _, err := os.Stat(p.Staging); err != nil {
				t.Fatal("retry source discarded without host acknowledgement", err)
			}
		})
	}
}
