package appherder

import (
	"reflect"
	"testing"

	"github.com/alyraffauf/goxdgdesktop/desktopexec"
)

func TestPatchExecCommandDropsOriginalEnvWrappedExecutable(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"env FOO=bar upstream-app --new-window %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "FOO=bar", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--new-window", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandStripsMetadataFieldCodes(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app --open %i %c %k %F",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--open", "%F"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandPreservesQuotedArguments(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app --name 'Example App' --flag=\"two words\" %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--name", "Example App", "--flag=two words", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandDoesNotDuplicateDesktopIntegration(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"env DESKTOPINTEGRATION=0 FOO=bar upstream-app %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=0", "FOO=bar", "/home/test/AppImages/example.appimage", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandKeepsPositionalKeyValueArgument(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app --set key=value %U",
		"/home/test/AppImages/example.appimage",
		nil,
	))
	want := []string{"env", "DESKTOPINTEGRATION=1", "/home/test/AppImages/example.appimage", "--set", "key=value", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandAppliesEnvOverrides(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"env FOO=upstream KEEP=1 upstream-app --flag %U",
		"/home/test/AppImages/example.appimage",
		map[string]string{
			"FOO":   "custom",
			"EMPTY": "",
			"WORDS": "hello world",
		},
	))
	want := []string{
		"env",
		"KEEP=1",
		"DESKTOPINTEGRATION=1",
		"EMPTY=",
		"FOO=custom",
		"WORDS=hello world",
		"/home/test/AppImages/example.appimage",
		"--flag",
		"%U",
	}
	assertTokens(t, got, want)
}

func TestPatchExecCommandEscapesDesktopSpecCharacters(t *testing.T) {
	got := patchExecCommand(
		"upstream-app %U",
		"/home/test/AppImages/example.appimage",
		map[string]string{
			"PERCENT": "50%f",
			"QUOTED":  `a"b$c\d'e` + "`f",
			"SPACED":  "two words",
		},
	)
	want := `env DESKTOPINTEGRATION=1 PERCENT=50%%f "QUOTED=a\\"b\\$c\\\\d'e\\` + "`f\"" + ` "SPACED=two words" /home/test/AppImages/example.appimage %U`
	if got != want {
		t.Fatalf("patchExecCommand =\n  %s\nwant:\n  %s", got, want)
	}
}

func TestPatchExecCommandAllowsOverridingDesktopIntegration(t *testing.T) {
	got := mustSplit(t, patchExecCommand(
		"upstream-app %U",
		"/home/test/AppImages/example.appimage",
		map[string]string{"DESKTOPINTEGRATION": "0"},
	))
	want := []string{"env", "DESKTOPINTEGRATION=0", "/home/test/AppImages/example.appimage", "%U"}
	assertTokens(t, got, want)
}

func TestPatchExecCommandHandlesBlankAndEnvOnlyExec(t *testing.T) {
	if got := patchExecCommand("", "/home/test/My Apps/example.appimage", map[string]string{"FOO": "1"}); got != `env FOO=1 "/home/test/My Apps/example.appimage"` {
		t.Fatalf("blank Exec = %q", got)
	}
	const raw = "env FOO=bar"
	if got := patchExecCommand(raw, "/home/test/AppImages/example.appimage", map[string]string{"BAZ": "1"}); got != raw {
		t.Fatalf("patchExecCommand(%q) = %q, want unchanged", raw, got)
	}
}

func mustSplit(t *testing.T, cmd string) []string {
	t.Helper()

	tokens, err := desktopexec.Split(cmd)
	if err != nil {
		t.Fatalf("split %q: %v", cmd, err)
	}
	return tokens
}

func assertTokens(t *testing.T, got []string, want []string) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens = %#v, want %#v", got, want)
	}
}
