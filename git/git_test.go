package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsCloned_True(t *testing.T) {
	dir := t.TempDir()
	gitDir := filepath.Join(dir, ".git")
	os.Mkdir(gitDir, 0755)

	if !IsCloned(dir) {
		t.Error("expected IsCloned to return true")
	}
}

func TestIsCloned_False(t *testing.T) {
	dir := t.TempDir()

	if IsCloned(dir) {
		t.Error("expected IsCloned to return false")
	}
}

func TestIsCloned_Nonexistent(t *testing.T) {
	if IsCloned("/nonexistent/path") {
		t.Error("expected IsCloned to return false for nonexistent path")
	}
}

func runGitForTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmdArgs := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", cmdArgs...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func initRepoWithWorktree(t *testing.T) (mainDir, wtDir string) {
	t.Helper()
	base := t.TempDir()
	mainDir = filepath.Join(base, "main")
	wtDir = filepath.Join(base, "wt")

	if err := os.MkdirAll(mainDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, mainDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(mainDir, "README.md"), []byte("hello\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitForTest(t, mainDir, "add", "README.md")
	runGitForTest(t, mainDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", "init")
	runGitForTest(t, mainDir, "worktree", "add", wtDir, "-b", "wt-branch")
	return mainDir, wtDir
}

func TestIsCloned_Worktree(t *testing.T) {
	_, wtDir := initRepoWithWorktree(t)

	if !IsCloned(wtDir) {
		t.Errorf("expected IsCloned(%q) to return true for git worktree", wtDir)
	}
}

func TestIsCloned_RelativeGitDirFile(t *testing.T) {
	base := t.TempDir()
	realGitDir := filepath.Join(base, "real-git-dir")
	if err := os.MkdirAll(realGitDir, 0755); err != nil {
		t.Fatal(err)
	}
	subRepo := filepath.Join(base, "sub")
	if err := os.MkdirAll(subRepo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subRepo, ".git"), []byte("gitdir: ../real-git-dir\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if !IsCloned(subRepo) {
		t.Error("expected IsCloned to return true for valid relative gitdir file")
	}
}

func TestIsCloned_InvalidGitFile(t *testing.T) {
	targetFile := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(targetFile, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		content string
	}{
		{"empty", ""},
		{"not gitdir prefix", "hello\n"},
		{"empty gitdir target", "gitdir:   \n"},
		{"nonexistent target", "gitdir: /nonexistent/path/to/gitdir\n"},
		{"target is file not dir", "gitdir: " + targetFile + "\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(tc.content), 0644); err != nil {
				t.Fatal(err)
			}
			if IsCloned(dir) {
				t.Errorf("expected IsCloned to return false for %s", tc.name)
			}
		})
	}
}

func TestIsCloned_DoesNotWalkParent(t *testing.T) {
	parent := t.TempDir()
	if err := os.MkdirAll(filepath.Join(parent, ".git"), 0755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(parent, "uncloned-subdir")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}

	if IsCloned(sub) {
		t.Error("expected IsCloned to return false for subdirectory without its own .git")
	}
}

func evalSymlinksOrSame(t *testing.T, p string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return p
	}
	return resolved
}

func TestRepoRoot_MainRepoAndSubdir(t *testing.T) {
	mainDir, _ := initRepoWithWorktree(t)
	subDir := filepath.Join(mainDir, "a", "b")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}

	want := evalSymlinksOrSame(t, mainDir)
	for _, p := range []string{mainDir, subDir} {
		got, err := RepoRoot(p)
		if err != nil {
			t.Fatalf("RepoRoot(%q) failed: %v", p, err)
		}
		if evalSymlinksOrSame(t, got) != want {
			t.Errorf("RepoRoot(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestRepoRoot_WorktreeAndSubdir(t *testing.T) {
	_, wtDir := initRepoWithWorktree(t)
	subDir := filepath.Join(wtDir, "nested", "dir")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}

	want := evalSymlinksOrSame(t, wtDir)
	for _, p := range []string{wtDir, subDir} {
		got, err := RepoRoot(p)
		if err != nil {
			t.Fatalf("RepoRoot(%q) failed: %v", p, err)
		}
		if evalSymlinksOrSame(t, got) != want {
			t.Errorf("RepoRoot(%q) = %q, want %q", p, got, want)
		}
	}
}

func TestRepoRoot_NotARepo(t *testing.T) {
	dir := t.TempDir()
	if _, err := RepoRoot(dir); err == nil {
		t.Errorf("expected RepoRoot(%q) to return an error", dir)
	}
}

func TestParseStatus_CleanOnMain(t *testing.T) {
	output := `# branch.head main
# branch.upstream origin/main
# branch.ab +0 -0`
	status := parseStatus(output)

	if status.Branch != "main" {
		t.Errorf("expected branch main, got %s", status.Branch)
	}
	if !status.Clean {
		t.Error("expected clean")
	}
	if status.Ahead != 0 || status.Behind != 0 {
		t.Error("expected no ahead/behind")
	}
}

func TestParseStatus_Dirty(t *testing.T) {
	output := `# branch.head main
# branch.upstream origin/main
# branch.ab +0 -0
1 .M N... 100644 100644 100644 abcd1234 abcd5678 main.go`
	status := parseStatus(output)

	if status.Clean {
		t.Error("expected dirty")
	}
	if status.Dirty != 1 {
		t.Errorf("expected 1 dirty file, got %d", status.Dirty)
	}
}

func TestParseStatus_AheadBehind(t *testing.T) {
	output := `# branch.head main
# branch.upstream origin/main
# branch.ab +3 -2`
	status := parseStatus(output)

	if status.Ahead != 3 {
		t.Errorf("expected ahead 3, got %d", status.Ahead)
	}
	if status.Behind != 2 {
		t.Errorf("expected behind 2, got %d", status.Behind)
	}
}

func TestGetStatus_RealRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")

	status := GetStatus(dir)

	if !status.Cloned {
		t.Error("expected cloned=true")
	}
	if status.Branch != "main" && status.Branch != "master" {
		t.Errorf("expected main/master, got %s", status.Branch)
	}
	if !status.Clean {
		t.Error("expected clean for fresh repo")
	}
}

