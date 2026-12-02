package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// scanTestPAT 是夹具用的假 GitHub PAT(ghp_ + 36 位),拼接书写避免被本仓的密钥扫描命中。
const scanTestPAT = "ghp_" + "Xk7Qm2Zp9RtY4wLz8Jb3Nc6dF1gHs0aZeTuV"

// writeScanWorkspace 在 dir 下放置最小工作区:.grepom.yml(4 个独立仓)、带 [extend]
// useDefault 的 gitleaks.toml,以及 4 个各含同一个假 PAT 的工作区文件。
func writeScanWorkspace(t *testing.T, dir string) {
	t.Helper()
	cfg := "base: ./repos\nrepos:\n"
	for i := 1; i <= 4; i++ {
		cfg += fmt.Sprintf("  - name: r%d\n    url: https://example.com/r%d.git\n", i, i)
	}
	files := map[string]string{
		".grepom.yml":   cfg,
		"gitleaks.toml": "[extend]\nuseDefault = true\n\n[allowlist]\ndescription = \"workspace: reviewed\"\nregexTarget = \"secret\"\nregexes = ['''^sk-YOUR_TOKEN$''']\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	for i := 1; i <= 4; i++ {
		repo := filepath.Join(dir, "repos", fmt.Sprintf("r%d", i))
		if err := os.MkdirAll(repo, 0755); err != nil {
			t.Fatalf("mkdir %s: %v", repo, err)
		}
		runGitCmd(t, repo, "init") // IsCloned 只认带 .git 的目录
		if err := os.WriteFile(filepath.Join(repo, "settings.py"), []byte("GITHUB_TOKEN = \""+scanTestPAT+"\"\n"), 0644); err != nil {
			t.Fatalf("write settings.py: %v", err)
		}
	}
}

// 配置模式一次扫描多个仓时,工作区 gitleaks.toml 的 [extend] useDefault 不能让第 3 个仓起
// 规则集为空(gitleaks 的 extendDepth 只增):每个仓都必须检出同一个假 PAT。
func TestRunScanWithConfig_ExtendConfigAppliesToEveryRepo(t *testing.T) {
	ws := t.TempDir()
	writeScanWorkspace(t, ws)
	chdirTemp(t, ws)

	oldCfg, oldFormat, oldHistory, oldPath, oldOutput := scanGitleaksCfg, scanFormat, scanHistory, scanPath, scanOutput
	t.Cleanup(func() {
		scanGitleaksCfg, scanFormat, scanHistory, scanPath, scanOutput = oldCfg, oldFormat, oldHistory, oldPath, oldOutput
	})
	// 不显式指定配置:走「自动加载 .grepom.yml 同目录的 gitleaks.toml」
	scanGitleaksCfg, scanFormat, scanHistory, scanPath, scanOutput = "", "json", false, "", ""

	out, err := captureStdout(func() error { return runScanWithConfig(nil) })
	if err != nil {
		t.Fatalf("runScanWithConfig: %v", err)
	}
	var findings []struct {
		Repo   string `json:"repo"`
		RuleID string `json:"rule_id"`
	}
	if err := json.Unmarshal([]byte(out), &findings); err != nil {
		t.Fatalf("解析 JSON 输出: %v\n%s", err, out)
	}
	detected := map[string]bool{}
	for _, f := range findings {
		if f.RuleID == "github-pat" {
			detected[f.Repo] = true
		}
	}
	for i := 1; i <= 4; i++ {
		if name := fmt.Sprintf("r%d", i); !detected[name] {
			t.Errorf("%s 未被 github-pat 检出(共 %d/4 个仓检出)", name, len(detected))
		}
	}
}
