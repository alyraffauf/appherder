package appherder

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSyncRemovesOrphanedManagedLauncher(t *testing.T) {
	a, home := newTestApp(t)
	if err := os.MkdirAll(filepath.Join(home, "AppImages"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeManagedDesktop(t, home, "gone")

	result, err := a.Sync(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(home, ".local", "share", "applications", "gone.desktop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphaned launcher should be removed, stat err: %v", err)
	}
	if !removalSucceeded(result, "gone") {
		t.Fatalf("sync result = %+v, want removal of gone", result)
	}
}

func TestSyncKeepsManagedLauncherWhenAppImagePresent(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}
	// Present but unparseable: install skips it, and the orphan pass must
	// still see it as present and keep the launcher.
	if err := os.WriteFile(filepath.Join(appimages, "present.appimage"), []byte("not an appimage"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeManagedDesktop(t, home, "present")

	result, err := a.Sync(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(home, ".local", "share", "applications", "present.desktop")); err != nil {
		t.Fatalf("launcher for a present (if unparseable) AppImage should be kept: %v", err)
	}
	if !installFailed(result, "present.appimage") {
		t.Fatalf("sync result = %+v, want a failed install for present.appimage", result)
	}
}

func TestSyncKeepsUnmanagedLauncherEvenWhenAppImageAbsent(t *testing.T) {
	a, home := newTestApp(t)
	if err := os.MkdirAll(filepath.Join(home, "AppImages"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// No TryExec under ~/AppImages: --force must leave it alone.
	handmade := filepath.Join(dir, "handmade.desktop")
	if err := os.WriteFile(handmade, []byte("[Desktop Entry]\nName=Mine\nTryExec=/usr/bin/foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, force := range []bool{false, true} {
		if _, err := a.Sync(context.Background(), force); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(handmade); err != nil {
			t.Fatalf("force=%v: unmanaged launcher must not be touched, stat err: %v", force, err)
		}
	}
}

func TestSyncForceRemovesAppImageBackedOrphan(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Unmanaged launcher pointing at a missing AppImage: --force removes it.
	target := filepath.Join(appimages, "gone.appimage")
	if err := os.WriteFile(filepath.Join(dir, "gone.desktop"),
		[]byte("[Desktop Entry]\nName=Gone\nTryExec="+target+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := a.Sync(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gone.desktop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("--force should remove the AppImage-backed orphan, stat err: %v", err)
	}
	if !removalSucceeded(result, "gone") {
		t.Fatalf("sync result = %+v, want removal reported", result)
	}
}

func TestSyncForceKeepsOrphanWhenAppImageStillPresent(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Present (if unparseable) AppImage: --force keeps it; install adopts it.
	target := filepath.Join(appimages, "present.appimage")
	if err := os.WriteFile(target, []byte("not an appimage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "present.desktop"),
		[]byte("[Desktop Entry]\nName=Present\nTryExec="+target+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Sync(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "present.desktop")); err != nil {
		t.Fatalf("--force must keep a launcher whose AppImage is still present: %v", err)
	}
}

func TestSyncIgnoresHiddenAndTempFiles(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}
	// Partial download and editor temp: the *.appimage glob must not match.
	for _, name := range []string{".foo.appimage.part", ".appimagetool.appimage.swp"} {
		if err := os.WriteFile(filepath.Join(appimages, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := a.Sync(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Installs) != 0 || len(result.Removals) != 0 {
		t.Fatalf("sync result = %+v, want no activity for hidden/temp files", result)
	}
}

func TestSyncHandlesMissingAppImagesDir(t *testing.T) {
	a, home := newTestApp(t)
	writeManagedDesktop(t, home, "orphan")

	if _, err := a.Sync(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "share", "applications", "orphan.desktop")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing ~/AppImages should still reconcile orphans away, stat err: %v", err)
	}
}

func TestSyncReportsSkipsInInputOrder(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}
	// Concurrent installs must still produce results in input order.
	for _, name := range []string{"charlie.appimage", "alpha.appimage", "bravo.appimage"} {
		if err := os.WriteFile(filepath.Join(appimages, name), []byte("not an appimage"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := a.Sync(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"alpha.appimage", "bravo.appimage", "charlie.appimage"}
	var failed []string
	for _, inst := range result.Installs {
		if inst.Err != nil {
			failed = append(failed, filepath.Base(inst.File))
		}
	}
	if len(failed) != len(want) {
		t.Fatalf("failed installs = %v, want %d", failed, len(want))
	}
	for i, name := range want {
		if failed[i] != name {
			t.Fatalf("failed[%d] = %s, want %s (order must be sorted)", i, failed[i], name)
		}
	}
}

// removalSucceeded reports whether result includes a successful removal of appid.
func removalSucceeded(result SyncResult, appid string) bool {
	for _, rem := range result.Removals {
		if rem.AppName == appid && rem.Err == nil {
			return true
		}
	}
	return false
}

// installFailed reports whether result includes a failed install whose File
// basename ends with filename.
func installFailed(result SyncResult, filename string) bool {
	for _, inst := range result.Installs {
		if inst.Err != nil && filepath.Base(inst.File) == filename {
			return true
		}
	}
	return false
}

func TestListShowsInstalledAndOrphaned(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	appsDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}

	// Present AppImage with a named desktop entry.
	if err := os.WriteFile(filepath.Join(appimages, "present.appimage"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appsDir, "present.desktop"), []byte(
		"[Desktop Entry]\nName=Present App\nX-AppImage-Version=1.2.3\n"+desktopOwnerKey+"=true\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	// Missing AppImage: orphaned launcher only.
	writeManagedDesktop(t, home, "gone")

	// Unmanaged: must not appear.
	if err := os.WriteFile(
		filepath.Join(appsDir, "other.desktop"),
		[]byte("[Desktop Entry]\nName=Other\n"), 0o644,
	); err != nil {
		t.Fatal(err)
	}

	infos, err := a.List()
	if err != nil {
		t.Fatal(err)
	}

	byName := make(map[string]AppInfo, len(infos))
	for _, info := range infos {
		byName[info.Name] = info
	}

	if info, ok := byName["Present App"]; !ok {
		t.Fatalf("list missing Present App: %+v", infos)
	} else {
		if info.Filename != "present.appimage" {
			t.Fatalf("filename = %q, want present.appimage", info.Filename)
		}
		if info.Version != "1.2.3" {
			t.Fatalf("version = %q, want 1.2.3", info.Version)
		}
	}

	if info, ok := byName["gone"]; !ok {
		t.Fatalf("list missing gone: %+v", infos)
	} else if info.Filename != "" {
		t.Fatalf("gone filename = %q, want empty (orphaned)", info.Filename)
	}

	if _, ok := byName["Other"]; ok {
		t.Fatal("unmanaged app appeared in list")
	}
}

func TestListSignatureStatus(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	appsDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	layout := buildSignableELF(2048, 4096)
	sig, key := signWith(t, layout, newTestEntity(t))
	signedImage := layout.embed(sig, key)
	unsignedImage := buildSignableELF(2048, 4096).bytes

	write := func(name string, image []byte, desktop string) {
		if err := os.WriteFile(filepath.Join(appimages, name+".appimage"), image, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(appsDir, name+".desktop"), []byte(desktop), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("signed", signedImage, "[Desktop Entry]\nName=Signed\n"+desktopOwnerKey+"=true\n")
	write("pinned", signedImage, "[Desktop Entry]\nName=Pinned\n"+desktopOwnerKey+"=true\n"+desktopSigningKey+"=ABC123\n")
	write("plain", unsignedImage, "[Desktop Entry]\nName=Plain\n"+desktopOwnerKey+"=true\n")

	infos, err := a.List()
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string, len(infos))
	for _, info := range infos {
		got[info.Name] = info.Signature
	}
	for name, want := range map[string]string{"Signed": "signed", "Pinned": "pinned", "Plain": "none"} {
		if got[name] != want {
			t.Errorf("%s signature = %q, want %q", name, got[name], want)
		}
	}
}

func TestListEmptyWhenNothingManaged(t *testing.T) {
	a, _ := newTestApp(t)
	infos, err := a.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 0 {
		t.Fatalf("expected no managed apps, got %d: %+v", len(infos), infos)
	}
}

func TestListFallsBackToFilenameForName(t *testing.T) {
	a, home := newTestApp(t)
	appimages := filepath.Join(home, "AppImages")
	appsDir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(appimages, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Desktop file with no Name= field; list should fall back to the filename.
	if err := os.WriteFile(filepath.Join(appimages, "noname.appimage"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appsDir, "noname.desktop"), []byte(
		"[Desktop Entry]\n"+desktopOwnerKey+"=true\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	infos, err := a.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Name != "noname.appimage" {
		t.Fatalf("expected filename fallback, got: %+v", infos)
	}
}

const managedDesktop = "[Desktop Entry]\n" + desktopOwnerKey + "=true\n"

func TestNormalizeAppNameAcceptsNamesAndAppImagePaths(t *testing.T) {
	tests := map[string]string{
		"example":                               "example",
		"example.appimage":                      "example",
		"example.AppImage":                      "example",
		"example.APPIMAGE":                      "example",
		"/home/test/AppImages/example.AppImage": "example",
		"/home/test/AppImages/example.appimage": "example",
	}

	for input, want := range tests {
		if got := NormalizeAppName(input); got != want {
			t.Fatalf("NormalizeAppName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestUninstallRemovesInstalledFilesOnly(t *testing.T) {
	a, home := newTestApp(t)
	for _, path := range a.installedPaths("example") {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		content := []byte("owned")
		if strings.HasSuffix(path, ".desktop") {
			content = []byte(managedDesktop)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := a.Uninstall(filepath.Join(home, "AppImages", "example.AppImage"), false); err != nil {
		t.Fatal(err)
	}

	for _, path := range a.installedPaths("example") {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be removed, stat err: %v", path, err)
		}
	}
}

func TestUninstallKeepsUnmanagedDesktopFile(t *testing.T) {
	a, home := newTestApp(t)
	desktop := filepath.Join(home, ".local", "share", "applications", "example.desktop")
	if err := os.MkdirAll(filepath.Dir(desktop), 0o755); err != nil {
		t.Fatal(err)
	}
	// A hand-made launcher with a colliding name and no ownership marker.
	if err := os.WriteFile(desktop, []byte("[Desktop Entry]\nName=Mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := a.Uninstall("example", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(desktop); err != nil {
		t.Fatalf("unmanaged desktop file should be kept: %v", err)
	}

	// --force removes it anyway.
	if err := a.Uninstall("example", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(desktop); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected forced removal, stat err: %v", err)
	}
}

func TestManagedApps(t *testing.T) {
	_, home := newTestApp(t)
	dir := filepath.Join(home, ".local", "share", "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "managed.desktop"), []byte(managedDesktop), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.desktop"), []byte("[Desktop Entry]\nName=Other\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := managedApps(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"managed"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("managedApps() = %#v, want %#v", got, want)
	}
}
