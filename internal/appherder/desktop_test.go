package appherder

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/alyraffauf/goxdgdesktop/desktopexec"
	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

const sampleDesktopFile = `# leading comment
[Desktop Entry]
Name=Example App
Exec=env FOO=bar upstream-app %U
Icon=example-app
Actions=new-window;new-private-window;

[Desktop Action new-window]
Name=New Window
Exec=upstream-app --new-window %U

[Desktop Action new-private-window]
Name=New Private Window
Exec=upstream-app --private-window %U
`

func TestPatchDesktopFilePreservesDesktopActions(t *testing.T) {
	app, home := newTestApp(t)

	desktop := desktopfile.Parse([]byte(sampleDesktopFile))
	iconPath := filepath.Join(home, "AppImages", ".icons", "example.png")
	if err := app.patchDesktopFile(desktop, "example", iconPath); err != nil {
		t.Fatal(err)
	}

	assertDesktopValue(t, desktop, desktopEntrySection, desktopOwnerKey, "true")
	assertDesktopValue(t, desktop, desktopEntrySection, "Icon", iconPath)
	assertDesktopValue(t, desktop, desktopEntrySection, "TryExec", filepath.Join(home, "AppImages", "example.appimage"))
	assertDesktopExec(t, desktop, desktopEntrySection, []string{"env", "FOO=bar", "DESKTOPINTEGRATION=1", filepath.Join(home, "AppImages", "example.appimage"), "%U"})
	assertDesktopExec(t, desktop, "Desktop Action new-window", []string{"env", "DESKTOPINTEGRATION=1", filepath.Join(home, "AppImages", "example.appimage"), "--new-window", "%U"})
	assertDesktopExec(t, desktop, "Desktop Action new-private-window", []string{"env", "DESKTOPINTEGRATION=1", filepath.Join(home, "AppImages", "example.appimage"), "--private-window", "%U"})
	assertDesktopValue(t, desktop, "Desktop Action new-private-window", "Name", "New Private Window")
}

