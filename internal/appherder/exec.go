package appherder

import (
	"maps"
	"slices"
	"strings"

	"github.com/alyraffauf/goxdgdesktop/desktopexec"
)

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
