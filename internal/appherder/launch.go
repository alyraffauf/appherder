package appherder

import (
	"fmt"
	"maps"
	"os/exec"
	"slices"
)

// Launch starts the installed AppImage for appid and returns immediately.
func (a App) Launch(appid string) error {
	appName := NormalizeAppName(appid)
	path, err := findAppImagePath(a.appimagesDir, appName)
	if err != nil {
		return err
	}
	if path == "" {
		return fmt.Errorf("appimage %s is not installed", appName)
	}
	overrides, err := a.Env(appName)
	if err != nil {
		return err
	}
	cmd := exec.Command(path)
	if overrides = validEnvOverrides(overrides); len(overrides) > 0 {
		cmd.Env = cmd.Environ()
		for _, k := range slices.Sorted(maps.Keys(overrides)) {
			cmd.Env = append(cmd.Env, k+"="+overrides[k])
		}
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", appName, err)
	}
	return cmd.Process.Release()
}
