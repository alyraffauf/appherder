package appherder

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/adrg/xdg"
	"github.com/alyraffauf/appherder/internal/updates"
	"github.com/pelletier/go-toml/v2"
)

// App is the core engine for managing AppImages. It holds no CLI or I/O
// state; all output formatting is the caller's responsibility.
type App struct {
	appimagesDir    string
	applicationsDir string
	iconsDir        string
	binDir          string
	configPath      string
	config          Config
}

// NewApp returns an App wired to the current user's home directory and
// ~/.config/appherder/config.toml. The applications directory honors
// XDG_DATA_HOME.
func NewApp() App {
	cfgPath := configPath()
	cfg := loadConfig(cfgPath)
	return App{
		appimagesDir:    cfg.AppImagesDir,
		applicationsDir: filepath.Join(xdg.DataHome, "applications"),
		iconsDir:        filepath.Join(cfg.AppImagesDir, ".icons"),
		binDir:          cfg.BinDir,
		configPath:      cfgPath,
		config:          cfg,
	}
}

// NewAppWithDirs returns an App that uses the given directories directly,
// for tests or non-standard layouts. Config defaults are used.
func NewAppWithDirs(appimagesDir, applicationsDir, iconsDir, binDir string) App {
	return App{
		appimagesDir:    appimagesDir,
		applicationsDir: applicationsDir,
		iconsDir:        iconsDir,
		binDir:          binDir,
		config: Config{
			AppImagesDir:     appimagesDir,
			MaxSavedVersions: 3,
			BinDir:           binDir,
		},
	}
}

// WithConfigPath returns a copy of App that reads and writes config.toml at path.
func (a App) WithConfigPath(path string) App {
	a.configPath = path
	return a
}

// AppImagesDir is the directory appherder manages as the source of truth.
func (a App) AppImagesDir() string {
	return a.appimagesDir
}

// ServiceWritePaths returns the directories systemd services need writable for
// sync and upgrade. Icons and saved versions live under AppImagesDir.
func (a App) ServiceWritePaths() []string {
	return []string{a.appimagesDir, a.applicationsDir, a.binDir}
}

type Config struct {
	AppImagesDir     string                       `toml:"appimages_dir"`
	MaxSavedVersions int                          `toml:"max_saved_versions"`
	BinDir           string                       `toml:"bin_dir"`
	Sources          map[string]updates.Config    `toml:"sources"`
	Env              map[string]map[string]string `toml:"env"`
}

func configPath() string {
	return filepath.Join(xdg.ConfigHome, "appherder", "config.toml")
}

func defaultConfig() Config {
	home, _ := os.UserHomeDir()
	return Config{
		AppImagesDir:     filepath.Join(home, "AppImages"),
		MaxSavedVersions: 3,
		BinDir:           filepath.Join(home, ".local", "bin"),
	}
}

func readConfigFile(path string) (Config, error) {
	cfg := defaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}

	if err := toml.Unmarshal(data, &cfg); err != nil {
		return defaultConfig(), fmt.Errorf("parse config %s: %w", path, err)
	}

	if cfg.MaxSavedVersions < 1 {
		cfg.MaxSavedVersions = 1
	}

	return cfg, nil
}

func loadConfig(path string) Config {
	cfg, err := readConfigFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "Warning: Failed to load config file: %v\n", err)
			fmt.Fprintf(os.Stderr, "Using default configuration\n")
		}
		return defaultConfig()
	}
	return cfg
}
