package failover

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/onsi/gomega"
	"go.uber.org/zap"

	"github.com/floatlab/floatlab-core/internal/hostnetwork"
	"github.com/floatlab/floatlab-core/internal/ipam"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/hostclient"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/notify"
	floatraft "github.com/floatlab/floatlab-core/pkg/raft"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/floatlab/floatlab-core/pkg/run"
)

// Exercise the legacy detector only against private IPC peers. Neither peer can
// invoke host commands or modify real datasets, addresses or containers.
func TestFailoverIntegration(t *testing.T) {
	if os.Getenv("FLOATLAB_FAILOVER_INTEGRATION") != "1" {
		t.Skip("run the disposable-appliance integration suite")
	}
	g := gomega.NewWithT(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	log := zap.NewNop()
	dir := t.TempDir()
	db, err := rqlite.OpenLocal(filepath.Join(dir, "control.sqlite"), "primary")
	g.Expect(err).NotTo(gomega.HaveOccurred())
	defer db.Close()
	g.Expect(rqlite.Migrate(ctx, db)).To(gomega.Succeed())
	g.Expect(config.Migrate(ctx, db)).To(gomega.Succeed())
	cfg := config.NewStore(db)
	node, err := floatraft.NewLocalNode(ctx, db, "primary", log)
	g.Expect(err).NotTo(gomega.HaveOccurred())
	for id, mode := range map[string]string{"web": "auto", "worker": "manual"} {
		g.Expect(cfg.CreateStack(ctx, &config.Stack{
			ID: id, Name: id, PrimaryNodeID: "primary", BackupNodeID: "backup",
			FailoverMode: mode, AutoTriggerAfter: "0s", ZFSDataset: "floatlab/" + id,
			ComposeYAML: "services:\n  app:\n    image: nginx:alpine\n    ports: [\"8080:80\"]\n",
		})).To(gomega.Succeed())
		g.Expect(node.Apply(run.StackStateChanged{StackID: id, To: run.StateRunningPrimary, Timestamp: time.Now().UTC()}, time.Second)).To(gomega.Succeed())
	}

	pool := ipam.Pool{Name: "lan", CIDR: "192.0.2.0/24", StartIP: "192.0.2.20", EndIP: "192.0.2.30", NodeIDs: []string{"primary", "backup"}}
	g.Expect(ipam.SavePool(ctx, db, &pool)).To(gomega.Succeed())
	ip, err := ipam.AllocateIPv4(ctx, db, pool, "web")
	g.Expect(err).NotTo(gomega.HaveOccurred())
	g.Expect(ipam.ActivateIPv4(ctx, db, "web")).To(gomega.Succeed())
	g.Expect(db.Execute(ctx, []rqlite.Statement{
		{SQL: `INSERT INTO stack_runtime(stack_id,stack_ip,network_pool,active_node_id,updated_at) VALUES('web',?,?,'primary',?)`, Params: []any{ip, pool.ID, time.Now().UTC()}},
		{SQL: `INSERT INTO ip_reservations(id,stack_id,service,address,prefix_pool,allocated_at) VALUES('legacy','worker','app','fd00::1/64','legacy',?)`, Params: []any{time.Now().UTC()}},
	})).To(gomega.Succeed())

	hosts := hostclient.NewPool(log)
	defer hosts.Close()
	var healthy atomic.Bool
	snapshots := make(chan ipc.SnapshotCreatePayload, 2)
	sends := make(chan ipc.ReplSendPayload, 1)
	serveFailoverPeer(t, hosts, "primary", map[string]ipc.Handler{
		"sys.info": func(context.Context, json.RawMessage) (any, error) {
			if !healthy.Load() {
				return nil, errors.New("offline")
			}
			return nil, nil
		},
		"fs.snapshot.create": recordFailoverCommand(snapshots, func(p ipc.SnapshotCreatePayload) error {
			if p.Dataset == "floatlab/web" {
				return errors.New("primary unreachable")
			}
			return nil
		}),
		"fs.repl.send": recordFailoverCommand(sends, nil),
	})
	services := make(chan hostnetwork.Service, 1)
	addresses := make(chan ipc.NetAddrPayload, 1)
	starts := make(chan ipc.ComposeUpPayload, 2)
	releaseStart := make(chan struct{})
	serveFailoverPeer(t, hosts, "backup", map[string]ipc.Handler{
		"net.settings.get": func(context.Context, json.RawMessage) (any, error) {
			return hostnetwork.Status{Live: hostnetwork.Live{PrimaryAddresses: []string{"192.0.2.2/24"}}}, nil
		},
		"net.service.add": recordFailoverCommand(services, nil),
		"net.addr.add":    recordFailoverCommand(addresses, nil),
		"compose.up": recordFailoverCommand(starts, func(p ipc.ComposeUpPayload) error {
			if p.StackID == "worker" {
				select {
				case <-releaseStart:
				case <-ctx.Done():
					return ctx.Err()
				}
				return errors.New("start refused")
			}
			return nil
		}),
	})
	broker := notify.NewBroker()
	events, unsubscribe := broker.Subscribe()
	defer unsubscribe()
	seq := NewSequence(db, cfg, node, hosts, broker, log)
	detector := NewDetector(cfg, node.FSM(), hosts, seq, log)

	// Even a zero threshold needs consecutive failed probes. A successful
	// probe clears both outage windows before the next outage starts.
	detector.tick(ctx)
	g.Expect(detector.downSince).To(gomega.HaveLen(2))
	healthy.Store(true)
	detector.tick(ctx)
	g.Expect(detector.downSince).To(gomega.BeEmpty())
	healthy.Store(false)
	detector.tick(ctx)
	g.Expect(detector.downSince).To(gomega.HaveLen(2))
	detector.tick(ctx)
	g.Expect(detector.downSince).To(gomega.HaveLen(1))
	g.Expect(detector.downSince).To(gomega.HaveKey("worker"))
	var event notify.Event
	g.Eventually(events, 10*time.Second).Should(gomega.Receive(&event))
	g.Expect(event.Type).To(gomega.Equal("notification.new"))
	var notification notify.Notification
	g.Expect(json.Unmarshal(event.Payload, &notification)).To(gomega.Succeed())
	g.Expect(notification.StackID).To(gomega.Equal("web"))
	g.Expect(notification.Kind).To(gomega.Equal("failover"))
	g.Expect(services).To(gomega.Receive(gomega.Equal(hostnetwork.Service{StackID: "web", PoolID: pool.ID, Address: ip + "/24"})))
	var start ipc.ComposeUpPayload
	g.Expect(starts).To(gomega.Receive(&start))
	g.Expect(start.StackID).To(gomega.Equal("web"))
	g.Expect(start.ComposeFile).To(gomega.ContainSubstring(ip))
	runtime, err := db.Query(ctx, rqlite.Statement{SQL: `SELECT active_node_id FROM stack_runtime WHERE stack_id='web'`})
	g.Expect(err).NotTo(gomega.HaveOccurred())
	g.Expect(runtime.Values).To(gomega.Equal([][]any{{"backup"}}))
	g.Expect(seq.Restore(ctx, "web")).To(gomega.MatchError(ErrCoordinatedHandoffRequired))

	// The manual stack takes the legacy address path. A successful final
	// sync must not mask a subsequent startup failure.
	result := make(chan error, 1)
	go func() { result <- seq.Execute(ctx, "worker") }()
	g.Eventually(starts, 5*time.Second).Should(gomega.Receive(&start))
	g.Expect(start.StackID).To(gomega.Equal("worker"))
	g.Expect(seq.Execute(ctx, "worker")).To(gomega.MatchError(gomega.ContainSubstring("already active")))
	close(releaseStart)
	g.Eventually(result, 5*time.Second).Should(gomega.Receive(gomega.MatchError(gomega.ContainSubstring("start refused"))))
	var web, worker ipc.SnapshotCreatePayload
	g.Expect(snapshots).To(gomega.Receive(&web))
	g.Expect(web.Dataset).To(gomega.Equal("floatlab/web"))
	g.Expect(snapshots).To(gomega.Receive(&worker))
	var send ipc.ReplSendPayload
	g.Expect(sends).To(gomega.Receive(&send))
	g.Expect(send.Snapshot).To(gomega.Equal(worker.Name))
	g.Expect(send.DestHost).To(gomega.Equal("backup"))
	g.Expect(send.Dataset).To(gomega.Equal("floatlab/worker"))
	var addr ipc.NetAddrPayload
	g.Expect(addresses).To(gomega.Receive(&addr))
	g.Expect(addr.Address).To(gomega.Equal("fd00::1/64"))
	g.Expect(events).NotTo(gomega.Receive())
	g.Expect(seq.Abort("worker")).To(gomega.BeFalse())
	g.Expect(seq.Execute(ctx, "worker")).To(gomega.MatchError(gomega.ContainSubstring("RunningPrimary")))
	detector.tick(ctx)
	g.Expect(detector.downSince).To(gomega.BeEmpty())
	stopped := make(chan struct{})
	runCtx, stop := context.WithCancel(ctx)
	go func() {
		detector.Run(runCtx)
		close(stopped)
	}()
	stop()
	g.Eventually(stopped, time.Second).Should(gomega.BeClosed())

	reloaded, err := floatraft.NewLocalNode(ctx, db, "primary", log)
	g.Expect(err).NotTo(gomega.HaveOccurred())
	g.Expect(reloaded.FSM().AllStates()["web"].State).To(gomega.Equal(run.StateRunningBackup))
	g.Expect(reloaded.FSM().AllStates()["worker"].State).To(gomega.Equal(run.StateFailed))
	steps, err := db.Query(ctx, rqlite.Statement{SQL: `SELECT stack_id,name,state FROM failover_steps ORDER BY stack_id,step`})
	g.Expect(err).NotTo(gomega.HaveOccurred())
	g.Expect(steps.Values).To(gomega.Equal([][]any{
		{"web", "raft-quorum", "complete"}, {"web", "zfs-sync", "failed"}, {"web", "snapshot-promote", "skipped"},
		{"web", "ip-takeover", "complete"}, {"web", "compose-up", "complete"}, {"web", "raft-apply", "complete"},
		{"worker", "raft-quorum", "complete"}, {"worker", "zfs-sync", "complete"}, {"worker", "snapshot-promote", "skipped"},
		{"worker", "ip-takeover", "complete"}, {"worker", "compose-up", "failed"},
	}))
}

func recordFailoverCommand[T any](out chan<- T, outcome func(T) error) ipc.Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var payload T
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
		select {
		case out <- payload:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if outcome != nil {
			return nil, outcome(payload)
		}
		return nil, nil
	}
}

func serveFailoverPeer(t *testing.T, hosts *hostclient.Pool, name string, handlers map[string]ipc.Handler) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".sock")
	server := ipc.NewServer(path, zap.NewNop())
	for command, handler := range handlers {
		server.Handle(command, handler)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	gomega.NewWithT(t).Eventually(func() error { _, err := os.Stat(path); return err }, 3*time.Second).Should(gomega.Succeed())
	hosts.Register(name, path)
}
