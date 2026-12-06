package scanner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func testPrivateKeyPEM() string {
	// 拼接构造，避免触发本仓自身扫描误报。
	return strings.Join([]string{
		"-----BEGIN " + "RSA PRIVATE KEY-----",
		"MIIEowIBAAKCAQEA0Z3VS5JJcds3xfn/ygWyF8PbnGy0AHB7mSrORbsXxHNHYtML", // gitleaks:allow
		"qWPQQe0XMs4RkhdVtPYlY8zVSUDAJdyhHL2spKagpKvX7eBZLii3OQNz7PdmPhD", // gitleaks:allow
		"-----END " + "RSA PRIVATE KEY-----",
		"",
	}, "\n")
}

func sortScanResult(r *Result) {
	sort.Slice(r.Findings, func(i, j int) bool {
		if r.Findings[i].File != r.Findings[j].File {
			return r.Findings[i].File < r.Findings[j].File
		}
		if r.Findings[i].Line != r.Findings[j].Line {
			return r.Findings[i].Line < r.Findings[j].Line
		}
		return r.Findings[i].RuleID < r.Findings[j].RuleID
	})
	sort.Slice(r.Ignored, func(i, j int) bool {
		if r.Ignored[i].File != r.Ignored[j].File {
			return r.Ignored[i].File < r.Ignored[j].File
		}
		if r.Ignored[i].Line != r.Ignored[j].Line {
			return r.Ignored[i].Line < r.Ignored[j].Line
		}
		return r.Ignored[i].RuleID < r.Ignored[j].RuleID
	})
}