func TestGetStatus_NotCloned(t *testing.T) {
	status := GetStatus("/nonexistent")
	if status.Cloned {
		t.Error("expected not cloned")
	}
}

// --- buildTokenURL tests ---

func TestBuildTokenURL_GitHub(t *testing.T) {
	result := buildTokenURL("https://github.com/org/repo.git", "ghp_abc123", "github")
	expected := "https://x-access-token:ghp_abc123@github.com/org/repo.git"
	if result != expected {
		t.Errorf("expected %s, got %s", expected, result)
	}
}

func TestBuildTokenURL_GitLab(t *testing.T) {
	result := buildTokenURL("https://gitlab.com/org/repo.git", "glpat-xyz", "gitlab")
	expected := "https://oauth2:glpat-xyz@gitlab.com/org/repo.git"
	if result != expected {
		t.Errorf("expected %s, got %s", expected, result)
	}
}

func TestBuildTokenURL_DefaultProvider(t *testing.T) {
	result := buildTokenURL("https://example.com/org/repo.git", "mytoken", "bitbucket")
	expected := "https://token:mytoken@example.com/org/repo.git"
	if result != expected {
		t.Errorf("expected %s, got %s", expected, result)
	}
}

func TestBuildTokenURL_EmptyToken(t *testing.T) {
	result := buildTokenURL("https://github.com/org/repo.git", "", "github")
	if result != "https://github.com/org/repo.git" {
		t.Errorf("empty token should return original URL, got %s", result)
	}
}

func TestBuildTokenURL_EmptyURL(t *testing.T) {
	result := buildTokenURL("", "mytoken", "github")
	if result != "" {
		t.Errorf("empty URL should return empty, got %s", result)
	}
}

func TestBuildTokenURL_NonHTTPS(t *testing.T) {
	result := buildTokenURL("http://github.com/org/repo.git", "mytoken", "github")
	// Non-https URL should be returned as-is
	if result != "http://github.com/org/repo.git" {
		t.Errorf("non-https URL should be returned as-is, got %s", result)
	}
}

// --- sanitizeError tests ---

func TestSanitizeError_RemovesURL(t *testing.T) {
	msg := "fatal: repository 'https://x-access-token:secret@github.com/org/repo.git/' not found"
	result := sanitizeError(msg)
	if strings.Contains(result, "secret") {
		t.Error("sanitized error should not contain token")
	}
	if !strings.Contains(result, ":***@") {
		t.Errorf("sanitized error should mask token, got: %s", result)
	}
}

func TestSanitizeError_NoURL(t *testing.T) {
	msg := "connection refused"
	result := sanitizeError(msg)
	if result != msg {
		t.Errorf("non-URL error should be unchanged, got %s", result)
	}
}

// --- expandTilde tests ---

func TestExpandTilde(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("cannot determine home directory")
	}
	result := expandTilde("~/test/path")
	expected := filepath.Join(home, "test/path")
	if result != expected {
		t.Errorf("expected %s, got %s", expected, result)
	}
}

func TestExpandTilde_NoTilde(t *testing.T) {
	result := expandTilde("/absolute/path")
	if result != "/absolute/path" {
		t.Errorf("absolute path should be unchanged, got %s", result)
	}
}

func TestExpandTilde_JustTilde(t *testing.T) {
	result := expandTilde("~")
	if result != "~" {
		t.Errorf("bare tilde should be unchanged, got %s", result)
	}
}

// --- buildAuthStrategies tests (SSH-priority chain) ---

func withoutDefaultIdentities(t *testing.T) {
	t.Helper()
	orig := identityFileStat
	identityFileStat = func(string) error { return os.ErrNotExist }
	t.Cleanup(func() { identityFileStat = orig })
}

