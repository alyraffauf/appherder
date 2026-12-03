package appherder

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// EnsureResult is one configured app's outcome from Ensure.
type EnsureResult struct {
	Name    string
	Skipped bool // true when the AppImage is already present
	Err     error
}

// Ensure installs apps configured in [sources] whose AppImage is missing from
// AppImagesDir. When names is empty, every configured source is checked in
// sorted order. Already-present AppImages are skipped without network requests.
func (a App) Ensure(ctx context.Context, names ...string) ([]EnsureResult, error) {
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
		results = append(results, a.ensureOne(ctx, name, sources[name]))
	}
	return results, nil
}

func (a App) configuredSources() (map[string]SourceConfig, error) {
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

func resolveEnsureTargets(sources map[string]SourceConfig, names []string) ([]string, error) {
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

func (a App) ensureOne(ctx context.Context, name string, sc SourceConfig) EnsureResult {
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

	tmpName, err := downloadToTemp(ctx, rel.URL, "appherder-ensure", a.progress, name)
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
		want:         rel.expectedChecksum(),
		expectedName: name,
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
