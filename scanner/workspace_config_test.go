package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// 工作区 gitleaks.toml 用 extend.useDefault 叠加在默认规则上：
// 默认规则仍然生效，自定义 allowlist 追加生效。
func TestScanDirWithConfigExtendingDefault(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	placeholder := "curl -H \"Authorization: Bearer sk-YOUR_TOKEN\" https://api.example.com/v1/models\n"
	if err := os.WriteFile(filepath.Join(dir, "docs", "api.md"), []byte(placeholder), 0644); err != nil {
		t.Fatalf("write docs/api.md: %v", err)
	}
	key := "-----BEGIN RSA PRIVATE KEY-----\n" + // gitleaks:allow
		"MIIEowIBAAKCAQEA0Z3VS5JJcds3xfn/ygWyF8PbnGy0AHB7mSrORbsXxHNHYtML\n" +
		"-----END RSA PRIVATE KEY-----\n"
	if err := os.WriteFile(filepath.Join(dir, "id_rsa"), []byte(key), 0644); err != nil {
		t.Fatalf("write id_rsa: %v", err)
	}

	// 配置文件放在被扫描目录之外，模拟「配置目录下的 gitleaks.toml」
	cfgPath := filepath.Join(t.TempDir(), "gitleaks.toml")
	cfg := "[extend]\nuseDefault = true\n\n[allowlist]\ndescription = \"test: reviewed non-secret\"\n" +
		"regexTarget = \"secret\"\nregexes = ['''sk-YOUR_TOKEN''']\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0644); err != nil {
		t.Fatalf("write gitleaks.toml: %v", err)
	}

	res, err := NewScanner(Options{Strict: true, GitleaksConfigPath: cfgPath}).ScanDirResult(context.Background(), dir)
	if err != nil {
		t.Fatalf("ScanDirResult error: %v", err)
	}
	// 默认规则仍生效：私钥照常报告
	if len(res.Findings) != 1 || res.Findings[0].RuleID != "private-key" {
		t.Fatalf("期望默认规则仍检出 private-key 且占位符被 allowlist 放行，实际: %+v", res.Findings)
	}
}
