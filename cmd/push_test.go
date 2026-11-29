package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	var cmd *exec.Cmd
	if dir != "" {
		cmdArgs := append([]string{"-C", dir}, args...)
		cmd = exec.Command("git", cmdArgs...)
	} else {
		cmd = exec.Command("git", args...)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func chdirTemp(t *testing.T, dir string) {
	t.Helper()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir %q: %v", dir, err)
	}

	oldForce := pushForce
	oldCfg := pushGitleaksCfg
	oldStrict := pushStrict
	pushForce = false
	pushGitleaksCfg = ""
	pushStrict = false

	t.Cleanup(func() {
		pushForce = oldForce
		pushGitleaksCfg = oldCfg
		pushStrict = oldStrict
		_ = os.Chdir(origWD)
	})
}

func setupBareMainAndWorktree(t *testing.T, withOrigin bool) (bareDir, mainDir, wtDir string) {
	t.Helper()
	base := t.TempDir()
	mainDir = filepath.Join(base, "main")
	wtDir = filepath.Join(base, "wt")

	if err := os.MkdirAll(mainDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, mainDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(mainDir, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, mainDir, "add", "README.md")
	runGitCmd(t, mainDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "init")

	if withOrigin {
		bareDir = filepath.Join(base, "origin.git")
		runGitCmd(t, "", "init", "--bare", bareDir)
		runGitCmd(t, mainDir, "remote", "add", "origin", bareDir)
		runGitCmd(t, mainDir, "push", "-u", "origin", "main")
	}

	runGitCmd(t, mainDir, "worktree", "add", wtDir, "-b", "wt-branch")
	return bareDir, mainDir, wtDir
}

func TestRunPush_WorktreeSuccess(t *testing.T) {
	bareDir, _, wtDir := setupBareMainAndWorktree(t, true)
	if err := os.WriteFile(filepath.Join(wtDir, "note.txt"), []byte("clean change\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, wtDir, "add", "note.txt")
	runGitCmd(t, wtDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "wt commit")

	chdirTemp(t, wtDir)
	if err := runPush(pushCmd, []string{"origin", "wt-branch"}); err != nil {
		t.Fatalf("runPush in worktree failed: %v", err)
	}

	remoteRef := runGitCmd(t, bareDir, "rev-parse", "--verify", "refs/heads/wt-branch")
	localRef := runGitCmd(t, wtDir, "rev-parse", "HEAD")
	if remoteRef != localRef {
		t.Errorf("remote branch commit = %s, want %s", remoteRef, localRef)
	}
}

func TestRunPush_WorktreeRejectsSecret(t *testing.T) {
	bareDir, _, wtDir := setupBareMainAndWorktree(t, true)
	fakeToken := "ghp_" + "K9mP2xL7qR4vN8wZ3yT6cB1fH5jD0sA9eG4u"
	if err := os.WriteFile(filepath.Join(wtDir, "secret.txt"), []byte("token="+fakeToken+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, wtDir, "add", "secret.txt")
	runGitCmd(t, wtDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "secret commit")

	chdirTemp(t, wtDir)
	err := runPush(pushCmd, []string{"origin", "wt-branch"})
	if err == nil || !strings.Contains(err.Error(), "push aborted") {
		t.Fatalf("expected push aborted error, got %v", err)
	}

	out := runGitCmd(t, bareDir, "branch", "--list", "wt-branch")
	if out != "" {
		t.Errorf("expected wt-branch not to be pushed, got %q", out)
	}
}

func TestRunPush_WorktreeSubdirScansRootAndPushes(t *testing.T) {
	bareDir, _, wtDir := setupBareMainAndWorktree(t, true)
	subDir := filepath.Join(wtDir, "sub", "nested")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "ok.txt"), []byte("ok\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, wtDir, "add", "sub/nested/ok.txt")
	runGitCmd(t, wtDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "sub commit")

	// 密钥放在 worktree 根目录，但从子目录执行 push，仍应扫描根目录并拦截
	secretPath := filepath.Join(wtDir, "root_secret.txt")
	fakeToken := "ghp_" + "K9mP2xL7qR4vN8wZ3yT6cB1fH5jD0sA9eG4u"
	if err := os.WriteFile(secretPath, []byte("token="+fakeToken+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	chdirTemp(t, subDir)
	err := runPush(pushCmd, []string{"origin", "wt-branch"})
	if err == nil || !strings.Contains(err.Error(), "push aborted") {
		t.Fatalf("expected push aborted when secret is at worktree root, got %v", err)
	}

	// 删除根目录密钥后，从子目录推送应成功
	if err := os.Remove(secretPath); err != nil {
		t.Fatal(err)
	}
	if err := runPush(pushCmd, []string{"origin", "wt-branch"}); err != nil {
		t.Fatalf("runPush from worktree subdir failed: %v", err)
	}

	remoteRef := runGitCmd(t, bareDir, "rev-parse", "--verify", "refs/heads/wt-branch")
	localRef := runGitCmd(t, wtDir, "rev-parse", "HEAD")
	if remoteRef != localRef {
		t.Errorf("remote branch commit = %s, want %s", remoteRef, localRef)
	}
}

func TestRunPush_NotAGitRepo(t *testing.T) {
	dir := t.TempDir()
	chdirTemp(t, dir)

	err := runPush(pushCmd, nil)
	if err == nil || err.Error() != "current directory is not a git repository" {
		t.Fatalf("expected 'current directory is not a git repository', got %v", err)
	}
}

func TestWatchResolveCurrentRepoPipeline_WorktreeRecognized(t *testing.T) {
	_, _, wtDir := setupBareMainAndWorktree(t, false)
	subDir := filepath.Join(wtDir, "sub")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}

	for _, dir := range []string{wtDir, subDir} {
		chdirTemp(t, dir)
		_, err := resolveCurrentRepoPipeline()
		if err == nil || err.Error() != noRemoteError {
			t.Errorf("in %q: expected %q, got %v", dir, noRemoteError, err)
		}
	}
}
