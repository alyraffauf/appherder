package appherder

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/adrg/xdg"
	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	AppImagesDir     string                       `toml:"appimages_dir"`
	MaxSavedVersions int                          `toml:"max_saved_versions"`
	BinDir           string                       `toml:"bin_dir"`
	Sources          map[string]SourceConfig      `toml:"sources"`
	Env              map[string]map[string]string `toml:"env"`
}

type SourceConfig struct {
	Type       string `toml:"type"`
	Owner      string `toml:"owner"`
	Repo       string `toml:"repo"`
	Host       string `toml:"host"`
	Project    string `toml:"project"`
	Tag        string `toml:"tag"`
	Pattern    string `toml:"pattern"`
	URL        string `toml:"url"`
	VersionKey string `toml:"version_key"`
	URLKey     string `toml:"url_key"`
	SHA256Key  string `toml:"sha256_key"`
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
