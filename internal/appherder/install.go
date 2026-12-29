package appherder

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alyraffauf/appherder/internal/updates"
	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

type installOptions struct {
	want         expectedChecksum
	expectedName string
	expectedArch string
}

func (a App) Install(appimage string) (string, error) {
	return a.install(context.Background(), appimage, installOptions{})
}

func (a App) install(ctx context.Context, appimage string, opts installOptions) (appName string, err error) {
	appimage, err = filepath.Abs(appimage)
	if err != nil {
		return "", fmt.Errorf("resolve AppImage path %q: %w", appimage, err)
	}

	if opts.expectedArch != "" {
		arch, err := appImageArchitecture(appimage)
		if err != nil {
			return "", err
		}
		if arch != opts.expectedArch {
			return "", fmt.Errorf("AppImage architecture %q differs from reviewed architecture %q", arch, opts.expectedArch)
		}
	}

	// Verify before opening the AppImage filesystem.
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
func (a App) InstallFromURL(ctx context.Context, url string, progress updates.Progress) (string, error) {
	tmpName, err := updates.DownloadToTemp(ctx, url, "appherder-install", progress, url)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmpName)
	return a.install(ctx, tmpName, installOptions{})
}

func (a App) applyUpgrade(ctx context.Context, check UpgradeCheck, progress updates.Progress) error {
	tmpName, err := updates.DownloadToTemp(ctx, check.Release.URL, "appherder-upgrade", progress, check.Name)
	if err != nil {
		return err
	}
	defer os.Remove(tmpName)

	options := installOptions{want: releaseChecksum(check.Release)}
	if source := a.config.Sources[check.Name]; source.AssetFamily != "" {
		options.expectedName = check.Name
		options.expectedArch = source.AssetArch
	}
	_, err = a.install(ctx, tmpName, options)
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

// EnsureResult is one configured app's outcome from Ensure.
type EnsureResult struct {
	Name    string
	Skipped bool // true when the AppImage is already present
	Err     error
}

// Ensure installs apps configured in [sources] whose AppImage is missing from
// AppImagesDir. When names is empty, every configured source is checked in
// sorted order. Already-present AppImages are skipped without network requests.
func (a App) Ensure(ctx context.Context, progress updates.Progress, names ...string) ([]EnsureResult, error) {
	sources, err := a.configuredSources()
	if err != nil {
		return nil, err
	}
	targets, err := resolveEnsureTargets(sources, names)
	if err != nil {
		return nil, err
	}

	results := make([]EnsureResult, 0, len(targets))
	for _, name := range targets {
		results = append(results, a.ensureOne(ctx, name, sources[name], progress))
	}
	return results, nil
}

func (a App) configuredSources() (map[string]updates.Config, error) {
	if a.configPath == "" {
		return a.config.Sources, nil
	}
	cfg, err := readConfigFile(a.configPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return cfg.Sources, nil
}

func resolveEnsureTargets(sources map[string]updates.Config, names []string) ([]string, error) {
	if len(names) == 0 {
		return slices.Sorted(maps.Keys(sources)), nil
	}

	seen := make(map[string]bool, len(names))
	targets := make([]string, 0, len(names))
	for _, raw := range names {
		trimmed := strings.TrimSpace(raw)
		name := trimmed
		if _, ok := sources[name]; !ok {
			var err error
			name, err = normalizeRequiredAppName(raw)
			if err != nil {
				return nil, err
			}
			if _, ok := sources[name]; !ok {
				return nil, fmt.Errorf("no source configured for %q", name)
			}
		}
		if !seen[name] {
			seen[name] = true
			targets = append(targets, name)
		}
	}
	return targets, nil
}

func (a App) ensureOne(ctx context.Context, name string, sc updates.Config, progress updates.Progress) EnsureResult {
	present, err := appImagePresent(a.appimagesDir, name)
	if err != nil {
		return EnsureResult{Name: name, Err: err}
	}
	if present {
		return EnsureResult{Name: name, Skipped: true}
	}

	src, err := sc.ToSource()
	if err != nil {
		return EnsureResult{Name: name, Err: err}
	}
	rel, err := src.Latest(ctx)
	if err != nil {
		return EnsureResult{Name: name, Err: err}
	}

	tmpName, err := updates.DownloadToTemp(ctx, rel.URL, "appherder-ensure", progress, name)
	if err != nil {
		return EnsureResult{Name: name, Err: err}
	}
	defer os.Remove(tmpName)

	if err := os.MkdirAll(a.appimagesDir, 0o755); err != nil {
		return EnsureResult{Name: name, Err: fmt.Errorf("create AppImages directory %s: %w", a.appimagesDir, err)}
	}
	unlock, err := lockFile(filepath.Join(a.appimagesDir, ".appherder.lock"))
	if err != nil {
		return EnsureResult{Name: name, Err: err}
	}
	defer unlock()

	// Recheck after download so we never overwrite an app installed concurrently.
	present, err = appImagePresent(a.appimagesDir, name)
	if err != nil {
		return EnsureResult{Name: name, Err: err}
	}
	if present {
		return EnsureResult{Name: name, Skipped: true}
	}

	if _, err := a.install(ctx, tmpName, installOptions{
		want:         releaseChecksum(rel),
		expectedName: name,
		expectedArch: sc.AssetArch,
	}); err != nil {
		return EnsureResult{Name: name, Err: err}
	}
	return EnsureResult{Name: name}
}

func nameMismatchError(configured, installed string) error {
	return fmt.Errorf(
		"AppImage resolved to name %q instead of %q; rename [sources.%s] to [sources.%s] so updates and env overrides match",
		installed, configured, configured, installed,
	)
}

// checkConcurrency caps concurrent update checks: enough to overlap network
// latency without hammering the API.
const checkConcurrency = 8

// UpgradeCheck is the per-app outcome of checking for an update.
type UpgradeCheck struct {
	Name      string
	Release   updates.Release
	Available bool  // a newer build is available
	NoSource  bool  // no embedded update info; skip silently
	Err       error // the check itself failed
}

// UpgradeApplied is the per-app outcome of downloading and installing an update.
type UpgradeApplied struct {
	Name    string
	Version string
	Err     error
}

// CheckUpgrades checks appherder-managed AppImages for available updates.
// Only apps whose desktop file carries the X-AppHerder=true marker are
// included. Results come back in sorted filename order. Apps with no update
// info or already current are included with NoSource/Available=false so the
// caller can decide what to show.
func (a App) CheckUpgrades(ctx context.Context) ([]UpgradeCheck, error) {
	files, err := listAppImages(a.appimagesDir)
	if err != nil {
		return nil, err
	}

	var managed []string
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		desktop := filepath.Join(a.applicationsDir, name+".desktop")
		if owned, _ := isManagedDesktop(desktop); owned {
			managed = append(managed, file)
		}
	}

	return parallelMap(ctx, managed, checkConcurrency, a.checkOne), nil
}

// ApplyUpgrades downloads and installs updates for the given checks, processing
// only those with Available=true. Apply is sequential (bandwidth-bound); per-app
// errors are included in the result rather than aborting the run.
func (a App) ApplyUpgrades(ctx context.Context, checks []UpgradeCheck, progress updates.Progress) []UpgradeApplied {
	var applied []UpgradeApplied
	for _, check := range checks {
		if check.Err != nil || check.NoSource || !check.Available {
			continue
		}
		err := a.applyUpgrade(ctx, check, progress)
		applied = append(applied, UpgradeApplied{
			Name:    check.Name,
			Version: check.Release.Version,
			Err:     err,
		})
	}
	return applied
}

func (a App) checkOne(ctx context.Context, file string) UpgradeCheck {
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))

	src, err := a.SourceForAppImage(file)
	if err != nil {
		return UpgradeCheck{Name: name, Err: err}
	}
	if src == nil {
		return UpgradeCheck{Name: name, NoSource: true}
	}

	rel, err := src.Latest(ctx)
	if err != nil {
		return UpgradeCheck{Name: name, Err: err}
	}

	current, err := rel.LocalMatches(file)
	if err != nil {
		return UpgradeCheck{Name: name, Err: err}
	}
	return UpgradeCheck{Name: name, Release: rel, Available: !current}
}

// ReadUpdateInfo returns the AppImage's embedded update-information string from
// its .upd_info ELF section, or "" when absent or empty.
func ReadUpdateInfo(path string) (string, error) {
	file, err := elf.Open(path)
	if err != nil {
		return "", fmt.Errorf("open AppImage %s: %w", path, err)
	}
	defer file.Close()

	data, _, _, err := sectionData(file, ".upd_info")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// SourceForAppImage resolves an update source for the given AppImage, checking
// config.toml's [sources] table first, then falling back to the embedded
// .upd_info ELF section. Returns (nil, nil) when no source is configured.
func (a App) SourceForAppImage(file string) (updates.Source, error) {
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	if sc, ok := a.config.Sources[name]; ok {
		return sc.ToSource()
	}
	return sourceFromELF(file)
}

// sourceFromELF reads the AppImage's embedded .upd_info ELF section and
// returns a source, or (nil, nil) when the AppImage carries none.
func sourceFromELF(file string) (updates.Source, error) {
	info, err := ReadUpdateInfo(file)
	if err != nil {
		return nil, err
	}
	if info == "" {
		return nil, nil
	}
	return updates.ParseUpdateInfo(info)
}
