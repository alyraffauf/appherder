package appherder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

// installConcurrency caps parallel installs: enough to overlap metadata I/O
// and squashfs decompression without copying several 200 MB binaries at once.
const installConcurrency = 4

// SyncInstall is one AppImage's outcome from the install phase of Sync.
type SyncInstall struct {
	File    string // source AppImage path
	AppName string // resolved install name; "" on error
	New     bool   // false if the app was already managed
	Err     error  // nil means success
}

// SyncRemoval is one launcher's outcome from the removal phase of Sync.
type SyncRemoval struct {
	AppName string
	Err     error // nil means removed
}

// SyncResult is the structured outcome of Sync: what was installed and what
// was removed, with per-item errors so the caller can format them.
type SyncResult struct {
	Installs []SyncInstall
	Removals []SyncRemoval
}

// Sync reconciles ~/AppImages with installed state: install every AppImage in
// the folder, remove launchers whose AppImage is gone. With force, also remove
// unmanaged launchers whose TryExec/Exec points at a missing file in ~/AppImages
// (entries left by another tool). Per-file errors are included in the result
// rather than aborting the pass.
func (a App) Sync(ctx context.Context, force bool) (SyncResult, error) {
	if _, err := os.Stat(a.appimagesDir); err == nil {
		unlock, err := lockFile(filepath.Join(a.appimagesDir, ".appherder.lock"))
		if err != nil {
			return SyncResult{}, err
		}
		defer unlock()
	}

	existing, err := managedApps(a.applicationsDir)
	if err != nil {
		return SyncResult{}, err
	}
	managed := make(map[string]bool, len(existing))
	for _, appid := range existing {
		managed[appid] = true
	}

	files, err := listAppImages(a.appimagesDir)
	if err != nil {
		return SyncResult{}, err
	}

	// parallelMap preserves input order, so results stay deterministic.
	installResults := parallelMap(ctx, files, installConcurrency, func(ctx context.Context, f string) SyncInstall {
		name, err := a.install(ctx, f, installOptions{})
		return SyncInstall{File: f, AppName: name, Err: err}
	})

	var result SyncResult
	for _, inst := range installResults {
		if inst.Err == nil && !managed[inst.AppName] {
			inst.New = true
		}
		result.Installs = append(result.Installs, inst)
	}

	candidates := existing
	if force {
		extra, err := appImageBackedOrphans(a.applicationsDir, a.appimagesDir)
		if err != nil {
			return result, err
		}
		candidates = append(candidates, extra...)
	}
	for _, appid := range candidates {
		present, err := appImagePresent(a.appimagesDir, appid)
		if err != nil {
			return result, err
		}
		if present {
			continue
		}
		if err := a.Uninstall(appid, force); err != nil {
			result.Removals = append(result.Removals, SyncRemoval{AppName: appid, Err: err})
			continue
		}
		result.Removals = append(result.Removals, SyncRemoval{AppName: appid})
	}
	return result, nil
}

// appImagePresent reports whether <appid>.appimage exists in dir, matching the
// extension case-insensitively.
func appImagePresent(dir, appid string) (bool, error) {
	path, err := findAppImagePath(dir, appid)
	if err != nil {
		return false, err
	}
	return path != "", nil
}

// appImageBackedOrphans returns appids of unmanaged desktop entries whose
// TryExec or Exec points at a missing file inside appimagesDir; launchers left
// by another tool after their AppImage was deleted.
func appImageBackedOrphans(applicationsDir, appimagesDir string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(applicationsDir, "*.desktop"))
	if err != nil {
		return nil, err
	}
	prefix := appimagesDir + string(filepath.Separator)
	var orphans []string
	for _, path := range matches {
		desktop, err := desktopfile.Read(path)
		if err != nil {
			return nil, fmt.Errorf("read desktop file %s: %w", path, err)
		}
		if value, ok := desktop.Get(desktopEntrySection, desktopOwnerKey); ok && value == "true" {
			continue
		}
		target := desktopTarget(desktop)
		if target == "" || !strings.HasPrefix(target, prefix) {
			continue
		}
		if _, err := os.Stat(target); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		orphans = append(orphans, strings.TrimSuffix(filepath.Base(path), ".desktop"))
	}
	return orphans, nil
}

