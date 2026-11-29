package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/go-chi/chi/v5"
)

const appCatalogURL = "https://raw.githubusercontent.com/floatlab-hq/floatlab-apps/main/"

type catalogApp struct {
	ID          string `json:"id"`
	Compose     string `json:"compose"`
	Title       string `json:"title,omitempty"`
	Tagline     string `json:"tagline,omitempty"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
	Icon        string `json:"icon,omitempty"`
}

type appCatalog struct {
	baseURL string
	client  *http.Client
}

var defaultAppCatalog = appCatalog{
	baseURL: appCatalogURL,
	client: &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	},
}

func registerCatalogRoutes(r chi.Router, s *Server, catalog appCatalog) {
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdminJWT)
		r.Get("/app-catalog", catalog.handleList)
		r.With(s.routeNodeOwner, func(next http.Handler) http.Handler {
			return http.MaxBytesHandler(next, 4096)
		}, s.idempotency).Post("/app-catalog/{app}/{id}/start", catalog.install(s))
	})
}

func (c appCatalog) read(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("catalog returned " + response.Status)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, compose.MaxCatalogComposeSize+1))
	if len(data) > compose.MaxCatalogComposeSize {
		return nil, errors.New("catalog response exceeds size limit")
	}
	return data, err
}

func (c appCatalog) list(ctx context.Context) ([]catalogApp, error) {
	data, err := c.read(ctx, "index.json")
	if err != nil {
		return nil, err
	}
	var index struct {
		Apps []catalogApp `json:"apps"`
	}
	if err := json.Unmarshal(data, &index); err != nil || index.Apps == nil {
		return nil, errors.New("invalid catalog index")
	}
	seen := make(map[string]bool, len(index.Apps))
	for i := range index.Apps {
		app := &index.Apps[i]
		slug, err := compose.Slug(app.ID)
		if err != nil || slug != app.ID || app.Compose != "apps/"+app.ID+"/docker-compose.yml" || seen[app.ID] {
			return nil, errors.New("invalid catalog app entry")
		}
		seen[app.ID] = true
		if !strings.HasPrefix(app.Icon, "https://cdn.jsdelivr.net/gh/") {
			app.Icon = ""
		}
	}
	return index.Apps, nil
}

func (c appCatalog) handleList(w http.ResponseWriter, r *http.Request) {
	apps, err := c.list(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "FloatLab app catalog is unavailable")
		return
	}
	writeJSON(w, http.StatusOK, apps)
}

func (c appCatalog) install(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Name string `json:"name"`
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, 4097))
		if err != nil || len(data) > 4096 || json.Unmarshal(data, &input) != nil {
			writeError(w, http.StatusBadRequest, "invalid catalog install request")
			return
		}
		name, err := compose.Slug(input.Name)
		if err != nil || name == "system" || name == "backups" || name == "restores" {
			writeError(w, http.StatusBadRequest, "choose a valid app name")
			return
		}
		apps, err := c.list(r.Context())
		if err != nil {
			writeError(w, http.StatusBadGateway, "FloatLab app catalog is unavailable")
			return
		}
		for _, app := range apps {
			if app.ID != chi.URLParam(r, "app") {
				continue
			}
			source, err := c.read(r.Context(), app.Compose)
			if err != nil {
				writeError(w, http.StatusBadGateway, "could not download the catalog app template")
				return
			}
			clean, err := compose.SanitizeCatalogCompose(name, source)
			if err != nil {
				writeError(w, http.StatusBadGateway, "catalog app template is incompatible with this FloatLab version")
				return
			}
			node, err := s.store.GetNode(r.Context(), chi.URLParam(r, "id"))
			if err != nil {
				writeError(w, http.StatusServiceUnavailable, "selected execution node is unavailable")
				return
			}
			clean = fmt.Appendf(clean, "x-fl-stack:\n  nodes:\n    %s: {type: primary}\n  storage: {pool: floatlab}\n", strconv.Quote(node.Name))
			r.Body = io.NopCloser(bytes.NewReader(clean))
			r.Header.Set("Content-Type", "application/yaml")
			s.handleCreateAndStartStack(w, r, name, node.ID)
			return
		}
		writeError(w, http.StatusNotFound, "app is no longer in the FloatLab catalog")
	}
}
