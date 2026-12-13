package hostd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/internal/hostnetwork"
)

var diagnosticUnits = []string{"floatlab-hostd.service", "floatlab-core-stack.service", "floatlab-network-config.service", "docker.service"}
var diagnosticContainers = []string{"floatlab-control", "rqlite", "victoria-logs", "victoria-metrics"}
var diagnosticID = regexp.MustCompile("^[a-f0-9]{12,64}$")

type serviceState struct {
	Name  string `json:"name"`
	State string `json:"state"`
}
type diagnosticEvent struct {
	Time    time.Time `json:"time"`
	Service string    `json:"service"`
	Event   string    `json:"event"`
}
type diagnosticNetwork struct {
	Config hostnetwork.Config `json:"config"`
	Live   hostnetwork.Live   `json:"live"`
}
type serviceReport struct {
	Services    []serviceState     `json:"services"`
	Network     *diagnosticNetwork `json:"network,omitempty"`
	ControlLogs *[]diagnosticEvent `json:"control_logs,omitempty"`
	Journal     *[]diagnosticEvent `json:"journal,omitempty"`
}

// Bound both streams even when a single log line is very large.
type diagnosticBuffer struct{ data bytes.Buffer }

func (b *diagnosticBuffer) Write(p []byte) (int, error) {
	if len(p) > 256*1024-b.data.Len() {
		return 0, io.ErrShortWrite
	}
	return b.data.Write(p)
}
func diagnosticOutput(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out diagnosticBuffer
	cmd.Stdout = &out
	if name == "docker" && args[0] == "logs" {
		cmd.Stderr = &out
	}
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.data.String(), nil
}

func (d *Dispatcher) serviceDiagnostics(ctx context.Context, _ json.RawMessage) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	report := inspectServices(ctx)
	if network, err := d.network.Status(ctx); err == nil {
		report.Network = diagnosticNetworkStatus(network)
	}
	return report, nil
}

// Older network journals can omit empty lists. Keep the wire format stable.
func diagnosticNetworkStatus(network hostnetwork.Status) *diagnosticNetwork {
	config, live := network.Config, network.Live
	config.ExcludedMACs = diagnosticList(config.ExcludedMACs)
	config.Bonds = diagnosticList(config.Bonds)
	config.DNSServers = diagnosticList(config.DNSServers)
	live.PrimaryAddresses = diagnosticList(live.PrimaryAddresses)
	live.Adapters = diagnosticList(live.Adapters)
	live.Addresses = diagnosticList(live.Addresses)
	live.Gateways = diagnosticList(live.Gateways)
	live.DNSServers = diagnosticList(live.DNSServers)
	return &diagnosticNetwork{Config: config, Live: live}
}

func diagnosticList[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

func inspectServices(ctx context.Context) serviceReport {
	var report serviceReport
	states := map[string]string{}
	args := append([]string{"show", "--property=Id,ActiveState"}, diagnosticUnits...)
	if out, err := diagnosticOutput(ctx, "systemctl", args...); err == nil {
		for _, block := range strings.Split(out, "\n\n") {
			var unit, state string
			for _, line := range strings.Split(block, "\n") {
				k, v, _ := strings.Cut(line, "=")
				switch k {
				case "Id":
					unit = v
				case "ActiveState":
					state = v
				}
			}
			states[unit] = state
		}
	}
	out, err := diagnosticOutput(ctx, "docker", "ps", "-a", "--filter", "label=com.docker.compose.project=floatlab-system", "--format", `{{.ID}} {{.State}} {{.Label "com.docker.compose.service"}}`)
	var controlID string
	if err == nil {
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) != 3 || !diagnosticID.MatchString(f[0]) || !slices.Contains(diagnosticContainers, f[2]) || states[f[2]] != "" {
				continue
			}
			states[f[2]] = f[1]
			if f[2] == "floatlab-control" {
				controlID = f[0]
			}
		}
	}
	for _, name := range slices.Concat(diagnosticUnits, diagnosticContainers) {
		state := states[name]
		if state == "" {
			state = "unavailable"
		}
		report.Services = append(report.Services, serviceState{Name: name, State: state})
	}
	if controlID != "" {
		if out, err := diagnosticOutput(ctx, "docker", "logs", "--timestamps", "--tail", "40", controlID); err == nil {
			report.ControlLogs = diagnosticEvents(out, false)
		}
	}
	args = []string{"--boot", "--no-pager", "--output=json", "--output-fields=MESSAGE,_SYSTEMD_UNIT,UNIT", "--lines=40"}
	for _, unit := range diagnosticUnits {
		args = append(args, "--unit="+unit)
	}
	if out, err := diagnosticOutput(ctx, "journalctl", args...); err == nil {
		report.Journal = diagnosticEvents(out, true)
	}
	return report
}

func diagnosticEvents(out string, journal bool) *[]diagnosticEvent {
	events := []diagnosticEvent{}
	for _, line := range strings.Split(out, "\n") {
		if len(events) == 40 {
			break
		}
		var event diagnosticEvent
		var message string
		if journal {
			var entry map[string]json.RawMessage
			if json.Unmarshal([]byte(line), &entry) != nil {
				continue
			}
			micros, err := strconv.ParseInt(journalText(entry["__REALTIME_TIMESTAMP"]), 10, 64)
			if err != nil {
				continue
			}
			event.Time = time.UnixMicro(micros).UTC()
			event.Service = journalText(entry["_SYSTEMD_UNIT"])
			if !slices.Contains(diagnosticUnits, event.Service) {
				event.Service = journalText(entry["UNIT"])
			}
			if !slices.Contains(diagnosticUnits, event.Service) {
				continue
			}
			message = journalText(entry["MESSAGE"])
		} else {
			stamp, body, _ := strings.Cut(line, " ")
			at, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil {
				continue
			}
			event.Time = at.UTC()
			event.Service = "floatlab-control"
			message = body
		}
		event.Event = diagnosticSummary(message)
		events = append(events, event)
	}
	return &events
}

// Only emit fixed summaries. Messages, paths, error fields, stack traces and
// continuation lines can all contain credentials, even without a key name.
func diagnosticSummary(message string) string {
	var fields struct {
		Msg    string `json:"msg"`
		Status int    `json:"status"`
		Level  string `json:"level"`
	}
	if json.Unmarshal([]byte(message), &fields) == nil {
		switch fields.Msg {
		case "http":
			if fields.Status >= 100 && fields.Status <= 599 {
				return fmt.Sprintf("HTTP %d", fields.Status)
			}
		case "floatlab-control starting", "worker exited", "orchestrator exited", "network startup failed", "workload startup reconciliation incomplete", "service address restoration incomplete", "hostd: restore failed", "network pool migration incomplete", "workload startup protection unavailable", "hostd: journal forwarding interrupted; retrying":
			return fields.Msg
		}
	}
	message = strings.ToLower(message)
	for _, summary := range []string{"connection refused", "permission denied", "no space left on device", "read-only file system", "connection reset", "context deadline exceeded", "timed out", "out of memory", "panic", "failed", "starting", "started", "stopping", "stopped", "warning", "error"} {
		if strings.Contains(message, summary) {
			return summary
		}
	}
	switch fields.Level {
	case "info", "warn", "error", "fatal", "debug":
		return fields.Level + " (details redacted)"
	}
	return "Details redacted"
}
