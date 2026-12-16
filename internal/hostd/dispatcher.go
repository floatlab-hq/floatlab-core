package hostd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/floatlab/floatlab-core/internal/hostnetwork"
	"github.com/floatlab/floatlab-core/internal/update"
	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/docker"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/release"
	"github.com/floatlab/floatlab-core/pkg/store"
	"go.uber.org/zap"
	"gopkg.in/yaml.v3"
)

// Dispatcher registers all IPC command handlers on the IPC server.
// Each handler is a thin wrapper that shells out or calls a system API.
type Dispatcher struct {
	network    *hostnetwork.Manager
	overlay    *overlayManager
	srv        *ipc.Server
	log        *zap.Logger
	docker     *docker.Client // nil if Docker daemon is unavailable at startup
	zfs        store.ZFSStore
	mu         sync.Mutex
	terminals  map[string]*docker.Terminal
	mutationMu sync.Mutex
	mutations  int
}

func newDispatcher(srv *ipc.Server, dc *docker.Client, log *zap.Logger) *Dispatcher {
	return &Dispatcher{network: hostnetwork.New(hostnetwork.ConfigPath, hostnetwork.Linux{}), srv: srv, log: log, docker: dc, zfs: store.New(), terminals: make(map[string]*docker.Terminal)}
}

func (d *Dispatcher) register() {
	d.registerNetwork()
	d.registerOverlay()
	d.handle("docker.exec.run", func(ctx context.Context, raw json.RawMessage) (any, error) {
		if d.docker == nil {
			return nil, fmt.Errorf("docker client not available")
		}
		var p ipc.ExecPayload
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		return d.docker.Exec(ctx, p.StackID, p.ContainerID, p.Command)
	})
	d.handle("compose.up", d.composeUp)
	d.handle("compose.validate", d.validateCompose)
	d.handle("compose.down", d.composeDown)
	d.handle("compose.stop", d.composeStop)
	d.handle("compose.pull", d.composePull)
	d.srv.Handle("compose.source.read", d.composeSourceRead)
	d.handle("compose.source.write", d.composeSourceWrite)
	d.handle("compose.source.migrate", d.composeSourceMigrate)
	d.handle("compose.running-images", d.composeRunningImages)
	d.handle("docker.image.lookup", d.lookupImage)
	d.handle("fs.dataset.create", d.datasetCreate)
	d.handle("fs.dataset.destroy", d.datasetDestroy)
	d.handle("fs.dataset.set", d.datasetSet)
	d.handle("fs.dataset.clone", d.datasetClone)
	d.handle("fs.dataset.rename", d.datasetRename)
	d.handle("fs.dataset.promote", d.datasetPromote)
	d.handle("fs.snapshot.create", d.snapshotCreate)
	d.handle("fs.snapshot.destroy", d.snapshotDestroy)
	d.handle("fs.snapshot.rollback", d.snapshotRollback)
	d.handle("fs.repl.send", d.replSend)
	d.handle("fs.repl.recv", d.replRecv)
	d.handle("fs.repl.status", d.replStatus)
	d.handle("fs.repl.cleanup", d.replCleanup)
	d.handle("fs.repl.release", d.replCleanup)
	d.handle("fs.backup.recovery-points", d.backupRecoveryPoints)
	d.handle("fs.backup.restore.prepare", d.backupRestorePrepare)
	d.handle("fs.backup.restore.reserve", d.backupRestoreReserve)
	d.handle("fs.backup.restore.activate", d.backupRestoreActivate)
	d.handle("fs.move.activate", d.stackMoveActivate)
	d.handle("fs.move.archive", d.stackMoveArchive)
	d.handle("fs.snapshot.prune", d.snapshotPrune)
	d.handle("net.addr.add", d.netAddrAdd)
	d.handle("net.addr.del", d.netAddrDel)
	d.handle("net.route.add", d.netRouteAdd)
	d.handle("net.route.del", d.netRouteDel)
	d.handle("net.veth.ensure", d.vethEnsure)
	d.handle("net.veth.delete", d.vethDelete)
	d.srv.Handle("fs.backup.held", heldSnapshot)
	d.srv.Handle("fs.backup.inspect", inspectReplica)
	d.srv.Handle("sys.diagnostics", d.serviceDiagnostics)
	d.handle("sys.info", d.sysInfo)
	d.handle("sys.version", func(context.Context, json.RawMessage) (any, error) {
		return ipc.VersionResult{HostVersion: release.Version, GitCommit: release.GitCommit}, nil
	})
	d.handle("sys.docker.events", d.dockerEvents)
	d.handle("docker.list", d.dockerList)
	d.srv.Handle("docker.startup.guard", dockerStartupGuard)
	d.handle("docker.startup.restore", d.resumeStackOnStartup)
	d.srv.Handle("net.address.probe", probeWorkloadAddress)
	d.handle("docker.start", d.dockerStart)
	d.handle("docker.stop", d.dockerStop)
	d.handle("docker.exec.open", d.terminalOpen)
	d.handle("docker.exec.write", d.terminalWrite)
	d.handle("docker.exec.resize", d.terminalResize)
	d.handle("docker.exec.close", d.terminalClose)
	d.handle("fs.pool.list", d.poolList)
	d.handle("fs.pool.health", d.poolHealth)
	d.handle("fs.snapshot.list", d.snapshotList)
	d.handle("fs.dataset.list", d.datasetList)
}

