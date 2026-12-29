package appherder

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/adrg/xdg"
	"github.com/alyraffauf/appherder/internal/updates"
	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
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

// SaveDiscoveredSource records a confirmed candidate for a managed AppImage.
func (a App) SaveDiscoveredSource(ctx context.Context, file string, candidate updates.GitHubCandidate) error {
	name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	managed, err := a.managesAppImage(file, name)
	if err != nil {
		return err
	}
	if !managed {
		return fmt.Errorf("AppImage %q must be managed by AppHerder before saving a source", file)
	}
	if info, err := ReadUpdateInfo(file); err != nil {
		return err
	} else if info != "" {
		return fmt.Errorf("AppImage %q already has embedded update information", file)
	}
	config, err := candidate.SourceConfig()
	if err != nil {
		return err
	}
	config.AssetArch, err = appImageArchitecture(file)
	if err != nil {
		return err
	}
	source, err := config.ToSource()
	if err != nil {
		return err
	}
	latest, err := source.Latest(ctx)
	if err != nil {
		return err
	}
	if latest.Version != candidate.Tag || latest.URL != candidate.URL {
		return fmt.Errorf("GitHub release changed during review; run discovery again")
	}

	return a.editConfig(func(data []byte) ([]byte, error) {
		return appendSource(data, name, config)
	})
}

// Append a regular TOML table without rewriting the user's existing comments.
func appendSource(data []byte, name string, config updates.Config) ([]byte, error) {
	var existing struct {
		Sources map[string]updates.Config
	}
	if err := toml.Unmarshal(data, &existing); err != nil {
		return nil, fmt.Errorf("parse existing config: %w", err)
	}
	if _, exists := existing.Sources[name]; exists {
		return nil, fmt.Errorf("update source for %q already exists", name)
	}
	entry := map[string]string{
		"type": config.Type, "owner": config.Owner, "repo": config.Repo, "tag": config.Tag,
		"pattern": config.Pattern, "asset_family": config.AssetFamily,
	}
	if config.AssetArch != "" {
		entry["asset_arch"] = config.AssetArch
	}
	addition, err := toml.Marshal(map[string]any{"sources": map[string]any{name: entry}})
	if err != nil {
		return nil, err
	}
	addition = bytes.TrimPrefix(addition, []byte("[sources]\n"))
	merged := bytes.Join([][]byte{bytes.TrimRight(data, "\r\n"), addition}, []byte("\n\n"))
	if toml.Unmarshal(merged, &existing) == nil {
		return merged, nil
	}

	return insertInlineSource(data, name, entry)
}

func insertInlineSource(data []byte, name string, entry map[string]string) ([]byte, error) {
	var parser unstable.Parser
	parser.Reset(data)
	for parser.NextExpression() {
		expr := parser.Expression()
		if expr.Kind == unstable.Table || expr.Kind == unstable.ArrayTable {
			break // Subsequent keys belong to their declared table.
		}
		if expr.Kind != unstable.KeyValue || expr.Value().Kind != unstable.InlineTable {
			continue
		}
		keys := expr.Key()
		if !keys.Next() || !strings.EqualFold(string(keys.Node().Data), "sources") || keys.Next() {
			continue
		}
		var encoded bytes.Buffer
		if err := toml.NewEncoder(&encoded).SetTablesInline(true).Encode(map[string]any{name: entry}); err != nil {
			return nil, err
		}
		separator := ""
		if expr.Value().Child() != nil {
			separator = ", "
		}
		at := int(expr.Value().Raw.Offset) + 1
		result := bytes.Join([][]byte{data[:at], bytes.TrimSpace(encoded.Bytes()), []byte(separator), data[at:]}, nil)
		var checked Config
		if err := toml.Unmarshal(result, &checked); err != nil {
			return nil, err
		}
		return result, nil
	}
	return nil, fmt.Errorf("could not extend the config's sources table")
}

func (a App) managesAppImage(file, name string) (bool, error) {
	dir, err := os.Stat(a.appimagesDir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	parent, err := os.Stat(filepath.Dir(file))
	if err != nil || !os.SameFile(dir, parent) {
		return false, err
	}
	return isManagedDesktop(filepath.Join(a.applicationsDir, name+".desktop"))
}