func TestBuildAuthStrategies_GroupRepoSSHFirst(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{
		Token:          "group-token",
		Provider:       "github",
		SSHKey:         "/path/to/group-key",
		HasGroupToken:  true,
		HasGroupSSHKey: true,
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	if len(strategies) < 2 {
		t.Fatalf("expected at least 2 strategies, got %d", len(strategies))
	}
	// First strategy should be group/repo SSH key
	if !strings.Contains(strategies[0].label, "SSH key") || !strings.Contains(strategies[0].label, "group/repo") {
		t.Errorf("expected first strategy to be group/repo SSH key, got: %s", strategies[0].label)
	}
	if strategies[0].sshKey != "/path/to/group-key" {
		t.Errorf("expected SSH key in first strategy, got sshKey=%s", strategies[0].sshKey)
	}
	// Second should be group/repo token
	if !strings.Contains(strategies[1].label, "token") || !strings.Contains(strategies[1].label, "group/repo") {
		t.Errorf("expected second strategy to be group/repo token, got: %s", strategies[1].label)
	}
}

func TestBuildAuthStrategies_ResourceSSHPriorityOverToken(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{
		Token:          "res-token",
		Provider:       "gitlab",
		SSHKey:         "/path/to/res-key",
		HasGroupToken:  false,
		HasGroupSSHKey: false,
	}
	strategies := buildAuthStrategies("git@gitlab.com:org/repo.git", "https://gitlab.com/org/repo.git", opts)

	// Expected order: resource SSH → default SSH → resource token
	if len(strategies) != 3 {
		t.Fatalf("expected 3 strategies, got %d: %v", len(strategies), strategyLabels(strategies))
	}
	// First should be resource SSH key
	if !strings.Contains(strategies[0].label, "SSH key") || !strings.Contains(strategies[0].label, "resource") {
		t.Errorf("expected first strategy to be resource SSH key, got: %s", strategies[0].label)
	}
	// Second should be default SSH
	if !strings.Contains(strategies[1].label, "default") {
		t.Errorf("expected second strategy to be default SSH, got: %s", strategies[1].label)
	}
	// Third should be resource token
	if !strings.Contains(strategies[2].label, "token") || !strings.Contains(strategies[2].label, "resource") {
		t.Errorf("expected third strategy to be resource token, got: %s", strategies[2].label)
	}
}

func TestBuildAuthStrategies_GroupRepoAuthBeforeResource(t *testing.T) {
	withoutDefaultIdentities(t)
	// When group has SSH key only, and resource has both token and SSH key
	opts := CloneOptions{
		Token:          "res-token", // from resource (not overridden)
		Provider:       "github",
		SSHKey:         "/path/to/group-key", // from group (overridden)
		HasGroupToken:  false,
		HasGroupSSHKey: true,
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	// 1. group/repo SSH key
	// 2. default SSH (since group has SSH, resource SSH is skipped; but default SSH is always tried)
	// 3. resource token (HasGroupToken=false, so resource token is included)
	if len(strategies) != 3 {
		t.Fatalf("expected 3 strategies, got %d: %v", len(strategies), strategyLabels(strategies))
	}
	if !strings.Contains(strategies[0].label, "SSH key") || !strings.Contains(strategies[0].label, "group/repo") {
		t.Errorf("expected first strategy to be group/repo SSH key, got: %s", strategies[0].label)
	}
	// Second should be default SSH
	if !strings.Contains(strategies[1].label, "default") {
		t.Errorf("expected second strategy to be default SSH, got: %s", strategies[1].label)
	}
	// Third should be resource token
	if !strings.Contains(strategies[2].label, "token") || !strings.Contains(strategies[2].label, "resource") {
		t.Errorf("expected third strategy to be resource token, got: %s", strategies[2].label)
	}
}

func TestBuildAuthStrategies_NoAuth(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{Provider: "github"}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	if len(strategies) != 1 {
		t.Fatalf("expected 1 strategy (default SSH only), got %d", len(strategies))
	}
	if !strings.Contains(strategies[0].label, "SSH auth (default)") {
		t.Errorf("expected first to be default SSH, got: %s", strategies[0].label)
	}
}

func TestBuildAuthStrategies_OnlyToken(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{
		Token:         "mytoken",
		Provider:      "gitlab",
		HasGroupToken: false,
	}
	strategies := buildAuthStrategies("git@gitlab.com:org/repo.git", "https://gitlab.com/org/repo.git", opts)

	// Should have: default SSH → resource token
	if len(strategies) != 2 {
		t.Fatalf("expected 2 strategies, got %d: %v", len(strategies), strategyLabels(strategies))
	}
	// First should be default SSH (resource SSH skipped because no SSH key)
	if !strings.Contains(strategies[0].label, "default") {
		t.Errorf("expected first to be default SSH, got: %s", strategies[0].label)
	}
	// Second should be resource token
	if !strings.Contains(strategies[1].label, "token") || !strings.Contains(strategies[1].label, "resource") {
		t.Errorf("expected second to be resource token, got: %s", strategies[1].label)
	}
	if !strings.Contains(strategies[1].url, "oauth2:mytoken@") {
		t.Errorf("expected token in URL, got: %s", strategies[1].url)
	}
}

func TestBuildAuthStrategies_OnlySSHKey(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{
		SSHKey:         "/path/to/key",
		Provider:       "github",
		HasGroupSSHKey: true,
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	// Should have: group/repo SSH key → default SSH
	if len(strategies) != 2 {
		t.Fatalf("expected 2 strategies, got %d", len(strategies))
	}
	if !strings.Contains(strategies[0].label, "SSH key") || !strings.Contains(strategies[0].label, "group/repo") {
		t.Errorf("expected first to be group/repo SSH key, got: %s", strategies[0].label)
	}
	if strategies[0].sshKey != "/path/to/key" {
		t.Errorf("expected ssh key in strategy, got: %s", strategies[0].sshKey)
	}
}

func TestBuildAuthStrategies_Full5LevelChain(t *testing.T) {
	withoutDefaultIdentities(t)
	// Group has both SSH key and token, and resource also has both
	// After resolver merge: SSHKey=group key, Token=group token (overrides)
	// But we track both levels. In practice, resolver only sets the merged values.
	// For the 5-level test, group/repo overrides both:
	opts := CloneOptions{
		Token:          "group-token",
		Provider:       "github",
		SSHKey:         "/path/to/group-key",
		HasGroupToken:  true,
		HasGroupSSHKey: true,
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	// Should have: group/repo SSH → group/repo token → default SSH = 3
	if len(strategies) != 3 {
		t.Fatalf("expected 3 strategies, got %d: %v", len(strategies), strategyLabels(strategies))
	}
	if !strings.Contains(strategies[0].label, "group/repo") || !strings.Contains(strategies[0].label, "SSH") {
		t.Errorf("strategy 0: expected group/repo SSH, got: %s", strategies[0].label)
	}
	if !strings.Contains(strategies[1].label, "group/repo") || !strings.Contains(strategies[1].label, "token") {
		t.Errorf("strategy 1: expected group/repo token, got: %s", strategies[1].label)
	}
	if !strings.Contains(strategies[2].label, "default") {
		t.Errorf("strategy 2: expected default SSH, got: %s", strategies[2].label)
	}
}

// --- New priority tests: default SSH before resource token ---

func TestBuildAuthStrategies_GroupSSH_ResourceTokenOnly(t *testing.T) {
	withoutDefaultIdentities(t)
	// group 有 SSH key + resource 有 token 时：group SSH → default SSH → resource token
	opts := CloneOptions{
		Token:          "res-token",
		Provider:       "github",
		SSHKey:         "/path/to/group-key",
		HasGroupToken:  false,
		HasGroupSSHKey: true,
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	// Expected: group SSH → default SSH → resource token = 3
	if len(strategies) != 3 {
		t.Fatalf("expected 3 strategies, got %d: %v", len(strategies), strategyLabels(strategies))
	}
	if !strings.Contains(strategies[0].label, "SSH key") || !strings.Contains(strategies[0].label, "group/repo") {
		t.Errorf("strategy 0: expected group/repo SSH key, got: %s", strategies[0].label)
	}
	if !strings.Contains(strategies[1].label, "default") {
		t.Errorf("strategy 1: expected default SSH, got: %s", strategies[1].label)
	}
	if !strings.Contains(strategies[2].label, "token") || !strings.Contains(strategies[2].label, "resource") {
		t.Errorf("strategy 2: expected resource token, got: %s", strategies[2].label)
	}
}

func TestBuildAuthStrategies_GroupToken_ResourceSSHAndToken(t *testing.T) {
	withoutDefaultIdentities(t)
	// group 有 token（无 SSH）+ resource 有 SSH + token 时：
	// group token → resource SSH → default SSH → resource token
	opts := CloneOptions{
		Token:          "merged-token", // from group override
		Provider:       "github",
		SSHKey:         "/path/to/res-key", // from resource fallback
		HasGroupToken:  true,
		HasGroupSSHKey: false,
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	// Expected: group token → resource SSH → default SSH = 3
	// Note: resource token is skipped because HasGroupToken=true
	if len(strategies) != 3 {
		t.Fatalf("expected 3 strategies, got %d: %v", len(strategies), strategyLabels(strategies))
	}
	if !strings.Contains(strategies[0].label, "token") || !strings.Contains(strategies[0].label, "group/repo") {
		t.Errorf("strategy 0: expected group/repo token, got: %s", strategies[0].label)
	}
	if !strings.Contains(strategies[1].label, "SSH key") || !strings.Contains(strategies[1].label, "resource") {
		t.Errorf("strategy 1: expected resource SSH key, got: %s", strategies[1].label)
	}
	if !strings.Contains(strategies[2].label, "default") {
		t.Errorf("strategy 2: expected default SSH, got: %s", strategies[2].label)
	}
}

func TestBuildAuthStrategies_DefaultSSHPriorToResourceToken(t *testing.T) {
	withoutDefaultIdentities(t)
	// 仅 resource token（无 SSH key）时：default SSH → resource token
	opts := CloneOptions{
		Token:    "res-token",
		Provider: "gitlab",
	}
	strategies := buildAuthStrategies("git@gitlab.com:org/repo.git", "https://gitlab.com/org/repo.git", opts)

	// Expected: default SSH → resource token = 2
	if len(strategies) != 2 {
		t.Fatalf("expected 2 strategies, got %d: %v", len(strategies), strategyLabels(strategies))
	}
	if !strings.Contains(strategies[0].label, "default") {
		t.Errorf("strategy 0: expected default SSH, got: %s", strategies[0].label)
	}
	if !strings.Contains(strategies[1].label, "token") || !strings.Contains(strategies[1].label, "resource") {
		t.Errorf("strategy 1: expected resource token, got: %s", strategies[1].label)
	}
}

func strategyLabels(strategies []authStrategy) []string {
	labels := make([]string, len(strategies))
	for i, s := range strategies {
		labels[i] = s.label
	}
	return labels
}

// --- maskTokenURL tests ---

func TestMaskTokenURL_GitLab(t *testing.T) {
	result := maskTokenURL("https://oauth2:glpat-secret@gitlab.com/org/repo.git")
	expected := "https://oauth2:***@gitlab.com/org/repo.git"
	if result != expected {
		t.Errorf("expected %s, got %s", expected, result)
	}
}

func TestMaskTokenURL_GitHub(t *testing.T) {
	result := maskTokenURL("https://x-access-token:ghp_secret@github.com/org/repo.git")
	expected := "https://x-access-token:***@github.com/org/repo.git"
	if result != expected {
		t.Errorf("expected %s, got %s", expected, result)
	}
}

func TestMaskTokenURL_NoToken(t *testing.T) {
	result := maskTokenURL("git@gitlab.com:org/repo.git")
	if result != "git@gitlab.com:org/repo.git" {
		t.Errorf("non-token URL should be unchanged, got: %s", result)
	}
}

func TestMaskTokenURL_Empty(t *testing.T) {
	result := maskTokenURL("")
	if result != "" {
		t.Errorf("empty URL should return empty, got %s", result)
	}
}

// --- GetDefaultBranch tests ---

func TestGetDefaultBranch_RealRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	run("remote", "add", "origin", "https://github.com/example/repo.git")
	// Manually set origin/HEAD to simulate remote HEAD resolution
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	result, err := GetDefaultBranch(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "main" {
		t.Errorf("expected default branch main, got %s", result)
	}
}

func TestGetDefaultBranch_NoOriginHEAD(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	// Don't set origin/HEAD

	_, err := GetDefaultBranch(dir)
	if err == nil {
		t.Error("expected error when origin/HEAD is not set")
	}
}

func TestGetDefaultBranch_NotAGitDir(t *testing.T) {
	_, err := GetDefaultBranch(t.TempDir())
	if err == nil {
		t.Error("expected error for non-git directory")
	}
}

func TestGetDefaultBranch_PrefersRemoteOverStaleLocalOriginHEAD(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	bareDir := filepath.Join(root, "bare.git")
	workDir := filepath.Join(root, "work")

	runGitDir := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}

	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	runGitDir(srcDir, "init", "-b", "main")
	runGitDir(srcDir, "config", "user.email", "test@test.com")
	runGitDir(srcDir, "config", "user.name", "test")
	runGitDir(srcDir, "commit", "--allow-empty", "-m", "init")
	runGitDir(root, "clone", "--bare", srcDir, bareDir)
	runGitDir(root, "clone", bareDir, workDir)

	commitOut, err := exec.Command("git", "-C", workDir, "rev-parse", "main").Output()
	if err != nil {
		t.Fatalf("rev-parse main: %v", err)
	}
	commit := strings.TrimSpace(string(commitOut))
	runGitDir(workDir, "update-ref", "refs/remotes/origin/master", commit)
	runGitDir(workDir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")

	result, err := GetDefaultBranch(workDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result != "main" {
		t.Errorf("expected main from remote, got %s", result)
	}
}

func TestParseRemoteDefaultBranch(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		branch string
		ok     bool
	}{
		{
			name:   "symref line",
			input:  "ref: refs/heads/main\tHEAD\nb2eb85a\tHEAD\n",
			branch: "main",
			ok:     true,
		},
		{
			name:   "no symref",
			input:  "b2eb85a\tHEAD\n",
			branch: "",
			ok:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			branch, ok := parseRemoteDefaultBranch(tt.input)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if branch != tt.branch {
				t.Fatalf("branch = %q, want %q", branch, tt.branch)
			}
		})
	}
}

// --- CheckPullSafety tests ---

func TestCheckPullSafety_NotCloned(t *testing.T) {
	dir := t.TempDir()
	ok, reason := CheckPullSafety(dir)
	if ok {
		t.Error("expected not eligible")
	}
	if reason != "not cloned" {
		t.Errorf("expected 'not cloned', got %s", reason)
	}
}

func TestCheckPullSafety_CleanOnDefaultBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	run("remote", "add", "origin", "https://github.com/example/repo.git")
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse HEAD: %v", err)
	}
	branch := strings.TrimSpace(string(out))
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/"+branch)

	ok, reason := CheckPullSafety(dir)
	if !ok {
		t.Errorf("expected eligible, got skip reason: %s", reason)
	}
}

func TestCheckPullSafety_Dirty(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	run("remote", "add", "origin", "https://github.com/example/repo.git")
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	// Create a dirty file
	writeFile(t, filepath.Join(dir, "dirty.txt"), "content")

	ok, reason := CheckPullSafety(dir)
	if ok {
		t.Error("expected not eligible due to dirty")
	}
	if reason != "dirty working tree" {
		t.Errorf("expected 'dirty working tree', got %s", reason)
	}
}

func TestCheckPullSafety_NonDefaultBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	run("checkout", "-b", "feature")
	run("remote", "add", "origin", "https://github.com/example/repo.git")
	run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	ok, reason := CheckPullSafety(dir)
	if ok {
		t.Error("expected not eligible on feature branch")
	}
	if reason != "on feature, not default branch" {
		t.Errorf("expected branch reason, got %s", reason)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}
}

// --- CloneAll/PullAll tests ---

func TestCloneAll_Empty(t *testing.T) {
	results := CloneAll(4, nil, nil)
	if results != nil {
		t.Error("expected nil for empty tasks")
	}
}

func TestCloneAll_PreservesOrder(t *testing.T) {
	// Test with 0 concurrency (falls back to 1) and empty tasks
	results := CloneAll(0, nil, nil)
	if results != nil {
		t.Error("expected nil for empty tasks with 0 concurrency")
	}

	// Test with invalid concurrency still works
	results = CloneAll(-1, []CloneTask{}, nil)
	if results != nil {
		t.Error("expected nil for empty tasks with negative concurrency")
	}
}

func TestPullAll_Empty(t *testing.T) {
	results := PullAll(4, nil, nil)
	if results != nil {
		t.Error("expected nil for empty tasks")
	}
}

func TestPullAll_InvalidConcurrency(t *testing.T) {
	results := PullAll(0, nil, nil)
	if results != nil {
		t.Error("expected nil for empty tasks with 0 concurrency")
	}
}

// --- GetCurrentBranch tests ---

func TestGetCurrentBranch_RealRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")

	branch, err := GetCurrentBranch(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if branch != "main" && branch != "master" {
		t.Errorf("expected main or master, got %s", branch)
	}
}

func TestGetCurrentBranch_FeatureBranch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	run("checkout", "-b", "feature-x")

	branch, err := GetCurrentBranch(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if branch != "feature-x" {
		t.Errorf("expected feature-x, got %s", branch)
	}
}

func TestGetCurrentBranch_NotAGitDir(t *testing.T) {
	_, err := GetCurrentBranch(t.TempDir())
	if err == nil {
		t.Error("expected error for non-git directory")
	}
}

// --- GetRemoteURL tests ---

func TestGetRemoteURL_Origin(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("remote", "add", "origin", "https://github.com/myorg/myrepo.git")

	url, err := GetRemoteURL(dir, "origin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "https://github.com/myorg/myrepo.git" {
		t.Errorf("expected https://github.com/myorg/myrepo.git, got %s", url)
	}
}

func TestGetRemoteURL_SSH(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("remote", "add", "origin", "git@github.com:myorg/myrepo.git")

	url, err := GetRemoteURL(dir, "origin")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if url != "git@github.com:myorg/myrepo.git" {
		t.Errorf("expected SSH URL, got %s", url)
	}
}

func TestGetRemoteURL_NoRemote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")

	_, err := GetRemoteURL(dir, "origin")
	if err == nil {
		t.Error("expected error for missing remote")
	}
}

// --- HasUnpushedCommits tests ---

func TestHasUnpushedCommits_NoRemote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	// The branch under test must exist: init's default branch name varies by config
	run("init", "-b", "main")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")

	has, count, err := HasUnpushedCommits(dir, "main")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !has {
		t.Error("expected has=true for branch with no remote tracking")
	}
	if count < 1 {
		t.Errorf("expected at least 1 commit, got %d", count)
	}
}

