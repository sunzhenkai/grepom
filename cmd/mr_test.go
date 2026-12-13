package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gitpkg "github.com/wii/grepom/git"
	"github.com/wii/grepom/mergerequest"
)

func TestExtractHost(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		expected string
	}{
		// HTTPS with oauth2 token
		{"HTTPS with oauth2 token", "https://oauth2:glpat-xxx@gitlab.company.com/myorg/repo.git", "gitlab.company.com"},
		// HTTPS with username:password
		{"HTTPS with username:password", "https://user:pass@host.example.com/org/repo.git", "host.example.com"},
		// HTTPS with username only (token)
		{"HTTPS with username only", "https://token@github.com/user/repo.git", "github.com"},
		// HTTPS without userinfo (backward compat)
		{"HTTPS without userinfo", "https://gitlab.com/myorg/repo.git", "gitlab.com"},
		// HTTP without userinfo
		{"HTTP without userinfo", "http://gitlab.company.com:8080/org/repo.git", "gitlab.company.com:8080"},
		// HTTPS without userinfo, no path
		{"HTTPS no path", "https://github.com", "github.com"},
		// SSH via ssh:// with username
		{"ssh:// with username", "ssh://git@gitlab.company.com:2222/org/repo.git", "gitlab.company.com:2222"},
		// SSH via ssh:// without username
		{"ssh:// without username", "ssh://gitlab.company.com/org/repo.git", "gitlab.company.com"},
		// SCP style git@host:path
		{"git@ SCP style", "git@github.com:user/repo.git", "github.com"},
		// SCP style self-hosted git@
		{"git@ self-hosted SCP", "git@gitlab.mycompany.com:org/repo.git", "gitlab.mycompany.com"},
		// HTTPS with @ in path (not userinfo) - @ comes after first /
		{"HTTPS @ in path (not userinfo)", "https://example.com/org/repo@v1.git", "example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractHost(tt.url)
			if got != tt.expected {
				t.Errorf("extractHost(%q) = %q, want %q", tt.url, got, tt.expected)
			}
		})
	}
}

// --- detectProvider Codeup 用例 ---

// writeTempConfig 在临时目录写入 .grepom.yml 并返回路径。
func writeTempConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := dir + "/.grepom.yml"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDetectProvider_CodeupFromConfig(t *testing.T) {
	t.Setenv("CODEUP_TOKEN_TEST", "tok-abc")
	cfgPath := writeTempConfig(t, `
base: ~/projects
resources:
  my-codeup:
    provider: codeup
    url: codeup.aliyun.com
    token: ${CODEUP_TOKEN_TEST}
    organization_id: "org-999"
`)

	old := configFile
	configFile = cfgPath
	t.Cleanup(func() { configFile = old })

	provider, serverURL, token, orgID, err := detectProvider("https://codeup.aliyun.com/wii/solo/grepom.git")
	if err != nil {
		t.Fatalf("detectProvider: %v", err)
	}
	if provider != "codeup" {
		t.Errorf("provider = %q", provider)
	}
	if serverURL != "https://codeup.aliyun.com" {
		t.Errorf("serverURL = %q", serverURL)
	}
	if token != "tok-abc" {
		t.Errorf("token = %q", token)
	}
	if orgID != "org-999" {
		t.Errorf("organizationID = %q, want org-999", orgID)
	}
}

func TestDetectProvider_CodeupKnownDomainEnvToken(t *testing.T) {
	// 无 config 命中（configFile 指向不存在的路径时 tryLoadConfig 失败，走知名域名分支）
	t.Setenv("GREPOM_CODEUP_TOKEN", "tok-env")

	old := configFile
	configFile = t.TempDir() + "/nonexistent.yml"
	t.Cleanup(func() { configFile = old })

	// 知名域名分支：token 来自环境变量，organizationID 为空
	provider, _, token, orgID, err := detectProvider("https://codeup.aliyun.com/wii/solo/grepom.git")
	if err != nil {
		t.Fatalf("detectProvider: %v", err)
	}
	if provider != "codeup" {
		t.Errorf("provider = %q", provider)
	}
	if token != "tok-env" {
		t.Errorf("token = %q, want tok-env (GREPOM_CODEUP_TOKEN)", token)
	}
	if orgID != "" {
		t.Errorf("organizationID = %q, want empty (no config resource)", orgID)
	}
}