func TestScanDirPathNormalizationConsistency(t *testing.T) {
	parent := t.TempDir()
	repoDir := filepath.Join(parent, "myrepo")
	if err := os.MkdirAll(filepath.Join(repoDir, "sub"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	// .gitignore 含仓库同名二进制名，测试绝对路径不会误排除整仓
	if err := os.WriteFile(filepath.Join(repoDir, ".gitignore"), []byte("myrepo\nignored_dir/\n"), 0644); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	// 真发现项（会报告）
	if err := os.WriteFile(filepath.Join(repoDir, "sub", "id_rsa"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write sub/id_rsa: %v", err)
	}
	// 被 .gitleaksignore 豁免的发现项（工作区无 commit 指纹）
	if err := os.WriteFile(filepath.Join(repoDir, "exempt.key"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write exempt.key: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".gitleaksignore"), []byte("exempt.key:private-key:1\n"), 0644); err != nil {
		t.Fatalf("write .gitleaksignore: %v", err)
	}
	// 明显假值（会归入 Ignored）
	fakeLine := "github_token = \"" + "ghp_123456789012345678901234567890123456" + "\"\n"
	if err := os.WriteFile(filepath.Join(repoDir, "docs.md"), []byte(fakeLine), 0644); err != nil {
		t.Fatalf("write docs.md: %v", err)
	}
	// 被 .gitignore 忽略的目录
	if err := os.MkdirAll(filepath.Join(repoDir, "ignored_dir"), 0755); err != nil {
		t.Fatalf("mkdir ignored_dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "ignored_dir", "secret.key"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write ignored_dir/secret.key: %v", err)
	}

	s := NewScanner(Options{})
	resAbs, err := s.ScanDirResult(context.Background(), repoDir)
	if err != nil {
		t.Fatalf("ScanDirResult(abs): %v", err)
	}

	t.Chdir(repoDir)
	resDot, err := s.ScanDirResult(context.Background(), ".")
	if err != nil {
		t.Fatalf("ScanDirResult(.): %v", err)
	}

	t.Chdir(parent)
	resRel, err := s.ScanDirResult(context.Background(), "myrepo")
	if err != nil {
		t.Fatalf("ScanDirResult(rel): %v", err)
	}

	sortScanResult(resAbs)
	sortScanResult(resDot)
	sortScanResult(resRel)

	if len(resAbs.Findings) != 1 {
		t.Fatalf("want 1 finding, got %d: %+v", len(resAbs.Findings), resAbs.Findings)
	}
	if resAbs.Findings[0].File != "sub/id_rsa" {
		t.Errorf("Finding.File = %q, want %q", resAbs.Findings[0].File, "sub/id_rsa")
	}
	if len(resAbs.Ignored) == 0 {
		t.Fatalf("want >=1 ignored fake value, got 0")
	}
	for _, ig := range resAbs.Ignored {
		if filepath.IsAbs(ig.File) || strings.HasPrefix(ig.File, "myrepo/") {
			t.Errorf("Ignored.File 未归一化到仓库根: %q", ig.File)
		}
	}

	if !reflect.DeepEqual(resAbs, resDot) {
		t.Errorf("绝对路径与 -p . 扫描结果不一致:\nabs=%+v\ndot=%+v", resAbs, resDot)
	}
	if !reflect.DeepEqual(resAbs, resRel) {
		t.Errorf("绝对路径与相对路径 myrepo 扫描结果不一致:\nabs=%+v\nrel=%+v", resAbs, resRel)
	}
}

func TestScanDirGitignoreSelfNameDoesNotExcludeRepo(t *testing.T) {
	// 模拟上级目录名为 data/ 且仓库目录名为 itoolkit，.gitignore 同时写了 itoolkit 与 data/
	parent := filepath.Join(t.TempDir(), "data")
	repoDir := filepath.Join(parent, "itoolkit")
	if err := os.MkdirAll(filepath.Join(repoDir, "pkg"), 0755); err != nil {
		t.Fatalf("mkdir pkg: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(repoDir, "data"), 0755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}

	if err := os.WriteFile(filepath.Join(repoDir, ".gitignore"), []byte("itoolkit\ndata/\n"), 0644); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	// 仓内正常文件应被扫出
	if err := os.WriteFile(filepath.Join(repoDir, "pkg", "id_rsa"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write pkg/id_rsa: %v", err)
	}
	// 仓内真实匹配 .gitignore 的文件和目录仍应被排除
	if err := os.WriteFile(filepath.Join(repoDir, "itoolkit"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write itoolkit: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "data", "ignored.key"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write data/ignored.key: %v", err)
	}

	res, err := NewScanner(Options{}).ScanDirResult(context.Background(), repoDir)
	if err != nil {
		t.Fatalf("ScanDirResult: %v", err)
	}

	if len(res.Findings) != 1 {
		t.Fatalf("want 1 finding (pkg/id_rsa), got %d: %+v", len(res.Findings), res.Findings)
	}
	if res.Findings[0].File != "pkg/id_rsa" {
		t.Errorf("Finding.File = %q, want %q", res.Findings[0].File, "pkg/id_rsa")
	}
}

func TestScanDirGitleaksignoreWorkspaceFingerprint(t *testing.T) {
	repoDir := filepath.Join(t.TempDir(), "nested", "demo")
	if err := os.MkdirAll(filepath.Join(repoDir, "docs"), 0755); err != nil {
		t.Fatalf("mkdir docs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "docs", "api.md"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write docs/api.md: %v", err)
	}
	// 不带 commit 的工作区相对路径指纹
	if err := os.WriteFile(filepath.Join(repoDir, ".gitleaksignore"), []byte("docs/api.md:private-key:1\n"), 0644); err != nil {
		t.Fatalf("write .gitleaksignore: %v", err)
	}

	s := NewScanner(Options{})
	resAbs, err := s.ScanDirResult(context.Background(), repoDir)
	if err != nil {
		t.Fatalf("ScanDirResult(abs): %v", err)
	}
	if len(resAbs.Findings) != 0 {
		t.Errorf("绝对路径下工作区 .gitleaksignore 指纹未生效: %+v", resAbs.Findings)
	}

	t.Chdir(repoDir)
	resDot, err := s.ScanDirResult(context.Background(), ".")
	if err != nil {
		t.Fatalf("ScanDirResult(.): %v", err)
	}
	if len(resDot.Findings) != 0 {
		t.Errorf("相对路径下工作区 .gitleaksignore 指纹未生效: %+v", resDot.Findings)
	}
}

func TestScanDirClassifyNotVetoedByParentDirName(t *testing.T) {
	// 上级目录名为 config（命中 fakeLiveConfigRe），但不应影响仓内普通文件的假值判定
	repoDir := filepath.Join(t.TempDir(), "config", "myrepo")
	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// T2 假值（非字面占位符，受在用配置路径否决影响）
	fakeToken := "github_token = \"" + "ghp_123456789012345678901234567890123456" + "\"\n"
	if err := os.WriteFile(filepath.Join(repoDir, "notes.md"), []byte(fakeToken), 0644); err != nil {
		t.Fatalf("write notes.md: %v", err)
	}

	s := NewScanner(Options{})
	resAbs, err := s.ScanDirResult(context.Background(), repoDir)
	if err != nil {
		t.Fatalf("ScanDirResult(abs): %v", err)
	}
	if len(resAbs.Findings) != 0 || len(resAbs.Ignored) != 1 {
		t.Fatalf("父目录名 config/ 不应否决仓内 notes.md 的假值判定: findings=%+v ignored=%+v", resAbs.Findings, resAbs.Ignored)
	}
	if resAbs.Ignored[0].File != "notes.md" {
		t.Errorf("Ignored.File = %q, want %q", resAbs.Ignored[0].File, "notes.md")
	}
}

func TestScanDirSingleFile(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "single.key")
	if err := os.WriteFile(filePath, []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write single.key: %v", err)
	}

	res, err := NewScanner(Options{}).ScanDirResult(context.Background(), filePath)
	if err != nil {
		t.Fatalf("ScanDirResult(single file): %v", err)
	}
	if len(res.Findings) != 1 {
		t.Fatalf("want 1 finding, got %d: %+v", len(res.Findings), res.Findings)
	}
	if res.Findings[0].File != "single.key" {
		t.Errorf("Finding.File = %q, want %q", res.Findings[0].File, "single.key")
	}
}

func TestScanGitHistoryRelativePaths(t *testing.T) {
	parent := t.TempDir()
	repoDir := filepath.Join(parent, "itoolkit")
	if err := os.MkdirAll(filepath.Join(repoDir, "sub"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, args := range [][]string{
		{"init", repoDir},
		{"-C", repoDir, "config", "user.email", "test@test.com"},
		{"-C", repoDir, "config", "user.name", "Test"},
	} {
		if err := exec.Command("git", args...).Run(); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".gitignore"), []byte("itoolkit\n"), 0644); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "sub", "id_rsa"), []byte(testPrivateKeyPEM()), 0644); err != nil {
		t.Fatalf("write sub/id_rsa: %v", err)
	}
	for _, args := range [][]string{
		{"-C", repoDir, "add", "."},
		{"-C", repoDir, "commit", "-m", "init"},
	} {
		if err := exec.Command("git", args...).Run(); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}

	s := NewScanner(Options{})
	resAbs, err := s.ScanGitHistoryResult(context.Background(), repoDir)
	if err != nil {
		t.Fatalf("ScanGitHistoryResult(abs): %v", err)
	}
	t.Chdir(repoDir)
	resDot, err := s.ScanGitHistoryResult(context.Background(), ".")
	if err != nil {
		t.Fatalf("ScanGitHistoryResult(.): %v", err)
	}

	sortScanResult(resAbs)
	sortScanResult(resDot)
	if len(resAbs.Findings) != 1 || resAbs.Findings[0].File != "sub/id_rsa" {
		t.Fatalf("want 1 history finding at sub/id_rsa, got %+v", resAbs.Findings)
	}
	if !reflect.DeepEqual(resAbs, resDot) {
		t.Errorf("历史扫描绝对路径与 -p . 不一致:\nabs=%+v\ndot=%+v", resAbs, resDot)
	}
}
