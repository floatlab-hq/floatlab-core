package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/store"
	"github.com/go-chi/chi/v5"
)

type stackStorageLocation struct {
	Role         string `json:"role"`
	NodeID       string `json:"node_id"`
	SourceNodeID string `json:"source_node_id"`
	Retained     bool   `json:"retained,omitempty"`
	storageMeasurement
}

type storageMeasurement struct {
	Datasets  []string `json:"datasets"`
	Current   *int64   `json:"current_bytes,omitempty"`
	Snapshots *int64   `json:"snapshot_bytes,omitempty"`
	Error     string   `json:"error,omitempty"`
}

func unavailableStorage(reason string) storageMeasurement {
	return storageMeasurement{Datasets: []string{}, Error: reason}
}

// The owner knows the backup namespaces, including retained copies whose
// schedules were removed. Several mount targets can share a single tree.
func (s *Server) handleStackStorageUsage(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "stack_id")
	stack, err := s.store.GetStack(r.Context(), id)
	if err != nil {
		writeError(w, 404, "Stack not found")
		return
	}
	targets, err := s.store.BackupTargets(r.Context(), id)
	if err != nil {
		writeError(w, 500, "Could not load backup destinations")
		return
	}
	rows := []stackStorageLocation{{Role: "primary", NodeID: stack.PrimaryNodeID, SourceNodeID: stack.PrimaryNodeID}}
	indexes := make(map[[2]string]int)
	for _, target := range targets {
		key := [2]string{target.NodeID, target.SourceNodeID}
		index, found := indexes[key]
		if !found {
			index = len(rows)
			indexes[key] = index
			rows = append(rows, stackStorageLocation{Role: "backup", NodeID: target.NodeID, SourceNodeID: target.SourceNodeID, Retained: true})
		}
		if target.Enabled {
			rows[index].Retained = false
		}
		rows[index].Datasets = append(rows[index].Datasets, target.Dataset)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range rows {
		wg.Go(func() {
			row := &rows[i]
			if row.Role == "primary" {
				row.storageMeasurement = s.measureTree(ctx, row.NodeID, stack.ZFSDataset, stack.ZFSDataset)
				return
			}
			usage := s.measureBackup(ctx, row.NodeID, row.SourceNodeID, stack.ZFSDataset)
			// Older hosts can still list snapshots for the configured mounts.
			if usage.Error != "" {
				usage.Datasets = row.Datasets
			}
			row.storageMeasurement = usage
		})
	}
	wg.Wait()
	writeJSON(w, 200, rows)
}

func (s *Server) measureBackup(ctx context.Context, node, source, root string) storageMeasurement {
	if !validBackupRoot(source, root) {
		return unavailableStorage("Invalid backup location.")
	}
	if s.cfg != nil && s.cfg.LocalNodeID != "" && node != s.cfg.LocalNodeID {
		var usage storageMeasurement
		params := url.Values{"source_node_id": {source}, "root": {root}}
		err := s.backupPeerRequest(ctx, node, http.MethodGet, "/internal/backups/usage?"+params.Encode(), nil, &usage)
		if err != nil {
			return unavailableStorage("Could not read usage from the backup host.")
		}
		return usage
	}
	return s.measureTree(ctx, node, store.BackupDataset(source, root), root)
}

func validBackupRoot(source, root string) bool {
	return backupSourceID.MatchString(source) && backupProjectRoot.MatchString(root)
}

// used includes descendants and reservations. Count each dataset's own
// allocations once, including blocks shared by multiple snapshots.
func (s *Server) measureTree(ctx context.Context, node, root, sourceRoot string) storageMeasurement {
	raw, err := s.hosts.Execute(ctx, node, "fs.dataset.list", ipc.DatasetListPayload{Parent: root})
	var result ipc.DatasetListResult
	if err != nil || json.Unmarshal(raw, &result) != nil {
		return unavailableStorage("Dataset unavailable. Check the host and replication status.")
	}
	var current, snapshots int64
	mounts := []string{}
	foundRoot := false
	for _, ds := range result.Datasets {
		if ds.Name == root {
			foundRoot = true
		} else if relative, ok := strings.CutPrefix(ds.Name, root+"/"); ok {
			if !strings.Contains(relative, "/") {
				mounts = append(mounts, sourceRoot+"/"+relative)
			}
		} else {
			continue
		}
		if ds.UsedByDataset == nil || ds.UsedBySnapshots == nil {
			return unavailableStorage("This host did not report separate data and snapshot usage.")
		}
		current += *ds.UsedByDataset
		snapshots += *ds.UsedBySnapshots
	}
	if !foundRoot {
		return unavailableStorage("Dataset not found on this host.")
	}
	return storageMeasurement{Datasets: mounts, Current: &current, Snapshots: &snapshots}
}
