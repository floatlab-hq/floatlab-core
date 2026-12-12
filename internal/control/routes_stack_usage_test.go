package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/floatlab/floatlab-core/api/openapi"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/ipc"
)

func TestStackStorageUsage(t *testing.T) {
	source, _ := peerWorkloadServer(t, "source")
	backup, _ := peerWorkloadServer(t, "backup")
	ctx := t.Context()
	const id = "5afb34d9-7fa4-46a7-a5eb-f4c073cda364"
	const root = "floatlab/original"
	const path = "/api/v1/storage/datasets/" + id + "/usage"
	for _, node := range []string{"source", "backup", "offline"} {
		if err := source.store.CreateNode(ctx, &config.Node{ID: node, Name: node}); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.store.CreateStack(ctx, &config.Stack{ID: id, Name: "original", PrimaryNodeID: "source", ZFSDataset: root, ComposeYAML: backupRestoreCompose}); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"backup", "data"}, {"backup", "cache"}, {"offline", "data"}} {
		target := config.BackupTarget{StackID: id, Dataset: root + "/" + pair[1], NodeID: pair[0], SourceNodeID: "source", Schedule: "h/24"}
		if err := source.store.PutBackupTarget(ctx, target); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.store.RemoveBackupTarget(ctx, id, root+"/data", "offline"); err != nil {
		t.Fatal(err)
	}
	handler := func(parent string, base int64) ipc.Handler {
		return func(_ context.Context, raw json.RawMessage) (any, error) {
			var payload ipc.DatasetListPayload
			if json.Unmarshal(raw, &payload) != nil || payload.Parent != parent {
				return nil, fmt.Errorf("unexpected parent %s", raw)
			}
			dataset := func(name string, current, snapshots int64) ipc.DatasetInfoResult {
				return ipc.DatasetInfoResult{Name: name, Used: 9000, UsedByDataset: &current, UsedBySnapshots: &snapshots}
			}
			return ipc.DatasetListResult{Datasets: []ipc.DatasetInfoResult{
				dataset(parent, base, 0), dataset(parent+"/cache", 2, 3), dataset(parent+"/data", 1, 4),
				dataset(parent+"/data/sub", 2, 1), dataset(parent+"-other", 55, 55),
			}}, nil
		}
	}
	source.hosts = moveTestHosts(t, "source", map[string]ipc.Handler{"fs.dataset.list": handler(root, 10)})
	backup.hosts = moveTestHosts(t, "backup", map[string]ipc.Handler{"fs.dataset.list": handler("floatlab/backups/source/floatlab/original", 20)})
	endpoint := httptest.NewTLSServer(http.HandlerFunc(backup.ServeBackupPeer))
	defer endpoint.Close()
	if err := source.SetWorkloadPeers(t.TempDir(), endpoint.Client(), func(node string) (string, bool) { return endpoint.URL, node == "backup" }); err != nil {
		t.Fatal(err)
	}
	response := peerRequest(t, source, http.MethodGet, path, "")
	if response.Code != 200 {
		t.Fatalf("%d %s", response.Code, response.Body.String())
	}
	if err := openapi.ValidateJSONResponse("GET", "/api/v1/storage/datasets/{stack_id}/usage", 200, response.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	var rows []stackStorageLocation
	if err := json.Unmarshal(response.Body.Bytes(), &rows); err != nil || len(rows) != 3 {
		t.Fatalf("%v %s", err, response.Body.String())
	}
	if rows[0].Role != "primary" || rows[1].NodeID != "backup" || rows[1].Role != "backup" || rows[1].Retained {
		t.Fatal(response.Body.String())
	}
	for i, want := range []int64{15, 25} {
		row := rows[i]
		if row.Current == nil || *row.Current != want || row.Snapshots == nil || *row.Snapshots != 8 || !reflect.DeepEqual(row.Datasets, []string{root + "/cache", root + "/data"}) {
			t.Fatal(response.Body.String())
		}
	}
	if row := rows[2]; row.NodeID != "offline" || row.Error == "" || !row.Retained || row.Current != nil || row.Snapshots != nil || !reflect.DeepEqual(row.Datasets, []string{root + "/data"}) {
		t.Fatal(response.Body.String())
	}
	if resp := peerRequest(t, source, "GET", "/api/v1/storage/datasets/unknown/usage", ""); resp.Code != 404 {
		t.Fatalf("missing stack: %d", resp.Code)
	}
}

func TestBackupUsageRequiresScopedPeerRequest(t *testing.T) {
	server, _ := peerWorkloadServer(t, "backup")
	const path = "/internal/backups/usage?source_node_id=source&root=floatlab/original"
	if response := peerRequest(t, server, "GET", path, ""); response.Code != 404 {
		t.Fatal("internal route exposed")
	}
	for _, url := range []string{path + "/nested", path + "/..", "/internal/backups/usage?source_node_id=../source&root=floatlab/original"} {
		response := httptest.NewRecorder()
		server.ServeBackupPeer(response, httptest.NewRequest("GET", url, nil))
		if response.Code != 400 {
			t.Fatalf("invalid namespace accepted %s", url)
		}
	}
}

func TestStorageMissingCountersDoNotReportZero(t *testing.T) {
	s, _ := peerWorkloadServer(t, "node")
	s.hosts = moveTestHosts(t, "node", map[string]ipc.Handler{"fs.dataset.list": func(context.Context, json.RawMessage) (any, error) {
		zero := int64(0)
		return ipc.DatasetListResult{Datasets: []ipc.DatasetInfoResult{
			{Name: "floatlab/legacy", Used: 88},
			{Name: "floatlab/empty", UsedByDataset: &zero, UsedBySnapshots: &zero},
		}}, nil
	}})
	for _, root := range []string{"floatlab/legacy", "floatlab/not-present"} {
		row := s.measureTree(t.Context(), "node", root, root)
		if row.Error == "" || row.Current != nil || row.Snapshots != nil {
			t.Fatalf("unexpected usage %+v", row)
		}
	}
	row := s.measureTree(t.Context(), "node", "floatlab/empty", "floatlab/empty")
	if row.Error != "" || row.Current == nil || *row.Current != 0 || row.Snapshots == nil || *row.Snapshots != 0 {
		t.Fatalf("lost measured zero %+v", row)
	}
}
