package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/api/openapi"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/store"
)

func TestServiceDiagnosticsAdminAndRemoteHost(t *testing.T) {
	owner, _ := peerWorkloadServer(t, "node-b")
	owner.hosts = moveTestHosts(t, "node-b", map[string]ipc.Handler{
		"sys.diagnostics": func(_ context.Context, raw json.RawMessage) (any, error) {
			if string(raw) != "null" && len(raw) != 0 {
				return nil, errors.New("unexpected command payload")
			}
			return map[string]any{"services": []map[string]string{{"name": "docker.service", "state": "active"}}}, nil
		},
	})
	front, _ := peerWorkloadServer(t, "node-a")
	endpoint := httptest.NewTLSServer(owner.Handler())
	defer endpoint.Close()
	if err := front.SetWorkloadPeers(t.TempDir(), endpoint.Client(), func(node string) (string, bool) { return endpoint.URL, node == "node-b" }); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/nodes/node-b/diagnostics"
	response := httptest.NewRecorder()
	front.Handler().ServeHTTP(response, httptest.NewRequest("GET", path, nil))
	if response.Code != 401 {
		t.Fatalf("unauthenticated %d", response.Code)
	}
	got := peerRequest(t, front, "GET", path+"?command=ignored", "")
	if got.Code != 200 || !strings.Contains(got.Body.String(), "docker.service") || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("diagnostics %d %v %s", got.Code, got.Header(), got.Body.String())
	}
	if err := openapi.ValidateJSONResponse("GET", "/nodes/{id}/diagnostics", 200, got.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
}

func TestReplicationVerificationAcrossPeers(t *testing.T) {
	source, _ := peerWorkloadServer(t, "source")
	backup, _ := peerWorkloadServer(t, "backup")
	ctx := t.Context()
	const dataset = "floatlab/original/data"
	const id = "5afb34d9-7fa4-46a7-a5eb-f4c073cda364"
	const path = "/api/v1/storage/replication/" + id + "/verification"
	const query = "?dataset=floatlab%2Foriginal%2Fdata&dest_node_id=backup"
	for _, node := range []string{"source", "backup"} {
		if err := source.store.CreateNode(ctx, &config.Node{ID: node, Name: node}); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.store.CreateStack(ctx, &config.Stack{ID: id, Name: "original", PrimaryNodeID: "source", ZFSDataset: "floatlab/original", ComposeYAML: backupRestoreCompose}); err != nil {
		t.Fatal(err)
	}
	if err := source.store.PutBackupTarget(ctx, config.BackupTarget{StackID: id, Dataset: dataset, SourceNodeID: "source", NodeID: "backup", Schedule: "h/24"}); err != nil {
		t.Fatal(err)
	}
	const guid = "18446744073709551615"
	const snapshot = "fl-000001"
	held := make(chan store.BackupSnapshot, 1)
	source.hosts = moveTestHosts(t, "source", map[string]ipc.Handler{
		"fs.backup.held": func(_ context.Context, raw json.RawMessage) (any, error) {
			var p ipc.HeldSnapshotPayload
			if json.Unmarshal(raw, &p) != nil || p.Dataset != dataset || p.DestNodeID != "backup" {
				return nil, errors.New("bad hold request")
			}
			select {
			case point := <-held:
				return point, nil
			default:
				return store.BackupSnapshot{Name: snapshot, GUID: guid}, nil
			}
		},
	})
	results := make(chan store.ReplicaProperties, 1)
	backup.hosts = moveTestHosts(t, "backup", map[string]ipc.Handler{
		"fs.backup.inspect": func(_ context.Context, raw json.RawMessage) (any, error) {
			var p ipc.InspectReplicaPayload
			if json.Unmarshal(raw, &p) != nil || p.Dataset != dataset || p.SourceNodeID != "source" || p.Snapshot != snapshot {
				return nil, errors.New("bad inspection request")
			}
			select {
			case result := <-results:
				return result, nil
			default:
				return nil, errors.New("secret failure details")
			}
		},
	})
	endpoint := httptest.NewTLSServer(http.HandlerFunc(backup.ServeBackupPeer))
	defer endpoint.Close()
	if err := source.SetWorkloadPeers(t.TempDir(), endpoint.Client(), func(node string) (string, bool) { return endpoint.URL, node == "backup" }); err != nil {
		t.Fatal(err)
	}
	call := func(q string, status int) string {
		t.Helper()
		got := peerRequest(t, source, "GET", path+q, "")
		if got.Code != status || strings.Contains(got.Body.String(), "secret") {
			t.Fatalf("%d %s", got.Code, got.Body.String())
		}
		if status == 200 {
			if err := openapi.ValidateJSONResponse("GET", "/storage/replication/{stack_id}/verification", 200, got.Body.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
		return got.Body.String()
	}
	call("", 400)
	call(query+"-other", 404)
	held <- store.BackupSnapshot{}
	call(query, 409)
	call(query, 503)
	valid := store.ReplicaProperties{DestGUID: guid, Readonly: true, Mountpoint: "none", BackupSource: "source"}
	for _, result := range []store.ReplicaProperties{
		valid,
		{DestGUID: "1", Readonly: true, Mountpoint: "none", BackupSource: "source"},
		{DestGUID: guid, Readonly: false, Mountpoint: "none", BackupSource: "source"},
		{DestGUID: guid, Readonly: true, Mountpoint: "/mounted", BackupSource: "source"},
		{DestGUID: guid, Readonly: true, Mountpoint: "none", BackupSource: "wrong"},
	} {
		results <- result
		body := call(query, 200)
		if strings.Contains(body, `"verified":true`) != (result == valid) || !strings.Contains(body, "floatlab/backups/source/floatlab/original/data") || !strings.Contains(body, guid) {
			t.Fatal(body)
		}
	}
	if err := source.store.RemoveBackupTarget(ctx, id, dataset, "backup"); err != nil {
		t.Fatal(err)
	}
	call(query, 404)
}
