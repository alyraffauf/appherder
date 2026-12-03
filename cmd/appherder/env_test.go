package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alyraffauf/appherder/internal/appherder"
)

func runCLI(t *testing.T, app appherder.App, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := newRootCommand(app, &stdout, &stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func TestCLIEnvSetListUnset(t *testing.T) {
	home := t.TempDir()
	app := appherder.NewAppWithDirs(
		filepath.Join(home, "AppImages"),
		filepath.Join(home, ".local", "share", "applications"),
		filepath.Join(home, "AppImages", ".icons"),
		filepath.Join(home, ".local", "bin"),
	).WithConfigPath(filepath.Join(home, ".config", "appherder", "config.toml"))

	if _, _, err := runCLI(t, app, "env", "set", "firefox", "MOZ_ENABLE_WAYLAND=1", "EMPTY="); err != nil {
		t.Fatalf("env set: %v", err)
	}

	out, _, err := runCLI(t, app, "env", "firefox")
	if err != nil {
		t.Fatalf("env firefox: %v", err)
	}
	want := "EMPTY=\nMOZ_ENABLE_WAYLAND=1\n"
	if out != want {
		t.Fatalf("env firefox stdout = %q, want %q", out, want)
	}

	out, _, err = runCLI(t, app, "env", "list")
	if err != nil {
		t.Fatalf("env list: %v", err)
	}
	if !strings.Contains(out, "firefox") || !strings.Contains(out, "MOZ_ENABLE_WAYLAND=1") {
		t.Fatalf("env list stdout = %q", out)
	}

	if _, _, err := runCLI(t, app, "env", "unset", "firefox", "EMPTY"); err != nil {
		t.Fatalf("env unset: %v", err)
	}
	out, _, err = runCLI(t, app, "env", "firefox")
	if err != nil {
		t.Fatalf("env firefox after unset: %v", err)
	}
	if out != "MOZ_ENABLE_WAYLAND=1\n" {
		t.Fatalf("env firefox after unset = %q", out)
	}

	if _, _, err := runCLI(t, app, "env", "unset", "--all", "firefox"); err != nil {
		t.Fatalf("env unset --all: %v", err)
	}
	out, _, err = runCLI(t, app, "env")
	if err != nil {
		t.Fatalf("env after clear: %v", err)
	}
	if out != "" {
		t.Fatalf("expected empty output after clear, got %q", out)
	}
}

func TestCLIEnvValidationErrors(t *testing.T) {
	home := t.TempDir()
	app := appherder.NewAppWithDirs(
		filepath.Join(home, "AppImages"),
		filepath.Join(home, ".local", "share", "applications"),
		filepath.Join(home, "AppImages", ".icons"),
		filepath.Join(home, ".local", "bin"),
	).WithConfigPath(filepath.Join(home, ".config", "appherder", "config.toml"))

	cases := [][]string{
		{"env", "set", "firefox", "MISSING_EQUALS"},
		{"env", "set", "firefox", "1BAD=value"},
		{"env", "unset", "firefox"},
		{"env", "unset", "--all", "firefox", "EXTRA"},
	}
	for _, args := range cases {
		if _, _, err := runCLI(t, app, args...); err == nil {
			t.Errorf("args %v: expected error, got nil", args)
		}
	}
}
