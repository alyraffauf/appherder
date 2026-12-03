package main

import (
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/alyraffauf/appherder/internal/appherder"
	"github.com/spf13/cobra"
)

func newRootCommand(a appherder.App, stdout io.Writer, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "appherder",
		Short: "A shepherd for your AppImages",
		Long: "appherder manages your AppImages for you. Drop them in ~/AppImages and they show\n" +
			"up in your menu like any other app, with their real name and icon. New versions\n" +
			"replace the old ones. Add or remove AppImages and appherder sorts it out,\n" +
			"optionally on its own.",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.AddCommand(
		newInstallCommand(a),
		newEnsureCommand(a),
		newUninstallCommand(a),
		newListCommand(a),
		newEnvCommand(a),
		newLinkCommand(a),
		newUnlinkCommand(a),
		newSyncCommand(a),
		newMigrateCommand(a),
		newUpgradeCommand(a),
		newRollbackCommand(a),
		newAutosyncCommand(a),
		newAutoupgradeCommand(a),
	)
	return cmd
}

func newInstallCommand(a appherder.App) *cobra.Command {
	return &cobra.Command{
		Use:   "install APPIMAGE|URL",
		Short: "Install an AppImage from a file or URL",
		Long: "Copies an AppImage into ~/AppImages and creates a launcher for it with the app's\n" +
			"real name and icon. You can delete the original download afterward.\n\n" +
			"Accepts a local file path or an HTTP/HTTPS URL to download directly.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			arg := args[0]
			var name string
			var err error
			if isURL(arg) {
				progress := newCliProgress(cmd.ErrOrStderr())
				name, err = a.WithProgress(progress).InstallFromURL(cmd.Context(), arg)
				progress.Done()
			} else {
				name, err = a.Install(arg)
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "installed %s\n", name)
			return nil
		},
	}
}

func newEnsureCommand(a appherder.App) *cobra.Command {
	return &cobra.Command{
		Use:   "ensure [APP ...]",
		Short: "Install missing apps configured in [sources]",
		Long: "Installs apps configured under [sources] in config.toml that are not yet in\n" +
			"~/AppImages. With no arguments, every configured source is checked.",
		RunE: func(cmd *cobra.Command, args []string) error {
			progress := newCliProgress(cmd.ErrOrStderr())
			results, err := a.WithProgress(progress).Ensure(cmd.Context(), args...)
			progress.Done()
			if err != nil {
				return err
			}
			failed := printEnsureResults(cmd.OutOrStdout(), results)
			if failed > 0 {
				return fmt.Errorf("%d app(s) failed to install", failed)
			}
			return nil
		},
	}
}

func isURL(s string) bool {
	parsed, err := url.Parse(s)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func newUninstallCommand(a appherder.App) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "uninstall APP|APPIMAGE",
		Short: "Uninstall an AppImage",
		Long:  "Removes an AppImage and its launcher and icon. Give the name as it appears in\n~/AppImages (without .appimage), or the full path.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.Uninstall(args[0], force); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %s\n", appherder.NormalizeAppName(args[0]))
			return nil
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false,
		"Remove the app even if appherder didn't install it")
	return cmd
}

func newListCommand(a appherder.App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "Show managed AppImages",
		Long:  "Shows every app appherder is managing: its display name, version, file size,\nand where it checks for updates.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			infos, err := a.List()
			if err != nil {
				return err
			}
			printAppList(cmd.OutOrStdout(), infos)
			return nil
		},
	}
}

func newSyncCommand(a appherder.App) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Match launchers to what's in ~/AppImages",
		Long: "Installs any AppImages in ~/AppImages that don't have a launcher yet, and removes\n" +
			"launchers whose AppImage is gone. Run this after adding or removing files from\n" +
			"~/AppImages.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := a.Sync(cmd.Context(), force)
			if err != nil {
				return err
			}
			printSyncResult(cmd.OutOrStdout(), result)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false,
		"Also remove launchers appherder didn't install, when their AppImage is gone")
	return cmd
}

func newMigrateCommand(a appherder.App) *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "Adopt apps from another tool",
		Long: "Like sync --force: adopts launchers another tool created and removes the ones\n" +
			"whose AppImage is missing. Safe to run anytime.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := a.Sync(cmd.Context(), true)
			if err != nil {
				return err
			}
			printSyncResult(cmd.OutOrStdout(), result)
			return nil
		},
	}
}

func newUpgradeCommand(a appherder.App) *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "upgrade",
		Short: "Download and install updates",
		Long: "Checks for and installs updates. appherder reads the update info baked into each\n" +
			"AppImage and fetches the latest from GitHub, GitLab, zsync, or a static URL.\n" +
			"Apps with no update info or already current are skipped silently.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			checks, err := a.CheckUpgrades(cmd.Context())
			if err != nil {
				return err
			}
			if check {
				printUpgradeChecks(out, checks)
				return nil
			}
			progress := newCliProgress(cmd.ErrOrStderr())
			applied := a.WithProgress(progress).ApplyUpgrades(cmd.Context(), checks)
			progress.Done()
			printUpgradeApplied(out, checks, applied)
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "Report available updates without installing them")
	return cmd
}

