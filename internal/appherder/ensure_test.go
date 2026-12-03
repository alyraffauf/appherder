package appherder

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

func TestEnsureSkipsAlreadyPresentWithoutNetwork(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	app, home := newTestApp(t)
	cfg := app.config
	cfg.Sources = map[string]SourceConfig{
		"foo": {Type: "static", URL: srv.URL + "/foo.AppImage"},
	}
	app = app.withConfig(cfg)

	if err := os.MkdirAll(filepath.Join(home, "AppImages"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "AppImages", "foo.appimage"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}

	results, err := app.Ensure(context.Background())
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
	if _, err := app.Ensure(context.Background(), "missing"); err == nil {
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
	cfg.Sources = map[string]SourceConfig{
		"example": {Type: "static", URL: srv.URL + "/Example.AppImage"},
	}
	cfg.Env = map[string]map[string]string{
		"example": {"CUSTOM_VAR": "enabled"},
	}
	app = app.withConfig(cfg)

	results, err := app.Ensure(context.Background())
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
	cfg.Sources = map[string]SourceConfig{
		"mytool": {Type: "static", URL: srv.URL + "/mytool.AppImage"},
	}
	app = app.withConfig(cfg)

	results, err := app.Ensure(context.Background(), "mytool")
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
	cfg.Sources = map[string]SourceConfig{
		"wrong_name": {Type: "static", URL: srv.URL + "/Example.AppImage"},
	}
	app = app.withConfig(cfg)

	results, err := app.Ensure(context.Background(), "wrong_name")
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