func (d *Dispatcher) terminalOpen(ctx context.Context, raw json.RawMessage) (any, error) {
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	var p ipc.TerminalOpenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	terminal, err := d.docker.OpenTerminal(ctx, p.StackID, p.ContainerID, p.Command, p.Rows, p.Cols)
	if err != nil {
		return nil, fmt.Errorf("docker.exec.open: %w", err)
	}
	d.mu.Lock()
	d.terminals[terminal.ID] = terminal
	d.mu.Unlock()
	connection := ipc.ConnectionContext(ctx)
	stop := context.AfterFunc(connection, func() { _ = terminal.Close() })
	go func() {
		defer stop()
		d.streamTerminal(connection, terminal)
	}()
	return ipc.TerminalSessionPayload{SessionID: terminal.ID}, nil
}

func (d *Dispatcher) streamTerminal(ctx context.Context, terminal *docker.Terminal) {
	buffer := make([]byte, 32*1024)
	for {
		n, err := terminal.Read(buffer)
		if n > 0 {
			d.srv.EmitContext(ctx, "docker.exec.output", ipc.TerminalOutputEvent{SessionID: terminal.ID, Data: append([]byte(nil), buffer[:n]...)})
		}
		if err != nil {
			event := ipc.TerminalOutputEvent{SessionID: terminal.ID, Closed: true}
			if !errors.Is(err, io.EOF) {
				event.Error = err.Error()
			}
			d.srv.EmitContext(ctx, "docker.exec.output", event)
			d.mu.Lock()
			delete(d.terminals, terminal.ID)
			d.mu.Unlock()
			_ = terminal.Close()
			return
		}
	}
}

func (d *Dispatcher) terminalWrite(_ context.Context, raw json.RawMessage) (any, error) {
	var p ipc.TerminalWritePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	t := d.getTerminal(p.SessionID)
	if t == nil {
		return nil, fmt.Errorf("terminal session not found")
	}
	_, err := t.Write(p.Data)
	return map[string]bool{"written": err == nil}, err
}

func (d *Dispatcher) terminalResize(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.TerminalResizePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	t := d.getTerminal(p.SessionID)
	if t == nil {
		return nil, fmt.Errorf("terminal session not found")
	}
	err := t.Resize(ctx, p.Rows, p.Cols)
	return map[string]bool{"resized": err == nil}, err
}

func (d *Dispatcher) terminalClose(_ context.Context, raw json.RawMessage) (any, error) {
	var p ipc.TerminalSessionPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	d.mu.Lock()
	t := d.terminals[p.SessionID]
	delete(d.terminals, p.SessionID)
	d.mu.Unlock()
	if t != nil {
		_ = t.Close()
	}
	return map[string]bool{"closed": true}, nil
}

func (d *Dispatcher) getTerminal(id string) *docker.Terminal {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.terminals[id]
}

func (d *Dispatcher) composeUp(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ComposeUpPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("compose.up: parse payload: %w", err)
	}
	_, composePath, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, fmt.Errorf("compose.up: %w", err)
	}
	runtimePath, cleanup, err := temporaryCompose(composePath, p.ComposeFile)
	if err != nil {
		return nil, fmt.Errorf("compose.up: temporary config: %w", err)
	}
	defer cleanup()
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	if err := d.docker.ComposeUp(ctx, p.StackID, runtimePath); err != nil {
		return nil, fmt.Errorf("compose.up: %w", err)
	}
	if err := update.ReplaceFile(appliedComposePath(composePath), []byte(composeFingerprint(p.ComposeFile)), 0600); err != nil {
		d.log.Warn("could not record applied Compose configuration", zap.Error(err))
	}
	d.log.Info("compose.up", zap.String("stack", p.StackID))
	return map[string]string{"status": "up"}, nil
}

func (d *Dispatcher) validateCompose(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ComposeUpPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, path, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, err
	}
	path, cleanup, err := temporaryCompose(path, p.ComposeFile)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	return nil, d.docker.ValidateCompose(ctx, p.StackID, path)
}

func (d *Dispatcher) composeStop(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DockerListPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !composeProject.MatchString(p.StackID) {
		return nil, fmt.Errorf("invalid stack ID")
	}
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	return nil, d.docker.ComposeStop(ctx, p.StackID)
}

