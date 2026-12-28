package appherder

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/alyraffauf/appherder/internal/fileops"
	"github.com/alyraffauf/goxdgdesktop/desktopfile"
	"github.com/pelletier/go-toml/v2"
)

// ValidateEnvKey reports whether key is a valid POSIX environment variable name.
func ValidateEnvKey(key string) error {
	if key == "" {
		return errors.New("environment variable name cannot be empty")
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		isLetter := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return fmt.Errorf("invalid environment variable name %q: must start with a letter or underscore", key)
		}
		if !isLetter && !isDigit {
			return fmt.Errorf("invalid environment variable name %q: must contain only ASCII letters, digits, or underscores", key)
		}
	}
	return nil
}

// ValidateEnvValue reports whether value can be safely written into a desktop
// entry Exec line and passed to a child process environment.
func ValidateEnvValue(value string) error {
	if strings.ContainsAny(value, "\n\r\x00") {
		return errors.New("environment variable value cannot contain newlines or NUL bytes")
	}
	return nil
}

// Env returns the configured environment variable overrides for appName.
func (a App) Env(appName string) (map[string]string, error) {
	appName, err := normalizeRequiredAppName(appName)
	if err != nil {
		return nil, err
	}
	all, err := a.AllEnv()
	if err != nil {
		return nil, err
	}
	if vars := all[appName]; len(vars) > 0 {
		return vars, nil
	}
	return map[string]string{}, nil
}

// AllEnv returns all configured per-app environment variable overrides.
func (a App) AllEnv() (map[string]map[string]string, error) {
	if a.configPath != "" {
		data, err := os.ReadFile(a.configPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return map[string]map[string]string{}, nil
			}
			return nil, fmt.Errorf("read config %s: %w", a.configPath, err)
		}
		return decodeConfigEnv(data, a.configPath)
	}
	out := make(map[string]map[string]string, len(a.config.Env))
	for appName, vars := range a.config.Env {
		if len(vars) > 0 {
			out[appName] = maps.Clone(vars)
		}
	}
	return out, nil
}

// SetEnv merges vars into appName's environment variable overrides in config.toml
// and updates appName's managed desktop file if installed.
func (a App) SetEnv(ctx context.Context, appName string, vars map[string]string) error {
	if len(vars) == 0 {
		return errors.New("at least one environment variable is required")
	}
	for k, v := range vars {
		if err := ValidateEnvKey(k); err != nil {
			return err
		}
		if err := ValidateEnvValue(v); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
	}
	return a.mutateAppEnv(ctx, appName, func(appEnv map[string]string) map[string]string {
		if appEnv == nil {
			appEnv = make(map[string]string, len(vars))
		}
		maps.Copy(appEnv, vars)
		return appEnv
	})
}

// UnsetEnv removes keys from appName's environment variable overrides in
// config.toml and updates appName's managed desktop file if installed.
func (a App) UnsetEnv(ctx context.Context, appName string, keys ...string) error {
	if len(keys) == 0 {
		return errors.New("at least one environment variable name is required")
	}
	for _, k := range keys {
		if err := ValidateEnvKey(k); err != nil {
			return err
		}
	}
	return a.mutateAppEnv(ctx, appName, func(appEnv map[string]string) map[string]string {
		for _, k := range keys {
			delete(appEnv, k)
		}
		return appEnv
	})
}

// ClearEnv removes all environment variable overrides for appName in config.toml
// and updates appName's managed desktop file if installed.
func (a App) ClearEnv(ctx context.Context, appName string) error {
	return a.mutateAppEnv(ctx, appName, func(map[string]string) map[string]string {
		return nil
	})
}

func (a App) mutateAppEnv(ctx context.Context, name string, mutate func(map[string]string) map[string]string) error {
	appName, err := normalizeRequiredAppName(name)
	if err != nil {
		return err
	}
	if err := a.updateConfigEnv(appName, mutate); err != nil {
		return err
	}
	return a.refreshInstalledDesktop(ctx, appName)
}

func (a App) updateConfigEnv(appName string, mutate func(map[string]string) map[string]string) error {
	return a.editConfig(func(data []byte) ([]byte, error) {
		doc := make(map[string]any)
		if err := toml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", a.configPath, err)
		}
		env, err := decodeConfigEnv(data, a.configPath)
		if err != nil {
			return nil, err
		}
		updated := mutate(env[appName])
		if len(updated) == 0 {
			delete(env, appName)
		} else {
			env[appName] = updated
		}
		if len(env) == 0 {
			delete(doc, "env")
		} else {
			doc["env"] = env
		}
		return toml.Marshal(doc)
	})
}

func (a App) editConfig(edit func([]byte) ([]byte, error)) error {
	if a.configPath == "" {
		return errors.New("config file path is not set")
	}

	targetPath, perm, err := resolveWritableConfigPath(a.configPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return fmt.Errorf("create config directory %s: %w", filepath.Dir(targetPath), err)
	}

	unlock, err := lockFile(filepath.Join(filepath.Dir(targetPath), "."+filepath.Base(targetPath)+".lock"))
	if err != nil {
		return err
	}
	defer unlock()

	data, err := os.ReadFile(targetPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read config %s: %w", targetPath, err)
	}
	encoded, err := edit(data)
	if err != nil {
		return err
	}
	if err := fileops.WriteIfChanged(targetPath, perm, encoded); err != nil {
		return fmt.Errorf("write config %s: %w", targetPath, err)
	}
	return nil
}

