package appherder

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alyraffauf/appherder/internal/fileops"
	"github.com/alyraffauf/goxdgdesktop/desktopexec"
	"github.com/alyraffauf/goxdgdesktop/desktopfile"
)

const (
	desktopEntrySection = desktopfile.EntrySection
	// desktopOwnerKey marks launchers appherder owns.
	desktopOwnerKey = "X-AppHerder"
)

// findDesktopFile returns the AppImage's desktop entry and filename.
func findDesktopFile(fsys fs.FS) (*desktopfile.File, string, error) {
	return desktopfile.FirstInFS(fsys, "*.desktop", "default.desktop")
}

func synthesizeCLIDesktop(name string) *desktopfile.File {
	return desktopfile.Parse([]byte(fmt.Sprintf(
		"[Desktop Entry]\nType=Application\nName=%s\nTerminal=true\n",
		name,
	)))
}

// isManagedDesktop reports whether path is owned by appherder.
func isManagedDesktop(path string) (bool, error) {
	desktop, err := desktopfile.Read(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("read desktop file %s: %w", path, err)
	}
	value, ok := desktop.Get(desktopEntrySection, desktopOwnerKey)
	return ok && value == "true", nil
}

// managedApps returns the app IDs of launchers appherder installed.
func managedApps(applicationsDir string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(applicationsDir, "*.desktop"))
	if err != nil {
		return nil, err
	}

	var apps []string
	for _, path := range matches {
		managed, err := isManagedDesktop(path)
		if err != nil {
			return nil, err
		}
		if managed {
			apps = append(apps, strings.TrimSuffix(filepath.Base(path), ".desktop"))
		}
	}
	return apps, nil
}

func (a App) patchDesktopFile(desktop *desktopfile.File, appName string, iconPath string) error {
	appimage := filepath.Join(a.appimagesDir, appName+".appimage")
	envOverrides, err := a.Env(appName)
	if err != nil {
		return err
	}

	desktop.Set(desktopEntrySection, desktopOwnerKey, "true")
	if iconPath != "" {
		desktop.Set(desktopEntrySection, "Icon", iconPath)
	}
	desktop.Set(desktopEntrySection, "TryExec", appimage)

	if len(envOverrides) > 0 {
		if activatable, ok := desktop.Get(desktopEntrySection, "DBusActivatable"); ok && strings.EqualFold(activatable, "true") {
			desktop.Set(desktopEntrySection, "DBusActivatable", "false")
		}
	}

	execCmd, _ := desktop.Get(desktopEntrySection, "Exec")
	desktop.Set(desktopEntrySection, "Exec", patchExecCommand(execCmd, appimage, envOverrides))

	for _, section := range desktop.Sections() {
		if !strings.HasPrefix(section.Name, desktopfile.ActionSectionStart) {
			continue
		}
		if actionExec, ok := section.Get("Exec"); ok {
			desktop.Set(section.Name, "Exec", patchExecCommand(actionExec, appimage, envOverrides))
		}
	}

	return nil
}

func (a App) installDesktopFile(desktop *desktopfile.File, appName string) (string, error) {
	dest := filepath.Join(a.applicationsDir, appName+".desktop")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("create desktop file directory %s: %w", filepath.Dir(dest), err)
	}
	if err := fileops.WriteIfChanged(dest, 0o644, desktop.Bytes()); err != nil {
		return "", fmt.Errorf("write desktop file %s: %w", dest, err)
	}
	return dest, nil
}

func patchExecCommand(execCmd string, appimage string, envOverrides map[string]string) string {
	overrides := validEnvOverrides(envOverrides)

	if strings.TrimSpace(execCmd) == "" {
		return formatDesktopExec(overridesToAssignments(overrides), appimage, nil)
	}

	tokens, err := desktopexec.Split(execCmd)
	if err != nil || len(tokens) == 0 {
		return execCmd
	}

	var upstreamEnv []string
	executableIndex := 0
	if tokens[0] == "env" {
		executableIndex = 1
	}
	for executableIndex < len(tokens) && desktopexec.IsEnvAssignment(tokens[executableIndex]) {
		upstreamEnv = append(upstreamEnv, tokens[executableIndex])
		executableIndex++
	}
	if executableIndex >= len(tokens) {
		return execCmd
	}

	var args []string
	for _, token := range tokens[executableIndex+1:] {
		if desktopexec.IsMetadataFieldCode(token) {
			continue
		}
		args = append(args, token)
	}

	envVars := mergeExecEnv(upstreamEnv, overrides)
	return formatDesktopExec(envVars, appimage, args)
}