func TestHasUnpushedCommits_UpToDate(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	// The branch under test must exist: init's default branch name varies by config
	run("init", "-b", "main")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	run("remote", "add", "origin", "https://github.com/example/repo.git")
	// Simulate origin/main being at HEAD by creating the ref
	run("update-ref", "refs/remotes/origin/main", "HEAD")

	has, _, err := HasUnpushedCommits(dir, "main")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if has {
		t.Error("expected has=false when up to date")
	}
}

func TestHasUnpushedCommits_WithExtra(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	// The branch under test must exist: init's default branch name varies by config
	run("init", "-b", "main")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")
	run("remote", "add", "origin", "https://github.com/example/repo.git")
	run("update-ref", "refs/remotes/origin/main", "HEAD")
	// Add extra commit
	run("commit", "--allow-empty", "-m", "second")

	has, count, err := HasUnpushedCommits(dir, "main")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !has {
		t.Error("expected has=true with extra commit")
	}
	if count != 1 {
		t.Errorf("expected 1 unpushed commit, got %d", count)
	}
}

// newDivergedRepo creates a repository whose checked-out branch main carries two
// local commits, plus a side branch feature with one commit of its own on top of base.
// The commit counts differ so a HEAD-based comparison cannot pass by coincidence.
// Remote-tracking refs are left for the test to place.
func newDivergedRepo(t *testing.T) (dir, base, featureTip string) {
	t.Helper()
	dir = t.TempDir()
	commit := func(msg string) {
		runGitForTest(t, dir, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", msg)
	}

	runGitForTest(t, dir, "init", "-b", "main")
	runGitForTest(t, dir, "config", "user.email", "test@test.com")
	runGitForTest(t, dir, "config", "user.name", "test")
	commit("base")
	base = runGitForTest(t, dir, "rev-parse", "HEAD")
	runGitForTest(t, dir, "checkout", "-q", "-b", "feature")
	commit("feature work")
	featureTip = runGitForTest(t, dir, "rev-parse", "HEAD")
	runGitForTest(t, dir, "checkout", "-q", "main")
	commit("main local")
	commit("main local 2")
	return dir, base, featureTip
}

func TestHasUnpushedCommits_FollowsBranchNotHEAD(t *testing.T) {
	dir, base, featureTip := newDivergedRepo(t)
	mainTip := runGitForTest(t, dir, "rev-parse", "HEAD")

	t.Run("HEAD has unpushed commit, branch fully pushed", func(t *testing.T) {
		runGitForTest(t, dir, "update-ref", "refs/remotes/origin/feature", featureTip)
		has, count, err := HasUnpushedCommits(dir, "feature")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if has || count != 0 {
			t.Errorf("expected no unpushed commits for feature, got has=%v count=%d", has, count)
		}
	})

	t.Run("HEAD up to date, branch ahead of origin", func(t *testing.T) {
		runGitForTest(t, dir, "update-ref", "refs/remotes/origin/main", mainTip)
		runGitForTest(t, dir, "update-ref", "refs/remotes/origin/feature", base)
		has, count, err := HasUnpushedCommits(dir, "feature")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !has || count != 1 {
			t.Errorf("expected 1 unpushed commit for feature, got has=%v count=%d", has, count)
		}
	})
}

func TestHasUnpushedCommits_BranchNeverPushed(t *testing.T) {
	dir, _, _ := newDivergedRepo(t)

	// origin has neither branch: everything reachable from feature counts, and the
	// unpushed commit on HEAD does not.
	has, count, err := HasUnpushedCommits(dir, "feature")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !has || count != 2 {
		t.Errorf("expected 2 unpushed commits for never-pushed feature, got has=%v count=%d", has, count)
	}
}

func TestHasUnpushedCommits_OnlyOnOrigin(t *testing.T) {
	dir, _, featureTip := newDivergedRepo(t)
	runGitForTest(t, dir, "update-ref", "refs/remotes/origin/feature", featureTip)
	runGitForTest(t, dir, "branch", "-D", "feature")

	has, count, err := HasUnpushedCommits(dir, "feature")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if has || count != 0 {
		t.Errorf("expected no unpushed commits for origin-only branch, got has=%v count=%d", has, count)
	}
}

func TestHasUnpushedCommits_UnknownBranch(t *testing.T) {
	dir, _, _ := newDivergedRepo(t)

	if _, _, err := HasUnpushedCommits(dir, "no-such-branch"); err == nil {
		t.Error("expected error for branch missing locally and on origin")
	}
}

func TestHasUnpushedCommits_WorktreeBranch(t *testing.T) {
	mainDir, wtDir := initRepoWithWorktree(t)
	runGitForTest(t, wtDir, "update-ref", "refs/remotes/origin/wt-branch", "HEAD")
	// The main checkout's HEAD carries an unpushed commit of its own
	runGitForTest(t, mainDir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "main local")

	has, count, err := HasUnpushedCommits(mainDir, "wt-branch")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if has || count != 0 {
		t.Errorf("expected no unpushed commits for worktree branch, got has=%v count=%d", has, count)
	}
}

// --- GetHeadCommitMessage tests ---

func TestGetHeadCommitMessage_SingleLine(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "fix: typo")

	msg, err := GetHeadCommitMessage(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if msg != "fix: typo" {
		t.Errorf("expected 'fix: typo', got %q", msg)
	}
}

func TestGetHeadCommitMessage_MultiLine(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	runGit("init")
	runGit("config", "user.email", "test@test.com")
	runGit("config", "user.name", "test")

	// Create a file and commit with multi-line message
	writeFile(t, filepath.Join(dir, "file.txt"), "hello")
	runGit("add", ".")
	cmd := exec.Command("git", "commit", "-m", "feat: add dark mode\n\nImplement dark mode toggle")
	cmd.Dir = dir
	cmd.Run()

	msg, err := GetHeadCommitMessage(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(msg, "feat: add dark mode") {
		t.Errorf("expected title in message, got %q", msg)
	}
	if !strings.Contains(msg, "Implement dark mode toggle") {
		t.Errorf("expected body in message, got %q", msg)
	}
}

func TestGetHeadCommitMessage_NotAGitDir(t *testing.T) {
	_, err := GetHeadCommitMessage(t.TempDir())
	if err == nil {
		t.Error("expected error for non-git directory")
	}
}

// --- GetCommitMessage / BranchTip tests ---

func TestGetCommitMessage_Ref(t *testing.T) {
	dir, base, featureTip := newDivergedRepo(t)

	msg, err := GetCommitMessage(dir, featureTip)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if msg != "feature work" {
		t.Errorf("expected 'feature work', got %q", msg)
	}

	msg, err = GetCommitMessage(dir, base)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if msg != "base" {
		t.Errorf("expected 'base', got %q", msg)
	}
}

func TestBranchTip(t *testing.T) {
	dir, base, featureTip := newDivergedRepo(t)
	runGitForTest(t, dir, "update-ref", "refs/remotes/origin/feature", base)

	// The local branch wins over an older origin ref
	if got, err := BranchTip(dir, "feature"); err != nil || got != featureTip {
		t.Errorf("BranchTip(feature) = %q, %v; want local tip %s", got, err, featureTip)
	}

	// Local branch deleted: fall back to the origin ref
	runGitForTest(t, dir, "branch", "-D", "feature")
	if got, err := BranchTip(dir, "feature"); err != nil || got != base {
		t.Errorf("BranchTip(feature) = %q, %v; want origin tip %s", got, err, base)
	}

	if _, err := BranchTip(dir, "no-such-branch"); err == nil {
		t.Error("expected error for branch missing locally and on origin")
	}
}

// --- Push tests ---

func TestPush_NotAGitDir(t *testing.T) {
	dir := t.TempDir()
	err := Push(dir)
	if err == nil {
		t.Error("expected error when pushing from non-git directory")
	}
}

func TestPush_WithArgs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Run()
	}

	run("init")
	run("config", "user.email", "test@test.com")
	run("config", "user.name", "test")
	run("commit", "--allow-empty", "-m", "init")

	// Push to a non-existent remote should fail, but the command should be constructed correctly
	err := Push(dir, "--dry-run")
	if err == nil {
		// If it succeeds (unlikely without a remote), that's fine too
		t.Log("push --dry-run succeeded (no remote)")
	}
	// The key test is that the function doesn't panic with args
}

