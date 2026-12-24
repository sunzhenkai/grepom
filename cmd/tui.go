package cmd

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"github.com/wii/grepom/tui"
)

var (
	tuiTab      string
	tuiPrintDir bool
	tuiShell    bool
)

// Testable hooks for TTY detection and TUI execution.
var (
	isInteractiveTTYFunc = tui.IsInteractiveTTY
	runTUIFunc           = tui.Run
)

var tuiCmd = &cobra.Command{
	Use:   "tui",
	Short: "Launch the interactive terminal workbench",
	Long: `Launch the unified Bubble Tea terminal UI for managing repositories, groups,
secret scanning, pushes, MR/PR creation, CI/CD pipelines, and local services.

Running "grepom" with no arguments in an interactive terminal launches this TUI
automatically. In non-TTY environments (pipes, scripts, CI), bare "grepom" prints
help instead.

Use --shell to print a gtui() shell helper function for jumping directly into a
selected repository directory from the TUI (press G inside gtui).`,
	Example: `  grepom                          # Auto-launch TUI in an interactive terminal
  grepom tui                      # Explicitly launch the TUI
  grepom tui --tab services       # Open directly on the Services tab
  grepom tui --shell              # Print gtui() shell helper for cd-on-exit
  eval "$(grepom tui --shell)"    # Enable gtui command in current shell`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE:         runTUICmd,
}

func init() {
	tuiCmd.Flags().StringVar(&tuiTab, "tab", "repos", "initial tab: repos, groups, services, activity")
	tuiCmd.Flags().BoolVar(&tuiPrintDir, "print-dir", false, "render TUI on stderr and print selected repo directory to stdout (used by gtui)")
	tuiCmd.Flags().BoolVar(&tuiShell, "shell", false, "print gtui() shell function for cd-on-exit (add to .bashrc/.zshrc)")
	rootCmd.AddCommand(tuiCmd)
}

func runTUICmd(cmd *cobra.Command, _ []string) error {
	if tuiShell {
		fmt.Fprintln(cmd.OutOrStdout(), tui.ShellHelper())
		return nil
	}

	tab, err := tui.ParseTab(tuiTab)
	if err != nil {
		return err
	}

	return launchTUI(cmd, tui.Options{
		ConfigPath: configFile,
		InitialTab: tab,
		PrintDir:   tuiPrintDir,
	})
}

func launchTUI(cmd *cobra.Command, opts tui.Options) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	dir, err := runTUIFunc(ctx, opts)
	if err != nil {
		return err
	}
	if opts.PrintDir && dir != "" {
		fmt.Fprintln(cmd.OutOrStdout(), dir)
	}
	return nil
}
