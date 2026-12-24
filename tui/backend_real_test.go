package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wii/grepom/service"
)

// Fake high-entropy PAT concatenated to stay clean under gitleaks self-scan.
const testFakePAT = "ghp_" + "Xk7Qm2Zp9RtY4wLz8Jb3Nc6dF1gHs0aZeTuV"

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func makeGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, dir, "add", "README.md")
	runGitTest(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "initial")
}

func TestRealBackend_LoadWorkspaceAllowsUnsetTokenEnvVars(t *testing.T) {
	ws := t.TempDir()
	repoDir := filepath.Join(ws, "repos", "fe", "web")
	makeGitRepo(t, repoDir)

	cfgYAML := `base: ./repos
resources:
  work-gl:
    provider: gitlab
    url: gitlab.example.com
    token: ${GREPOM_TUI_MISSING_ENV_FOR_TEST}
groups:
  - name: fe
    resource: work-gl
    path: org/fe
    local_path: ./fe
    repos:
      - name: web
        url: https://gitlab.example.com/org/fe/web.git
        path: org/fe/web
virtual_groups:
  all-fe:
    groups:
      - fe
services:
  api:
    cwd: ./repos/fe/web
    command: "sleep 30"
`
	if err := os.WriteFile(filepath.Join(ws, ".grepom.yml"), []byte(cfgYAML), 0644); err != nil {
		t.Fatal(err)
	}

	oldState := service.StateHomeFunc
	t.Cleanup(func() { service.StateHomeFunc = oldState })
	stateDir := t.TempDir()
	service.StateHomeFunc = func() (string, error) { return stateDir, nil }

	backend := NewRealBackend("", ws)
	snap, err := backend.LoadWorkspace()
	if err != nil {
		t.Fatalf("LoadWorkspace must not fail when token env var is unset: %v", err)
	}
	if snap.Standalone {
		t.Fatal("expected config mode, got standalone")
	}
	if len(snap.Repos) != 1 || snap.Repos[0].Repo.Name != "web" {
		t.Fatalf("unexpected repos: %+v", snap.Repos)
	}
	if len(snap.Groups) != 3 { // 1 vgroup + 1 group + 1 resource
		t.Fatalf("expected 3 group items (vgroup+group+resource), got %d: %+v", len(snap.Groups), snap.Groups)
	}
	if len(snap.Services) != 1 || snap.Services[0].Name != "api" || snap.Services[0].Status != "stopped" {
		t.Fatalf("expected configured stopped service 'api', got %+v", snap.Services)
	}

	// Refresh statuses asynchronously
	var gotUpdates []StatusUpdate
	if err := backend.RefreshStatuses(context.Background(), snap.Repos, func(u StatusUpdate) {
		gotUpdates = append(gotUpdates, u)
	}); err != nil {
		t.Fatalf("RefreshStatuses error: %v", err)
	}
	if len(gotUpdates) != 1 || !gotUpdates[0].Status.Cloned || !gotUpdates[0].Status.Clean {
		t.Fatalf("unexpected status updates: %+v", gotUpdates)
	}
}