// desktopTarget returns the executable path a launcher points at, preferring
// TryExec.
func desktopTarget(desktop *desktopfile.File) string {
	if tryExec, ok := desktop.Get(desktopEntrySection, "TryExec"); ok && tryExec != "" {
		return tryExec
	}
	if exec, ok := desktop.Get(desktopEntrySection, "Exec"); ok {
		return execPath(exec)
	}
	return ""
}

// parallelMap applies fn to each item with at most limit concurrent calls,
// returning results in input order.
func parallelMap[T, R any](ctx context.Context, items []T, limit int, fn func(context.Context, T) R) []R {
	if limit < 1 {
		limit = 1
	}
	results := make([]R, len(items))
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, item := range items {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, item T) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = fn(ctx, item)
		}(i, item)
	}
	wg.Wait()
	return results
}

// AppInfo is one managed app's display metadata, as returned by List.
type AppInfo struct {
	AppID     string
	Name      string // desktop Name= field, falls back to filename
	Icon      string // desktop Icon= field, usually appherder's installed icon path
	Filename  string // basename of the AppImage in ~/AppImages, "" when missing
	Path      string // full path to the AppImage in ~/AppImages, "" when missing
	Version   string // desktop X-AppImage-Version=
	Size      int64
	Source    string // update source kind, "none" when no info
	Signature string // "pinned", "signed", or "none"
}

// List returns display metadata for every app appherder manages. Offline and
// instant; use CheckUpgrades to see what's stale.
func (a App) List() ([]AppInfo, error) {
	appids, err := managedApps(a.applicationsDir)
	if err != nil {
		return nil, err
	}

	infos := make([]AppInfo, 0, len(appids))
	for _, appid := range appids {
		infos = append(infos, a.gatherAppInfo(appid))
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Name < infos[j].Name })
	return infos, nil
}

func (a App) gatherAppInfo(appid string) AppInfo {
	info := AppInfo{AppID: appid, Source: "none"}

	var pinned string
	if desktop, err := desktopfile.Read(filepath.Join(a.applicationsDir, appid+".desktop")); err == nil {
		if name, ok := desktop.Get(desktopEntrySection, "Name"); ok && name != "" {
			info.Name = name
		}
		if icon, ok := desktop.Get(desktopEntrySection, "Icon"); ok {
			info.Icon = icon
		}
		if version, ok := desktop.Get(desktopEntrySection, "X-AppImage-Version"); ok {
			info.Version = version
		}
		pinned, _ = desktop.Get(desktopEntrySection, desktopSigningKey)
	}

	var signed bool
	if path, err := findAppImagePath(a.appimagesDir, appid); err == nil && path != "" {
		info.Path = path
		info.Filename = filepath.Base(path)
		if stat, err := os.Stat(path); err == nil {
			info.Size = stat.Size()
		}
		if src, err := a.SourceForAppImage(path); err == nil && src != nil {
			info.Source = src.Kind()
		}
		signed = appImageSigned(path)
	}
	info.Signature = signatureStatus(pinned, signed)

	if info.Name == "" {
		if info.Filename != "" {
			info.Name = info.Filename
		} else {
			info.Name = appid
		}
	}
	return info
}

func (a App) Uninstall(name string, force bool) error {
	appName := NormalizeAppName(name)

	for _, path := range a.installedPaths(appName) {
		if strings.HasSuffix(path, ".desktop") && !force {
			managed, err := isManagedDesktop(path)
			if err != nil {
				return err
			}
			if !managed {
				continue
			}
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
	}
	for _, path := range a.installedIconPaths(appName) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", path, err)
		}
	}

	_ = os.RemoveAll(filepath.Join(a.appimagesDir, ".versions", appName))

	return nil
}

func (a App) installedPaths(appName string) []string {
	return []string{
		filepath.Join(a.appimagesDir, appName+".appimage"),
		filepath.Join(a.iconsDir, appName),
		filepath.Join(a.applicationsDir, appName+".desktop"),
		a.linkPath(appName),
	}
}

func (a App) installedIconPaths(appName string) []string {
	matches, _ := filepath.Glob(filepath.Join(a.iconsDir, appName+".*"))
	return matches
}