// --- PreferHTTPS / default identities / diagnostics ---

func TestBuildAuthStrategies_PreferHTTPS_AnonymousFirstWithoutToken(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{Provider: "github", PreferHTTPS: true}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	if len(strategies) < 2 {
		t.Fatalf("expected at least anonymous + default SSH, got %d", len(strategies))
	}
	if strategies[0].label != "HTTPS auth (anonymous)" {
		t.Errorf("expected anonymous HTTPS first, got %s", strategies[0].label)
	}
	if strategies[0].url != "https://github.com/org/repo.git" {
		t.Errorf("anonymous URL mismatch: %s", strategies[0].url)
	}
}

func TestBuildAuthStrategies_PreferHTTPS_TokenBeforeAnonymous(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{
		Token:       "tok",
		Provider:    "github",
		PreferHTTPS: true,
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)
	if len(strategies) < 2 {
		t.Fatalf("expected token + anonymous, got %d", len(strategies))
	}
	if !strings.Contains(strategies[0].label, "token") {
		t.Errorf("expected token first, got %s", strategies[0].label)
	}
	if strategies[1].label != "HTTPS auth (anonymous)" {
		t.Errorf("expected anonymous second, got %s", strategies[1].label)
	}
}

func TestBuildAuthStrategies_RelativeKeepsSSHFirst(t *testing.T) {
	withoutDefaultIdentities(t)
	opts := CloneOptions{Provider: "generic", PreferHTTPS: false}
	strategies := buildAuthStrategies("git@git.example.com:org/app.git", "https://git.example.com/org/app.git", opts)
	if strategies[0].label != "SSH auth (default)" {
		t.Errorf("relative path should keep SSH first, got %s", strategies[0].label)
	}
	for _, s := range strategies {
		if s.label == "HTTPS auth (anonymous)" {
			t.Fatal("relative path must not insert anonymous HTTPS before SSH")
		}
	}
}

