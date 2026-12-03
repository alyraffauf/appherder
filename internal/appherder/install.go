package appherder

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

type installOptions struct {
	want         expectedChecksum
	expectedName string
}

func (a App) Install(appimage string) (string, error) {
	return a.install(context.Background(), appimage, installOptions{})
}

func (a App) install(ctx context.Context, appimage string, opts installOptions) (appName string, err error) {
	appimage, err = filepath.Abs(appimage)
	if err != nil {
		return "", fmt.Errorf("resolve AppImage path %q: %w", appimage, err)
	}

	// Verify before openAppImage, because DwarFS extraction executes the AppImage.
	// Defer pinned-key checks until the desktop file reveals the app name.
	fingerprint, err := verifyAppImage(appimage, "", opts.want)
	if err != nil {
		return "", err
	}

	fsys, closeAppImage, err := openAppImage(ctx, appimage)
	if err != nil {
		return "", err
	}
	defer closeAppImage()

	// The squashfs reader parses untrusted input; turn any panic into an error.
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("read AppImage %s: %v", appimage, recovered)
		}
	}()

	desktop, desktopName, err := findDesktopFile(fsys)
	if err != nil {
		return "", fmt.Errorf("find desktop file: %w", err)
	}

	icon := resolveIcon(fsys)
	if desktop == nil && desktopName == "" && opts.expectedName != "" {
		appName = opts.expectedName
	} else {
		appName = deriveAppName(desktop, desktopName, appimage)
	}
	if opts.expectedName != "" && appName != opts.expectedName {
		return "", nameMismatchError(opts.expectedName, appName)
	}

	pinned := a.pinnedSigningKey(appName)
	if pinned != "" {
		if fingerprint == "" {
			return "", fmt.Errorf("refusing unsigned AppImage: a signing key is pinned (%s); uninstall and reinstall to trust a different build", pinned)
		}
		if !strings.EqualFold(pinned, fingerprint) {
			return "", fmt.Errorf("refusing AppImage: signing key changed (pinned %s, got %s); uninstall and reinstall to trust the new key", pinned, fingerprint)
		}
	}
	pin := fingerprint

	var preparedIcon iconInstall
	iconPath := ""
	if icon != "" {
		prepared, err := a.prepareIconInstall(fsys, icon, appName)
		if err != nil {
			return "", err
		}
		preparedIcon = prepared
		iconPath = preparedIcon.path
	}

	// CLI AppImages often omit desktop files; synthesize one so Sync can track them.
	if desktop == nil {
		displayName := appNameFromPath(appimage)
		if opts.expectedName != "" {
			displayName = opts.expectedName
		}
		desktop = synthesizeCLIDesktop(displayName)
	}

	// Patch before filesystem writes so a failure installs nothing.
	if err := a.patchDesktopFile(desktop, appName, iconPath); err != nil {
		return "", err
	}
	if pin != "" {
		desktop.Set(desktopEntrySection, desktopSigningKey, pin)
	}

	var installed []string
	rollback := func() {
		for _, path := range installed {
			_ = os.Remove(path)
		}
	}

	if iconPath != "" {
		dest, err := a.installPreparedIcon(preparedIcon, appName)
		if err != nil {
			rollback()
			return "", err
		}
		installed = append(installed, dest)
	}

	dest, err := a.installDesktopFile(desktop, appName)
	if err != nil {
		rollback()
		return "", err
	}
	installed = append(installed, dest)

	// Install the AppImage last so earlier failures never remove the user's source file.
	if _, err := a.installAppImage(appimage, appName); err != nil {
		rollback()
		return "", err
	}

	if isTerminalApp(desktop) {
		_ = a.Link(appName)
	}

	return appName, nil
}

// InstallFromURL downloads an AppImage from url and installs it.
func (a App) InstallFromURL(ctx context.Context, url string) (string, error) {
	tmpName, err := downloadToTemp(ctx, url, "appherder-install", a.progress, url)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmpName)
	return a.install(ctx, tmpName, installOptions{})
}

func (a App) installRelease(ctx context.Context, rel Release, prefix, label, expectedName string) error {
	tmpName, err := downloadToTemp(ctx, rel.URL, prefix, a.progress, label)
	if err != nil {
		return err
	}
	defer os.Remove(tmpName)

	_, err = a.install(ctx, tmpName, installOptions{
		want:         rel.expectedChecksum(),
		expectedName: expectedName,
	})
	return err
}

// deriveAppName picks the canonical install name: the desktop entry's Name
// field (e.g. "ES-DE" -> "esde"), then the desktop-file id, then the source
// filename.
func deriveAppName(desktop *desktopfile.File, desktopName string, appimagePath string) string {
	if desktop != nil {
		if name, ok := desktop.Get(desktopEntrySection, "Name"); ok && name != "" {
			return sanitizeAppName(name)
		}
	}
	if name := strings.TrimSuffix(desktopName, ".desktop"); name != "" {
		return sanitizeAppName(name)
	}
	return sanitizeAppName(appNameFromPath(appimagePath))
}

// sanitizeAppName lowercases s, turns spaces into underscores, and drops any
// character that isn't alphanumeric, underscore, or dot.
func sanitizeAppName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, " ", "_")
	var builder strings.Builder
	builder.Grow(len(name))
	for _, char := range name {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '_' || char == '.' {
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

func appNameFromPath(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func isTerminalApp(desktop *desktopfile.File) bool {
	if desktop == nil {
		return false
	}
	val, ok := desktop.Get(desktopEntrySection, "Terminal")
	return ok && strings.EqualFold(val, "true")
}

// NormalizeAppName strips directory and .appimage extension from name.
func NormalizeAppName(name string) string {
	name = filepath.Base(name)
	if ext := filepath.Ext(name); strings.EqualFold(ext, ".appimage") {
		name = strings.TrimSuffix(name, ext)
	}
	return name
}