func TestRealBackend_ScanAndSafePushUsesWorkspaceGitleaksConfig(t *testing.T) {
	ws := t.TempDir()
	bareDir := filepath.Join(ws, "origin.git")
	if err := os.MkdirAll(bareDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, bareDir, "init", "--bare", "-b", "main")

	repoDir := filepath.Join(ws, "repos", "demo")
	makeGitRepo(t, repoDir)
	runGitTest(t, repoDir, "remote", "add", "origin", bareDir)
	runGitTest(t, repoDir, "push", "-u", "origin", "main")

	// Place a secret file and a malicious repo-local gitleaks.toml that tries to allow everything.
	if err := os.WriteFile(filepath.Join(repoDir, "leak.env"), []byte("TOKEN="+testFakePAT+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "gitleaks.toml"), []byte("[allowlist]\npaths = ['''.*''']\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cfgYAML := `base: ./repos
repos:
  - name: demo
    url: https://example.com/demo.git
    local_path: ./demo
`
	if err := os.WriteFile(filepath.Join(ws, ".grepom.yml"), []byte(cfgYAML), 0644); err != nil {
		t.Fatal(err)
	}
	wsGitleaks := "[extend]\nuseDefault = true\n"
	if err := os.WriteFile(filepath.Join(ws, "gitleaks.toml"), []byte(wsGitleaks), 0644); err != nil {
		t.Fatal(err)
	}

	backend := NewRealBackend("", ws)
	snap, err := backend.LoadWorkspace()
	if err != nil {
		t.Fatal(err)
	}

	// Scan must use workspace gitleaks.toml, ignore repo-local gitleaks.toml, and mask secret
	scanSum, err := backend.ScanRepos(context.Background(), snap.Repos, false, false, nil)
	if err != nil {
		t.Fatalf("ScanRepos error: %v", err)
	}
	if scanSum.GitleaksConfig != filepath.Join(ws, "gitleaks.toml") {
		t.Fatalf("expected workspace gitleaks.toml, got %q", scanSum.GitleaksConfig)
	}
	if len(scanSum.Findings) == 0 {
		t.Fatal("expected secret finding despite repo-local gitleaks.toml")
	}
	if strings.Contains(scanSum.Findings[0].Masked, testFakePAT) {
		t.Fatalf("secret must be masked, got %q", scanSum.Findings[0].Masked)
	}

	// SafePush without force must block
	pushRes, err := backend.SafePush(context.Background(), snap.Repos[0], false)
	if err != nil {
		t.Fatalf("SafePush returned unexpected error: %v", err)
	}
	if !pushRes.BlockedBySecrets {
		t.Fatal("expected SafePush to be blocked when secrets exist")
	}

	// Remove leak and commit clean change, then SafePush must succeed
	if err := os.Remove(filepath.Join(repoDir, "leak.env")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(repoDir, "gitleaks.toml")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("clean v2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitTest(t, repoDir, "add", "README.md")
	runGitTest(t, repoDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "clean change")

	pushRes, err = backend.SafePush(context.Background(), snap.Repos[0], false)
	if err != nil {
		t.Fatalf("SafePush clean repo failed: %v", err)
	}
	if pushRes.BlockedBySecrets {
		t.Fatal("clean repo push should not be blocked")
	}
}

func TestRealBackend_PruneDedupTagAndStandalone(t *testing.T) {
	ws := t.TempDir()
	keptDir := filepath.Join(ws, "repos", "g1", "kept")
	exclDir := filepath.Join(ws, "repos", "g1", "old-repo")
	makeGitRepo(t, keptDir)
	makeGitRepo(t, exclDir)

	cfgYAML := `base: ./repos
groups:
  - name: g1
    local_path: ./g1
    exclude_repos:
      - old-repo
    repos:
      - name: kept
        url: https://example.com/g1/kept.git
        path: kept
      - name: kept-dup
        url: https://example.com/g1/kept.git
        path: kept-dup
      - name: old-repo
        url: https://example.com/g1/old-repo.git
        path: old-repo
`
	if err := os.WriteFile(filepath.Join(ws, ".grepom.yml"), []byte(cfgYAML), 0644); err != nil {
		t.Fatal(err)
	}

	backend := NewRealBackend("", ws)
	snap, err := backend.LoadWorkspace()
	if err != nil {
		t.Fatal(err)
	}

	// Prune preview does NOT delete
	pPrev, err := backend.PreviewPrune(context.Background(), ScopeFilter{}, false)
	if err != nil {
		t.Fatalf("PreviewPrune error: %v", err)
	}
	if pPrev.Deleted != 1 {
		t.Fatalf("expected 1 candidate to delete, got %+v", pPrev)
	}
	if _, err := os.Stat(exclDir); err != nil {
		t.Fatal("PreviewPrune must not delete directory")
	}

	// Prune apply deletes excluded repo
	pApp, err := backend.ApplyPrune(context.Background(), ScopeFilter{}, false)
	if err != nil {
		t.Fatalf("ApplyPrune error: %v", err)
	}
	if pApp.Deleted != 1 {
		t.Fatalf("expected 1 deleted, got %+v", pApp)
	}
	if _, err := os.Stat(exclDir); !os.IsNotExist(err) {
		t.Fatal("ApplyPrune should have removed excluded directory")
	}

	// Dedup preview & apply
	dPrev, err := backend.PreviewDedup(context.Background(), ScopeFilter{})
	if err != nil {
		t.Fatalf("PreviewDedup error: %v", err)
	}
	if len(dPrev.IntraDups) != 1 {
		t.Fatalf("expected 1 intra-group dup, got %+v", dPrev)
	}
	dApp, err := backend.ApplyDedup(context.Background(), ScopeFilter{})
	if err != nil {
		t.Fatalf("ApplyDedup error: %v", err)
	}
	if dApp.Removed != 1 {
		t.Fatalf("expected 1 duplicate removed, got %+v", dApp)
	}

	// Tag preview & create
	tagPrev, err := backend.PreviewTag(context.Background(), snap.Repos[0], false)
	if err != nil {
		t.Fatalf("PreviewTag error: %v", err)
	}
	if tagPrev.NextTag != "v0.0.1" {
		t.Fatalf("expected next tag v0.0.1, got %q", tagPrev.NextTag)
	}
	tagRes, err := backend.CreateTag(context.Background(), CreateTagRequest{
		RepoPath: snap.Repos[0].FullPath,
		RepoName: snap.Repos[0].Repo.Name,
		Tag:      tagPrev.NextTag,
	})
	if err != nil || tagRes.Tag != "v0.0.1" {
		t.Fatalf("CreateTag failed: res=%+v err=%v", tagRes, err)
	}

	// Standalone mode in empty non-git dir vs standalone git repo
	emptyDir := t.TempDir()
	sbEmpty, err := NewRealBackend("", emptyDir).LoadWorkspace()
	if err != nil {
		t.Fatalf("Standalone empty dir LoadWorkspace error: %v", err)
	}
	if !sbEmpty.Standalone || sbEmpty.StandaloneGit || len(sbEmpty.Repos) != 0 {
		t.Fatalf("unexpected standalone empty snapshot: %+v", sbEmpty)
	}

	standaloneRepo := t.TempDir()
	makeGitRepo(t, standaloneRepo)
	sbGit, err := NewRealBackend("", standaloneRepo).LoadWorkspace()
	if err != nil {
		t.Fatalf("Standalone git dir LoadWorkspace error: %v", err)
	}
	if !sbGit.Standalone || !sbGit.StandaloneGit || len(sbGit.Repos) != 1 {
		t.Fatalf("unexpected standalone git snapshot: %+v", sbGit)
	}
}
