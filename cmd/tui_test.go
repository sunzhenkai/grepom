package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/wii/grepom/tui"
)

func resetTUITestState(t *testing.T) {
	t.Helper()
	oldTTY := isInteractiveTTYFunc
	oldRun := runTUIFunc
	oldTab, oldPrintDir, oldShell, oldCfg := tuiTab, tuiPrintDir, tuiShell, configFile
	t.Cleanup(func() {
		isInteractiveTTYFunc = oldTTY
		runTUIFunc = oldRun
		tuiTab, tuiPrintDir, tuiShell, configFile = oldTab, oldPrintDir, oldShell, oldCfg
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
	})
	tuiTab = "repos"
	tuiPrintDir = false
	tuiShell = false
	configFile = ""
}

func TestRootCmd_NonTTYPrintsHelpEvenWhenTERMSet(t *testing.T) {
	resetTUITestState(t)
	t.Setenv("TERM", "xterm-256color")

	called := false
	isInteractiveTTYFunc = func() bool { return false }
	runTUIFunc = func(_ context.Context, _ tui.Options) (string, error) {
		called = true
		return "", nil
	}

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("rootCmd.Execute() in non-TTY failed: %v", err)
	}
	if called {
		t.Fatal("rootCmd must not launch TUI in non-TTY environment")
	}
	if !strings.Contains(out.String(), "Available Commands:") {
		t.Fatalf("expected help output in non-TTY, got:\n%s", out.String())
	}
}

func TestRootCmd_TTYLaunchesTUI(t *testing.T) {
	resetTUITestState(t)

	var gotOpts tui.Options
	called := false
	isInteractiveTTYFunc = func() bool { return true }
	runTUIFunc = func(_ context.Context, opts tui.Options) (string, error) {
		called = true
		gotOpts = opts
		return "", nil
	}

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"-c", "/tmp/custom.yml"})

	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("rootCmd.Execute() in TTY failed: %v", err)
	}
	if !called {
		t.Fatal("expected rootCmd to launch TUI in TTY mode")
	}
	if gotOpts.ConfigPath != "/tmp/custom.yml" || gotOpts.InitialTab != tui.TabRepos || gotOpts.PrintDir {
		t.Fatalf("unexpected TUI options: %+v", gotOpts)
	}
}

func TestRootCmd_UnknownSubcommandFailsWithoutLaunchingTUI(t *testing.T) {
	resetTUITestState(t)

	called := false
	isInteractiveTTYFunc = func() bool { return true }
	runTUIFunc = func(_ context.Context, _ tui.Options) (string, error) {
		called = true
		return "", nil
	}

	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"definitely-not-a-command"})

	if err := rootCmd.Execute(); err == nil {
		t.Fatal("expected error for unknown command")
	}
	if called {
		t.Fatal("unknown command must not launch TUI")
	}
}

func TestTUICmd_ShellHelperAndPrintDirAndFlags(t *testing.T) {
	resetTUITestState(t)

	// --shell prints gtui() helper without invoking TUI
	var out bytes.Buffer
	called := false
	runTUIFunc = func(_ context.Context, _ tui.Options) (string, error) {
		called = true
		return "", nil
	}
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"tui", "--shell"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("grepom tui --shell failed: %v", err)
	}
	if called {
		t.Fatal("--shell must not launch TUI")
	}
	if !strings.Contains(out.String(), "gtui()") || !strings.Contains(out.String(), "--print-dir") {
		t.Fatalf("unexpected shell helper output:\n%s", out.String())
	}

	// --print-dir prints selected directory cleanly to stdout
	resetTUITestState(t)
	out.Reset()
	var gotOpts tui.Options
	runTUIFunc = func(_ context.Context, opts tui.Options) (string, error) {
		gotOpts = opts
		return "/tmp/projects/web-app", nil
	}
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"tui", "--tab", "services", "--print-dir"})
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("grepom tui --print-dir failed: %v", err)
	}
	if !gotOpts.PrintDir || gotOpts.InitialTab != tui.TabServices {
		t.Fatalf("unexpected opts: %+v", gotOpts)
	}
	if strings.TrimSpace(out.String()) != "/tmp/projects/web-app" {
		t.Fatalf("expected printed dir on stdout, got %q", out.String())
	}

	// Invalid --tab returns error
	resetTUITestState(t)
	out.Reset()
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"tui", "--tab", "unknown"})
	if err := rootCmd.Execute(); err == nil || !strings.Contains(err.Error(), "invalid --tab") {
		t.Fatalf("expected invalid --tab error, got: %v", err)
	}
}

func TestTUICmd_NonTTYReturnsError(t *testing.T) {
	resetTUITestState(t)
	t.Setenv("TERM", "xterm-256color")

	// Use real tui.Run against non-TTY test stdio
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetErr(&out)
	rootCmd.SetArgs([]string{"tui"})

	err := rootCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "tui requires a TTY") {
		t.Fatalf("expected 'tui requires a TTY' error in non-TTY test, got: %v", err)
	}
}
