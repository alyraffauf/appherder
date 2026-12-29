package appherder

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alyraffauf/appherder/internal/updates"
	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

func TestInstallFromURLDownloadsAndCleansUp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not an appimage"))
	}))
	defer srv.Close()

	a, _ := newTestApp(t)
	_, err := a.InstallFromURL(context.Background(), srv.URL+"/Foo.AppImage", nil)
	if err == nil {
		t.Fatal("expected error for non-AppImage content")
	}

	matches, _ := filepath.Glob(filepath.Join(tmp, "appherder-install-*.appimage"))
	if len(matches) > 0 {
		t.Fatalf("temp files left behind: %v", matches)
	}
}

func TestInstallFromURLHandlesDownloadFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	a, _ := newTestApp(t)
	if _, err := a.InstallFromURL(context.Background(), srv.URL+"/Foo.AppImage", nil); err == nil {
		t.Fatal("expected error for 404 download")
	}
}

func TestEnsureSkipsAlreadyPresentWithoutNetwork(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	app, home := newTestApp(t)
	cfg := app.config
	cfg.Sources = map[string]updates.Config{
		"foo": {Type: "static", URL: srv.URL + "/foo.AppImage"},
	}
	app.config = cfg

	if err := os.MkdirAll(filepath.Join(home, "AppImages"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "AppImages", "foo.appimage"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}

	results, err := app.Ensure(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || !results[0].Skipped || results[0].Err != nil {
		t.Fatalf("results = %+v, want 1 skipped", results)
	}
	if hits.Load() != 0 {
		t.Fatalf("server received %d requests, want 0", hits.Load())
	}
}

func TestEnsureRejectsUnconfiguredAppName(t *testing.T) {
	app, _ := newTestApp(t)
	if _, err := app.Ensure(context.Background(), nil, "missing"); err == nil {
		t.Fatal("expected error for app without configured source")
	}
}

func TestEnsureDownloadsAndInstallsMissingAppWithEnv(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}

	fixture := makeAppImageFixture(t, map[string][]byte{
		"example.desktop": []byte("[Desktop Entry]\nType=Application\nName=Example\nExec=example %U\n"),
	})
	payload, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer srv.Close()

	app, home := newTestApp(t)
	cfg := app.config
	cfg.Sources = map[string]updates.Config{
		"example": {Type: "static", URL: srv.URL + "/Example.AppImage"},
	}
	cfg.Env = map[string]map[string]string{
		"example": {"CUSTOM_VAR": "enabled"},
	}
	app.config = cfg

	results, err := app.Ensure(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Err != nil || results[0].Skipped {
		t.Fatalf("Ensure = %+v, want installed", results)
	}

	desktop, err := desktopfile.Read(filepath.Join(home, ".local", "share", "applications", "example.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	assertDesktopExec(t, desktop, desktopEntrySection, []string{
		"env", "DESKTOPINTEGRATION=1", "CUSTOM_VAR=enabled",
		filepath.Join(home, "AppImages", "example.appimage"), "%U",
	})
}

func TestEnsureInstallsDesktoplessAppUnderConfiguredName(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}

	fixture := makeAppImageFixture(t, map[string][]byte{
		"AppRun": []byte("#!/bin/sh\n"),
	})
	payload, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer srv.Close()

	app, home := newTestApp(t)
	cfg := app.config
	cfg.Sources = map[string]updates.Config{
		"mytool": {Type: "static", URL: srv.URL + "/mytool.AppImage"},
	}
	app.config = cfg

	results, err := app.Ensure(context.Background(), nil, "mytool")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Err != nil || results[0].Skipped {
		t.Fatalf("Ensure = %+v, want installed", results)
	}
	if _, err := os.Stat(filepath.Join(home, "AppImages", "mytool.appimage")); err != nil {
		t.Fatalf("expected mytool.appimage to be installed: %v", err)
	}
}

func TestEnsureRejectsNameMismatchBeforeWritingFiles(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}

	fixture := makeAppImageFixture(t, map[string][]byte{
		"example.desktop": []byte("[Desktop Entry]\nType=Application\nName=Real Name\nExec=example %U\n"),
	})
	payload, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer srv.Close()

	app, home := newTestApp(t)
	// Seed an existing real_name.appimage to prove mismatch does not clobber it.
	if err := os.MkdirAll(filepath.Join(home, "AppImages"), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(home, "AppImages", "real_name.appimage")
	if err := os.WriteFile(existing, []byte("original"), 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := app.config
	cfg.Sources = map[string]updates.Config{
		"wrong_name": {Type: "static", URL: srv.URL + "/Example.AppImage"},
	}
	app.config = cfg

	results, err := app.Ensure(context.Background(), nil, "wrong_name")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Err == nil || !strings.Contains(results[0].Err.Error(), "real_name") {
		t.Fatalf("results = %+v, want name mismatch pointing to real_name", results)
	}

	got, err := os.ReadFile(existing)
	if err != nil || string(got) != "original" {
		t.Fatalf("existing real_name.appimage was modified: got=%q err=%v", string(got), err)
	}
	for _, path := range []string{
		filepath.Join(home, "AppImages", "wrong_name.appimage"),
		filepath.Join(home, ".local", "share", "applications", "real_name.desktop"),
		filepath.Join(home, ".local", "share", "applications", "wrong_name.desktop"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("mismatch should not have written %s", path)
		}
	}
}

func TestParallelMapPreservesInputOrder(t *testing.T) {
	items := []int{1, 2, 3, 4, 5, 6, 7}
	got := parallelMap(context.Background(), items, 3, func(_ context.Context, n int) int {
		return n * n
	})
	want := []int{1, 4, 9, 16, 25, 36, 49}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParallelMapEmpty(t *testing.T) {
	got := parallelMap(context.Background(), []int{}, 4, func(_ context.Context, n int) int { return n })
	if len(got) != 0 {
		t.Fatalf("got %v, want empty", got)
	}
}

func TestAppendReviewedSourcePreservesExistingConfiguration(t *testing.T) {
	data := []byte("# existing comment\n[sources]\n[sources.other]\ntype = 'static'\nurl = 'https://example.org/other.AppImage'\n")
	config := updates.Config{
		Type: "github", Owner: "publisher", Repo: "app", Tag: "latest",
		Pattern: "App-*-x86_64.AppImage", AssetFamily: "app",
	}
	saved, err := appendSource(data, "app.v2", config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(saved), string(data)) {
		t.Fatal("existing config text was rewritten")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	decoded, err := readConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Sources["app.v2"] != config || decoded.Sources["other"].Type != "static" {
		t.Fatalf("unexpected sources: %+v", decoded.Sources)
	}
	if _, err := appendSource(saved, "app.v2", config); err == nil {
		t.Fatal("duplicate source was accepted")
	}
}

func TestAppendReviewedSourcePreservesInlineTable(t *testing.T) {
	data := []byte("# retained settings\nsources = { other = { type = 'static', url = 'https://example.org/other.AppImage' } } # inline comment\n")
	cfg := updates.Config{Type: "github", Owner: "publisher", Repo: "app", Tag: "latest",
		Pattern: "App-*.AppImage", AssetFamily: "app", AssetArch: "x86_64"}
	got, err := appendSource(data, "app.v2", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), "# retained settings\nsources = {") ||
		!strings.HasSuffix(string(got), " other = { type = 'static', url = 'https://example.org/other.AppImage' } } # inline comment\n") {
		t.Fatalf("existing table text was changed: %s", got)
	}
}

func TestAppendReviewedSourceRejectsInvalidConfig(t *testing.T) {
	data := []byte("max_saved_versions = 'three'\n")
	_, err := appendSource(data, "app", updates.Config{Type: "github"})
	if err == nil {
		t.Fatal("saved a source into a config the application cannot load")
	}
}

func TestApplyReviewedUpgradeKeepsDesktoplessAppIdentity(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}
	image := makeAppImageFixture(t, map[string][]byte{"AppRun": []byte("#!/bin/sh\n")})
	payload, err := os.ReadFile(image)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(payload)
	}))
	defer srv.Close()

	app, home := newTestApp(t)
	name := "mytool"
	app.config.Sources = map[string]updates.Config{
		name: {Type: "github", AssetFamily: name},
	}
	file := filepath.Join(home, "AppImages", name+".appimage")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("old build"), 0o755); err != nil {
		t.Fatal(err)
	}
	result := app.ApplyUpgrades(context.Background(), []UpgradeCheck{{
		Name: name, Available: true, Release: updates.Release{URL: srv.URL},
	}}, nil)
	if len(result) != 1 || result[0].Err != nil {
		t.Fatalf("ApplyUpgrades = %+v", result)
	}
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("managed file was not replaced: %v", err)
	}
}
