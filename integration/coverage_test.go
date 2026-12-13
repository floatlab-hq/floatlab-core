package integration_test

import (
	"encoding/json"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/floatlab/floatlab-core/api/openapi"
)

type endpointEvidence struct {
	Operation  openapi.Operation `json:"operation"`
	Successful []string          `json:"successful_scenarios"`
	Rejection  []string          `json:"rejection_scenarios"`
	Deferred   []string          `json:"deferred_scenarios"`
}
type coverageRun struct {
	mu         sync.Mutex
	operations []openapi.Operation
	scenario   string
	staged     map[string]map[int]bool
	evidence   map[string]*endpointEvidence
	completed  []string
}

func newCoverage(t testT) *coverageRun {
	t.Helper()
	operations, err := openapi.ManagementOperations()
	if err != nil {
		t.Fatal(err)
	}
	run := &coverageRun{operations: operations, evidence: map[string]*endpointEvidence{}}
	for _, op := range operations {
		entry := &endpointEvidence{Operation: op, Successful: []string{}, Rejection: []string{}, Deferred: []string{}}
		if multiNodeOperation(op) {
			entry.Deferred = []string{"real multi-node success"}
		}
		if strings.HasPrefix(op.Path, "/api/v1/lab/") {
			entry.Deferred = []string{"successful lab behavior is tested separately by the multi-node Ginkgo suite; this single-node report records unconfigured rejection only"}
		}
		if strings.Contains(op.Path, "/release-peer-address") {
			entry.Deferred = []string{"single-node rejection only; successful peer-address release is unit-tested, appliance reset and fresh enrollment acceptance remains outstanding"}
		}
		run.evidence[op.Method+" "+op.Path] = entry
	}
	return run
}
func multiNodeOperation(op openapi.Operation) bool {
	switch op.Path {
	case "/api/v1/storage/backups", "/api/v1/storage/backups/restore", "/api/v1/failover/{stack_id}/preview",
		"/api/v1/storage/replication/{stack_id}/verification":
		return true
	}
	return strings.HasPrefix(op.Path, "/api/v1/lab/") || op.Method == "POST" && (strings.Contains(op.Path, "/failover") || op.Path == "/api/v1/stacks/{id}/restore" || op.Path == "/api/v1/stacks/{id}/move" || strings.Contains(op.Path, "/storage/replication/"))
}

func TestLabCoverageSeparatesRejectionFromSuccess(t *testing.T) {
	coverage := newCoverage(t)
	for _, method := range []string{"GET", "POST"} {
		op := openapi.Operation{Method: method, Path: "/api/v1/lab/status"}
		if !multiNodeOperation(op) {
			t.Fatalf("lab %s operation must record its separate acceptance requirement", method)
		}
	}
	for _, entry := range coverage.evidence {
		if strings.HasPrefix(entry.Operation.Path, "/api/v1/lab/") && (len(entry.Successful) != 0 || len(entry.Deferred) != 1 || !strings.Contains(entry.Deferred[0], "rejection only")) {
			t.Fatalf("lab success was implied without an executed scenario: %+v", entry)
		}
	}
}

func TestReplicaCoverageRequiresSeparateMultiNodeSuccess(t *testing.T) {
	for _, op := range []openapi.Operation{
		{Method: "GET", Path: "/api/v1/storage/backups"},
		{Method: "POST", Path: "/api/v1/storage/backups/restore"},
		{Method: "GET", Path: "/api/v1/failover/{stack_id}/preview"},
		{Method: "GET", Path: "/api/v1/storage/replication/{stack_id}/verification"},
	} {
		if !multiNodeOperation(op) {
			t.Fatalf("replica recovery operation must defer success to the multi-node suite: %+v", op)
		}
	}
	if multiNodeOperation(openapi.Operation{Method: "GET", Path: "/api/v1/storage/backups/config"}) {
		t.Fatal("local saved configuration needs successful single-node coverage")
	}
}
func matchesPath(pattern, path string) bool {
	a, b := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] && !(strings.HasPrefix(a[i], "{") && strings.HasSuffix(a[i], "}")) {
			return false
		}
	}
	return true
}
func (run *coverageRun) observe(method, path string, status int) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.staged == nil || status == 401 {
		return
	}
	u, err := url.Parse(path)
	if err != nil {
		return
	}
	key := ""
	specificity := -1
	for _, op := range run.operations {
		if op.Method == method && matchesPath(op.Path, u.Path) {
			score := len(op.Path) - strings.Count(op.Path, "{")*100
			if score > specificity || key == "" {
				specificity = score
				key = op.Method + " " + op.Path
			}
		}
	}
	if key == "" {
		return
	}
	if run.staged[key] == nil {
		run.staged[key] = map[int]bool{}
	}
	run.staged[key][status] = true
}
func (run *coverageRun) begin(name string) {
	run.mu.Lock()
	defer run.mu.Unlock()
	run.scenario = name
	run.staged = map[string]map[int]bool{}
}
func (run *coverageRun) finish(passed bool) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if passed {
		run.completed = appendUnique(run.completed, run.scenario)
		for key, statuses := range run.staged {
			for status := range statuses {
				entry := run.evidence[key]
				if status >= 200 && status < 300 || status == 101 {
					entry.Successful = appendUnique(entry.Successful, run.scenario)
				} else if status >= 400 {
					entry.Rejection = appendUnique(entry.Rejection, run.scenario)
				}
			}
		}
	}
	run.staged = nil
}
func appendUnique(values []string, value string) []string {
	for _, old := range values {
		if old == value {
			return values
		}
	}
	return append(values, value)
}
func (run *coverageRun) report(t testT, path string, complete bool) {
	t.Helper()
	run.mu.Lock()
	defer run.mu.Unlock()
	entries := []*endpointEvidence{}
	missing := []string{}
	for key, entry := range run.evidence {
		entries = append(entries, entry)
		covered := len(entry.Successful) > 0
		if multiNodeOperation(entry.Operation) {
			covered = covered || len(entry.Rejection) > 0
		}
		if entry.Operation.ID == "getFailoverLog" {
			covered = covered || len(entry.Rejection) > 0
			entry.Deferred = []string{"real multi-node step history"}
		}
		if !covered {
			missing = append(missing, key)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Operation.Path+entries[i].Operation.Method < entries[j].Operation.Path+entries[j].Operation.Method
	})
	sort.Strings(missing)
	payload, err := json.MarshalIndent(map[string]interface{}{"passed": !t.Failed() && (!complete || len(missing) == 0), "complete": complete, "total": len(entries), "covered": len(entries) - len(missing), "missing": missing, "operations": entries}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if path != "" {
		if err := os.WriteFile(path, payload, 0644); err != nil {
			t.Error(err)
		}
	}
	t.Logf("API endpoint coverage: %d/%d; multi-node success explicitly deferred", len(entries)-len(missing), len(entries))
	if complete && len(missing) > 0 {
		t.Errorf("uncovered required API operations:\n%s", strings.Join(missing, "\n"))
	}
}
