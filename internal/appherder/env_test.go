package appherder

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

func TestValidateEnvKey(t *testing.T) {
	valid := []string{"A", "FOO", "MOZ_ENABLE_WAYLAND", "_PRIVATE_1", "lower_case2"}
	for _, k := range valid {
		if err := ValidateEnvKey(k); err != nil {
			t.Errorf("ValidateEnvKey(%q) unexpected error: %v", k, err)
		}
	}

	invalid := []string{"", "1FOO", "FOO-BAR", "FOO=BAR", "FOO BAR", "-u", "/bin/sh", "FOO\nBAR"}
	for _, k := range invalid {
		if err := ValidateEnvKey(k); err == nil {
			t.Errorf("ValidateEnvKey(%q) expected error, got nil", k)
		}
	}
}

func TestValidateEnvValue(t *testing.T) {
	valid := []string{"", "1", "auto", "hello world", "a=b:c", "'quoted' \"value\""}
	for _, v := range valid {
		if err := ValidateEnvValue(v); err != nil {
			t.Errorf("ValidateEnvValue(%q) unexpected error: %v", v, err)
		}
	}

	invalid := []string{"line1\nline2", "cr\rvalue", "nul\x00value"}
	for _, v := range invalid {
		if err := ValidateEnvValue(v); err == nil {
			t.Errorf("ValidateEnvValue(%q) expected error, got nil", v)
		}
	}
}

func TestEnvPersistenceRoundTripPreservesConfigAndPermissions(t *testing.T) {
	app, home := newTestApp(t)
	cfgPath := filepath.Join(home, ".config", "appherder", "config.toml")
	app = app.WithConfigPath(cfgPath)

	initial := `max_saved_versions = 5

[sources.firefox]
type = "static"
url = "https://example.com/Firefox.AppImage"
`
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := app.SetEnv(ctx, "firefox.appimage", map[string]string{
		"MOZ_ENABLE_WAYLAND": "1",
		"EMPTY_VAL":          "",
	}); err != nil {
		t.Fatal(err)
	}

	// Preserve existing 0600 mode on private config files.
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("config mode = %04o, want 0600", got)
	}

	// Reload through loadConfig to verify config.toml compatibility.
	reloaded := loadConfig(cfgPath)
	if reloaded.MaxSavedVersions != 5 {
		t.Fatalf("MaxSavedVersions = %d, want 5", reloaded.MaxSavedVersions)
	}
	if reloaded.Sources["firefox"].URL != "https://example.com/Firefox.AppImage" {
		t.Fatalf("sources.firefox lost: %+v", reloaded.Sources["firefox"])
	}

	// Defaults that were not in the file should not have been injected.
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "appimages_dir") || strings.Contains(string(raw), "bin_dir") {
		t.Fatalf("unexpected default keys written to config.toml:\n%s", string(raw))
	}

	got, err := app.Env("firefox")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"MOZ_ENABLE_WAYLAND": "1", "EMPTY_VAL": ""}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Env(firefox) = %#v, want %#v", got, want)
	}

	// Update one var, unset one var.
	if err := app.SetEnv(ctx, "firefox", map[string]string{"MOZ_ENABLE_WAYLAND": "0"}); err != nil {
		t.Fatal(err)
	}
	if err := app.UnsetEnv(ctx, "firefox", "EMPTY_VAL"); err != nil {
		t.Fatal(err)
	}
	got, err = app.Env("firefox")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]string{"MOZ_ENABLE_WAYLAND": "0"}) {
		t.Fatalf("Env(firefox) after update/unset = %#v", got)
	}

	// Clearing the last app removes the [env] table cleanly.
	if err := app.ClearEnv(ctx, "firefox"); err != nil {
		t.Fatal(err)
	}
	all, err := app.AllEnv()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 0 {
		t.Fatalf("AllEnv() = %#v, want empty", all)
	}
	raw, err = os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "[env") {
		t.Fatalf("empty [env] table should be pruned from config.toml:\n%s", string(raw))
	}
}

func TestSetEnvConcurrentUpdatesPreserveAllKeys(t *testing.T) {
	app, home := newTestApp(t)
	app = app.WithConfigPath(filepath.Join(home, ".config", "appherder", "config.toml"))

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := fmt.Sprintf("VAR_%02d", idx)
			errs <- app.SetEnv(context.Background(), "firefox", map[string]string{key: fmt.Sprint(idx)})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent SetEnv: %v", err)
		}
	}

	got, err := app.Env("firefox")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != workers {
		t.Fatalf("saved %d keys, want %d: %#v", len(got), workers, got)
	}
}

