//go:build integrationcoverage

package control

import (
	"net/http"
	"os"
)

// The instrumented appliance reads the catalog published by the test runner.
// Only the transport changes. Index validation, import, placement and startup
// still go through the authenticated management endpoints.
func init() {
	if os.Getenv("GOCOVERDIR") == "/floatlab/system/integration-coverage" {
		defaultAppCatalog.baseURL = "file:///"
		defaultAppCatalog.client.Transport = http.NewFileTransport(http.Dir("/run/floatlab/integration-catalog"))
	}
}
