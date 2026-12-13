package control

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

func registerDiagnosticsRoutes(r chi.Router, s *Server) {
	r.With(s.requireAdminJWT, s.routeNodeOwner).Get("/nodes/{id}/diagnostics", s.handleServiceDiagnostics)
}

func (s *Server) handleServiceDiagnostics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	raw, err := s.hosts.Execute(ctx, chi.URLParam(r, "id"), "sys.diagnostics", nil)
	if err != nil || !json.Valid(raw) {
		writeError(w, 503, "Host diagnostics unavailable")
		return
	}
	writeJSON(w, 200, raw)
}
