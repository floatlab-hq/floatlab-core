package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPeerCatalogInstallRoute(t *testing.T) {
	const path = "/api/v1/app-catalog/silo/node-3/start"
	tests := []struct {
		name, method, path string
		want               bool
	}{
		{"forward install to its owner", http.MethodPost, path, true},
		{"different owner", http.MethodPost, "/api/v1/app-catalog/silo/node-2/start", false},
		{"catalog listing", http.MethodGet, "/api/v1/app-catalog", false},
		{"wrong method", http.MethodGet, path, false},
		{"empty app", http.MethodPost, "/api/v1/app-catalog//node-3/start", false},
		{"extra segment", http.MethodPost, "/api/v1/app-catalog/silo/extra/node-3/start", false},
		{"other action", http.MethodPost, "/api/v1/app-catalog/silo/node-3/stop", false},
		{"similar prefix", http.MethodPost, "/api/v1/app-catalog-extra/silo/node-3/start", false},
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
