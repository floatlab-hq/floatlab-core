package docker

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	composeapi "github.com/docker/compose/v5/pkg/api"
	composesdk "github.com/docker/compose/v5/pkg/compose"
	dockerclient "github.com/moby/moby/client"
)

func TestRunningImagesSeparatesConfigurationAndReadiness(t *testing.T) {
	service := types.ServiceConfig{Name: "job", Image: "busybox"}
	hash, err := composesdk.ServiceHash(service)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		state         string
		hash          string
		wantConfig    bool
		wantReadiness bool
	}{
		{"ready", "running", hash, true, true},
		{"completed one-shot", "exited", hash, true, false},
		{"paused", "paused", hash, true, false},
		{"drift", "running", "different", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, "/containers/json"):
					_ = json.NewEncoder(w).Encode([]map[string]any{{
						"Id": "job-1", "State": tc.state, "ImageID": "sha256:" + strings.Repeat("a", 64),
						"Labels": map[string]string{composeapi.ServiceLabel: service.Name, composeapi.ConfigHashLabel: tc.hash},
					}})
				case strings.HasSuffix(r.URL.Path, "/containers/job-1/json"):
					_ = json.NewEncoder(w).Encode(map[string]any{
						"Config": map[string]any{"Image": service.Image}, "State": map[string]any{"Running": tc.state != "exited"},
					})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			dc, err := dockerclient.NewClientWithOpts(dockerclient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")), dockerclient.WithVersion("1.55"))
			if err != nil {
				t.Fatal(err)
			}
			defer dc.Close()
			client := Client{dc: dc, compose: validationProject{project: &types.Project{Services: types.Services{"job": service}}}}
			result, err := client.RunningImages(t.Context(), "app", "unused.yaml")
			if err != nil || result.ConfigurationMatches != tc.wantConfig || result.Matches != tc.wantReadiness {
				t.Fatalf("got %+v, err = %v", result, err)
			}
		})
	}
}
