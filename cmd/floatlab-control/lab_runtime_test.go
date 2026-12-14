package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPeerWorkloadRoutes(t *testing.T) {
	const path = "/api/v1/app-catalog/silo/node-3/start"
	tests := []struct {
		name, method, path string
		want               bool
	}{
		{"preview destination network", http.MethodGet, "/api/v1/app-catalog/mysql/node-3/network", true},
		{"wrong preview owner", http.MethodGet, "/api/v1/app-catalog/mysql/node-2/network", false},
		{"forward install to its owner", http.MethodPost, path, true},
		{"different owner", http.MethodPost, "/api/v1/app-catalog/silo/node-2/start", false},
		{"catalog listing", http.MethodGet, "/api/v1/app-catalog", false},
		{"wrong method", http.MethodGet, path, false},
		{"empty app", http.MethodPost, "/api/v1/app-catalog//node-3/start", false},
		{"extra segment", http.MethodPost, "/api/v1/app-catalog/silo/extra/node-3/start", false},
		{"other action", http.MethodPost, "/api/v1/app-catalog/silo/node-3/stop", false},
		{"similar prefix", http.MethodPost, "/api/v1/app-catalog-extra/silo/node-3/start", false},
		{"local health", http.MethodGet, "/api/v1/nodes/node-3/health", true},
		{"local diagnostics", http.MethodGet, "/api/v1/nodes/node-3/diagnostics", true},
		{"other node diagnostics", http.MethodGet, "/api/v1/nodes/node-2/diagnostics", false},
		{"diagnostics write", http.MethodPost, "/api/v1/nodes/node-3/diagnostics", false},
		{"diagnostics subpath", http.MethodGet, "/api/v1/nodes/node-3/diagnostics/logs", false},
		{"replication verification", http.MethodGet, "/api/v1/storage/replication/example/verification", true},
		{"compose migration", http.MethodPost, "/api/v1/stacks/example/compose/migration", true},
		{"deployment recovery", http.MethodPost, "/api/v1/stacks/example/recovery", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(tt.method, tt.path, nil)
			if got := allowsPeerWorkloadRequest(request, "node-3"); got != tt.want {
				t.Fatalf("allowsPeerWorkloadRequest() = %t, want %t", got, tt.want)
			}
		})
	}
}