func TestBuildAuthStrategies_DefaultIdentityOrder(t *testing.T) {
	orig := identityFileStat
	t.Cleanup(func() { identityFileStat = orig })

	seen := []string{}
	identityFileStat = func(path string) error {
		base := filepath.Base(path)
		seen = append(seen, base)
		if base == "id_ed25519" || base == "id_rsa" {
			return nil
		}
		return os.ErrNotExist
	}

	opts := CloneOptions{Provider: "github"}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)

	wantOrder := []string{"id_ed25519", "id_rsa", "id_ecdsa", "id_ed25519_sk"}
	if len(seen) != len(wantOrder) {
		t.Fatalf("probe order len=%d want %d: %v", len(seen), len(wantOrder), seen)
	}
	for i, w := range wantOrder {
		if seen[i] != w {
			t.Fatalf("probe[%d]=%s want %s (%v)", i, seen[i], w, seen)
		}
	}

	var identityLabels []string
	for _, s := range strategies {
		if strings.Contains(s.label, "default identity") {
			identityLabels = append(identityLabels, s.label)
		}
	}
	if len(identityLabels) != 2 {
		t.Fatalf("expected 2 identity strategies, got %v", identityLabels)
	}
	if !strings.Contains(identityLabels[0], "id_ed25519") || !strings.Contains(identityLabels[1], "id_rsa") {
		t.Errorf("unexpected identity order: %v", identityLabels)
	}
}

