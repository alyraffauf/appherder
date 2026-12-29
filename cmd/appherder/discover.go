package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/alyraffauf/appherder/internal/appherder"
	"github.com/alyraffauf/appherder/internal/updates"
	"github.com/spf13/cobra"
)

func newDiscoverCommand(a appherder.App) *cobra.Command {
	var review bool
	var saveSource bool
	var model string
	cmd := &cobra.Command{
		Use:   "discover [APPIMAGE|DIRECTORY]",
		Short: "Find possible GitHub update sources for local AppImages",
		Long: "Scans the configured AppImage directory or a path you supply. For AppImages\n" +
			"without update sources, sends app names to GitHub and lists matching assets\n" +
			"from stable releases. Use --save-source to review and save a source for a managed app.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var path string
			if len(args) == 1 {
				path = args[0]
			}
			results, err := a.Discover(cmd.Context(), path)
			if err != nil && len(results) == 0 {
				return err
			}
			failures := printDiscovery(cmd, a, results, review, saveSource, model)
			if err != nil {
				return err
			}
			if failures > 0 {
				return fmt.Errorf("discovery incomplete for %d AppImage(s)", failures)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&review, "review", false, "Prompt to select among ambiguous matches for this session")
	cmd.Flags().BoolVar(&saveSource, "save-source", false, "Review and confirm a source to save for a managed AppImage")
	cmd.Flags().StringVar(&model, "laya-model", "", "Ask a local Ollaya model (for example laya:en) for an advisory choice")
	return cmd
}

func printDiscovery(cmd *cobra.Command, a appherder.App, results []appherder.Discovery, review, saveSource bool, model string) int {
	out := cmd.OutOrStdout()
	if len(results) == 0 {
		fmt.Fprintln(out, "No AppImages found.")
		return 0
	}

	input := bufio.NewScanner(cmd.InOrStdin())
	failures := 0
	for _, result := range results {
		fmt.Fprintf(out, "%q\n", result.File)
		switch {
		case result.Source != "":
			fmt.Fprintf(out, "  Existing update source (%s)\n", result.Source)
		case len(result.Candidates) > 0:
			printCandidates(out, result.Candidates)
			if result.Err == nil {
				if model != "" && len(result.Candidates) > 1 {
					printLayaSuggestion(cmd.Context(), out, result, model)
				}
				if saveSource || (review && len(result.Candidates) > 1) {
					if err := reviewCandidates(cmd.Context(), a, out, input, result, saveSource); err != nil {
						fmt.Fprintf(out, "  Save error: %s\n", strconv.QuoteToGraphic(err.Error()))
						failures++
					}
				}
			}
		case result.Err == nil:
			fmt.Fprintln(out, "  No matching GitHub release asset found.")
		}
		if result.Err != nil {
			fmt.Fprintf(out, "  Discovery error: %s\n", strconv.QuoteToGraphic(result.Err.Error()))
			failures++
		}
	}
	return failures
}

func printCandidates(out io.Writer, candidates []updates.GitHubCandidate) {
	if len(candidates) == 1 {
		fmt.Fprintln(out, "  Possible match. Verify the publisher and build.")
	} else {
		fmt.Fprintln(out, "  Multiple possible matches. Confirm the publisher and build before updating.")
	}
	for i, candidate := range candidates {
		arch := candidate.Arch
		if arch == "" {
			arch = "architecture unspecified in asset name"
		}
		fmt.Fprintf(out, "  %d. %s %q / %q (%s)\n     %s\n",
			i+1, candidate.Repository, candidate.Tag, candidate.Asset, arch, candidate.URL)
	}
}

func reviewCandidates(ctx context.Context, a appherder.App, out io.Writer, input *bufio.Scanner, result appherder.Discovery, save bool) error {
	candidates := result.Candidates
	for {
		fmt.Fprintf(out, "  Select a match [1–%d, Enter to skip]: ", len(candidates))
		if !input.Scan() || strings.TrimSpace(input.Text()) == "" {
			fmt.Fprintln(out, "Skipped.")
			return input.Err()
		}
		index, err := strconv.Atoi(strings.TrimSpace(input.Text()))
		if err == nil && index >= 1 && index <= len(candidates) {
			selected := candidates[index-1]
			if save {
				return confirmDiscoveredSource(ctx, a, out, input, result.File, selected)
			}
			fmt.Fprintf(out, "  Selected %s %q / %q for this session.\n", selected.Repository, selected.Tag, selected.Asset)
			return nil
		}
		fmt.Fprintln(out, "Enter one of the listed numbers or press Enter to skip.")
	}
}

func confirmDiscoveredSource(ctx context.Context, a appherder.App, out io.Writer, input *bufio.Scanner, file string, candidate updates.GitHubCandidate) error {
	config, err := candidate.SourceConfig()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "  Save source for %q\n  Repository %s\n  Asset pattern %q\n  Match family %q\n  Save? [y/N]: ",
		filepath.Base(file), candidate.Repository, config.Pattern, config.AssetFamily)
	if !input.Scan() || !strings.EqualFold(strings.TrimSpace(input.Text()), "y") {
		fmt.Fprintln(out, "Skipped.")
		return input.Err()
	}
	if err := a.SaveDiscoveredSource(ctx, file, candidate); err != nil {
		return err
	}
	fmt.Fprintln(out, "  Source saved. Check it with appherder upgrade --check.")
	return nil
}

func printLayaSuggestion(ctx context.Context, out io.Writer, result appherder.Discovery, model string) {
	if len(result.Candidates) > updates.MaxLayaCandidates {
		fmt.Fprintln(out, "  Laya suggestion skipped because there are too many candidates.")
		return
	}
	fmt.Fprintln(out, "  Asking local Laya for a suggestion…")
	index, err := updates.SuggestWithLaya(ctx, model, filepath.Base(result.File), result.Candidates)
	switch {
	case err != nil:
		fmt.Fprintf(out, "  Laya suggestion unavailable: %s\n", strconv.QuoteToGraphic(err.Error()))
	case index < 0:
		fmt.Fprintln(out, "  Laya found insufficient evidence to choose.")
	default:
		fmt.Fprintf(out, "  Laya suggests reviewing option %d first.\n", index+1)
	}
}