func (d *Dispatcher) composeDown(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ComposeDownPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("compose.down: parse payload: %w", err)
	}
	_, composePath, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, fmt.Errorf("compose.down: %w", err)
	}
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	if p.ProjectOnly {
		composePath = ""
	}
	if d.overlay != nil {
		d.overlay.mu.Lock()
		defer d.overlay.mu.Unlock()
		d.overlay.closeStack(p.StackID)
	}
	err = d.docker.ComposeDown(ctx, p.StackID, composePath, p.RemoveVolumes)
	return map[string]string{"status": "down"}, err
}

func (d *Dispatcher) composePull(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ComposePullPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, composePath, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, fmt.Errorf("compose.pull: %w", err)
	}
	pullPath, cleanup, err := temporaryCompose(composePath, p.ComposeFile)
	if err != nil {
		return nil, fmt.Errorf("compose.pull: temporary config: %w", err)
	}
	defer cleanup()
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	err = d.docker.ComposePull(ctx, p.StackID, pullPath, p.Services)
	return map[string]string{"status": "pulled"}, err
}

func (d *Dispatcher) composeSourceWrite(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ComposeSourcePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, composePath, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, err
	}
	if err := publishComposeSource(ctx, composePath, p.StackID, []byte(p.ComposeFile)); err != nil {
		return nil, err
	}
	return map[string]string{"path": composePath}, nil
}

func (d *Dispatcher) composeSourceRead(_ context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ComposeSourceReadPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, path, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, err
	}
	if p.Snapshot != "" {
		if !validSnapshot(p.DatasetPath + "@" + p.Snapshot) {
			return nil, fmt.Errorf("invalid Compose snapshot name")
		}
		path = filepath.Join(filepath.Dir(path), ".zfs", "snapshot", p.Snapshot, filepath.Base(path))
	}
	content, err := compose.ReadProjectSource(path)
	if err != nil {
		return nil, err
	}
	return ipc.ComposeSourceReadResult{ComposeFile: content}, nil
}

func (d *Dispatcher) lookupImage(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ImageLookupPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return docker.LookupImage(ctx, p)
}

func (d *Dispatcher) composeRunningImages(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.InspectStackImagesPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, composePath, err := composeArgs(p.StackID, p.DatasetPath)
	if err != nil {
		return nil, err
	}
	runtimePath, cleanup, err := temporaryCompose(composePath, p.ComposeFile)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	result, err := d.docker.RunningImages(ctx, p.StackID, runtimePath)
	if err != nil || !result.ConfigurationMatches {
		return result, err
	}
	applied, err := os.ReadFile(appliedComposePath(composePath))
	if os.IsNotExist(err) {
		result.ConfigurationMatches = false
		// Legacy image upgrades already accept the saved file when no marker exists.
		applied, err = os.ReadFile(composePath)
		result.Matches = result.Matches && err == nil && composeFingerprint(string(applied)) == composeFingerprint(p.Source)
	} else {
		result.ConfigurationMatches = err == nil && string(applied) == composeFingerprint(p.ComposeFile)
		result.Matches = result.Matches && result.ConfigurationMatches
	}
	return result, nil
}

func appliedComposePath(composePath string) string {
	return filepath.Join(filepath.Dir(composePath), ".floatlab-applied-compose")
}

