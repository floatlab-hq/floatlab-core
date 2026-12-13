package control

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

type raftObservation struct {
	NodeID    string             `json:"node_id"`
	Reachable bool               `json:"reachable"`
	Raft      *rqlite.RaftStatus `json:"raft,omitempty"`
}
type clusterDiagnostics struct {
	ObservedAt time.Time         `json:"observed_at"`
	LeaderID   string            `json:"leader_id,omitempty"`
	Converged  bool              `json:"converged"`
	Members    []raftObservation `json:"members"`
}

func (s *Server) handleClusterDiagnostics(w http.ResponseWriter, r *http.Request) {
	if s.labSetup == nil || s.cfg.LabDB == nil {
		writeError(w, http.StatusServiceUnavailable, "lab not configured")
		return
	}
	snapshot := s.labSetup.snapshot()
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	members := make([]raftObservation, len(snapshot.Members))
	var wg sync.WaitGroup
	n := 0
	for _, member := range snapshot.Members {
		if member.Status != "active" {
			continue
		}
		observation := &members[n]
		n++
		observation.NodeID = member.NodeID
		wg.Go(func() {
			status, err := s.cfg.LabDB.MemberStatus(ctx, member.RQLiteAddress, member.NodeID)
			observation.Reachable = err == nil
			observation.Raft = status
		})
	}
	wg.Wait()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, summarizeRaft(members[:n]))
}

func summarizeRaft(members []raftObservation) clusterDiagnostics {
	report := clusterDiagnostics{ObservedAt: time.Now().UTC(), Members: members}
	expected := make([]string, len(members))
	var leader *rqlite.RaftStatus
	for i, member := range members {
		expected[i] = member.NodeID
		if member.Raft != nil && member.Raft.State == "Leader" {
			if leader != nil {
				report.LeaderID = ""
				return report
			}
			leader = member.Raft
			report.LeaderID = member.NodeID
		}
	}
	if leader == nil {
		return report
	}
	slices.Sort(expected)
	for _, member := range members {
		r := member.Raft
		if r == nil || r.LeaderID != report.LeaderID || !r.Voter || (r.State != "Follower" && r.State != "Leader") || r.Term != leader.Term || r.AppliedIndex != leader.CommitIndex || r.CommitIndex != leader.CommitIndex || !slices.Equal(r.Voters, expected) {
			return report
		}
	}
	report.Converged = true
	return report
}
