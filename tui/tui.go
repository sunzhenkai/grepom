package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"
)

// Options configures a TUI session.
type Options struct {
	ConfigPath string
	WorkDir    string
	InitialTab Tab
	PrintDir   bool
}

// isTTYFunc allows unit tests to override TTY detection cleanly.
var (
	isStdinTTY  = func() bool { return isatty.IsTerminal(os.Stdin.Fd()) }
	isStdoutTTY = func() bool { return isatty.IsTerminal(os.Stdout.Fd()) }
	isStderrTTY = func() bool { return isatty.IsTerminal(os.Stderr.Fd()) }
)

// IsInteractiveTTY reports whether stdin and stdout are both real terminals.
// Unlike cmd/progress.go's TERM-based fallback, this never misclassifies piped
// stdout as a TTY when TERM happens to be set.
func IsInteractiveTTY() bool {
	return isStdinTTY() && isStdoutTTY()
}

// EnsureTTY verifies that the required terminal streams are attached for TUI rendering.
// In --print-dir mode, Bubble Tea renders to stderr while stdout stays reserved for
// printing the selected repository path, so stdin+stderr must be TTYs.
func EnsureTTY(printDir bool) error {
	if printDir {
		if !isStdinTTY() || !isStderrTTY() {
			return fmt.Errorf("tui requires a TTY")
		}
		return nil
	}
	if !IsInteractiveTTY() {
		return fmt.Errorf("tui requires a TTY")
	}
	return nil
}

// ParseTab parses a --tab flag value.
func ParseTab(raw string) (Tab, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "repos", "repo":
		return TabRepos, nil
	case "groups", "group":
		return TabGroups, nil
	case "services", "service", "svc":
		return TabServices, nil
	case "activity", "tasks", "task":
		return TabActivity, nil
	default:
		return TabRepos, fmt.Errorf("invalid --tab %q (expected repos, groups, services, or activity)", raw)
	}
}

// ShellHelper returns the gtui() shell helper function for directory jumping.
func ShellHelper() string {
	return `gtui() {
  local dir
  dir=$(grepom tui --print-dir "$@") || return
  if [ -n "$dir" ]; then
    cd "$dir"
  fi
}`
}

// Run launches the interactive grepom Bubble Tea workbench.
// When opts.PrintDir is true, the UI renders to stderr and returns the chosen
// repository path (if any) so the caller can write it cleanly to stdout.
func Run(ctx context.Context, opts Options) (string, error) {
	if err := EnsureTTY(opts.PrintDir); err != nil {
		return "", err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	backend := NewRealBackend(opts.ConfigPath, opts.WorkDir)
	m := NewModel(ctx, backend, opts)

	programOpts := []tea.ProgramOption{tea.WithAltScreen()}
	if opts.PrintDir {
		programOpts = append(programOpts, tea.WithOutput(os.Stderr))
	}

	p := tea.NewProgram(m, programOpts...)
	finalModel, err := p.Run()
	if err != nil {
		return "", err
	}
	if fm, ok := finalModel.(Model); ok {
		fm.cancelAll()
		return fm.SelectedJumpDir(), nil
	}
	return "", nil
}

// copyOSC52 attempts to write text to the terminal clipboard via OSC 52.
// Failures are ignored silently because not all terminals support OSC 52.
func copyOSC52(w io.Writer, text string) {
	if w == nil || text == "" {
		return
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	_, _ = fmt.Fprintf(w, "\x1b]52;c;%s\x07", encoded)
}