func composeFingerprint(source string) string {
	content := []byte(source)
	var project map[string]any
	if yaml.Unmarshal(content, &project) == nil {
		services, _ := project["services"].(map[string]any)
		for _, service := range services {
			fields, _ := service.(map[string]any)
			// Docker separately verifies each running service's image identity.
			delete(fields, "image")
			delete(fields, compose.UpgradePolicyKey)
			delete(fields, compose.ManagedImageKey)
		}
		if normalized, err := json.Marshal(project); err == nil {
			content = normalized
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256(content))
}

func temporaryCompose(canonicalPath, content string) (string, func(), error) {
	file, err := os.CreateTemp(filepath.Dir(canonicalPath), ".floatlab-runtime-*.yaml")
	if err != nil {
		return "", func() {}, err
	}
	path := file.Name()
	cleanup := func() { _ = os.Remove(path) }
	if _, err := file.WriteString(content); err != nil {
		file.Close()
		cleanup()
		return "", func() {}, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return path, cleanup, nil
}

func (d *Dispatcher) datasetCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DatasetCreatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validDataset(p.Dataset) {
		return nil, fmt.Errorf("invalid dataset")
	}
	if !validDatasetProperties(p) {
		return nil, fmt.Errorf("invalid ZFS properties")
	}
	if p.ArchiveImportID != "" && (len(p.ArchiveImportID) > 64 || !composeProject.MatchString(p.ArchiveImportID) || !strings.HasPrefix(p.Dataset, "floatlab/") || strings.Count(p.Dataset, "/") != 1 || p.Dataset == "floatlab/system" || p.Dataset == "floatlab/backups" || p.Dataset == "floatlab/restores" || p.Dataset == "floatlab/os") {
		return nil, fmt.Errorf("invalid archive import ownership")
	}
	if _, err := runShell(ctx, "zfs", "list", "-H", "-o", "name", p.Dataset); err == nil {
		if p.ArchiveImportID != "" {
			owner, err := runShell(ctx, "zfs", "get", "-H", "-o", "value", "floatlab:archive-import", p.Dataset)
			if err != nil || strings.TrimSpace(owner) != p.ArchiveImportID {
				return nil, fmt.Errorf("archive destination dataset has another owner")
			}
		}
		mountpoint, err := runShell(ctx, "zfs", "get", "-H", "-o", "value", "mountpoint", p.Dataset)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(mountpoint) != "/"+p.Dataset {
			if _, err := runShell(ctx, "zfs", "set", "mountpoint=/"+p.Dataset, p.Dataset); err != nil {
				return nil, err
			}
		}
		mounted, err := runShell(ctx, "zfs", "get", "-H", "-o", "value", "mounted", p.Dataset)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(mounted) != "yes" {
			if _, err := runShell(ctx, "zfs", "mount", p.Dataset); err != nil {
				return nil, err
			}
		}
		return map[string]string{"dataset": p.Dataset, "archive_import_id": p.ArchiveImportID}, nil
	}
	// The pool uses mountpoint=none; workloads need an explicit mountpoint.
	args := []string{"create", "-o", "mountpoint=/" + p.Dataset}
	if p.ArchiveImportID != "" {
		if _, err := os.Lstat("/" + p.Dataset); !os.IsNotExist(err) {
			return nil, fmt.Errorf("archive destination path already exists or is inaccessible")
		}
		// Ownership must survive a crash or lost reply immediately after dataset creation.
		args = append(args, "-o", "floatlab:archive-import="+p.ArchiveImportID)
	}
	if p.BlockSize != "" {
		args = append(args, "-o", "recordsize="+p.BlockSize)
	}
	if p.Compression != "" {
		args = append(args, "-o", "compression="+p.Compression)
	}
	if p.Quota != "" {
		args = append(args, "-o", "quota="+p.Quota)
	}
	args = append(args, p.Dataset)
	_, err := runShell(ctx, "zfs", args...)
	return map[string]string{"dataset": p.Dataset, "archive_import_id": p.ArchiveImportID}, err
}

func (d *Dispatcher) datasetDestroy(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DatasetDestroyPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validDataset(p.Dataset) {
		return nil, fmt.Errorf("invalid dataset")
	}
	args := []string{"destroy"}
	if p.Recursive {
		args = append(args, "-r")
	}
	args = append(args, p.Dataset)
	output, err := runShell(ctx, "zfs", args...)
	if err != nil {
		pool, _, project := strings.Cut(p.Dataset, "/")
		if !project || !strings.Contains(output, "dataset does not exist") {
			return nil, fmt.Errorf("destroy dataset %s: %w: %s", p.Dataset, err, strings.TrimSpace(output))
		}
		if detail, err := runShell(ctx, "zfs", "list", "-H", "-o", "name", pool); err != nil {
			return nil, fmt.Errorf("verify storage pool %s: %w: %s", pool, err, strings.TrimSpace(detail))
		}
	}
	return map[string]string{"dataset": p.Dataset}, nil
}

func (d *Dispatcher) datasetSet(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DatasetSetPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validDataset(p.Dataset) {
		return nil, fmt.Errorf("invalid dataset")
	}
	allowed := map[string]bool{"recordsize": true, "compression": true, "quota": true, "mountpoint": true, "readonly": true}
	for property, value := range p.Properties {
		if !allowed[property] || value == "" || strings.ContainsAny(value, "\x00\n\r") {
			return nil, fmt.Errorf("invalid ZFS property")
		}
		if _, err := runShell(ctx, "zfs", "set", property+"="+value, p.Dataset); err != nil {
			return nil, err
		}
	}
	return map[string]string{"dataset": p.Dataset}, nil
}

func (d *Dispatcher) datasetClone(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DatasetClonePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validSnapshot(p.Snapshot) || !validDataset(p.Target) {
		return nil, fmt.Errorf("invalid clone target")
	}
	if _, err := runShell(ctx, "zfs", "list", "-H", "-o", "name", p.Target); err == nil {
		origin, err := runShell(ctx, "zfs", "get", "-H", "-o", "value", "origin", p.Target)
		if err != nil {
			return nil, fmt.Errorf("inspect existing clone %s: %w", p.Target, err)
		}
		if strings.TrimSpace(origin) != p.Snapshot {
			return nil, fmt.Errorf("existing dataset %s is not a clone of %s", p.Target, p.Snapshot)
		}
		return map[string]string{"dataset": p.Target}, nil
	}
	_, err := runShell(ctx, "zfs", "clone", p.Snapshot, p.Target)
	return map[string]string{"dataset": p.Target}, err
}

func (d *Dispatcher) datasetRename(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DatasetRenamePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validDataset(p.Source) || !validDataset(p.Target) {
		return nil, fmt.Errorf("invalid rename target")
	}
	if _, err := runShell(ctx, "zfs", "list", "-H", "-o", "name", p.Source); err != nil {
		if _, targetErr := runShell(ctx, "zfs", "list", "-H", "-o", "name", p.Target); targetErr == nil {
			return map[string]string{"dataset": p.Target}, nil
		}
	}
	args := []string{"rename"}
	if p.Recursive {
		args = append(args, "-r")
	}
	_, err := runShell(ctx, "zfs", append(args, p.Source, p.Target)...)
	return map[string]string{"dataset": p.Target}, err
}

func (d *Dispatcher) datasetPromote(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DatasetPromotePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validDataset(p.Dataset) {
		return nil, fmt.Errorf("invalid dataset")
	}
	if origin, err := runShell(ctx, "zfs", "get", "-H", "-o", "value", "origin", p.Dataset); err == nil && strings.TrimSpace(origin) == "-" {
		return map[string]string{"dataset": p.Dataset}, nil
	}
	_, err := runShell(ctx, "zfs", "promote", p.Dataset)
	return map[string]string{"dataset": p.Dataset}, err
}

func (d *Dispatcher) snapshotCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.SnapshotCreatePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	target := p.Dataset + "@" + p.Name
	if !validSnapshot(target) {
		return nil, fmt.Errorf("invalid snapshot")
	}
	for property, value := range p.Properties {
		if (property != "floatlab:operation-id" && property != "floatlab:purpose" && property != store.TransferTargetsProperty && property != "floatlab:transfer-generations") || value == "" || strings.ContainsAny(value, "\x00\r\n") {
			return nil, fmt.Errorf("invalid snapshot metadata")
		}
		if property == store.TransferTargetsProperty {
			var nodes []string
			if err := json.Unmarshal([]byte(value), &nodes); err != nil {
				return nil, fmt.Errorf("invalid snapshot transfer targets")
			}
			for _, node := range nodes {
				if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`).MatchString(node) {
					return nil, fmt.Errorf("invalid snapshot transfer target")
				}
			}
		}
	}
	unlock, err := store.LockSnapshotMutation(p.Dataset)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err = store.FilterSnapshotTargets(ctx, p.Dataset, p.Properties); err != nil {
		return nil, err
	}
	if _, err := runShell(ctx, "zfs", "list", "-H", "-o", "name", "-t", "snapshot", target); err == nil {
		if operation := p.Properties["floatlab:operation-id"]; operation != "" {
			owner, e := runShell(ctx, "zfs", "get", "-H", "-o", "value", "floatlab:operation-id", target)
			if e != nil || strings.TrimSpace(owner) != operation {
				return nil, fmt.Errorf("snapshot name collision: %s", target)
			}
		}
		return map[string]string{"snapshot": target}, snapshotTransferHolds(ctx, target, p)
	}
	args := []string{"snapshot"}
	if p.Recursive {
		args = append(args, "-r")
	}
	for property, value := range p.Properties {
		args = append(args, "-o", property+"="+value)
	}
	args = append(args, target)
	_, err = runShell(ctx, "zfs", args...)
	if err == nil {
		err = snapshotTransferHolds(ctx, target, p)
	}
	return map[string]string{"snapshot": target}, err
}

func snapshotTransferHolds(ctx context.Context, target string, p ipc.SnapshotCreatePayload) error {
	var nodes []string
	if raw := p.Properties[store.TransferTargetsProperty]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &nodes); err != nil {
			return err
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	targets := []string{target}
	if p.Recursive {
		out, err := runShell(ctx, "zfs", "list", "-H", "-t", "snapshot", "-o", "name", "-r", p.Dataset)
		if err != nil {
			return err
		}
		targets = nil
		for _, s := range strings.Fields(out) {
			if strings.HasSuffix(s, "@"+p.Name) {
				targets = append(targets, s)
			}
		}
	}
	for _, snapshot := range targets {
		parts := strings.SplitN(snapshot, "@", 2)
		for _, node := range nodes {
			if err := store.UpdateSnapshotProtection(ctx, parts[0], parts[1], node, "transfer", true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Dispatcher) snapshotDestroy(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.SnapshotDestroyPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	target := p.Dataset + "@" + p.Name
	if !validSnapshot(target) {
		return nil, fmt.Errorf("invalid snapshot")
	}
	unlock, lockErr := store.LockSnapshotMutation(p.Dataset)
	if lockErr != nil {
		return nil, lockErr
	}
	defer unlock()
	if _, err := runShell(ctx, "zfs", "list", "-H", "-o", "name", "-t", "snapshot", target); err != nil {
		return map[string]string{"snapshot": target}, nil
	}
	_, err := runShell(ctx, "zfs", "destroy", target)
	return map[string]string{"snapshot": target}, err
}

func (d *Dispatcher) replSend(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ReplSendPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.Snapshot == "" {
		return nil, fmt.Errorf("replication requires an existing scheduled snapshot")
	}
	return store.Replicate(ctx, store.ReplicationRequest{Generation: p.Generation, Dataset: p.Dataset, Snapshot: p.Snapshot, SourceNodeID: p.SourceNodeID, DestNodeID: p.DestNodeID, DestDataset: p.DestDataset, DestHost: p.DestHost, DestPort: p.DestPort, Policy: p.Policy, JobID: p.JobID})
}

func (d *Dispatcher) replRecv(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ReplRecvPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("replication receive requires the restricted SSH stream receiver")
}

func (d *Dispatcher) replStatus(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ReplStatusPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("replication status is recorded by the durable task worker")
}

func (d *Dispatcher) replCleanup(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.ReplCleanupPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.TargetNodeID == "" {
		p.TargetNodeID = p.DestNodeID
	}
	err := store.CleanupBackupGeneration(ctx, p.Dataset, p.TargetNodeID, p.LocalPolicy, p.Generation)
	return map[string]bool{"cleaned": err == nil}, err
}
func (d *Dispatcher) snapshotPrune(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.SnapshotPrunePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	err := store.PruneSnapshots(ctx, p.Dataset, p.Policy)
	return map[string]bool{"pruned": err == nil}, err
}

func (d *Dispatcher) netAddrAdd(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.NetAddrPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, err := runShell(ctx, "ip", "addr", "add", p.Address, "dev", p.Interface)
	return map[string]string{"address": p.Address}, err
}

func (d *Dispatcher) netAddrDel(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.NetAddrPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, err := runShell(ctx, "ip", "addr", "del", p.Address, "dev", p.Interface)
	return map[string]string{"address": p.Address}, err
}

func (d *Dispatcher) netRouteAdd(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.NetRoutePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, err := runShell(ctx, "ip", "-6", "route", "add", p.Prefix, "via", p.Nexthop)
	return map[string]string{"prefix": p.Prefix}, err
}

func (d *Dispatcher) netRouteDel(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.NetRoutePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	_, err := runShell(ctx, "ip", "-6", "route", "del", p.Prefix)
	return map[string]string{"prefix": p.Prefix}, err
}

func (d *Dispatcher) vethEnsure(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.VethPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validInterface(p.HostName) || !validInterface(p.PeerName) || !composeProject.MatchString(p.StackID) || p.Bridge != "floatlab-lan" {
		return nil, fmt.Errorf("invalid veth parameters")
	}
	alias := "floatlab:" + p.StackID
	if output, err := runShell(ctx, "ip", "-d", "link", "show", "dev", p.HostName); err == nil {
		if !strings.Contains(output, "alias "+alias) {
			return nil, fmt.Errorf("interface %s is not owned by stack", p.HostName)
		}
	} else {
		if _, err := runShell(ctx, "ip", "link", "add", p.HostName, "type", "veth", "peer", "name", p.PeerName); err != nil {
			return nil, err
		}
		if _, err := runShell(ctx, "ip", "link", "set", "dev", p.HostName, "alias", alias); err != nil {
			_, _ = runShell(ctx, "ip", "link", "delete", p.HostName)
			return nil, err
		}
	}
	if p.Address != "" {
		if _, _, err := net.ParseCIDR(p.Address); err != nil {
			return nil, fmt.Errorf("invalid veth address")
		}
		if _, err := runShell(ctx, "ip", "addr", "replace", p.Address, "dev", p.HostName); err != nil {
			return nil, err
		}
	}
	commands := [][]string{{"link", "set", p.HostName, "up"}, {"link", "set", p.PeerName, "master", p.Bridge}, {"link", "set", p.PeerName, "up"}}
	for _, args := range commands {
		if _, err := runShell(ctx, "ip", args...); err != nil {
			return nil, err
		}
	}
	return map[string]string{"host": p.HostName, "peer": p.PeerName}, nil
}

func (d *Dispatcher) vethDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.VethPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validInterface(p.HostName) || !composeProject.MatchString(p.StackID) {
		return nil, fmt.Errorf("invalid veth parameters")
	}
	output, err := runShell(ctx, "ip", "-d", "link", "show", "dev", p.HostName)
	if err != nil {
		return map[string]bool{"deleted": false}, nil
	}
	if !strings.Contains(output, "alias floatlab:"+p.StackID) {
		return nil, fmt.Errorf("interface %s is not owned by stack", p.HostName)
	}
	_, err = runShell(ctx, "ip", "link", "delete", p.HostName)
	return map[string]bool{"deleted": err == nil}, err
}

func (d *Dispatcher) dockerList(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DockerListPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	summaries, err := d.docker.ListByStack(ctx, p.StackID)
	if err != nil {
		return nil, fmt.Errorf("docker.list: %w", err)
	}
	result := ipc.DockerListResult{Containers: make([]ipc.ContainerInfo, 0, len(summaries))}
	for _, s := range summaries {
		result.Containers = append(result.Containers, ipc.ContainerInfo{
			ID:       s.ID,
			Name:     s.Name,
			Image:    s.Image,
			State:    s.State,
			Health:   s.Health,
			Service:  s.Service,
			StackID:  s.StackID,
			ExitCode: s.ExitCode,
		})
	}
	return result, nil
}

func (d *Dispatcher) dockerStart(ctx context.Context, raw json.RawMessage) (any, error) {
	return d.dockerContainerLifecycle(ctx, raw, true)
}

func (d *Dispatcher) dockerStop(ctx context.Context, raw json.RawMessage) (any, error) {
	return d.dockerContainerLifecycle(ctx, raw, false)
}

func (d *Dispatcher) dockerContainerLifecycle(ctx context.Context, raw json.RawMessage, start bool) (any, error) {
	var p ipc.DockerContainerPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	summaries, err := d.docker.ListByStack(ctx, p.StackID)
	if err != nil {
		return nil, fmt.Errorf("docker.list: %w", err)
	}
	var container *docker.ContainerSummary
	for i := range summaries {
		if summaries[i].ID == p.ContainerID || summaries[i].Name == p.ContainerID {
			container = &summaries[i]
			break
		}
	}
	if container == nil {
		return nil, fmt.Errorf("container does not belong to stack")
	}
	if (start && container.State != "running") || (!start && container.State == "running") {
		if start {
			err = d.docker.StartContainer(ctx, container.ID)
		} else {
			err = d.docker.StopContainer(ctx, container.ID)
		}
		if err != nil {
			return nil, err
		}
		summaries, err = d.docker.ListByStack(ctx, p.StackID)
		if err != nil {
			return nil, fmt.Errorf("docker.list: %w", err)
		}
		for i := range summaries {
			if summaries[i].ID == container.ID {
				container = &summaries[i]
				break
			}
		}
	}
	return ipc.DockerContainerResult{Container: ipc.ContainerInfo{ID: container.ID, Name: container.Name, Image: container.Image, State: container.State, Health: container.Health, Service: container.Service, StackID: container.StackID, ExitCode: container.ExitCode}}, nil
}

func (d *Dispatcher) sysInfo(ctx context.Context, _ json.RawMessage) (any, error) {
	h, _ := runShell(ctx, "hostname")
	k, _ := runShell(ctx, "uname", "-r")
	pools, _ := runShell(ctx, "zpool", "list", "-H", "-o", "name")
	dv, _ := runShell(ctx, "docker", "version", "--format", "{{.Server.Version}}")
	return ipc.SysInfoResult{
		Hostname:      strings.TrimSpace(h),
		KernelVersion: strings.TrimSpace(k),
		ZFSPools:      strings.Fields(pools),
		DockerVersion: strings.TrimSpace(dv),
	}, nil
}

func (d *Dispatcher) dockerEvents(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DockerEventsPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !p.Subscribe {
		return map[string]bool{"subscribed": false}, nil
	}
	if d.docker == nil {
		return nil, fmt.Errorf("docker client not available")
	}
	evCh := make(chan ipc.Event, 128)
	connection := ipc.ConnectionContext(ctx)
	go func() {
		defer close(evCh)
		d.docker.StreamEvents(connection, evCh, d.log)
	}()
	go func() {
		for ev := range evCh {
			d.srv.EmitContext(connection, ev.Name, json.RawMessage(ev.Payload))
		}
	}()
	d.log.Info("docker event stream started")
	return map[string]bool{"subscribed": true}, nil
}

func (d *Dispatcher) poolList(ctx context.Context, _ json.RawMessage) (any, error) {
	pools, err := d.zfs.PoolList(ctx)
	if err != nil {
		return nil, fmt.Errorf("fs.pool.list: %w", err)
	}
	result := ipc.PoolListResult{Pools: make([]ipc.PoolSummaryResult, 0, len(pools))}
	for _, p := range pools {
		result.Pools = append(result.Pools, ipc.PoolSummaryResult{
			Name:      p.Name,
			Health:    p.Health,
			Used:      p.Used,
			Available: p.Available,
		})
	}
	for i := range result.Pools {
		datasets, err := d.zfs.DatasetList(ctx, result.Pools[i].Name)
		if err == nil {
			for _, dataset := range datasets {
				if dataset.Name == result.Pools[i].Name {
					result.Pools[i].CreatedAt = dataset.CreatedAt
					break
				}
			}
		}
	}
	return result, nil
}

func (d *Dispatcher) poolHealth(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.PoolHealthPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	status, err := d.zfs.PoolHealth(ctx, p.Pool)
	if err != nil {
		return nil, fmt.Errorf("fs.pool.health: %w", err)
	}
	result := ipc.PoolHealthResult{
		Name:   status.Name,
		Health: status.Health,
		Errors: status.Errors,
		Scrub:  status.Scrub,
		VDevs:  make([]ipc.PoolVDevInfo, 0, len(status.VDevs)),
	}
	for _, v := range status.VDevs {
		result.VDevs = append(result.VDevs, ipc.PoolVDevInfo{Name: v.Name, State: v.State})
	}
	return result, nil
}

func (d *Dispatcher) snapshotList(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.SnapshotListPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	snaps, err := d.zfs.SnapshotList(ctx, p.Dataset)
	if err != nil {
		return nil, fmt.Errorf("fs.snapshot.list: %w", err)
	}
	result := ipc.SnapshotListResult{Snapshots: make([]ipc.SnapshotInfoResult, 0, len(snaps))}
	for _, s := range snaps {
		result.Snapshots = append(result.Snapshots, ipc.SnapshotInfoResult{
			HoldTargets:     s.HoldTargets,
			TransferTargets: s.TransferTargets,
			Holds:           s.Holds,
			Purpose:         s.Purpose,
			OperationID:     s.OperationID,
			CreateTXG:       s.CreateTXG,
			Name:            s.Name,
			Dataset:         s.Dataset,
			Used:            s.Used,
			CreatedAt:       s.CreatedAt,
		})
	}
	return result, nil
}

func (d *Dispatcher) datasetList(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.DatasetListPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	datasets, err := d.zfs.DatasetList(ctx, p.Parent)
	if err != nil {
		return nil, fmt.Errorf("fs.dataset.list: %w", err)
	}
	result := ipc.DatasetListResult{Datasets: make([]ipc.DatasetInfoResult, 0, len(datasets))}
	for _, ds := range datasets {
		result.Datasets = append(result.Datasets, ipc.DatasetInfoResult{
			Name:            ds.Name,
			Used:            ds.Used,
			UsedByDataset:   ds.UsedByDataset,
			UsedBySnapshots: ds.UsedBySnapshots,
			Available:       ds.Available,
			Quota:           ds.Quota,
			Mountpoint:      ds.Mountpoint,
			CreatedAt:       ds.CreatedAt,
			RecordSize:      ds.RecordSize,
			Compression:     ds.Compression,
		})
	}
	return result, nil
}

func runShell(ctx context.Context, name string, args ...string) (string, error) {
	var out strings.Builder
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

var (
	composeProject = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	datasetPart    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]*$`)
	interfaceName  = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`)
	zfsRecordSize  = regexp.MustCompile(`^(4K|8K|16K|32K|64K|128K|256K|512K|1M)$`)
	zfsCompression = regexp.MustCompile(`^(none|lz4|gzip|zstd)$`)
	zfsSize        = regexp.MustCompile(`^[1-9][0-9]*([KMGTPE]i?B?|[kmgtpe])?$`)
)

func validInterface(value string) bool { return interfaceName.MatchString(value) }

func validDataset(value string) bool {
	if value == "" {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if !datasetPart.MatchString(part) {
			return false
		}
	}
	return true
}

func validSnapshot(value string) bool {
	parts := strings.Split(value, "@")
	return len(parts) == 2 && validDataset(parts[0]) && datasetPart.MatchString(parts[1])
}

func validDatasetProperties(p ipc.DatasetCreatePayload) bool {
	return (p.BlockSize == "" || zfsRecordSize.MatchString(strings.ToUpper(p.BlockSize))) &&
		(p.Compression == "" || zfsCompression.MatchString(strings.ToLower(p.Compression))) &&
		(p.Quota == "" || p.Quota == "none" || zfsSize.MatchString(p.Quota))
}

func composeArgs(stackID, dataset string, action ...string) ([]string, string, error) {
	if !composeProject.MatchString(stackID) {
		return nil, "", fmt.Errorf("invalid stack ID")
	}
	path, err := compose.ProjectSourcePath(dataset)
	if err != nil {
		return nil, "", err
	}
	args := []string{"compose", "-p", stackID, "-f", path}
	return append(args, action...), path, nil
}

func (d *Dispatcher) snapshotRollback(ctx context.Context, raw json.RawMessage) (any, error) {
	var p ipc.SnapshotRollbackPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if !validDataset(p.Dataset) || !validSnapshot(p.Dataset+"@"+p.Name) {
		return nil, fmt.Errorf("invalid snapshot target")
	}
	args := []string{"rollback"}
	if p.DestroyNewer {
		args = append(args, "-r")
	}
	args = append(args, p.Dataset+"@"+p.Name)
	_, err := runShell(ctx, "zfs", args...)
	return map[string]bool{"restored": err == nil}, err
}