func TestDetectProvider_CodeupMissingOrgIDMessage(t *testing.T) {
	// 命中 config 中 codeup resource 但无 organization_id：config.Load 校验即报错
	cfgPath := writeTempConfig(t, `
resources:
  my-codeup:
    provider: codeup
    url: codeup.aliyun.com
    token: plain-tok
`)

	old := configFile
	configFile = cfgPath
	t.Cleanup(func() { configFile = old })

	// tryLoadConfig 失败（config 校验强制要求 organization_id），回落知名域名分支
	provider, _, _, orgID, err := detectProvider("https://codeup.aliyun.com/wii/solo/grepom.git")
	if err != nil {
		t.Fatalf("detectProvider: %v", err)
	}
	if provider != "codeup" {
		t.Errorf("provider = %q", provider)
	}
	if orgID != "" {
		t.Errorf("organizationID = %q, want empty", orgID)
	}
}

// --- runMR：源分支与当前 HEAD 解耦 ---

// fakeMRProvider 记录创建请求而不访问远端 API。
type fakeMRProvider struct {
	calls []mergerequest.CreateMergeRequestParams
}

func (p *fakeMRProvider) CreateMergeRequest(_ context.Context, params mergerequest.CreateMergeRequestParams) (*mergerequest.MergeRequest, error) {
	p.calls = append(p.calls, params)
	return &mergerequest.MergeRequest{
		Number:       1,
		Title:        params.Title,
		Description:  params.Description,
		URL:          "https://gitlab.example.com/org/repo/-/merge_requests/1",
		SourceBranch: params.SourceBranch,
		TargetBranch: params.TargetBranch,
	}, nil
}

func (p *fakeMRProvider) BuildWebURL(mergerequest.WebURLParams) string { return "" }

// useFakeGitLabProvider 把 gitlab provider 换成 fake，并写入把 originURL（本地 bare 仓路径）
// 声明为 gitlab resource 的 .grepom.yml，让 detectProvider 命中配置而无需网络。
// 须在 chdirTemp 之后调用（chdirTemp 会清空 configFile）。
func useFakeGitLabProvider(t *testing.T, originURL string) *fakeMRProvider {
	t.Helper()
	fake := &fakeMRProvider{}
	mergerequest.Register("gitlab", func() mergerequest.MergeRequestProvider { return fake })
	t.Cleanup(func() {
		mergerequest.Register("gitlab", func() mergerequest.MergeRequestProvider { return &mergerequest.GitLabMRProvider{} })
	})

	oldConfigFile := configFile
	configFile = writeTempConfig(t, fmt.Sprintf(`
base: .
resources:
  test-origin:
    provider: gitlab
    url: %s
    token: test-token
`, originURL))
	t.Cleanup(func() { configFile = oldConfigFile })
	return fake
}

// setMRFlags 设置 mr 命令标志并在测试结束后恢复。
func setMRFlags(t *testing.T, from, to, title, body string) {
	t.Helper()
	oldFrom, oldTo, oldTitle, oldBody := mrFrom, mrTo, mrTitle, mrBody
	oldBodyFile, oldDraft, oldWeb := mrBodyFile, mrDraft, mrWeb
	mrFrom, mrTo, mrTitle, mrBody, mrBodyFile, mrDraft, mrWeb = from, to, title, body, "", false, false
	t.Cleanup(func() {
		mrFrom, mrTo, mrTitle, mrBody, mrBodyFile, mrDraft, mrWeb = oldFrom, oldTo, oldTitle, oldBody, oldBodyFile, oldDraft, oldWeb
	})
}

// usePipeStdin 把 stdin 换成管道，让 isTerminal() 稳定返回 false
// （/dev/null 是字符设备，会被当成终端）。
func usePipeStdin(t *testing.T) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = old
		w.Close()
		r.Close()
	})
}

func TestRunMR_FromBranchFollowsSourceNotHEAD(t *testing.T) {
	bareDir, mainDir, wtDir := setupBareMainAndWorktree(t, true)
	usePipeStdin(t)
	chdirTemp(t, mainDir)
	fake := useFakeGitLabProvider(t, bareDir)

	// 源分支检出在 linked worktree 且已全部推送
	commitFile(t, wtDir, "feature.txt", "feature work\n", "feat: add feature\n\nfeature body")
	runGitCmd(t, wtDir, "push", "origin", "wt-branch")
	// 主仓当前 HEAD 另有一个未推送的提交
	commitFile(t, mainDir, "main.txt", "main work\n", "chore: main local commit")

	setMRFlags(t, "wt-branch", "main", "", "")
	if err := runMR(mrCmd, nil); err != nil {
		t.Fatalf("runMR --from wt-branch: %v", err)
	}
	if len(fake.calls) != 1 {
		t.Fatalf("expected 1 create call, got %d", len(fake.calls))
	}
	got := fake.calls[0]
	if got.SourceBranch != "wt-branch" || got.TargetBranch != "main" {
		t.Errorf("source/target = %s/%s, want wt-branch/main", got.SourceBranch, got.TargetBranch)
	}
	if got.Title != "feat: add feature" || got.Description != "feature body" {
		t.Errorf("title/body = %q/%q, want from the source branch tip commit", got.Title, got.Description)
	}
}

