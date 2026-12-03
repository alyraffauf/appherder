package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alyraffauf/appherder/internal/appherder"
)

func TestCLIEnsureReportsSourceFailuresAndUnknownApps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	home := t.TempDir()
	cfgPath := filepath.Join(home, ".config", "appherder", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`
[sources.broken]
type = "static"
url = "`+srv.URL+`/broken.AppImage"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	app := appherder.NewAppWithDirs(
		filepath.Join(home, "AppImages"),
		filepath.Join(home, ".local", "share", "applications"),
		filepath.Join(home, "AppImages", ".icons"),
		filepath.Join(home, ".local", "bin"),
	).WithConfigPath(cfgPath)

	out, _, err := runCLI(t, app, "ensure", "broken")
	if err == nil {
		t.Fatal("expected non-zero error when ensure fails to download source")
	}
	if !strings.Contains(out, "failed broken:") {
		t.Fatalf("stdout = %q, want failure line for broken", out)
	}

	_, _, err = runCLI(t, app, "ensure", "unknown")
	if err == nil || !strings.Contains(err.Error(), "no source configured") {
		t.Fatalf("ensure unknown err = %v, want no source configured", err)
	}
}
