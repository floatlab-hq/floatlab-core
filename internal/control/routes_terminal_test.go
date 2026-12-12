package control

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestBrowserTerminalCredentials(t *testing.T) {
	s := &Server{cfg: &Config{JWTSecret: "test-secret", JWTIssuer: "floatlab", JWTAudience: "management"}}
	admin := signedToken(t, "test-secret", []string{"admin"})
	viewer := signedToken(t, "test-secret", []string{"viewer"})
	handler := terminalCredentials(s.requireAdminJWT(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if actor(r) != "admin-user" || r.Header.Get("Sec-WebSocket-Protocol") != terminalProtocol {
			t.Fatalf("unexpected actor or credential retained in protocols")
		}
		w.WriteHeader(204)
	})))
	for _, tc := range []struct {
		name, upgrade, credential, authorization string
		status                                   int
	}{
		{"browser", "websocket", admin, "", 204},
		{"no upgrade", "", admin, "", 401},
		{"invalid", "websocket", "invalid", "", 401},
		{"viewer", "websocket", viewer, "", 401},
		{"prefer explicit authorization", "websocket", admin, "Bearer " + viewer, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest("GET", "/", nil)
			request.Header.Set("Upgrade", tc.upgrade)
			request.Header.Set("Sec-WebSocket-Protocol", terminalProtocol+", bearer."+tc.credential)
			request.Header.Set("Authorization", tc.authorization)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != tc.status {
				t.Fatalf("status = %d", response.Code)
			}
		})
	}
	router := chi.NewRouter()
	registerStackRoutes(router, s)
	for _, path := range []string{"/stacks/stack", "/stacks/stack/containers/container/terminal"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Upgrade", "websocket")
		token := admin
		if path != "/stacks/stack" {
			token = viewer
		}
		request.Header.Set("Sec-WebSocket-Protocol", terminalProtocol+", bearer."+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d", response.Code)
		}
	}
}
