package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wii/grepom/config"
	"github.com/wii/grepom/scanner"
)

// 工作区 gitleaks.toml：只从配置目录找，显式 --gitleaks-config 优先。
func TestResolveGitleaksConfig(t *testing.T) {
	configDir := t.TempDir()

	if got := resolveGitleaksConfig("", configDir); got != "" {
		t.Errorf("配置目录没有 gitleaks.toml 时应返回空串，实际 %q", got)
	}

	hidden := filepath.Join(configDir, ".gitleaks.toml")
	if err := os.WriteFile(hidden, []byte("[extend]\nuseDefault = true\n"), 0644); err != nil {
		t.Fatalf("write .gitleaks.toml: %v", err)
	}
	if got := resolveGitleaksConfig("", configDir); got != hidden {
		t.Errorf("应回退到 .gitleaks.toml，实际 %q", got)
	}

	plain := filepath.Join(configDir, "gitleaks.toml")
	if err := os.WriteFile(plain, []byte("[extend]\nuseDefault = true\n"), 0644); err != nil {
		t.Fatalf("write gitleaks.toml: %v", err)
	}
	if got := resolveGitleaksConfig("", configDir); got != plain {
		t.Errorf("gitleaks.toml 应优先于 .gitleaks.toml，实际 %q", got)
	}

	if got := resolveGitleaksConfig("/explicit/rules.toml", configDir); got != "/explicit/rules.toml" {
		t.Errorf("显式路径应优先，实际 %q", got)
	}
}

func scanTestResult() scanner.Result {
	return scanner.Result{
		Findings: []scanner.Finding{
			{Repo: "app", File: "keys/id_rsa", Line: 3, RuleID: "private-key", Secret: "abcdefghij1234567890", Severity: scanner.SeverityCritical},
		},
		Ignored: []scanner.Ignored{
			{Finding: scanner.Finding{Repo: "app", File: "docs/api.md", Line: 2, RuleID: "curl-auth-header", Secret: "sk-YOUR_TOKEN"}, Reason: scanner.IgnorePlaceholder},
			{Finding: scanner.Finding{Repo: "app", File: "internal/api/settings_test.go", Line: 12, RuleID: "generic-api-key", Secret: "sk-test-key-12345678"}, Reason: scanner.IgnoreTestMarker},
			{Finding: scanner.Finding{Repo: "app", File: "docs/other.md", Line: 5, RuleID: "curl-auth-header", Secret: "sk-ADMIN_TOKEN"}, Reason: scanner.IgnoreDictionary},
		},
	}
}