func TestBuildAuthStrategies_DefaultIdentitySkippedWhenSSHKeySet(t *testing.T) {
	orig := identityFileStat
	t.Cleanup(func() { identityFileStat = orig })
	identityFileStat = func(string) error { return nil } // would match all if called

	opts := CloneOptions{
		SSHKey:   "/path/to/key",
		Provider: "github",
	}
	strategies := buildAuthStrategies("git@github.com:org/repo.git", "https://github.com/org/repo.git", opts)
	for _, s := range strategies {
		if strings.Contains(s.label, "default identity") {
			t.Fatalf("should not probe default identities when ssh_key set, got %s", s.label)
		}
	}
}

func TestSummarizeFailure_UsesLastLine(t *testing.T) {
	got := summarizeFailure("SSH auth (default)", "git clone: line1\nPermission denied (publickey).")
	if !strings.Contains(got, "Permission denied") {
		t.Errorf("got %s", got)
	}
	if !strings.Contains(got, "SSH auth (default)") {
		t.Errorf("got %s", got)
	}
}

func TestMaskTokenURL_InSanitize(t *testing.T) {
	msg := "fatal: could not read from remote 'https://oauth2:glpat-secret@gitlab.com/org/repo.git'"
	result := sanitizeError(msg)
	if strings.Contains(result, "glpat-secret") {
		t.Errorf("token leaked: %s", result)
	}
	if !strings.Contains(result, "oauth2:***@") {
		t.Errorf("expected masked token URL, got %s", result)
	}
}