func TestRunMR_InLinkedWorktree(t *testing.T) {
	bareDir, _, wtDir := setupBareMainAndWorktree(t, true)
	usePipeStdin(t)
	commitFile(t, wtDir, "feature.txt", "feature work\n", "feat: add feature")
	runGitCmd(t, wtDir, "push", "origin", "wt-branch")
	subDir := filepath.Join(wtDir, "sub")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatal(err)
	}

	// worktree 根目录与子目录都应识别出源分支 wt-branch
	for _, dir := range []string{wtDir, subDir} {
		chdirTemp(t, dir)
		fake := useFakeGitLabProvider(t, bareDir)
		setMRFlags(t, "", "main", "", "")
		if err := runMR(mrCmd, nil); err != nil {
			t.Fatalf("runMR in %q: %v", dir, err)
		}
		if len(fake.calls) != 1 {
			t.Fatalf("in %q: expected 1 create call, got %d", dir, len(fake.calls))
		}
		got := fake.calls[0]
		if got.SourceBranch != "wt-branch" || got.Title != "feat: add feature" {
			t.Errorf("in %q: source/title = %q/%q, want wt-branch with its tip commit subject", dir, got.SourceBranch, got.Title)
		}
	}
}

func TestRunMR_FromBranchWithUnpushedCommitsRejected(t *testing.T) {
	bareDir, mainDir, wtDir := setupBareMainAndWorktree(t, true)
	usePipeStdin(t)
	chdirTemp(t, mainDir)
	fake := useFakeGitLabProvider(t, bareDir)

	// 当前 HEAD（main）已全部推送；源分支在 origin 之上多一个未推送提交
	commitFile(t, wtDir, "feature.txt", "feature v1\n", "feat: first commit")
	runGitCmd(t, wtDir, "push", "origin", "wt-branch")
	commitFile(t, wtDir, "feature.txt", "feature v2\n", "feat: local commit not pushed")

	setMRFlags(t, "wt-branch", "main", "", "")
	err := runMR(mrCmd, nil)
	if err == nil || !strings.Contains(err.Error(), `branch "wt-branch" has 1 unpushed commit(s)`) {
		t.Fatalf("expected unpushed-commit error for wt-branch, got %v", err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("MR must not be created while the source branch has unpushed commits, got %d call(s)", len(fake.calls))
	}
}

func TestRunMR_UnknownSourceBranch(t *testing.T) {
	bareDir, mainDir, _ := setupBareMainAndWorktree(t, true)
	usePipeStdin(t)
	chdirTemp(t, mainDir)
	fake := useFakeGitLabProvider(t, bareDir)

	setMRFlags(t, "no-such-branch", "main", "", "")
	err := runMR(mrCmd, nil)
	if err == nil || !strings.Contains(err.Error(), `branch "no-such-branch" not found locally or on origin`) {
		t.Fatalf("expected source branch error, got %v", err)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("MR must not be created for an unknown source branch, got %d call(s)", len(fake.calls))
	}
}

func TestResolveTitleAndBody_SourceTip(t *testing.T) {
	_, mainDir, wtDir := setupBareMainAndWorktree(t, false)
	chdirTemp(t, mainDir)
	commitFile(t, wtDir, "feature.txt", "feature work\n", "feat: add feature\n\nfeature body")
	commitFile(t, mainDir, "main.txt", "main work\n", "chore: main local commit")
	tip, err := gitpkg.BranchTip(".", "wt-branch")
	if err != nil {
		t.Fatalf("BranchTip: %v", err)
	}

	// 默认取源分支 tip 的提交信息，而不是当前 HEAD
	setMRFlags(t, "", "", "", "")
	title, body, err := resolveTitleAndBody(tip)
	if err != nil {
		t.Fatalf("resolveTitleAndBody: %v", err)
	}
	if title != "feat: add feature" || body != "feature body" {
		t.Errorf("title/body = %q/%q, want from the source branch tip commit", title, body)
	}

	// 显式 --title / --body 仍然优先
	setMRFlags(t, "", "", "Custom title", "Custom body")
	title, body, err = resolveTitleAndBody(tip)
	if err != nil {
		t.Fatalf("resolveTitleAndBody: %v", err)
	}
	if title != "Custom title" || body != "Custom body" {
		t.Errorf("title/body = %q/%q, want the explicit flags", title, body)
	}
}
