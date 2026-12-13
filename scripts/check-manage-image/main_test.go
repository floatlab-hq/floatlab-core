package main

import (
	"strings"
	"testing"
)

func TestReadAssets(t *testing.T) {
	page := `<div id="app"></div><script src="/app.js"></script><script src="//example.com/app.js"></script><link href="/app.css" rel="stylesheet">`
	assets, err := readAssets(strings.NewReader(page))
	if err != nil || len(assets) != 2 || assets[0] != (asset{"/app.js", "javascript"}) || assets[1] != (asset{"/app.css", "text/css"}) {
		t.Fatalf("assets = %v, error = %v", assets, err)
	}
	if _, err := readAssets(strings.NewReader(`<div id="app"></div>`)); err == nil {
		t.Fatal("accepted UI without assets")
	}
}

func TestVerifyRQLiteBuild(t *testing.T) {
	image := "rqlite/rqlite:8.26.0@sha256:" + strings.Repeat("a", 64)
	if err := verifyRQLiteBuild(image, `{"build":{"version":"v8.26.0"}}`); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{`{}`, `{"build":{"version":"8.26.1"}}`, `malformed`} {
		if err := verifyRQLiteBuild(image, status); err == nil {
			t.Fatalf("accepted status %s", status)
		}
	}
}