// resolveWritableConfigPath resolves symlinks, refuses read-only files (such as
// Home Manager store links), and returns the mode to preserve on write.
func resolveWritableConfigPath(path string) (string, os.FileMode, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return path, 0o644, nil
		}
		return "", 0, fmt.Errorf("stat config %s: %w", path, err)
	}

	target := path
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", 0, fmt.Errorf("resolve config symlink %s: %w", path, err)
		}
		target = resolved
		info, err = os.Stat(target)
		if err != nil {
			return "", 0, fmt.Errorf("stat config target %s: %w", target, err)
		}
	}

	perm := info.Mode().Perm()
	if perm&0o200 == 0 {
		if target != path {
			return "", 0, fmt.Errorf("config file %s is read-only (symlink to %s); edit your configuration source instead", path, target)
		}
		return "", 0, fmt.Errorf("config file %s is read-only", path)
	}
	return target, perm, nil
}

// lockFile serializes concurrent operations across processes via flock.
func lockFile(lockPath string) (func(), error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", lockPath, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func decodeConfigEnv(data []byte, path string) (map[string]map[string]string, error) {
	var cfg struct {
		Env map[string]map[string]string `toml:"env"`
	}
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}
	out := make(map[string]map[string]string, len(cfg.Env))
	for appName, vars := range cfg.Env {
		if len(vars) > 0 {
			out[appName] = vars
		}
	}
	return out, nil
}

func normalizeRequiredAppName(name string) (string, error) {
	appName := NormalizeAppName(strings.TrimSpace(name))
	if appName == "" || appName == "." || appName == string(filepath.Separator) {
		return "", fmt.Errorf("invalid app name %q", name)
	}
	return appName, nil
}

// refreshInstalledDesktop re-patches appName's managed desktop file from its
// installed AppImage so env changes (including removals) take effect immediately.
func (a App) refreshInstalledDesktop(ctx context.Context, appName string) error {
	desktopPath := filepath.Join(a.applicationsDir, appName+".desktop")
	existing, err := desktopfile.Read(desktopPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read desktop file %s: %w", desktopPath, err)
	}
	if owner, ok := existing.Get(desktopEntrySection, desktopOwnerKey); !ok || owner != "true" {
		return nil
	}

	appimagePath, err := findAppImagePath(a.appimagesDir, appName)
	if err != nil || appimagePath == "" {
		return err
	}

	existingIcon, _ := existing.Get(desktopEntrySection, "Icon")
	existingName, _ := existing.Get(desktopEntrySection, "Name")
	pinnedKey, _ := existing.Get(desktopEntrySection, desktopSigningKey)

	if _, err := verifyAppImage(appimagePath, pinnedKey, expectedChecksum{}); err != nil {
		return fmt.Errorf("saved env config, but refused to update desktop file for %s: %w", appName, err)
	}

	desktop, err := readEmbeddedDesktop(ctx, appimagePath)
	if err != nil {
		return fmt.Errorf("saved env config, but failed to update desktop file for %s: %w", appName, err)
	}
	if desktop == nil {
		name := existingName
		if name == "" {
			name = appNameFromPath(appimagePath)
		}
		desktop = synthesizeCLIDesktop(name)
	}

	if err := a.patchDesktopFile(desktop, appName, existingIcon); err != nil {
		return err
	}
	if pinnedKey != "" {
		desktop.Set(desktopEntrySection, desktopSigningKey, pinnedKey)
	}
	_, err = a.installDesktopFile(desktop, appName)
	return err
}

func readEmbeddedDesktop(ctx context.Context, appimagePath string) (desktop *desktopfile.File, err error) {
	fsys, closeAppImage, err := openAppImage(ctx, appimagePath)
	if err != nil {
		return nil, err
	}
	defer closeAppImage()

	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("read AppImage %s: %v", appimagePath, recovered)
		}
	}()

	desktop, _, err = findDesktopFile(fsys)
	return desktop, err
}

// Launch starts the installed AppImage for appid and returns immediately.
func (a App) Launch(appid string) error {
	cmd, err := a.startAppImage(appid)
	if err != nil {
		return err
	}
	return cmd.Process.Release()
}

func (a App) startAppImage(appid string) (*exec.Cmd, error) {
	appName := NormalizeAppName(appid)
	path, err := findAppImagePath(a.appimagesDir, appName)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, fmt.Errorf("appimage %s is not installed", appName)
	}
	overrides, err := a.Env(appName)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(path)
	if overrides = validEnvOverrides(overrides); len(overrides) > 0 {
		cmd.Env = cmd.Environ()
		for _, k := range slices.Sorted(maps.Keys(overrides)) {
			cmd.Env = append(cmd.Env, k+"="+overrides[k])
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("launch %s: %w", appName, err)
	}
	return cmd, nil
}
