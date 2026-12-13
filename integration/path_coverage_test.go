package integration_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	"github.com/onsi/ginkgo/v2/types"
	"golang.org/x/tools/cover"
)

// Only enforce a floor when every scenario contributing to that file ran.
// Compose apply needs both the installed API workflow and worker recovery.
var coverageTargets = []struct {
	file   string
	labels []string
}{
	{"internal/worker/compose_apply.go", []string{"compose-apply", "worker"}},
	{"pkg/compose/catalog.go", []string{"app-catalog"}},
	{"internal/installer/service.go", []string{"installer"}},
	{"internal/failover/detector.go", []string{"failover"}},
	{"internal/failover/sequence.go", []string{"failover"}},
}

var _ = ReportAfterSuite("integration statement coverage", func(report Report) {
	passed := map[string]bool{}
	for _, spec := range report.SpecReports {
		if spec.LeafNodeType == types.NodeTypeIt && spec.State == types.SpecStatePassed {
			for _, l := range spec.Labels() {
				passed[l] = true
			}
		}
	}
	var paths []string
	for _, target := range coverageTargets {
		if !slices.ContainsFunc(target.labels, func(l string) bool { return !passed[l] }) {
			paths = append(paths, target.file)
		}
	}
	if len(paths) == 0 {
		return
	}
	counts, err := measuredCoverage(filepath.Join(suiteDirectory, "coverage.out"))
	if err != nil {
		Fail(err.Error())
	}
	var failures string
	for _, file := range paths {
		count := counts["github.com/floatlab/floatlab-core/"+file]
		result := fmt.Sprintf("%s: %d/%d statements", file, count.hit, count.total)
		if count.total > 0 {
			result += fmt.Sprintf(" (%.1f%%)", 100*float64(count.hit)/float64(count.total))
		}
		GinkgoWriter.Println(result)
		if !count.met() {
			failures += "\n" + result
		}
	}
	if failures != "" {
		Fail("Integration coverage below 80% or missing:" + failures)
	}
})

type statementCount struct{ hit, total int }

func (s statementCount) met() bool { return s.total > 0 && s.hit*100 >= s.total*80 }

func measuredCoverage(path string) (map[string]statementCount, error) {
	profiles, err := cover.ParseProfiles(path)
	if err != nil {
		return nil, err
	}
	counts := map[string]statementCount{}
	for _, p := range profiles {
		var s statementCount
		for _, b := range p.Blocks {
			s.total += b.NumStmt
			if b.Count > 0 {
				s.hit += b.NumStmt
			}
		}
		counts[p.FileName] = s
	}
	return counts, nil
}

func TestIntegrationCoverageFloor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "coverage.out")
	const profile = "mode: atomic\npass.go:1.1,1.9 4 1\npass.go:2.1,2.9 1 0\nlow.go:1.1,1.9 3 100\nlow.go:2.1,2.9 1 0\n"
	if err := os.WriteFile(path, []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	counts, err := measuredCoverage(path)
	if err != nil {
		t.Fatal(err)
	}
	if !counts["pass.go"].met() || counts["low.go"].met() || counts["missing.go"].met() {
		t.Fatalf("incorrect coverage threshold: %v", counts)
	}
}
