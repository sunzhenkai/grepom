package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/wii/grepom/provider"
)

func TestView_ResponsiveLayoutsAndNarrowScreens(t *testing.T) {
	fb := newFakeBackend()
	fb.snap.Repos[0].Repo.Name = "extremely-long-repository-name-for-narrow-terminal-truncation-test"
	m := loadedModel(fb, Options{})

	sizes := [][2]int{
		{140, 40}, // wide split-pane
		{80, 24},  // medium single-column
		{40, 14},  // ultra-narrow terminal
		{24, 10},  // extreme minimal terminal
	}
	for _, sz := range sizes {
		next, _ := m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		cur := next.(Model)

		// Render every tab without panicking
		for tab := TabRepos; tab <= TabActivity; tab++ {
			cur.tab = tab
			out := cur.View()
			if strings.TrimSpace(out) == "" {
				t.Fatalf("empty render for tab=%v at %dx%d", tab, sz[0], sz[1])
			}
		}

		// Render narrow detail drawer
		cur.tab = TabRepos
		cur.showDetail = true
		if out := cur.View(); strings.TrimSpace(out) == "" {
			t.Fatalf("empty render with detail drawer at %dx%d", sz[0], sz[1])
		}

		// Render all modals cleanly
		cur.modal = ModalHelp
		if out := cur.View(); !strings.Contains(out, "Keyboard Shortcuts") {
			t.Fatalf("help modal missing heading at %dx%d", sz[0], sz[1])
		}

		cur.modal = ModalPalette
		if out := cur.View(); !strings.Contains(out, "Command Palette") {
			t.Fatalf("palette modal missing heading at %dx%d", sz[0], sz[1])
		}

		cur.confirm = &ConfirmModal{Title: "Confirm Test", Message: "Proceed?", Details: []string{"item-1"}}
		cur.modal = ModalConfirm
		if out := cur.View(); !strings.Contains(out, "Confirm Test") {
			t.Fatalf("confirm modal missing heading at %dx%d", sz[0], sz[1])
		}

		cur.openInitFormModal()
		if out := cur.View(); !strings.Contains(out, "Initialize") {
			t.Fatalf("form modal missing heading at %dx%d", sz[0], sz[1])
		}

		cur.openTextModal("Scan Results", "sub", []string{"No secrets found."})
		if out := cur.View(); !strings.Contains(out, "Scan Results") {
			t.Fatalf("text modal missing heading at %dx%d", sz[0], sz[1])
		}
	}
}

func TestView_StandaloneEmptyAndStandaloneGit(t *testing.T) {
	// Empty non-git standalone directory
	fbEmpty := newFakeBackend()
	fbEmpty.snap = &WorkspaceSnapshot{
		Standalone:    true,
		StandaloneGit: false,
		Cwd:           "/tmp/empty",
	}
	mEmpty := loadedModel(fbEmpty, Options{})
	out := mEmpty.View()
	if !strings.Contains(out, "No .grepom.yml found") || !strings.Contains(out, "Quick actions") {
		t.Fatalf("expected standalone quick start view, got:\n%s", out)
	}

	// Standalone git repository without .grepom.yml
	fbGit := newFakeBackend()
	fbGit.snap = &WorkspaceSnapshot{
		Standalone:    true,
		StandaloneGit: true,
		Cwd:           "/tmp/solo-repo",
		Repos: []RepoItem{
			{
				Repo:       provider.Repo{Name: "solo-repo", Path: "/tmp/solo-repo"},
				FullPath:   "/tmp/solo-repo",
				Standalone: true,
			},
		},
	}
	mGit := loadedModel(fbGit, Options{})
	outGit := mGit.View()
	if !strings.Contains(outGit, "solo-repo") || !strings.Contains(outGit, "standalone") {
		t.Fatalf("expected standalone git repo row, got:\n%s", outGit)
	}
}

func TestEnsureTTY_NormalAndPrintDirModes(t *testing.T) {
	oldIn, oldOut, oldErr := isStdinTTY, isStdoutTTY, isStderrTTY
	t.Cleanup(func() {
		isStdinTTY, isStdoutTTY, isStderrTTY = oldIn, oldOut, oldErr
	})

	// Normal mode requires stdin AND stdout
	isStdinTTY = func() bool { return true }
	isStdoutTTY = func() bool { return false }
	isStderrTTY = func() bool { return true }
	if IsInteractiveTTY() {
		t.Fatal("expected IsInteractiveTTY=false when stdout is piped")
	}
	if err := EnsureTTY(false); err == nil {
		t.Fatal("expected EnsureTTY(false) error when stdout is not a TTY")
	}
	// --print-dir mode uses stderr for TUI while stdout is captured by command substitution
	if err := EnsureTTY(true); err != nil {
		t.Fatalf("expected EnsureTTY(true) to pass when stdin+stderr are TTYs, got %v", err)
	}

	isStderrTTY = func() bool { return false }
	if err := EnsureTTY(true); err == nil {
		t.Fatal("expected EnsureTTY(true) error when stderr is not a TTY")
	}
}

func TestParseTabAndShellHelper(t *testing.T) {
	cases := map[string]Tab{
		"":         TabRepos,
		"repos":    TabRepos,
		"groups":   TabGroups,
		"services": TabServices,
		"svc":      TabServices,
		"activity": TabActivity,
	}
	for in, want := range cases {
		got, err := ParseTab(in)
		if err != nil || got != want {
			t.Fatalf("ParseTab(%q) = (%v, %v), want (%v, nil)", in, got, err, want)
		}
	}
	if _, err := ParseTab("bogus"); err == nil {
		t.Fatal("expected error for invalid tab")
	}
	if helper := ShellHelper(); !strings.Contains(helper, "gtui()") || !strings.Contains(helper, "--print-dir") {
		t.Fatalf("unexpected shell helper: %q", helper)
	}

	// Ensure context cancellation in NewModel doesn't panic
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m := NewModel(ctx, newFakeBackend(), Options{})
	m.cancelAll()
}
