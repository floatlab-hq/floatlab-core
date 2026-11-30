package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateCatalogMergesSources(t *testing.T) {
	const officialApp = `services: {app: {image: nginx, container_name: fixed}}
x-casaos:
  title: {en_GB: Example UK, en_US: Example}
  tagline: Share files
  description:
    en_US: |
      A useful app.

      Full help stays in the Compose template.
  category: Productivity
  icon: https://cdn.jsdelivr.net/gh/official/apps@main/Apps/EXAMPLE/icon.svg
`
	const communityApp = `services:
  app:
    image: nginx
    labels: {homepage.name: Example, glance.name: Example}
x-casaos: {title: Community}
`
	official := testCatalogSource(t, "official/apps", map[string]string{
		"Apps/Example/docker-compose.yml": officialApp,
		"Apps/Example/icon.svg":           "<svg/>",
		"Apps/Other/docker-compose.yml":   `services: {app: {image: nginx, privileged: true}}`,
	})
	community := testCatalogSource(t, "community/apps", map[string]string{
		"Apps/Example/docker-compose.yml": communityApp,
		"Apps/Other/docker-compose.yml":   communityApp,
	})
	output := filepath.Join(t.TempDir(), "generated")
	if err := generateCatalog(output, []string{official, community}, io.Discard); err != nil {
		t.Fatal(err)
	}
	var index catalogIndex[catalogEntry]
	readTestCatalogJSON(t, output, "index.json", &index)
	if len(index.Upstreams) != 2 || len(index.Apps) != 2 || index.Upstream != index.Upstreams[0] {
		t.Fatalf("unexpected catalog index: %+v", index)
	}
	app := index.Apps[0]
	wantIcon := "https://cdn.jsdelivr.net/gh/official/apps@" + index.Upstream.Commit + "/Apps/Example/icon.svg"
	if app.ID != "example" || app.Repository != githubURL+"official/apps" || app.Title != "Example" || app.Tagline != "Share files" || app.Description != "A useful app." || app.Category != "Productivity" || app.Icon != wantIcon {
		t.Fatalf("unexpected official app: %+v", app)
	}
	if other := index.Apps[1]; other.ID != "other" || other.Repository != githubURL+"community/apps" || other.Icon != "" {
		t.Fatalf("unexpected community app: %+v", other)
	}
	communityTemplate, err := os.ReadFile(filepath.Join(output, index.Apps[1].Compose))
	if err != nil || !strings.Contains(string(communityTemplate), "homepage.name: Example") || !strings.Contains(string(communityTemplate), "glance.name: Example") {
		t.Fatalf("unexpected community template: %v\n%s", err, communityTemplate)
	}
	template, err := os.ReadFile(filepath.Join(output, app.Compose))
	if err != nil || !strings.Contains(string(template), "Full help stays in the Compose template.") || strings.Contains(string(template), "container_name") {
		t.Fatalf("unexpected template: %v\n%s", err, template)
	}
	var skipped catalogIndex[skippedEntry]
	readTestCatalogJSON(t, output, "skipped.json", &skipped)
	if len(skipped.Apps) != 2 || !strings.Contains(skipped.Apps[0].Reason, "privileged") || !strings.Contains(skipped.Apps[1].Reason, "duplicate app ID") {
		t.Fatalf("unexpected skipped entries: %+v", skipped)
	}
}

func testCatalogSource(t *testing.T, repo string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if _, err := catalogGit(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "--quiet")
	git("remote", "add", "origin", githubURL+repo+".git")
	files["LICENSE"] = "Fixture license\n"
	for name, content := range files {
		if err := writeCatalogFile(dir, name, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("-c", "user.name=FloatLab Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "Fixture")
	return dir
}

func readTestCatalogJSON(t *testing.T, output, name string, value any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(output, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, value); err != nil {
		t.Fatal(err)
	}
}
