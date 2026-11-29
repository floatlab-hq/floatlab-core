package docker

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	composeapi "github.com/docker/compose/v5/pkg/api"
	dockerclient "github.com/moby/moby/client"
)

type validationProject struct {
	composeapi.Compose
	project *types.Project
}

func (p validationProject) LoadProject(context.Context, composeapi.ProjectLoadOptions) (*types.Project, error) {
	return p.project, nil
}

func TestValidateComposeHostPrerequisites(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"message":"missing on host"}`)
	}))
	defer server.Close()
	dc, err := dockerclient.NewClientWithOpts(dockerclient.WithHost("tcp://"+strings.TrimPrefix(server.URL, "http://")), dockerclient.WithVersion("1.55"))
	if err != nil {
		t.Fatal(err)
	}
	defer dc.Close()
	project := &types.Project{
		Networks: types.Networks{"lan": {Name: "missing-lan", External: true}},
		Volumes:  types.Volumes{"data": {Name: "missing-data", External: true}},
		Secrets:  types.Secrets{"token": types.SecretConfig(types.FileObjectConfig{File: filepath.Join(t.TempDir(), "token")})},
		Services: types.Services{"app": {
			Name: "app", Image: "local:latest", PullPolicy: "never",
			Secrets: []types.ServiceSecretConfig{{Source: "token"}},
		}},
	}
	client := Client{dc: dc, compose: validationProject{project: project}}
	err = client.ValidateCompose(t.Context(), "app", "unused.yaml")
	if err == nil {
		t.Fatal("deployment with missing runtime prerequisites passed")
	}
	for _, expected := range []string{"external network", "external volume", "secret", "requires a local image"} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("missing %q diagnostic in %v", expected, err)
		}
	}
}

func TestValidateComposeChecksBuildSourcesBeforeDeployment(t *testing.T) {
	for _, tc := range []struct {
		build types.BuildConfig
		want  string
	}{
		{build: types.BuildConfig{Context: t.TempDir()}, want: "Dockerfile"},
		{build: types.BuildConfig{DockerfileInline: "FROM\n"}, want: "FROM"},
		{build: types.BuildConfig{DockerfileInline: "FROM alpine AS base\n", Target: "deploy"}, want: "no build target"},
		{build: types.BuildConfig{DockerfileInline: "FROM alpine AS base\nRUN printf ok\n", Target: "base"}},
	} {
		client := Client{compose: validationProject{project: &types.Project{Services: types.Services{
			"app": {Name: "app", Build: &tc.build},
		}}}}
		err := client.ValidateCompose(t.Context(), "app", "unused.yaml")
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("Dockerfile validation returned %v, want %q", err, tc.want)
		}
	}
}