func validEnvOverrides(overrides map[string]string) map[string]string {
	if len(overrides) == 0 {
		return nil
	}
	valid := make(map[string]string, len(overrides))
	for k, v := range overrides {
		if ValidateEnvKey(k) == nil && ValidateEnvValue(v) == nil {
			valid[k] = v
		}
	}
	if len(valid) == 0 {
		return nil
	}
	return valid
}

func overridesToAssignments(overrides map[string]string) []string {
	if len(overrides) == 0 {
		return nil
	}
	out := make([]string, 0, len(overrides))
	for _, k := range slices.Sorted(maps.Keys(overrides)) {
		out = append(out, k+"="+overrides[k])
	}
	return out
}

func mergeExecEnv(upstream []string, overrides map[string]string) []string {
	result := make([]string, 0, len(upstream)+len(overrides)+1)
	hasDesktopIntegration := false

	for _, assignment := range upstream {
		k, _, ok := strings.Cut(assignment, "=")
		if ok {
			if _, overridden := overrides[k]; overridden {
				continue
			}
			if k == "DESKTOPINTEGRATION" {
				hasDesktopIntegration = true
			}
		}
		result = append(result, assignment)
	}

	if _, overridden := overrides["DESKTOPINTEGRATION"]; !hasDesktopIntegration && !overridden {
		result = append(result, "DESKTOPINTEGRATION=1")
	}

	return append(result, overridesToAssignments(overrides)...)
}

func formatDesktopExec(envVars []string, appimage string, args []string) string {
	parts := make([]string, 0, len(envVars)+len(args)+2)
	if len(envVars) > 0 {
		parts = append(parts, "env")
		for _, assignment := range envVars {
			parts = append(parts, quoteDesktopExecArg(assignment, true))
		}
	}
	parts = append(parts, quoteDesktopExecArg(appimage, true))
	for _, arg := range args {
		parts = append(parts, quoteDesktopExecArg(arg, false))
	}
	return strings.Join(parts, " ")
}