func TestFindDesktopFileSkipsDefault(t *testing.T) {
	fsys := fstest.MapFS{
		"default.desktop": {Data: []byte("[Desktop Entry]\nName=Default\n")},
		"app.desktop":     {Data: []byte("[Desktop Entry]\nName=App\n")},
	}
	desktop, name, err := findDesktopFile(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if desktop == nil {
		t.Fatal("expected a desktop file")
	}
	if name != "app.desktop" {
		t.Fatalf("desktop name = %q, want app.desktop", name)
	}
	assertDesktopValue(t, desktop, desktopEntrySection, "Name", "App")
}

func TestFindDesktopFileReturnsNilWhenOnlyDefault(t *testing.T) {
	fsys := fstest.MapFS{
		"default.desktop": {Data: []byte("[Desktop Entry]\nName=Default\n")},
	}
	desktop, name, err := findDesktopFile(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if desktop != nil || name != "" {
		t.Fatalf("expected no desktop file, got %v %q", desktop, name)
	}
}

func TestDeriveAppName(t *testing.T) {
	tests := []struct {
		name         string
		desktop      *desktopfile.File
		desktopName  string
		appimagePath string
		want         string
	}{
		{"Name with hyphen", desktopfile.Parse([]byte("[Desktop Entry]\nName=ES-DE\n")), "org.es_de.frontend.desktop", "", "esde"},
		{"Name with spaces", desktopfile.Parse([]byte("[Desktop Entry]\nName=Visual Studio Code\n")), "code.desktop", "", "visual_studio_code"},
		{"Name lowercased", desktopfile.Parse([]byte("[Desktop Entry]\nName=Krita\n")), "krita.desktop", "", "krita"},
		{"desktop id fallback", nil, "org.kde.krita.desktop", "", "org.kde.krita"},
		{"filename fallback", nil, "", "/dl/Krita-5.2.0-x86_64.AppImage", "krita5.2.0x86_64"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := deriveAppName(tc.desktop, tc.desktopName, tc.appimagePath); got != tc.want {
				t.Fatalf("deriveAppName = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPatchDesktopFileSetsExecWhenMissing(t *testing.T) {
	app, home := newTestApp(t)
	desktop := desktopfile.Parse([]byte(
		"[Desktop Entry]\nType=Application\nName=Foo\nTerminal=true\n",
	))
	if err := app.patchDesktopFile(desktop, "foo", ""); err != nil {
		t.Fatal(err)
	}
	assertDesktopValue(t, desktop, desktopEntrySection, "Terminal", "true")
	assertDesktopValue(t, desktop, desktopEntrySection, "TryExec", filepath.Join(home, "AppImages", "foo.appimage"))
	assertDesktopValue(t, desktop, desktopEntrySection, "Exec", filepath.Join(home, "AppImages", "foo.appimage"))
	assertDesktopValue(t, desktop, desktopEntrySection, desktopOwnerKey, "true")
}

func TestPatchDesktopFileAppliesPerAppEnvOverridesToEntryAndActions(t *testing.T) {
	app, home := newTestApp(t)
	cfg := app.config
	cfg.Env = map[string]map[string]string{
		"example": {
			"FOO":                "overridden",
			"MOZ_ENABLE_WAYLAND": "1",
		},
		"other": {
			"OTHER_VAR": "ignored",
		},
	}
	app.config = cfg

	desktop := desktopfile.Parse([]byte(sampleDesktopFile))
	if err := app.patchDesktopFile(desktop, "example", ""); err != nil {
		t.Fatal(err)
	}

	appimage := filepath.Join(home, "AppImages", "example.appimage")
	assertDesktopExec(t, desktop, desktopEntrySection, []string{"env", "DESKTOPINTEGRATION=1", "FOO=overridden", "MOZ_ENABLE_WAYLAND=1", appimage, "%U"})
	assertDesktopExec(t, desktop, "Desktop Action new-window", []string{"env", "DESKTOPINTEGRATION=1", "FOO=overridden", "MOZ_ENABLE_WAYLAND=1", appimage, "--new-window", "%U"})
	assertDesktopExec(t, desktop, "Desktop Action new-private-window", []string{"env", "DESKTOPINTEGRATION=1", "FOO=overridden", "MOZ_ENABLE_WAYLAND=1", appimage, "--private-window", "%U"})
}

func TestPatchDesktopFileDisablesDBusActivationWhenEnvOverridden(t *testing.T) {
	app, _ := newTestApp(t)
	cfg := app.config
	cfg.Env = map[string]map[string]string{
		"example": {"FOO": "1"},
	}
	app.config = cfg

	desktop := desktopfile.Parse([]byte("[Desktop Entry]\nType=Application\nName=Example\nDBusActivatable=true\nExec=example %U\n"))
	if err := app.patchDesktopFile(desktop, "example", ""); err != nil {
		t.Fatal(err)
	}
	assertDesktopValue(t, desktop, desktopEntrySection, "DBusActivatable", "false")
}

func TestPatchDesktopFileAppliesEnvOverridesWhenExecMissing(t *testing.T) {
	app, home := newTestApp(t)
	cfg := app.config
	cfg.Env = map[string]map[string]string{
		"foo": {"TERM_MODE": "fast"},
	}
	app.config = cfg

	desktop := desktopfile.Parse([]byte("[Desktop Entry]\nType=Application\nName=Foo\n"))
	if err := app.patchDesktopFile(desktop, "foo", ""); err != nil {
		t.Fatal(err)
	}
	assertDesktopExec(t, desktop, desktopEntrySection, []string{"env", "TERM_MODE=fast", filepath.Join(home, "AppImages", "foo.appimage")})
}

func assertDesktopValue(t *testing.T, desktop *desktopfile.File, section string, key string, want string) {
	t.Helper()

	got, ok := desktop.Get(section, key)
	if !ok {
		t.Fatalf("missing %s in section %s", key, section)
	}
	if got != want {
		t.Fatalf("%s/%s = %q, want %q", section, key, got, want)
	}
}

func assertDesktopExec(t *testing.T, desktop *desktopfile.File, section string, want []string) {
	t.Helper()

	execCmd, ok := desktop.Get(section, "Exec")
	if !ok {
		t.Fatalf("missing Exec in section %s", section)
	}
	assertTokens(t, mustSplit(t, execCmd), want)
}

func TestPatchExecCommandDropsOriginalEnvWrappedExecutable(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"env FOO=bar upstream-app --new-window %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "FOO=bar", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--new-window", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandStripsMetadataFieldCodes(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app --open %i %c %k %F",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--open", "%F"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandPreservesQuotedArguments(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app --name 'Example App' --flag=\"two words\" %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--name", "Example App", "--flag=two words", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandDoesNotDuplicateDesktopIntegration(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"env DESKTOPINTEGRATION=0 FOO=bar upstream-app %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=0", "FOO=bar", "/home/test/AppImages/example.appimage", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandKeepsPositionalKeyValueArgument(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app --set key=value %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--set", "key=value", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandAppliesEnvOverrides(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"env FOO=upstream KEEP=1 upstream-app --flag %U",
		"/home/test/AppImages/example.appimage",
		map[string]string{
			"FOO":   "custom",
			"EMPTY": "",
			"WORDS": "hello world",
		},
	))
	want := []string{
		"env",
		"KEEP=1",
		"DESKTOPINTEGRATION=1",
		"EMPTY=",
		"FOO=custom",
		"WORDS=hello world",
		"/home/test/AppImages/example.appimage",
		"--flag",
		"%U",
	}
	assertTokens(t, got, want)
}

func TestPatchExecCommandEscapesDesktopSpecCharacters(t *testing.T) {
	got := patchExecCommand(
		"upstream-app %U",
		"/home/test/AppImages/example.appimage",
		map[string]string{
			"PERCENT": "50%f",
			"QUOTED":  `a"b$c\d'e` + "`f",
			"SPACED":  "two words",
		},
	)
	want := `env DESKTOPINTEGRATION=1 PERCENT=50%%f "QUOTED=a\\"b\\$c\\\\d'e\\` + "`f\"" + ` "SPACED=two words" /home/test/AppImages/example.appimage %U`
	if got != want {
		t.Fatalf("patchExecCommand =\n  %s\nwant:\n  %s", got, want)
	}
}

func TestPatchExecCommandAllowsOverridingDesktopIntegration(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app %U",
		"/home/test/AppImages/example.appimage",
		map[string]string{"DESKTOPINTEGRATION": "0"},
	))
	want := []string{"env", "DESKTOPINTEGRATION=0", "/home/test/AppImages/example.appimage", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandHandlesBlankAndEnvOnlyExec(t *testing.T) {
	if got := patchExecCommand("", "/home/test/My Apps/example.appimage", map[string]string{"FOO": "1"}); got != `env FOO=1 "/home/test/My Apps/example.appimage"` {
		t.Fatalf("blank Exec = %q", got)
	}
	const raw = "env FOO=bar"
	if got := patchExecCommand(raw, "/home/test/AppImages/example.appimage", map[string]string{"BAZ": "1"}); got != raw {
		t.Fatalf("patchExecCommand(%q) = %q, want unchanged", raw, got)
	}
}

func mustSplit(t *testing.T, cmd string) []string {
	t.Helper()

	tokens, err := desktopexec.Split(cmd)
	if err != nil {
		t.Fatalf("split %q: %v", cmd, err)
	}
	return tokens
}

func assertTokens(t *testing.T, got []string, want []string) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens = %#v, want %#v", got, want)
	}
}

func TestResolveIconPrefersDirIcon(t *testing.T) {
	fsys := fstest.MapFS{
		".DirIcon":              {Data: []byte("dir")},
		"app.png":               {Data: []byte("png")},
		"usr/share/icons/a.svg": {Data: []byte("svg")},
	}
	if got := resolveIcon(fsys); got != ".DirIcon" {
		t.Fatalf("resolveIcon = %q, want .DirIcon", got)
	}
}

func TestResolveIconPrefersRootOverThemedEvenIfSmaller(t *testing.T) {
	fsys := fstest.MapFS{
		"app.png":                 {Data: []byte("x")},                // root, tiny png
		"usr/share/icons/big.svg": {Data: []byte("a larger payload")}, // themed, higher format and larger
	}
	if got := resolveIcon(fsys); got != "app.png" {
		t.Fatalf("resolveIcon = %q, want app.png (root beats themed)", got)
	}
}

func TestResolveIconPrefersSvgWithinTier(t *testing.T) {
	fsys := fstest.MapFS{
		"app.png": {Data: []byte("0123456789")}, // larger png
		"app.svg": {Data: []byte("s")},          // smaller, but higher format
	}
	if got := resolveIcon(fsys); got != "app.svg" {
		t.Fatalf("resolveIcon = %q, want app.svg", got)
	}
}

func TestResolveIconPrefersLargerWithinSameFormat(t *testing.T) {
	fsys := fstest.MapFS{
		"small.png": {Data: []byte("a")},
		"big.png":   {Data: []byte("aaaaaaaaaa")},
	}
	if got := resolveIcon(fsys); got != "big.png" {
		t.Fatalf("resolveIcon = %q, want big.png", got)
	}
}

func TestResolveIconUsesThemedWhenNoRootIcon(t *testing.T) {
	fsys := fstest.MapFS{
		"usr/share/icons/a.png": {Data: []byte("png")},
		"usr/share/icons/b.svg": {Data: []byte("svg")},
	}
	if got := resolveIcon(fsys); got != "usr/share/icons/b.svg" {
		t.Fatalf("resolveIcon = %q, want usr/share/icons/b.svg", got)
	}
}

func TestResolveIconReturnsEmptyWhenNoIcon(t *testing.T) {
	fsys := fstest.MapFS{
		"AppRun":      {Data: []byte("x")},
		"app.desktop": {Data: []byte("x")},
	}
	if got := resolveIcon(fsys); got != "" {
		t.Fatalf("resolveIcon = %q, want empty", got)
	}
}

func TestInstallIconPreservesExtension(t *testing.T) {
	app, home := newTestApp(t)
	fsys := fstest.MapFS{
		"keepassxc.png": {Data: []byte("\x89PNG\r\n\x1a\npng")},
	}

	got, err := app.installIcon(fsys, "keepassxc.png", "keepassxc")
	if err != nil {
		t.Fatal(err)
	}

	want := filepath.Join(home, "AppImages", ".icons", "keepassxc.png")
	if got != want {
		t.Fatalf("installIcon = %q, want %q", got, want)
	}
}

func TestInstallIconDetectsDirIconPNG(t *testing.T) {
	app, home := newTestApp(t)
	fsys := fstest.MapFS{
		".DirIcon": {Data: []byte("\x89PNG\r\n\x1a\npng")},
	}

	got, err := app.installIcon(fsys, ".DirIcon", "keepassxc")
	if err != nil {
		t.Fatal(err)
	}

	want := filepath.Join(home, "AppImages", ".icons", "keepassxc.png")
	if got != want {
		t.Fatalf("installIcon = %q, want %q", got, want)
	}
}

func TestInstallIconRemovesStaleSiblings(t *testing.T) {
	app, home := newTestApp(t)
	iconDir := filepath.Join(home, "AppImages", ".icons")
	if err := os.MkdirAll(iconDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(iconDir, "keepassxc.svg")
	if err := os.WriteFile(stale, []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"keepassxc.png": {Data: []byte("\x89PNG\r\n\x1a\npng")},
	}

	if _, err := app.installIcon(fsys, "keepassxc.png", "keepassxc"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("expected stale icon to be removed, stat err: %v", err)
	}
}

func TestInstallAppImageWritesExtensionedDirIconPath(t *testing.T) {
	if _, err := exec.LookPath("mksquashfs"); err != nil {
		t.Skip("mksquashfs not installed")
	}

	app, home := newTestApp(t)
	appimage := makeAppImageFixture(t, map[string][]byte{
		".DirIcon": []byte("\x89PNG\r\n\x1a\npng"),
		"keepassxc.desktop": []byte(
			"[Desktop Entry]\n" +
				"Type=Application\n" +
				"Name=KeePassXC\n" +
				"Exec=keepassxc %U\n",
		),
	})

	name, err := app.Install(appimage)
	if err != nil {
		t.Fatal(err)
	}
	if name != "keepassxc" {
		t.Fatalf("installed name = %q, want keepassxc", name)
	}

	iconPath := filepath.Join(home, "AppImages", ".icons", "keepassxc.png")
	if _, err := os.Stat(iconPath); err != nil {
		t.Fatalf("installed icon missing: %v", err)
	}
	desktop, err := os.ReadFile(filepath.Join(home, ".local", "share", "applications", "keepassxc.desktop"))
	if err != nil {
		t.Fatal(err)
	}
	want := "Icon=" + iconPath + "\n"
	if !bytes.Contains(desktop, []byte(want)) {
		t.Fatalf("desktop file missing %q:\n%s", want, desktop)
	}
}

func makeAppImageFixture(t *testing.T, files map[string][]byte) string {
	t.Helper()

	root := filepath.Join(t.TempDir(), "root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	squashfs := filepath.Join(t.TempDir(), "payload.squashfs")
	cmd := exec.Command("mksquashfs", root, squashfs, "-noappend", "-quiet")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mksquashfs: %v\n%s", err, out)
	}
	payload, err := os.ReadFile(squashfs)
	if err != nil {
		t.Fatal(err)
	}

	layout := buildSignableELF(0, 0)
	appimage := filepath.Join(t.TempDir(), "fixture.AppImage")
	if err := os.WriteFile(appimage, append(layout.bytes, payload...), 0o755); err != nil {
		t.Fatal(err)
	}
	return appimage
}

func TestLink(t *testing.T) {
	app, home := newTestApp(t)
	mustWrite(t, filepath.Join(home, "AppImages", "foo.appimage"), []byte("fake appimage"))

	if err := app.Link("foo"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	link := filepath.Join(home, ".local", "bin", "foo")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	want := filepath.Join(home, "AppImages", "foo.appimage")
	if target != want {
		t.Errorf("link target = %q, want %q", target, want)
	}
}

func TestLinkUninstalled(t *testing.T) {
	app, _ := newTestApp(t)
	err := app.Link("nope")
	if err == nil {
		t.Fatal("expected error linking uninstalled app")
	}
}

func TestLinkNormalizesName(t *testing.T) {
	app, home := newTestApp(t)
	mustWrite(t, filepath.Join(home, "AppImages", "foo.appimage"), []byte("x"))

	if err := app.Link("foo.appimage"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	link := filepath.Join(home, ".local", "bin", "foo")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	if target != filepath.Join(home, "AppImages", "foo.appimage") {
		t.Errorf("unexpected target: %s", target)
	}
}

func TestUnlink(t *testing.T) {
	app, home := newTestApp(t)
	mustWrite(t, filepath.Join(home, "AppImages", "foo.appimage"), []byte("x"))
	binDir := filepath.Join(home, ".local", "bin")
	mustMkdir(t, binDir)
	mustSymlink(t, filepath.Join(home, "AppImages", "foo.appimage"), filepath.Join(binDir, "foo"))

	if err := app.Unlink("foo"); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if _, err := os.Readlink(filepath.Join(binDir, "foo")); !os.IsNotExist(err) {
		t.Fatal("link still exists after unlink")
	}
}

func TestUnlinkNotLinked(t *testing.T) {
	app, _ := newTestApp(t)
	err := app.Unlink("nope")
	if err == nil {
		t.Fatal("expected error unlinking nonexistent link")
	}
}

func TestUnlinkNormalizesName(t *testing.T) {
	app, home := newTestApp(t)
	mustWrite(t, filepath.Join(home, "AppImages", "foo.appimage"), []byte("x"))
	binDir := filepath.Join(home, ".local", "bin")
	mustMkdir(t, binDir)
	mustSymlink(t, filepath.Join(home, "AppImages", "foo.appimage"), filepath.Join(binDir, "foo"))

	if err := app.Unlink("foo.appimage"); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if _, err := os.Readlink(filepath.Join(binDir, "foo")); !os.IsNotExist(err) {
		t.Fatal("link still exists after unlink")
	}
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}
