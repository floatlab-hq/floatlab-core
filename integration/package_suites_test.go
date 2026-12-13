package integration_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
)

var _ = DescribeTableSubtree("Package integration", func(label, pkg, runner, gate string, required int) {
	Describe(label, Ordered, Serial, Label(label), func() {
		fixture := &applianceFixture{}
		var client *apiClient
		BeforeAll(func(ctx SpecContext) {
			fixture.open(label)
			client = startApplianceWithAnswers(integrationT(), fixture, nil)
		})
		AfterAll(func(ctx SpecContext) { DeferCleanup(fixture.collect) })
		It("runs the package suite on the installed appliance", func(ctx SpecContext) {
			runGuestPackage(client, label, pkg, runner, gate, required)
		})
	})
}, Entry("Docker", "docker", "./pkg/docker", "TestDockerIntegration", "FLOATLAB_DOCKER_INTEGRATION", 2),
	Entry("rqlite", "rqlite", "./cmd/floatlab-control", "TestRQLiteIntegration", "FLOATLAB_RQLITE_INTEGRATION", 1))

var _ = Describe("Component integration", Ordered, Serial, ContinueOnFailure, Label("component-integration"), func() {
	fixture := &applianceFixture{}
	var client *apiClient
	BeforeAll(func(ctx SpecContext) {
		fixture.open("components")
		client = startApplianceWithAnswers(integrationT(), fixture, nil)
	})
	AfterAll(func(ctx SpecContext) { DeferCleanup(fixture.collect) })
	for _, tc := range []struct{ label, runner, gate string }{
		{"installer", "TestInstallerIntegration", "FLOATLAB_INSTALLER_INTEGRATION"},
		{"failover", "TestFailoverIntegration", "FLOATLAB_FAILOVER_INTEGRATION"},
		{"worker", "TestWorkerIntegration", "FLOATLAB_WORKER_INTEGRATION"},
	} {
		It(tc.label, Label(tc.label), func(ctx SpecContext) {
			runGuestPackage(client, tc.label, "./internal/"+tc.label, tc.runner, tc.gate, 0)
		})
	}
})

// The Docker and rqlite packages emit nested Ginkgo reports. The other
// binaries run a single top-level Go test and must pass every subtest.
func runGuestPackage(client *apiClient, label, pkg, runner, gate string, required int) {
	t := integrationT()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "package-tests")
	run(t, root, []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"}, "go", "test", "-c", "-cover", "-covermode=atomic", "-coverpkg=./...", "-tags=integrationcoverage", "-o", binary, pkg)
	target := "/floatlab/system/updates/package-tests-" + label
	uploadUpgradeGuestFile(t, client.vm, binary, target)
	report := ""
	if required > 0 {
		report = " -ginkgo.json-report=" + target + ".json"
	}
	script := fmt.Sprintf(`mkdir -p /floatlab/system/integration-coverage/package-%[1]s
(
  %[2]s=1 %[3]s -test.gocoverdir=/floatlab/system/integration-coverage/package-%[1]s -test.run='^%[4]s$' -test.v -test.timeout=5m%[5]s >%[3]s.log 2>&1
  echo $? >%[3]s.exit
) </dev/null >/dev/null 2>&1 & echo started`, label, gate, target, runner, report)
	if out, err := guestCommand(client.vm, script); err != nil {
		t.Fatal(out, err)
	}
	waitFor(t, 6*time.Minute, func() error {
		out, err := guestCommand(client.vm, "if test -f "+target+".exit; then cat "+target+".exit; else echo running; fi")
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) == "running" {
			return fmt.Errorf("%s still running", label)
		}
		logs, err := guestCommand(client.vm, "cat "+target+".log")
		if err != nil {
			t.Fatal(err)
		}
		t.Log(logs)
		if strings.TrimSpace(out) != "0" {
			t.Fatalf("%s exited %s", label, out)
		}
		if required > 0 {
			verifyGuestReport(t, client.vm, target+".json", required)
		} else if !guestTestPassed(logs, runner) {
			t.Fatalf("%s did not run to completion or skipped a check", runner)
		}
		return nil
	})
}

// An unmatched -test.run or a skipped test also exits zero.
func guestTestPassed(logs, runner string) bool {
	passed := false
	for line := range strings.Lines(logs) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "--- SKIP: ") {
			return false
		}
		if strings.HasPrefix(line, "--- PASS: "+runner+" (") {
			passed = true
		}
	}
	return passed
}

func TestGuestTestRequiresNamedPass(t *testing.T) {
	const success = "--- PASS: TestGuest (0.1s)\nPASS\n"
	if !guestTestPassed(success, "TestGuest") {
		t.Fatal("missed required test")
	}
	for _, logs := range []string{"PASS\n", "--- PASS: TestGuestExtra (0.1s)\nPASS\n", success + "    --- SKIP: TestGuest/part (0s)\n"} {
		if guestTestPassed(logs, "TestGuest") {
			t.Fatalf("accepted partial guest run %q", logs)
		}
	}
}