// quoteDesktopExecArg formats one argument for a Freedesktop Exec= line,
// applying both Exec double-quoting and desktop-entry string escaping.
// When escapePercent is true, literal '%' is doubled to '%%' so launchers
// do not interpret it as a field code.
func quoteDesktopExecArg(arg string, escapePercent bool) string {
	if escapePercent {
		arg = strings.ReplaceAll(arg, "%", "%%")
	}
	if arg != "" && !strings.ContainsAny(arg, " \t\n\"'\\><~|&;$*?#()`") {
		return arg
	}

	var b strings.Builder
	b.Grow(len(arg) + 4)
	b.WriteByte('"')
	for i := 0; i < len(arg); i++ {
		switch arg[i] {
		case '"', '`', '$':
			// Exec layer requires \" \` \$, and desktop string layer escapes \.
			b.WriteString(`\\`)
			b.WriteByte(arg[i])
		case '\\':
			// Exec layer requires \\, doubled again by desktop string layer.
			b.WriteString(`\\\\`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(arg[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}

// execPath returns the executable from a desktop Exec/TryExec line.
func execPath(cmd string) string {
	return desktopexec.ExecutablePath(cmd)
}

// resolveIcon picks the AppImage's icon by location first: .DirIcon, then any
// icon at the root, then the themed directories. Format (svg > png > xpm) and
// size only break ties within a tier. It returns "" when none is found.
func resolveIcon(fsys fs.FS) string {
	if info, err := fs.Stat(fsys, ".DirIcon"); err == nil && !info.IsDir() {
		return ".DirIcon"
	}
	if icon := bestRootIcon(fsys); icon != "" {
		return icon
	}
	return bestThemedIcon(fsys)
}

func bestRootIcon(fsys fs.FS) string {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return ""
	}
	var picker iconPicker
	for _, entry := range entries {
		if !entry.IsDir() {
			picker.consider(entry.Name())
		}
	}
	return picker.best
}

func bestThemedIcon(fsys fs.FS) string {
	var picker iconPicker
	for _, dir := range []string{"usr/share/icons", "usr/share/pixmaps"} {
		_ = fs.WalkDir(fsys, dir, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return nil
			}
			picker.consider(name)
			return nil
		})
	}
	return picker.best
}

// iconPicker keeps the best icon seen, preferring svg > png > xpm.
type iconPicker struct {
	best string
	rank int
}

func (p *iconPicker) consider(name string) {
	rank := iconRank(name)
	if rank < 0 || (p.best != "" && rank <= p.rank) {
		return
	}
	p.best, p.rank = name, rank
}

// iconRank ranks icon extensions (higher preferred); -1 means not an icon.
func iconRank(name string) int {
	switch strings.ToLower(path.Ext(name)) {
	case ".svg":
		return 2
	case ".png":
		return 1
	case ".xpm":
		return 0
	default:
		return -1
	}
}

type iconInstall struct {
	source  string
	path    string
	content []byte
}

func (a App) installIcon(fsys fs.FS, icon string, appName string) (string, error) {
	preparedIcon, err := a.prepareIconInstall(fsys, icon, appName)
	if err != nil {
		return "", err
	}
	return a.installPreparedIcon(preparedIcon, appName)
}

func (a App) prepareIconInstall(fsys fs.FS, icon string, appName string) (iconInstall, error) {
	content, err := fs.ReadFile(fsys, icon)
	if err != nil {
		return iconInstall{}, fmt.Errorf("read icon %s: %w", icon, err)
	}
	ext := iconExt(icon, content)
	if ext == "" {
		return iconInstall{}, fmt.Errorf("unsupported icon format %s", icon)
	}
	return iconInstall{
		source:  icon,
		path:    filepath.Join(a.iconsDir, appName+ext),
		content: content,
	}, nil
}

func (a App) installPreparedIcon(preparedIcon iconInstall, appName string) (string, error) {
	if err := os.MkdirAll(a.iconsDir, 0o755); err != nil {
		return "", fmt.Errorf("create icon directory %s: %w", a.iconsDir, err)
	}
	if err := fileops.WriteIfChanged(preparedIcon.path, 0o644, preparedIcon.content); err != nil {
		return "", fmt.Errorf("install icon %s to %s: %w", preparedIcon.source, preparedIcon.path, err)
	}
	for _, path := range a.installedIconPaths(appName) {
		if path != preparedIcon.path {
			_ = os.Remove(path)
		}
	}
	_ = os.Remove(filepath.Join(a.iconsDir, appName))
	return preparedIcon.path, nil
}

func iconExt(name string, content []byte) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".svg":
		return ".svg"
	case ".png":
		return ".png"
	case ".xpm":
		return ".xpm"
	}
	if bytes.HasPrefix(content, []byte("\x89PNG\r\n\x1a\n")) {
		return ".png"
	}
	head := bytes.ToLower(bytes.TrimSpace(content[:min(len(content), 1024)]))
	if bytes.Contains(head, []byte("<svg")) {
		return ".svg"
	}
	if bytes.HasPrefix(head, []byte("/* xpm */")) {
		return ".xpm"
	}
	return ""
}

func (a App) linkPath(appName string) string {
	return filepath.Join(a.binDir, appName)
}

func (a App) appImagePath(appName string) string {
	return filepath.Join(a.appimagesDir, appName+".appimage")
}

func (a App) Link(appName string) error {
	appName = NormalizeAppName(appName)
	src := a.appImagePath(appName)
	if _, err := os.Stat(src); err != nil {
		return fmt.Errorf("%s is not installed", appName)
	}
	if err := os.MkdirAll(a.binDir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", a.binDir, err)
	}
	dst := a.linkPath(appName)

	if target, err := os.Readlink(dst); err == nil {
		if target == src {
			return nil
		}
		fmt.Fprintf(os.Stderr, "Warning: %s is already linked to a different target\n", dst)
		return nil
	}
	if _, err := os.Lstat(dst); err == nil {
		fmt.Fprintf(os.Stderr, "Warning: %s already exists, skipping\n", dst)
		return nil
	}

	if err := os.Symlink(src, dst); err != nil {
		return fmt.Errorf("link %s -> %s: %w", dst, src, err)
	}
	return nil
}

func (a App) Unlink(appName string) error {
	appName = NormalizeAppName(appName)
	dst := a.linkPath(appName)

	target, err := os.Readlink(dst)
	if err != nil {
		return fmt.Errorf("%s is not a link managed by appherder", dst)
	}
	if !strings.HasPrefix(target, a.appimagesDir+string(filepath.Separator)) {
		return fmt.Errorf("%s is not a link managed by appherder", dst)
	}

	if err := os.Remove(dst); err != nil {
		return fmt.Errorf("remove link %s: %w", dst, err)
	}
	return nil
}
