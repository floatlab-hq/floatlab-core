package integration_test

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func runStackArchives(t testT, c *apiClient) {
	name := fmt.Sprintf("archive-%d", time.Now().UnixNano())
	source := c.composeFixture(name, name, "alpine:3.20", "archive-marker")
	created := c.startNewStack(name, source)
	t.Cleanup(func() { c.cleanupStack(created.StackID) })
	c.waitOperation(created.OperationID)
	c.waitStackState(created.StackID, "RunningPrimary")
	stackPath := "/api/v1/stacks/" + created.StackID
	c.expect(http.MethodGet, stackPath+"/export", nil, http.StatusConflict)
	stopped := c.mutate(http.MethodPost, stackPath+"/stop", nil, "application/json")
	c.waitOperation(stopped.OperationID)
	c.waitStackState(created.StackID, "Stopped")
	for _, codec := range []string{"gzip", "bzip2", "zstd"} {
		response, archive, err := c.request(http.MethodGet, stackPath+"/export?compression="+codec, c.token, "", "", nil)
		if err != nil || response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Disposition"), "attachment;") {
			t.Fatalf("export %s: %s %v", codec, archive, err)
		}
		importName := name + "-" + codec
		var imported mutationResponse
		contentType := "application/octet-stream"
		if codec == "gzip" {
			contentType = "application/json" // An untrusted media header must not load a binary archive into the audit payload.
		}
		if err := c.doJSON(http.MethodPost, "/api/v1/stacks/import?name="+importName, c.token, contentType, bytes.NewReader(archive), &imported, "import-"+importName); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.cleanupStack(imported.StackID) })
		c.waitOperation(imported.OperationID)
		query := "SELECT length(coalesce(payload,'')) FROM operations WHERE id='" + strings.ReplaceAll(imported.OperationID, "'", "''") + "'"
		// The API deliberately hides payload, so inspect the persisted audit independently.
		auditSize, err := guestCommand(c.vm, "sqlite3 -readonly /floatlab/system/workloads/local.sqlite "+hostShellQuote(query))
		if err != nil || strings.TrimSpace(auditSize) != "0" {
			t.Fatalf("binary archive was retained in the operation audit: %s %v", auditSize, err)
		}
		c.waitStackState(imported.StackID, "Idle")
		config := c.object(http.MethodGet, "/api/v1/stacks/"+imported.StackID, nil, http.StatusOK)
		if config["primary_node"] != c.nodeID || config["dataset_path"] != "floatlab/"+importName {
			t.Fatalf("import placement: %+v", config)
		}
		out, err := guestCommand(c.vm, "set -eu; test \"$(zfs list -H -o mountpoint floatlab/"+importName+"/data)\" = /floatlab/"+importName+"/data; cat /floatlab/"+importName+"/data/revision.txt")
		if err != nil || strings.TrimSpace(out) != "archive-marker" {
			t.Fatalf("%s imported mounted data differs: %s %v", codec, out, err)
		}
		// A second import must never adopt or overwrite the first one's data.
		response, payload, err := c.request(http.MethodPost, "/api/v1/stacks/import?name="+importName, c.token, "collision-"+importName, "application/octet-stream", bytes.NewReader(archive))
		if err != nil || response.StatusCode != http.StatusConflict {
			t.Fatalf("import collision: %s %v", payload, err)
		}
		// The exact request remains idempotent after all provisioning completed.
		var replay mutationResponse
		if err := c.doJSON(http.MethodPost, "/api/v1/stacks/import?name="+importName, c.token, "application/octet-stream", bytes.NewReader(archive), &replay, "import-"+importName); err != nil || replay.StackID != imported.StackID {
			t.Fatalf("import replay: %+v %v", replay, err)
		}
	}
}