func newRollbackCommand(a appherder.App) *cobra.Command {
	return &cobra.Command{
		Use:   "rollback APP [VERSION]",
		Short: "Restore a previously saved version",
		Long: "Rolls the app back to a saved version. Without a version, the most recently\n" +
			"saved one is restored. appherder saves the current version whenever it is\n" +
			"replaced by an install or upgrade.",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			version := ""
			if len(args) > 1 {
				version = args[1]
			}
			if err := a.Rollback(args[0], version); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "rolled back %s\n", appherder.NormalizeAppName(args[0]))
			return nil
		},
	}
}

func newAutoCommand(use, short, long, offHelp string, enable, disable func() error) *cobra.Command {
	var off bool
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if off {
				return disable()
			}
			return enable()
		},
	}
	cmd.Flags().BoolVar(&off, "off", false, offHelp)
	return cmd
}

func newLinkCommand(a appherder.App) *cobra.Command {
	return &cobra.Command{
		Use:   "link APP",
		Short: "Add an installed AppImage to PATH",
		Long: "Creates a symlink in the configured bin directory so the AppImage can be\n" +
			"invoked by its name from a terminal. The app must already be installed.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.Link(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "linked %s\n", appherder.NormalizeAppName(args[0]))
			return nil
		},
	}
}

func newUnlinkCommand(a appherder.App) *cobra.Command {
	return &cobra.Command{
		Use:   "unlink APP",
		Short: "Remove an AppImage symlink from PATH",
		Long:  "Removes the bin directory symlink created by `appherder link`.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.Unlink(args[0]); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "unlinked %s\n", appherder.NormalizeAppName(args[0]))
			return nil
		},
	}
}

func newEnvCommand(a appherder.App) *cobra.Command {
	runList := func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			vars, err := a.Env(args[0])
			if err != nil {
				return err
			}
			printAppEnv(cmd.OutOrStdout(), vars)
			return nil
		}
		all, err := a.AllEnv()
		if err != nil {
			return err
		}
		printAllEnv(cmd.OutOrStdout(), all)
		return nil
	}

	cmd := &cobra.Command{
		Use:   "env [APP]",
		Short: "Manage per-app environment variable overrides",
		Long: "Shows or edits per-app environment variable overrides stored in config.toml.\n" +
			"Overrides are written into the app's desktop launcher Exec lines and applied\n" +
			"when launching from the GUI.",
		Args: cobra.MaximumNArgs(1),
		RunE: runList,
	}

	listCmd := &cobra.Command{
		Use:   "list [APP]",
		Short: "List environment variable overrides",
		Args:  cobra.MaximumNArgs(1),
		RunE:  runList,
	}

	setCmd := &cobra.Command{
		Use:   "set APP KEY=VALUE [KEY=VALUE ...]",
		Short: "Set environment variable overrides for an app",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			vars, err := parseEnvAssignments(args[1:])
			if err != nil {
				return err
			}
			if err := a.SetEnv(cmd.Context(), args[0], vars); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "updated env for %s\n", appherder.NormalizeAppName(args[0]))
			return nil
		},
	}

	var unsetAll bool
	unsetCmd := &cobra.Command{
		Use:   "unset APP [KEY ...]",
		Short: "Remove environment variable overrides for an app",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if unsetAll {
				if len(args) > 1 {
					return fmt.Errorf("cannot pass variable names with --all")
				}
				if err := a.ClearEnv(cmd.Context(), args[0]); err != nil {
					return err
				}
			} else {
				if len(args) < 2 {
					return fmt.Errorf("specify at least one variable name or use --all")
				}
				if err := a.UnsetEnv(cmd.Context(), args[0], args[1:]...); err != nil {
					return err
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "updated env for %s\n", appherder.NormalizeAppName(args[0]))
			return nil
		},
	}
	unsetCmd.Flags().BoolVar(&unsetAll, "all", false, "Remove all environment variable overrides for the app")

	cmd.AddCommand(listCmd, setCmd, unsetCmd)
	return cmd
}

func parseEnvAssignments(args []string) (map[string]string, error) {
	vars := make(map[string]string, len(args))
	for _, arg := range args {
		key, value, ok := strings.Cut(arg, "=")
		if !ok {
			return nil, fmt.Errorf("invalid assignment %q (expected KEY=VALUE)", arg)
		}
		vars[key] = value
	}
	return vars, nil
}

func newAutosyncCommand(a appherder.App) *cobra.Command {
	return newAutoCommand(
		"autosync",
		"Enable or disable automatic sync when AppImages change",
		"Installs a systemd user unit that watches the configured AppImages directory\n"+
			"and runs sync whenever a file is added or removed. No root required.",
		"Disable and remove the autosync watcher",
		func() error { return enableUnits(a, syncUnits) },
		func() error { return disableUnits(syncUnits) },
	)
}

func newAutoupgradeCommand(a appherder.App) *cobra.Command {
	return newAutoCommand(
		"autoupgrade",
		"Enable or disable daily automatic upgrades",
		"Installs a systemd user timer that checks for and installs AppImage updates\n"+
			"once a day. No root required.",
		"Disable and remove the upgrade timer",
		func() error { return enableUnits(a, upgradeUnits) },
		func() error { return disableUnits(upgradeUnits) },
	)
}
