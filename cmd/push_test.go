package cmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wii/grepom/config"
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
	oldConfigFile := configFile
	pushForce = false
	pushGitleaksCfg = ""
	pushStrict = false
	configFile = ""

	t.Cleanup(func() {
		pushForce = oldForce
		pushGitleaksCfg = oldCfg
		pushStrict = oldStrict
		configFile = oldConfigFile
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

// pushTestRule 是测试用 gitleaks 规则：匹配 tok_ 前缀的随机形 token。
// 值刻意不带 [extend]，只用自定义规则，避免依赖默认规则集。
const pushTestRule = `[[rules]]
id = "test-push-token"
description = "Test token"
regex = '''tok_[A-Za-z0-9]{20,}'''
keywords = ["tok_"]
`

const (
	// pushTestExempt 是工作区 gitleaks.toml 精确放行的值。
	pushTestExempt = "tok_K9mP2xL7qR4vN8wZ3yT6cB1fH5jD0sA9eG4u"
	// pushTestUnreviewed 是未登记的值，命中同一条规则。
	pushTestUnreviewed = "tok_Q7wLn3Vb9sXrT5pYh2KdM4uJ6gR8eW1zC0y"
)

// writePushWorkspace 在 dir 下放置最小工作区配置：.grepom.yml（push 只借用其所在目录）
// 与精确放行 pushTestExempt 的 gitleaks.toml，返回 gitleaks.toml 路径。
func writePushWorkspace(t *testing.T, dir string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".grepom.yml"), []byte("# workspace marker\n"), 0644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "gitleaks.toml")
	cfg := pushTestRule + `
[[allowlists]]
description = "workspace: reviewed value"
regexTarget = "secret"
regexes = ['''^` + pushTestExempt + `$''']
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

// commitFile 在 dir 下写入文件并提交。
func commitFile(t *testing.T, dir, name, content, msg string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, dir, "add", name)
	runGitCmd(t, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", msg)
}

func TestRunPush_LoadsWorkspaceGitleaksConfig(t *testing.T) {
	bareDir, mainDir, wtDir := setupBareMainAndWorktree(t, true)
	writePushWorkspace(t, filepath.Dir(mainDir))

	// 工作区 gitleaks.toml 精确放行的值：不再拦截，正常推送
	commitFile(t, wtDir, "cfg.txt", pushTestExempt+"\n", "exempt commit")
	chdirTemp(t, wtDir)
	if err := runPush(pushCmd, []string{"origin", "wt-branch"}); err != nil {
		t.Fatalf("workspace-exempt value should pass, got: %v", err)
	}
	pushedRef := runGitCmd(t, wtDir, "rev-parse", "HEAD")
	if got := runGitCmd(t, bareDir, "rev-parse", "--verify", "refs/heads/wt-branch"); got != pushedRef {
		t.Errorf("remote branch commit = %s, want %s", got, pushedRef)
	}

	// 未登记的值命中同一条规则：仍然拒绝推送，远端不更新
	commitFile(t, wtDir, "cfg.txt", pushTestExempt+"\n"+pushTestUnreviewed+"\n", "unreviewed commit")
	err := runPush(pushCmd, []string{"origin", "wt-branch"})
	if err == nil || !strings.Contains(err.Error(), "push aborted") {
		t.Fatalf("expected push aborted for unreviewed value, got %v", err)
	}
	if got := runGitCmd(t, bareDir, "rev-parse", "--verify", "refs/heads/wt-branch"); got != pushedRef {
		t.Errorf("rejected push must not update remote: got %s, want %s", got, pushedRef)
	}
}

func TestRunPush_ExplicitGitleaksConfigOverridesWorkspace(t *testing.T) {
	_, _, wtDir := setupBareMainAndWorktree(t, true)
	writePushWorkspace(t, filepath.Dir(wtDir))
	commitFile(t, wtDir, "cfg.txt", pushTestExempt+"\n", "exempt commit")

	// 显式指定的配置不含放行：工作区 gitleaks.toml 不生效
	explicitCfg := filepath.Join(t.TempDir(), "gitleaks.toml")
	if err := os.WriteFile(explicitCfg, []byte(pushTestRule), 0644); err != nil {
		t.Fatal(err)
	}

	chdirTemp(t, wtDir)
	pushGitleaksCfg = explicitCfg
	err := runPush(pushCmd, []string{"origin", "wt-branch"})
	if err == nil || !strings.Contains(err.Error(), "push aborted") {
		t.Fatalf("explicit --gitleaks-config must take precedence over workspace config, got %v", err)
	}
}

// push 的工作区 gitleaks.toml 解析：与 scan 同源，显式 --gitleaks-config 优先。
func TestResolvePushGitleaksConfig(t *testing.T) {
	ws := t.TempDir()
	deep := filepath.Join(ws, "a", "b")
	if err := os.MkdirAll(deep, 0755); err != nil {
		t.Fatal(err)
	}
	chdirTemp(t, ws)

	// 不在任何工作区：内置默认规则
	if got, err := resolvePushGitleaksConfig(""); err != nil || got != "" {
		t.Errorf("outside workspace: got %q, %v; want \"\", nil", got, err)
	}

	// 向上找到 .grepom.yml，但同目录没有 gitleaks.toml
	marker := filepath.Join(ws, ".grepom.yml")
	if err := os.WriteFile(marker, []byte("# workspace marker\n"), 0644); err != nil {
		t.Fatal(err)
	}
	chdirTemp(t, deep)
	if got, err := resolvePushGitleaksConfig(""); err != nil || got != "" {
		t.Errorf("no gitleaks.toml next to .grepom.yml: got %q, %v; want \"\", nil", got, err)
	}

	hidden := filepath.Join(ws, ".gitleaks.toml")
	if err := os.WriteFile(hidden, []byte(pushTestRule), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolvePushGitleaksConfig(""); err != nil || got != hidden {
		t.Errorf("should fall back to .gitleaks.toml, got %q, %v", got, err)
	}

	plain := filepath.Join(ws, "gitleaks.toml")
	if err := os.WriteFile(plain, []byte(pushTestRule), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolvePushGitleaksConfig(""); err != nil || got != plain {
		t.Errorf("gitleaks.toml should take precedence over .gitleaks.toml, got %q, %v", got, err)
	}

	// 显式 --gitleaks-config 优先于工作区回退
	if got, err := resolvePushGitleaksConfig("/explicit/rules.toml"); err != nil || got != "/explicit/rules.toml" {
		t.Errorf("explicit path should win, got %q, %v", got, err)
	}

	// -c 指定另一份 .grepom.yml：取其所在目录的 gitleaks.toml
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, ".grepom.yml"), []byte("# other workspace\n"), 0644); err != nil {
		t.Fatal(err)
	}
	otherCfg := filepath.Join(other, "gitleaks.toml")
	if err := os.WriteFile(otherCfg, []byte(pushTestRule), 0644); err != nil {
		t.Fatal(err)
	}
	configFile = filepath.Join(other, ".grepom.yml")
	if got, err := resolvePushGitleaksConfig(""); err != nil || got != otherCfg {
		t.Errorf("-c should select its config dir, got %q, %v", got, err)
	}

	// -c 指向不存在的文件：报错而不是静默回退
	configFile = filepath.Join(other, "missing.yml")
	if _, err := resolvePushGitleaksConfig(""); !errors.Is(err, config.ErrConfigNotFound) {
		t.Errorf("missing -c file should return ErrConfigNotFound, got %v", err)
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