func TestSetEnvRejectsInvalidInputWithoutMutatingConfig(t *testing.T) {
	app, home := newTestApp(t)
	cfgPath := filepath.Join(home, ".config", "appherder", "config.toml")
	app = app.WithConfigPath(cfgPath)

	if err := app.SetEnv(context.Background(), "foo", map[string]string{"BAD-KEY": "1"}); err == nil {
		t.Fatal("expected error for invalid env key")
	}
	if err := app.SetEnv(context.Background(), "foo", map[string]string{"GOOD": "bad\nval"}); err == nil {
		t.Fatal("expected error for newline in value")
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("config file should not be created on validation failure, stat err: %v", err)
	}
}

func TestSetEnvRefusesReadOnlySymlinkAndPreservesWritableSymlink(t *testing.T) {
	app, home := newTestApp(t)
	cfgDir := filepath.Join(home, ".config", "appherder")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	roTarget := filepath.Join(home, "store-config.toml")
	if err := os.WriteFile(roTarget, []byte("max_saved_versions = 3\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	roLink := filepath.Join(cfgDir, "ro-config.toml")
	if err := os.Symlink(roTarget, roLink); err != nil {
		t.Fatal(err)
	}

	if err := app.WithConfigPath(roLink).SetEnv(context.Background(), "foo", map[string]string{"A": "1"}); err == nil {
		t.Fatal("expected error when config symlink points to read-only file")
	}
	if target, err := os.Readlink(roLink); err != nil || target != roTarget {
		t.Fatalf("read-only symlink was modified: target=%q err=%v", target, err)
	}

	rwTarget := filepath.Join(home, "dotfiles-config.toml")
	if err := os.WriteFile(rwTarget, []byte("max_saved_versions = 4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rwLink := filepath.Join(cfgDir, "rw-config.toml")
	if err := os.Symlink(rwTarget, rwLink); err != nil {
		t.Fatal(err)
	}

	if err := app.WithConfigPath(rwLink).SetEnv(context.Background(), "foo", map[string]string{"A": "1"}); err != nil {
		t.Fatalf("writable symlink SetEnv failed: %v", err)
	}
	if target, err := os.Readlink(rwLink); err != nil || target != rwTarget {
		t.Fatalf("writable symlink should stay intact: target=%q err=%v", target, err)
	}
	got, err := app.WithConfigPath(rwLink).Env("foo")
	if err != nil {
		t.Fatal(err)
	}
	if got["A"] != "1" {
		t.Fatalf("Env(foo) = %#v, want A=1", got)
	}
}

func TestSetEnvDoesNotOverwriteMalformedTOML(t *testing.T) {
	app, home := newTestApp(t)
	cfgPath := filepath.Join(home, ".config", "appherder", "config.toml")
	app = app.WithConfigPath(cfgPath)

	broken := "this is = [not valid toml\n"
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := app.SetEnv(context.Background(), "foo", map[string]string{"A": "1"}); err == nil {
		t.Fatal("expected error for malformed config.toml")
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != broken {
		t.Fatalf("malformed config.toml was modified: %q", string(after))
	}
}

func TestSetAndUnsetEnvImmediatelyRefreshInstalledDesktop(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}

	app, home := newTestApp(t)
	app = app.WithConfigPath(filepath.Join(home, ".config", "appherder", "config.toml"))

	fixture := makeAppImageFixture(t, map[string][]byte{
		"example.desktop": []byte(
			"[Desktop Entry]\n" +
				"Type=Application\n" +
				"Name=Example\n" +
				"Exec=env FOO=upstream example %U\n\n" +
				"[Desktop Action new-window]\n" +
				"Name=New Window\n" +
				"Exec=env FOO=upstream example --new-window %U\n",
		),
	})

	appName, err := app.Install(fixture)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := app.SetEnv(ctx, appName, map[string]string{"FOO": "custom", "BAR": "hello world"}); err != nil {
		t.Fatal(err)
	}

	desktopPath := filepath.Join(home, ".local", "share", "applications", appName+".desktop")
	desktop, err := desktopfile.Read(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	appimage := filepath.Join(home, "AppImages", appName+".appimage")
	assertDesktopExec(t, desktop, desktopEntrySection, []string{"env", "DESKTOPINTEGRATION=1", "BAR=hello world", "FOO=custom", appimage, "%U"})
	assertDesktopExec(t, desktop, "Desktop Action new-window", []string{"env", "DESKTOPINTEGRATION=1", "BAR=hello world", "FOO=custom", appimage, "--new-window", "%U"})

	// Unsetting restores upstream FOO=upstream and drops BAR.
	if err := app.UnsetEnv(ctx, appName, "FOO", "BAR"); err != nil {
		t.Fatal(err)
	}
	desktop, err = desktopfile.Read(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	assertDesktopExec(t, desktop, desktopEntrySection, []string{"env", "FOO=upstream", "DESKTOPINTEGRATION=1", appimage, "%U"})
	assertDesktopExec(t, desktop, "Desktop Action new-window", []string{"env", "FOO=upstream", "DESKTOPINTEGRATION=1", appimage, "--new-window", "%U"})
}

func TestSetEnvPreservesSynthesizedCLILauncherName(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}

	app, home := newTestApp(t)
	app = app.WithConfigPath(filepath.Join(home, ".config", "appherder", "config.toml"))

	fixture := makeAppImageFixture(t, map[string][]byte{
		"AppRun": []byte("#!/bin/sh\n"),
	})
	namedFixture := filepath.Join(filepath.Dir(fixture), "Tool-CLI.AppImage")
	if err := os.Rename(fixture, namedFixture); err != nil {
		t.Fatal(err)
	}

	appName, err := app.Install(namedFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetEnv(context.Background(), appName, map[string]string{"FOO": "1"}); err != nil {
		t.Fatal(err)
	}

	desktop, err := desktopfile.Read(filepath.Join(home, ".local", "share", "applications", appName+".desktop"))
	if err != nil {
		t.Fatal(err)
	}
	assertDesktopValue(t, desktop, desktopEntrySection, "Name", "Tool-CLI")
}

func TestJSONSourceConfigTOML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `
[sources.app]
type = "json"
url = "https://example.com/latest.json"
version_key = "info.version"
url_key = "assets.linux.url"
sha256_key = "checksum.sha256"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := readConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sc := cfg.Sources["app"]
	if sc.Type != "json" || sc.URL != "https://example.com/latest.json" {
		t.Fatalf("source = %+v", sc)
	}
	if sc.VersionKey != "info.version" || sc.URLKey != "assets.linux.url" || sc.SHA256Key != "checksum.sha256" {
		t.Fatalf("keys = %+v", sc)
	}
	src, err := sc.ToSource()
	if err != nil {
		t.Fatal(err)
	}
	if src.Kind() != "json" {
		t.Fatalf("unexpected source %T", src)
	}
}

func TestLaunchExecutesInstalledAppImage(t *testing.T) {
	app, home := newTestApp(t)
	want := "launched"
	marker := filepath.Join(home, "launched")
	script := "#!/bin/sh\nprintf launched > " + shellQuote(marker) + "\n"
	if err := os.MkdirAll(filepath.Join(home, "AppImages"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "AppImages", "foo.appimage"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	assertLaunchOutput(t, app, marker, want)
}

func TestLaunchAppliesPerAppEnvOverrides(t *testing.T) {
	app, home := newTestApp(t)
	t.Setenv("OVERRIDDEN", "parent")
	t.Setenv("INHERITED", "from-parent")

	cfg := app.config
	cfg.Env = map[string]map[string]string{
		"foo": {
			"OVERRIDDEN": "from-config",
			"ADDED":      "hello world",
		},
		"other": {
			"ADDED": "wrong-app",
		},
	}
	app.config = cfg

	want := "from-config|hello world|from-parent"
	marker := filepath.Join(home, "env.out")
	script := "#!/bin/sh\nprintf '%s|%s|%s' \"$OVERRIDDEN\" \"$ADDED\" \"$INHERITED\" > " + shellQuote(marker) + "\n"
	if err := os.MkdirAll(filepath.Join(home, "AppImages"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "AppImages", "foo.appimage"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	assertLaunchOutput(t, app, marker, want)
}

func assertLaunchOutput(t *testing.T, app App, marker, want string) {
	t.Helper()
	cmd, err := app.startAppImage("foo")
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("launched output = %q, want %q", got, want)
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
