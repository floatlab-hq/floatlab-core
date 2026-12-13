package hostd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/api/openapi"
	"github.com/floatlab/floatlab-core/internal/hostnetwork"
)

func TestDiagnosticProbesBoundAndRedactBothStreams(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for name, script := range map[string]string{
		"systemctl": `printf 'ActiveState=active\nId=floatlab-hostd.service\n\nId=docker.service\nActiveState=failed\n'`,
		"docker": `case "$*" in
 'ps -a --filter label=com.docker.compose.project=floatlab-system '*)
 printf 'deadbeefabcd running floatlab-control\nfeedfaceabcd running secret-app\n';;
 'logs --timestamps --tail 40 deadbeefabcd')
 printf '2026-01-01T00:00:00Z {"msg":"http","status":503,"path":"secret"}\n'
 printf '2026-01-01T00:00:01Z {"msg":"secret","level":"warn","password":"secret"}\n' >&2;;
 *) exit 1;;
 esac`,
		"journalctl": `printf '%s\n' '{"__REALTIME_TIMESTAMP":"1000000","_SYSTEMD_UNIT":"docker.service","MESSAGE":"connection refused token=secret"}' '{"__REALTIME_TIMESTAMP":"2000000","_SYSTEMD_UNIT":"secret.service","MESSAGE":"secret"}'`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	report := inspectServices(t.Context())
	report.Network = diagnosticNetworkStatus(hostnetwork.Status{Config: hostnetwork.Config{Version: 1, IPv4: hostnetwork.IPv4{Mode: "dhcp"}}})
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := openapi.ValidateJSONResponse("GET", "/nodes/{id}/diagnostics", 200, body); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "secret") || report.ControlLogs == nil || report.Journal == nil || len(*report.ControlLogs) != 2 || len(*report.Journal) != 1 || report.Services[0].State != "active" || report.Services[3].State != "failed" || report.Services[4].State != "running" {
		t.Fatal(string(body))
	}
	if (*report.ControlLogs)[0].Event != "HTTP 503" || (*report.Journal)[0].Event != "connection refused" {
		t.Fatal(string(body))
	}
	if got := diagnosticEvents(strings.Repeat("2026-01-01T00:00:01Z secret\n", 80), false); len(*got) != 40 || (*got)[0].Event != "Details redacted" {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nprintf '%300000s' x\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := diagnosticOutput(t.Context(), "docker", "logs"); err == nil {
		t.Fatal("unbounded output")
	}
}
