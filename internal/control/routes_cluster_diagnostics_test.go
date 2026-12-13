package control

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/floatlab/floatlab-core/internal/lab"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

func TestClusterDiagnostics(t *testing.T) {
	s, _ := peerWorkloadServer(t, "a")
	const path = "/api/v1/lab/diagnostics"
	if res := peerRequest(t, s, "GET", path, ""); res.Code != 503 {
		t.Fatalf("unconfigured %d", res.Code)
	}
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" || r.Method != "GET" {
			t.Errorf("unexpected request %s", r.URL)
		}
		fmt.Fprint(w, `{"store":{"node_id":"a","nodes":[{"id":"a","suffrage":"Voter","addr":"127.0.0.1:4002"}],"leader":{"node_id":"a"},"raft":{"term":5,"voter":true,"state":"Leader","commit_index":301,"applied_index":301,"latest_configuration":"[{Suffrage:Voter ID:a Address:127.0.0.1:4002}]","bolt":{"secret":true}}}}`)
	}))
	defer endpoint.Close()
	db := rqlite.NewClient(endpoint.URL)
	db.ConfigureHTTP(endpoint.URL, endpoint.Client())
	s.cfg.LabDB = db
	addr := strings.TrimPrefix(endpoint.URL, "https://")
	state := lab.State{Members: []lab.Member{{NodeID: "a", RQLiteAddress: addr, Status: "active"}, {NodeID: "b", Status: "removed"}}}
	s.SetLabSetup(func() lab.State { return state }, "")
	for _, partial := range []bool{false, true} {
		if partial {
			state.Members[1].Status = "active"
		}
		res := peerRequest(t, s, "GET", path, "")
		var view clusterDiagnostics
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &view) != nil || view.LeaderID != "a" || view.Converged == partial || strings.Contains(res.Body.String(), "secret") || strings.Contains(res.Body.String(), "127.0.0.1") {
			t.Fatalf("view %d %s", res.Code, res.Body)
		}
		if partial && (len(view.Members) != 2 || view.Members[1].Reachable) {
			t.Fatalf("partial %+v", view)
		}
	}
}
func TestClusterDiagnosticsRejectDivergence(t *testing.T) {
	leader := rqlite.RaftStatus{LeaderID: "a", State: "Leader", Term: 5, CommitIndex: 3, AppliedIndex: 3, Voter: true, Voters: []string{"a", "b"}}
	follower := leader
	follower.State = "Follower"
	report := func() clusterDiagnostics {
		return summarizeRaft([]raftObservation{{NodeID: "a", Reachable: true, Raft: &leader}, {NodeID: "b", Reachable: true, Raft: &follower}})
	}
	if !report().Converged {
		t.Fatal("aligned voters diverged")
	}
	follower.LeaderID = "b"
	if report().Converged {
		t.Fatal("leader disagreement")
	}
	follower.LeaderID = "a"
	follower.AppliedIndex--
	if report().Converged {
		t.Fatal("lagging follower")
	}
	follower.AppliedIndex++
	follower.Voters = []string{"a"}
	if report().Converged {
		t.Fatal("membership mismatch")
	}
	follower.State = "Leader"
	if report().LeaderID != "" {
		t.Fatal("multiple leaders")
	}
}
