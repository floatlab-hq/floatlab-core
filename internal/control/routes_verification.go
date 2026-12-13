package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/floatlab/floatlab-core/pkg/ipc"
	"github.com/floatlab/floatlab-core/pkg/store"
	"github.com/go-chi/chi/v5"
)

type replicationVerification struct {
	ipc.InspectReplicaPayload
	DestNodeID  string `json:"dest_node_id"`
	DestDataset string `json:"dest_dataset"`
	SourceGUID  string `json:"source_guid"`
	store.ReplicaProperties
	Verified bool `json:"verified"`
}

func (s *Server) handleVerifyReplication(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	dataset, dest := r.URL.Query().Get("dataset"), r.URL.Query().Get("dest_node_id")
	if dataset == "" || dest == "" {
		writeError(w, 400, "dataset and dest_node_id required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	targets, err := s.store.BackupTargets(ctx, chi.URLParam(r, "stack_id"))
	if err != nil {
		writeError(w, 503, "Backup configuration unavailable")
		return
	}
	source := ""
	for _, t := range targets {
		if t.Enabled && t.Dataset == dataset && t.NodeID == dest {
			source = t.SourceNodeID
			break
		}
	}
	if source == "" {
		writeError(w, 404, "Enabled backup target not found")
		return
	}
	raw, err := s.hosts.Execute(ctx, source, "fs.backup.held", ipc.HeldSnapshotPayload{Dataset: dataset, DestNodeID: dest})
	var held store.BackupSnapshot
	if err != nil || json.Unmarshal(raw, &held) != nil {
		writeError(w, 503, "Could not inspect source snapshot holds")
		return
	}
	if held.Name == "" || held.GUID == "" {
		writeError(w, 409, "No source snapshot held for this destination")
		return
	}
	p := ipc.InspectReplicaPayload{Dataset: dataset, SourceNodeID: source, Snapshot: held.Name}
	result := replicationVerification{InspectReplicaPayload: p, DestNodeID: dest, DestDataset: store.BackupDataset(source, dataset), SourceGUID: held.GUID}
	if s.cfg.LocalNodeID != "" && dest != s.cfg.LocalNodeID {
		q := url.Values{"source_node_id": {source}, "dataset": {dataset}, "snapshot": {held.Name}}
		err = s.backupPeerRequest(ctx, dest, http.MethodGet, "/internal/backups/verification?"+q.Encode(), nil, &result.ReplicaProperties)
	} else {
		result.ReplicaProperties, err = s.inspectReplica(ctx, dest, p)
	}
	if err != nil {
		writeError(w, 503, "Could not inspect destination backup")
		return
	}
	result.Verified = result.SourceGUID == result.DestGUID && result.Readonly && result.Mountpoint == "none" && result.BackupSource == source
	writeJSON(w, 200, result)
}

func (s *Server) inspectReplica(ctx context.Context, node string, p ipc.InspectReplicaPayload) (store.ReplicaProperties, error) {
	var result store.ReplicaProperties
	raw, err := s.hosts.Execute(ctx, node, "fs.backup.inspect", p)
	if err == nil {
		err = json.Unmarshal(raw, &result)
	}
	return result, err
}

func (s *Server) serveReplicaInspection(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := ipc.InspectReplicaPayload{Dataset: q.Get("dataset"), SourceNodeID: q.Get("source_node_id"), Snapshot: q.Get("snapshot")}
	if !backupSourceID.MatchString(p.SourceNodeID) || !backupWorkloadDataset.MatchString(p.Dataset) || !store.IsAutomatedSnapshot(p.Snapshot) {
		writeError(w, 400, "Invalid backup identity")
		return
	}
	result, err := s.inspectReplica(r.Context(), s.cfg.LocalNodeID, p)
	if err != nil {
		writeError(w, 503, "Could not inspect destination backup")
		return
	}
	writeJSON(w, 200, result)
}