func TestOutputTableReportsIgnoredCount(t *testing.T) {
	old := scanShowIgnored
	scanShowIgnored = false
	t.Cleanup(func() { scanShowIgnored = old })

	var buf bytes.Buffer
	res := scanTestResult()
	if err := outputTable(&buf, res); err != nil {
		t.Fatalf("outputTable error: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"Found 1 findings in 1 repos.",
		"Ignored 3 obviously-fake value(s): 1 dictionary-key, 1 placeholder, 1 test-marker-key.",
		"Use --show-ignored to list them, or --strict to disable the filter.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("输出应包含 %q，实际:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[ignored:") {
		t.Errorf("未指定 --show-ignored 时不应逐条列出，实际:\n%s", out)
	}
}

func TestOutputTableListsIgnoredWhenRequested(t *testing.T) {
	old := scanShowIgnored
	scanShowIgnored = true
	t.Cleanup(func() { scanShowIgnored = old })

	var buf bytes.Buffer
	if err := outputTable(&buf, scanTestResult()); err != nil {
		t.Fatalf("outputTable error: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"Ignored 3 obviously-fake value(s):",
		"[ignored: placeholder     ] docs/api.md",
		"[ignored: test-marker-key ] internal/api/settings_test.go",
		"[ignored: dictionary-key  ] docs/other.md",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("输出应包含 %q，实际:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sk-test-key-12345678") {
		t.Errorf("列出忽略项时 secret 也必须脱敏，实际:\n%s", out)
	}
	if strings.Contains(out, "--show-ignored") {
		t.Errorf("已经在列出时不应再提示 --show-ignored，实际:\n%s", out)
	}
}

func TestOutputTableIgnoredOnly(t *testing.T) {
	old := scanShowIgnored
	scanShowIgnored = false
	t.Cleanup(func() { scanShowIgnored = old })

	var buf bytes.Buffer
	res := scanTestResult()
	res.Findings = nil
	if err := outputTable(&buf, res); err != nil {
		t.Fatalf("outputTable error: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "No secrets found.") || !strings.Contains(out, "Ignored 3 obviously-fake value(s)") {
		t.Errorf("只有忽略项时应同时输出 No secrets found. 与忽略计数，实际:\n%s", out)
	}
}

func TestOutputTableWithoutIgnored(t *testing.T) {
	var buf bytes.Buffer
	res := scanTestResult()
	res.Ignored = nil
	if err := outputTable(&buf, res); err != nil {
		t.Fatalf("outputTable error: %v", err)
	}
	if out := buf.String(); strings.Contains(out, "Ignored") {
		t.Errorf("没有忽略项时不应输出忽略信息，实际:\n%s", out)
	}
}

func TestOutputJSONWithIgnored(t *testing.T) {
	old := scanShowIgnored
	t.Cleanup(func() { scanShowIgnored = old })

	var plain bytes.Buffer
	scanShowIgnored = false
	if err := outputJSON(&plain, scanTestResult()); err != nil {
		t.Fatalf("outputJSON error: %v", err)
	}
	var onlyReported []map[string]any
	if err := json.Unmarshal(plain.Bytes(), &onlyReported); err != nil {
		t.Fatalf("JSON 解析失败: %v\n%s", err, plain.String())
	}
	if len(onlyReported) != 1 {
		t.Errorf("默认 JSON 应只含报告项，实际 %d 条", len(onlyReported))
	}

	var withIgnored bytes.Buffer
	scanShowIgnored = true
	if err := outputJSON(&withIgnored, scanTestResult()); err != nil {
		t.Fatalf("outputJSON error: %v", err)
	}
	var all []map[string]any
	if err := json.Unmarshal(withIgnored.Bytes(), &all); err != nil {
		t.Fatalf("JSON 解析失败: %v\n%s", err, withIgnored.String())
	}
	if len(all) != 4 {
		t.Fatalf("--show-ignored 的 JSON 应含 4 条，实际 %d", len(all))
	}
	if _, ok := all[0]["ignored_reason"]; ok {
		t.Errorf("报告项不应带 ignored_reason，实际 %v", all[0])
	}
	if got := all[1]["ignored_reason"]; got != "placeholder" {
		t.Errorf("忽略项应带 ignored_reason=placeholder，实际 %v", all[1])
	}
	if got := all[1]["file"]; got != "docs/api.md" {
		t.Errorf("忽略项应保留 file 字段，实际 %v", all[1])
	}
}

func TestResolveScanGitleaksConfig(t *testing.T) {
	oldCfg := configFile
	t.Cleanup(func() { configFile = oldCfg })
	configFile = ""

	// 1. 不在任何工作区：返回空串
	isolated := t.TempDir()
	if got, err := resolveScanGitleaksConfig("", isolated); err != nil || got != "" {
		t.Errorf("outside workspace: got %q, %v; want \"\", nil", got, err)
	}

	// 2. 被扫描目录自身放了 .grepom.yml + gitleaks.toml：绝不信任自身目录内的规则
	if err := os.WriteFile(filepath.Join(isolated, ".grepom.yml"), []byte("# fake\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(isolated, "gitleaks.toml"), []byte(pushTestRule), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveScanGitleaksConfig("", isolated); err != nil || got != "" {
		t.Errorf("targetDir own config must not be loaded: got %q, %v; want \"\", nil", got, err)
	}

	// 3. 工作区子目录 / linked worktree：自动沿严格父目录找到工作区 .grepom.yml 同级配置
	ws := t.TempDir()
	wt := filepath.Join(ws, "worktrees", "task-1", "repo")
	if err := os.MkdirAll(wt, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".grepom.yml"), []byte("# ws\n"), 0644); err != nil {
		t.Fatal(err)
	}
	hidden := filepath.Join(ws, ".gitleaks.toml")
	if err := os.WriteFile(hidden, []byte(pushTestRule), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveScanGitleaksConfig("", wt); err != nil || got != hidden {
		t.Errorf("worktree should fall back to parent .gitleaks.toml: got %q, %v", got, err)
	}

	plain := filepath.Join(ws, "gitleaks.toml")
	if err := os.WriteFile(plain, []byte(pushTestRule), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveScanGitleaksConfig("", wt); err != nil || got != plain {
		t.Errorf("worktree should prefer parent gitleaks.toml: got %q, %v", got, err)
	}

	// 4. 显式 --gitleaks-config 优先
	if got, err := resolveScanGitleaksConfig("/explicit/rules.toml", wt); err != nil || got != "/explicit/rules.toml" {
		t.Errorf("explicit flag should win: got %q, %v", got, err)
	}

	// 5. -c 指定其他工作区时加载其同级配置，指向不存在文件时报错
	other := t.TempDir()
	otherCfg := writePushWorkspace(t, other)
	configFile = filepath.Join(other, ".grepom.yml")
	if got, err := resolveScanGitleaksConfig("", isolated); err != nil || got != otherCfg {
		t.Errorf("-c should select its config dir: got %q, %v", got, err)
	}
	configFile = filepath.Join(other, "missing.yml")
	if _, err := resolveScanGitleaksConfig("", isolated); !errors.Is(err, config.ErrConfigNotFound) {
		t.Errorf("missing -c should return ErrConfigNotFound, got %v", err)
	}
}

func TestRunScanSingleDirLoadsWorkspaceGitleaksConfig(t *testing.T) {
	oldCfg, oldGitleaks, oldFormat, oldOutput, oldHistory, oldStrict, oldShowIgnored :=
		configFile, scanGitleaksCfg, scanFormat, scanOutput, scanHistory, scanStrict, scanShowIgnored
	t.Cleanup(func() {
		configFile = oldCfg
		scanGitleaksCfg = oldGitleaks
		scanFormat = oldFormat
		scanOutput = oldOutput
		scanHistory = oldHistory
		scanStrict = oldStrict
		scanShowIgnored = oldShowIgnored
	})
	configFile = ""
	scanGitleaksCfg = ""
	scanFormat = "json"
	scanHistory = false
	scanStrict = false
	scanShowIgnored = false

	ws := t.TempDir()
	writePushWorkspace(t, ws)
	wt := filepath.Join(ws, "worktrees", "demo", "repo")
	if err := os.MkdirAll(wt, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "cfg.txt"), []byte(pushTestExempt+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	readJSONFindings := func(fn func() error) []map[string]any {
		t.Helper()
		outFile := filepath.Join(t.TempDir(), "out.json")
		scanOutput = outFile
		if err := fn(); err != nil {
			t.Fatalf("scan failed: %v", err)
		}
		raw, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("read output: %v", err)
		}
		var findings []map[string]any
		if err := json.Unmarshal(raw, &findings); err != nil {
			t.Fatalf("unmarshal json: %v\n%s", err, raw)
		}
		return findings
	}

	// 1. 仅含工作区放行值：runScanCurrentDir 与 runScanPath 均应自动加载父目录 gitleaks.toml 且 0 命中
	chdirTemp(t, wt)
	if got := readJSONFindings(runScanCurrentDir); len(got) != 0 {
		t.Errorf("runScanCurrentDir should honor workspace gitleaks.toml, got %d findings: %v", len(got), got)
	}
	if got := readJSONFindings(func() error { return runScanPath(wt) }); len(got) != 0 {
		t.Errorf("runScanPath should honor workspace gitleaks.toml, got %d findings: %v", len(got), got)
	}

	// 2. 写入未放行值：仍应正常拦截
	if err := os.WriteFile(filepath.Join(wt, "cfg.txt"), []byte(pushTestExempt+"\n"+pushTestUnreviewed+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := readJSONFindings(runScanCurrentDir); len(got) != 1 {
		t.Errorf("runScanCurrentDir should still report unreviewed secret, got %d findings", len(got))
	}
	if got := readJSONFindings(func() error { return runScanPath(wt) }); len(got) != 1 {
		t.Errorf("runScanPath should still report unreviewed secret, got %d findings", len(got))
	}
}
