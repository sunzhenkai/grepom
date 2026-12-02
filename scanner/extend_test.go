package scanner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/viper"
	"github.com/zricethezav/gitleaks/v8/config"
	"github.com/zricethezav/gitleaks/v8/detect"
)

// 夹具用的假 GitHub PAT(ghp_ + 36 位),拼接书写避免被本仓的密钥扫描命中。
var (
	testPAT      = "ghp_" + "Xk7Qm2Zp9RtY4wLz8Jb3Nc6dF1gHs0aZeTuV"
	testOtherPAT = "ghp_" + "Q7wLn3Vb9sXrT5pYh2KdM4uJ6gR8eW1zC0yA"
)

// extendWorkspaceConfig 是工作区 gitleaks.toml 的形态:[extend] useDefault 叠加一条
// 旧式单数 [allowlist]。gitleaks 不允许单数 [allowlist] 与 [[allowlists]] 并存。
func extendWorkspaceConfig() string {
	return `[extend]
useDefault = true

[allowlist]
description = "workspace: reviewed placeholder"
regexTarget = "secret"
regexes = ['''^sk-YOUR_TOKEN$''']
`
}

// extendTargetedConfig 用 [[allowlists]] 叠加一条全局放行与一条指向默认规则的
// targetRules 放行:后者只有合并后的那次 Translate 会填充,是本缺陷第二个丢失点。
func extendTargetedConfig() string {
	return `[extend]
useDefault = true

[[allowlists]]
description = "workspace: reviewed placeholder"
regexTarget = "secret"
regexes = ['''^sk-YOUR_TOKEN$''']

[[allowlists]]
description = "workspace: reviewed GitHub PAT"
targetRules = ["github-pat"]
regexTarget = "secret"
regexes = ['''^` + testPAT + `$''']
`
}

// writeGitleaksConfig 在 dir 下写一个 gitleaks 配置文件,返回路径。
func writeGitleaksConfig(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// loadCustomConfig 用自定义配置路径构造 Scanner 并加载配置。
func loadCustomConfig(t *testing.T, cfgPath string) config.Config {
	t.Helper()
	cfg, err := NewScanner(Options{GitleaksConfigPath: cfgPath}).loadConfig()
	if err != nil {
		t.Fatalf("loadConfig(%s): %v", cfgPath, err)
	}
	return cfg
}

// defaultRuleSet 返回 gitleaks 内置默认规则翻译后的配置,作为「完整规则集」的独立基准。
// 只在测试主 goroutine 里顺序调用。
func defaultRuleSet(t *testing.T) config.Config {
	t.Helper()
	det, err := detect.NewDetectorDefaultConfig()
	if err != nil {
		t.Fatalf("NewDetectorDefaultConfig: %v", err)
	}
	return det.Config
}

// assertExtendedRuleSet 断言 cfg 是「默认规则全部保留 + n 条自定义规则」,
// 且工作区配置里的全局放行与 targetRules 放行都已生效。
func assertExtendedRuleSet(t *testing.T, cfg config.Config, n int, label string) {
	t.Helper()
	def := defaultRuleSet(t)
	if len(cfg.Rules) != len(def.Rules)+n {
		t.Errorf("%s: 规则数 = %d, 期望 %d(默认 %d 条 + 自定义 %d 条)", label,
			len(cfg.Rules), len(def.Rules)+n, len(def.Rules), n)
	}
	// 全局放行:工作区配置 1 条在前,默认规则自带的在后
	if len(cfg.Allowlists) != len(def.Allowlists)+1 {
		t.Errorf("%s: 全局放行数 = %d, 期望 %d", label, len(cfg.Allowlists), len(def.Allowlists)+1)
	}
	// targetRules 放行挂到默认规则 github-pat 上
	got, want := len(cfg.Rules["github-pat"].Allowlists), len(def.Rules["github-pat"].Allowlists)+1
	if got != want {
		t.Errorf("%s: github-pat 规则放行数 = %d, 期望 %d(targetRules 放行丢失)", label, got, want)
	}
}

// 同一进程内第 3 个 Scanner 起规则集为空是本缺陷的直接表现:
// gitleaks 的 extendDepth 只增,第一次 Translate 正常、第二次丢 targetRules、
// 第三次起不再合并默认规则。
func TestLoadConfigExtendUseDefaultIsRepeatable(t *testing.T) {
	cfgPath := writeGitleaksConfig(t, t.TempDir(), "gitleaks.toml", extendTargetedConfig())

	for i := 1; i <= 4; i++ {
		assertExtendedRuleSet(t, loadCustomConfig(t, cfgPath), 0, fmt.Sprintf("第 %d 个 Scanner", i))
	}
}

// runScanWithConfig 用一个 Scanner 并行扫描全部目标仓,每个仓各调一次 loadConfig:
// 两种模式都必须并发安全,且每个调用都拿到完整规则集。
func TestLoadConfigIsSafeForConcurrentRepos(t *testing.T) {
	cfgPath := writeGitleaksConfig(t, t.TempDir(), "gitleaks.toml", extendTargetedConfig())
	want := len(defaultRuleSet(t).Rules)

	for _, mode := range []struct{ name, cfgPath string }{{"内置规则", ""}, {"自定义配置", cfgPath}} {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(cfgPath string) {
				defer wg.Done()
				cfg, err := NewScanner(Options{GitleaksConfigPath: cfgPath}).loadConfig()
				if err != nil {
					t.Errorf("%s: loadConfig: %v", mode.name, err)
					return
				}
				if len(cfg.Rules) != want {
					t.Errorf("%s: 并发加载得到 %d 条规则, 期望 %d", mode.name, len(cfg.Rules), want)
				}
			}(mode.cfgPath)
		}
		wg.Wait()
	}
}

// 合并语义对齐 gitleaks Config.extend:disabledRules 摘除默认规则,新增规则追加,
// 同 ID 规则按字段覆盖(Tags / Keywords 追加且默认规则在前)。
func TestLoadConfigExtendMergesLikeGitleaks(t *testing.T) {
	cfgPath := writeGitleaksConfig(t, t.TempDir(), "gitleaks.toml", `
[extend]
useDefault = true
disabledRules = ["aws-access-token"]

[[rules]]
id = "generic-api-key"
regex = '''overridden_[a-z]{8}'''
tags = ["overridden"]
keywords = ["Override_Keyword"]

[[rules]]
id = "custom-rule"
regex = '''custom_[a-z]{8}'''
keywords = ["custom_"]
`)
	def := defaultRuleSet(t)
	cfg := loadCustomConfig(t, cfgPath)

	if _, ok := cfg.Rules["aws-access-token"]; ok {
		t.Error("disabledRules 里的 aws-access-token 应被摘除")
	}
	if _, ok := cfg.Rules["custom-rule"]; !ok {
		t.Error("自定义规则 custom-rule 应保留")
	}
	if got, want := len(cfg.Rules), len(def.Rules); got != want {
		t.Errorf("规则数 = %d, 期望 %d(摘除 1 条、新增 1 条)", got, want)
	}

	base, over := def.Rules["generic-api-key"], cfg.Rules["generic-api-key"]
	if over.Regex.String() != `overridden_[a-z]{8}` {
		t.Errorf("同 ID 规则的 regex 应被覆盖, 实际 %s", over.Regex.String())
	}
	if over.Description != base.Description || over.Entropy != base.Entropy {
		t.Errorf("未声明的字段应沿用默认规则, 实际 description=%q entropy=%v", over.Description, over.Entropy)
	}
	if want := append(append([]string{}, base.Tags...), "overridden"); !reflect.DeepEqual(over.Tags, want) {
		t.Errorf("Tags = %v, 期望 %v(默认规则在前)", over.Tags, want)
	}
	if want := append(append([]string{}, base.Keywords...), "override_keyword"); !reflect.DeepEqual(over.Keywords, want) {
		t.Errorf("Keywords = %v, 期望 %v(小写化后追加)", over.Keywords, want)
	}
}

// 不含 [extend] 的自定义配置只用自身规则,不合并默认规则。
func TestLoadConfigWithoutExtendUsesOwnRulesOnly(t *testing.T) {
	cfgPath := writeGitleaksConfig(t, t.TempDir(), "gitleaks.toml", `
[[rules]]
id = "only-rule"
regex = '''only_[a-z]{8}'''
keywords = ["only_"]

[allowlist]
description = "custom: reviewed"
regexes = ['''^reviewed$''']
`)
	cfg := loadCustomConfig(t, cfgPath)

	if len(cfg.Rules) != 1 {
		t.Fatalf("规则数 = %d, 期望 1(只用自身规则): %v", len(cfg.Rules), ruleIDs(cfg.Rules))
	}
	if cfg.Rules["only-rule"].Regex.String() != `only_[a-z]{8}` {
		t.Errorf("only-rule 的 regex = %s", cfg.Rules["only-rule"].Regex.String())
	}
	if len(cfg.Allowlists) != 1 || cfg.Allowlists[0].Description != "custom: reviewed" {
		t.Errorf("全局放行 = %d 条, 期望只有自定义的 1 条", len(cfg.Allowlists))
	}
	if !reflect.DeepEqual(cfg.Extend, config.Extend{}) {
		t.Errorf("Extend = %+v, 期望零值", cfg.Extend)
	}
}

// [extend] path 递归展开:相对路径以声明它的配置文件所在目录为基准(测试进程的
// 工作目录是包目录,按工作目录解析会找不到文件);经 path 引入的配置里的
// targetRules 放行与 required 生效——gitleaks 原生会静默丢弃前者。
func TestLoadConfigExtendPathIsRecursive(t *testing.T) {
	dir := t.TempDir()
	writeGitleaksConfig(t, dir, "shared/base.toml", `
[extend]
useDefault = true

[[rules]]
id = "base-rule"
regex = '''base_[a-z]{8}'''
keywords = ["base_"]

[[allowlists]]
description = "base: reviewed by base config"
targetRules = ["base-rule"]
regexes = ['''^reviewed_by_base$''']

[[allowlists]]
description = "base: global"
regexes = ['''^reviewed_globally$''']
`)
	topPath := writeGitleaksConfig(t, dir, "ws/nested/top.toml", `
[extend]
path = "../../shared/base.toml"

[[rules]]
id = "top-rule"
regex = '''top_[a-z]{8}'''
keywords = ["top_"]

  [[rules.required]]
  id = "github-pat"
`)
	def := defaultRuleSet(t)
	cfg := loadCustomConfig(t, topPath)

	if got, want := len(cfg.Rules), len(def.Rules)+2; got != want {
		t.Fatalf("规则数 = %d, 期望 %d(默认规则 + base-rule + top-rule): %v", got, want, ruleIDs(cfg.Rules))
	}
	if len(cfg.Rules["base-rule"].Allowlists) != 1 {
		t.Errorf("base 配置里的 targetRules 放行应生效, 实际 base-rule 规则放行 %d 条", len(cfg.Rules["base-rule"].Allowlists))
	}
	if len(cfg.Rules["top-rule"].RequiredRules) != 1 || cfg.Rules["top-rule"].RequiredRules[0].RuleID != "github-pat" {
		t.Errorf("required 应能引用默认规则, 实际 %v", cfg.Rules["top-rule"].RequiredRules)
	}
	// 全局放行:自定义 1 条(来自 base 配置)在前,默认规则自带的在后
	if got, want := len(cfg.Allowlists), len(def.Allowlists)+1; got != want {
		t.Errorf("全局放行数 = %d, 期望 %d", got, want)
	}
}

// [extend] 无法展开时必须报错,不能静默丢弃。
func TestLoadConfigExtendErrors(t *testing.T) {
	tests := []struct{ name, file, wantErr string }{
		{"path 与 useDefault 并存", "[extend]\nuseDefault = true\npath = \"a.toml\"\n", "extend.path and extend.useDefault"},
		{"只写 url", "[extend]\nurl = \"https://example.com/rules.toml\"\n", "[extend] url"},
		{"path 指向不存在的文件", "[extend]\npath = \"missing.toml\"\n", "missing.toml"},
		{"path 循环引用", "[extend]\npath = \"a.toml\"\n", "cycle"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			// a → b → a
			writeGitleaksConfig(t, dir, "a.toml", "[extend]\npath = \"b.toml\"\n")
			writeGitleaksConfig(t, dir, "b.toml", "[extend]\npath = \"a.toml\"\n")
			cfgPath := writeGitleaksConfig(t, dir, "gitleaks.toml", tc.file)
			_, err := NewScanner(Options{GitleaksConfigPath: cfgPath}).loadConfig()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("期望报错含 %q, 实际 %v", tc.wantErr, err)
			}
		})
	}
}

// targetRules 指向默认规则的放行要真正作用于扫描结果:同一个假 PAT,
// 未登记时 github-pat 报告,登记后不再报告,另一个未登记的 PAT 照常报告。
func TestScanDirWithConfigTargetingDefaultRule(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "reviewed.txt"), []byte("GITHUB_TOKEN = \""+testPAT+"\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unreviewed.txt"), []byte("GITHUB_TOKEN = \""+testOtherPAT+"\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// github-pat 的正则是 ghp_ + 36 位,夹具形状不对会让「未登记也应报告」的断言失真
	for _, pat := range []string{testPAT, testOtherPAT} {
		if body := strings.TrimPrefix(pat, "ghp_"); len(body) != 36 {
			t.Fatalf("夹具 %q 不是 GitHub PAT 形状", pat)
		}
	}
	plain := writeGitleaksConfig(t, t.TempDir(), "gitleaks.toml", "[extend]\nuseDefault = true\n")
	targeted := writeGitleaksConfig(t, t.TempDir(), "gitleaks.toml", fmt.Sprintf(`
[extend]
useDefault = true

[[allowlists]]
description = "workspace: reviewed GitHub PAT"
targetRules = ["github-pat"]
regexTarget = "secret"
regexes = ['''^%s$''']
`, testPAT))

	for _, tc := range []struct {
		name, cfgPath string
		wantReviewed  bool
	}{
		{"未登记", plain, true},
		{"targetRules 放行", targeted, false},
	} {
		res, err := NewScanner(Options{Strict: true, GitleaksConfigPath: tc.cfgPath}).ScanDirResult(context.Background(), dir)
		if err != nil {
			t.Fatalf("%s: ScanDirResult: %v", tc.name, err)
		}
		var reviewed, other bool
		for _, f := range res.Findings {
			if f.RuleID != "github-pat" {
				continue
			}
			switch filepath.Base(f.File) {
			case "reviewed.txt":
				reviewed = true
			case "unreviewed.txt":
				other = true
			}
		}
		if reviewed != tc.wantReviewed {
			t.Errorf("%s: reviewed.txt 被 github-pat 报告 = %v, 期望 %v", tc.name, reviewed, tc.wantReviewed)
		}
		if !other {
			t.Errorf("%s: unreviewed.txt 应被 github-pat 报告, 实际 %+v", tc.name, res.Findings)
		}
	}
}

func ruleIDs[T any](m map[string]T) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ---- 与 gitleaks 原生单次 useDefault 的差分 ----
//
// gitleaks 原生的 extend 依赖包级 extendDepth,只有进程内第一次 Translate 的结果是
// 正确的,所以原生基准在子进程里取(每个用例一个新进程),再与 grepom 自己合并的
// 结果比对完整摘要:规则(含正则源码、放行、required)、全局放行、OrderedRules、
// Keywords、DisabledRules 的效果。

const (
	nativeDigestEnv      = "GREPOM_TEST_NATIVE_DIGEST_DIR"
	nativeDigestCaseEnv  = "GREPOM_TEST_NATIVE_DIGEST_CASE"
	nativeDigestWarmup   = "GREPOM_TEST_NATIVE_DIGEST_WARMUP"
	nativeDigestMarker   = "GREPOM-NATIVE-DIGEST "
	nativeDigestErrMark  = "GREPOM-NATIVE-ERROR "
	extendDiffTopPattern = "case-%s.toml"
)

// extendDiffCases 是差分用配置。targetRules 与 required 只引用 gitleaks 原生也认的
// 规则:原生在 extend 之前校验 required(只能引用同文件的规则),经 path 引入的中间
// 配置里的 targetRules 放行会被原生静默丢弃——grepom 让两者生效,另由
// TestLoadConfigExtendPathIsRecursive 覆盖。
func extendDiffCases() map[string]map[string]string {
	return map[string]map[string]string{
		// 工作区 gitleaks.toml 的形态
		"workspace": {"case-workspace.toml": extendWorkspaceConfig()},
		"targeted":  {"case-targeted.toml": extendTargetedConfig()},
		// 覆盖 useDefault 的全部合并语义
		"full": {"case-full.toml": `
title = "full"
description = "differential case"
minVersion = "v8.25.0"

[extend]
useDefault = true
disabledRules = ["aws-access-token", "no-such-rule"]

[[rules]]
id = "custom-rule"
description = "Test custom rule"
regex = '''custom_[a-z0-9]{32}'''
keywords = ["custom_", "CUSTOM_"]
tags = ["test", "custom"]

  [rules.allowlist]
  description = "custom-rule: reviewed"
  regexTarget = "secret"
  regexes = ['''^custom_reviewed$''']

  [[rules.required]]
  id = "custom-helper"

[[rules]]
id = "custom-helper"
regex = '''helper_[a-z]{8}'''
keywords = ["helper_"]

[[rules]]
id = "generic-api-key"
description = "overridden description"
entropy = 3.7
keywords = ["Override_Keyword"]
tags = ["overridden"]

  [[rules.allowlists]]
  description = "generic-api-key: reviewed"
  regexes = ['''^workspace_reviewed$''']

[[rules]]
id = "github-pat"
path = '''(?i)\.txt$'''

  [rules.allowlist]
  description = "github-pat: legacy singular form"
  regexes = ['''^legacy_reviewed$''']

[[allowlists]]
description = "full: global"
regexTarget = "secret"
regexes = ['''^full_global$''']

[[allowlists]]
description = "full: targeted at a default rule"
targetRules = ["private-key"]
regexes = ['''^full_targeted$''']
`},
		// path 嵌套:top 经 path 叠在 base 上,base 再 useDefault
		"path": {
			"base.toml": `
title = "base"
minVersion = "v8.19.0"

[extend]
useDefault = true

[[rules]]
id = "base-rule"
regex = '''base_[a-z]{8}'''
keywords = ["base_"]
tags = ["from-base"]

  [rules.allowlist]
  description = "base-rule: legacy singular form"
  regexes = ['''^base_reviewed$''']

[[rules]]
id = "base-gone"
regex = '''gone_[a-z]{8}'''
keywords = ["gone_"]

[allowlist]
description = "base: global"
regexes = ['''^base_global$''']
`,
			"case-path.toml": `
title = "top"

[extend]
path = "./base.toml"
disabledRules = ["github-refresh-token", "base-gone"]

[[rules]]
id = "base-rule"
regex = '''base_[a-z0-9]{8,}'''
keywords = ["BASE_"]
tags = ["from-top"]

[[rules]]
id = "top-rule"
regex = '''top_[a-z]{8}'''
keywords = ["top_"]

[[allowlists]]
description = "top: global"
regexTarget = "secret"
regexes = ['''^top_global$''']
`,
		},
		// 不含 [extend]:同一条代码路径,作为基准
		"plain": {"case-plain.toml": `
title = "plain"

[[rules]]
id = "only-rule"
regex = '''only_[a-z]{8}'''
keywords = ["only_"]

[allowlist]
description = "plain: global"
regexes = ['''^plain_reviewed$''']
`},
	}
}

func TestExtendMatchesGitleaksNative(t *testing.T) {
	if dir := os.Getenv(nativeDigestEnv); dir != "" {
		// 子进程:只做一次 gitleaks 原生 Translate(extendDepth 从 0 起),把摘要打到 stdout
		emitNativeDigest(t, dir)
		return
	}

	cases := extendDiffCases()
	names := make([]string, 0, len(cases))
	for name := range cases {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for file, content := range cases[name] {
				writeGitleaksConfig(t, dir, file, content)
			}
			native, err := nativeDigestFromSubprocess(t, dir, name, 0)
			if err != nil {
				t.Fatalf("取 gitleaks 原生基准: %v", err)
			}
			var want configDigest
			if err := json.Unmarshal([]byte(native), &want); err != nil {
				t.Fatalf("解析原生基准: %v", err)
			}
			got := digestConfig(loadCustomConfig(t, filepath.Join(dir, fmt.Sprintf(extendDiffTopPattern, name))))

			if !reflect.DeepEqual(got, want) {
				t.Fatalf("与 gitleaks 原生单次 extend 的结果不一致:\n%s", describeDigestDiff(got, want))
			}

			// grepom 加载过 3 次之后,同进程的原生单次结果必须不变:说明 grepom 的加载
			// 没有推进 gitleaks 的包级 extendDepth
			if name == "full" {
				warm, err := nativeDigestFromSubprocess(t, dir, name, 3)
				if err != nil {
					t.Fatalf("取预热后的 gitleaks 原生基准: %v", err)
				}
				if warm != native {
					t.Fatalf("grepom 加载 3 次后原生结果发生变化, extendDepth 被推进:\n%s", describeDigestDiff(got, mustDigest(warm)))
				}
			}
		})
	}
}

func emitNativeDigest(t *testing.T, dir string) {
	name := os.Getenv(nativeDigestCaseEnv)
	if err := os.Chdir(dir); err != nil {
		fmt.Printf("%s%v\n", nativeDigestErrMark, strings.ReplaceAll(err.Error(), "\n", " | "))
		return
	}
	path := filepath.Join(dir, fmt.Sprintf(extendDiffTopPattern, name))

	// 预热:先用 grepom 加载 n 次
	if n, _ := strconv.Atoi(os.Getenv(nativeDigestWarmup)); n > 0 {
		for i := 0; i < n; i++ {
			if _, err := NewScanner(Options{GitleaksConfigPath: path}).loadConfig(); err != nil {
				fmt.Printf("%s%v\n", nativeDigestErrMark, strings.ReplaceAll(err.Error(), "\n", " | "))
				return
			}
		}
	}

	// gitleaks 原生:直接把带 [extend] 的配置交给 Translate
	v := viper.New()
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		fmt.Printf("%s%v\n", nativeDigestErrMark, strings.ReplaceAll(err.Error(), "\n", " | "))
		return
	}
	var vc config.ViperConfig
	if err := v.Unmarshal(&vc); err != nil {
		fmt.Printf("%s%v\n", nativeDigestErrMark, strings.ReplaceAll(err.Error(), "\n", " | "))
		return
	}
	cfg, err := vc.Translate()
	if err != nil {
		fmt.Printf("%s%v\n", nativeDigestErrMark, strings.ReplaceAll(err.Error(), "\n", " | "))
		return
	}
	b, err := json.Marshal(digestConfig(cfg))
	if err != nil {
		fmt.Printf("%s%v\n", nativeDigestErrMark, strings.ReplaceAll(err.Error(), "\n", " | "))
		return
	}
	fmt.Printf("%s%s\n", nativeDigestMarker, b)
}

// nativeDigestFromSubprocess 在新的测试进程里取原生基准;warmup > 0 时先让 grepom 加载 warmup 次。
func nativeDigestFromSubprocess(t *testing.T, dir, name string, warmup int) (string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestExtendMatchesGitleaksNative$")
	cmd.Env = append(os.Environ(),
		nativeDigestEnv+"="+dir,
		nativeDigestCaseEnv+"="+name,
		nativeDigestWarmup+"="+strconv.Itoa(warmup))
	out, err := cmd.CombinedOutput()
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, nativeDigestErrMark):
			return "", fmt.Errorf("子进程: %s\n完整输出:\n%s", strings.TrimPrefix(line, nativeDigestErrMark), out)
		case strings.HasPrefix(line, nativeDigestMarker):
			return strings.TrimPrefix(line, nativeDigestMarker), nil
		}
	}
	if err != nil {
		return "", fmt.Errorf("子进程退出: %v\n%s", err, out)
	}
	return "", fmt.Errorf("子进程没有输出摘要:\n%s", out)
}

func mustDigest(raw string) configDigest {
	var d configDigest
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		panic(err)
	}
	return d
}

// ---- 摘要 ----

// configDigest 是 config.Config 可跨进程比对的摘要:正则取源码字符串,nil 切片统一成空切片。
type configDigest struct {
	Title        string                `json:"title"`
	Description  string                `json:"description"`
	MinVersion   string                `json:"minVersion"`
	Extend       extendDigest          `json:"extend"`
	OrderedRules []string              `json:"orderedRules"`
	Keywords     []string              `json:"keywords"`
	Allowlists   []allowlistDigest     `json:"allowlists"`
	Rules        map[string]ruleDigest `json:"rules"`
}

type extendDigest struct {
	Path          string   `json:"path"`
	URL           string   `json:"url"`
	UseDefault    bool     `json:"useDefault"`
	DisabledRules []string `json:"disabledRules"`
}

type ruleDigest struct {
	Description string            `json:"description"`
	Entropy     float64           `json:"entropy"`
	SecretGroup int               `json:"secretGroup"`
	Regex       string            `json:"regex"`
	Path        string            `json:"path"`
	Tags        []string          `json:"tags"`
	Keywords    []string          `json:"keywords"`
	Allowlists  []allowlistDigest `json:"allowlists"`
	Required    []requiredDigest  `json:"required"`
	SkipReport  bool              `json:"skipReport"`
}

type allowlistDigest struct {
	Description    string   `json:"description"`
	MatchCondition int      `json:"matchCondition"`
	Commits        []string `json:"commits"`
	Paths          []string `json:"paths"`
	RegexTarget    string   `json:"regexTarget"`
	Regexes        []string `json:"regexes"`
	StopWords      []string `json:"stopWords"`
}

type requiredDigest struct {
	RuleID        string `json:"ruleId"`
	WithinLines   *int   `json:"withinLines"`
	WithinColumns *int   `json:"withinColumns"`
}

func digestConfig(cfg config.Config) configDigest {
	d := configDigest{
		Title:       cfg.Title,
		Description: cfg.Description,
		MinVersion:  cfg.MinVersion,
		Extend: extendDigest{
			Path:          cfg.Extend.Path,
			URL:           cfg.Extend.URL,
			UseDefault:    cfg.Extend.UseDefault,
			DisabledRules: strs(cfg.Extend.DisabledRules),
		},
		OrderedRules: strs(cfg.OrderedRules),
		Keywords:     strs(keysOf(cfg.Keywords)),
		Allowlists:   digestAllowlists(cfg.Allowlists),
		Rules:        make(map[string]ruleDigest, len(cfg.Rules)),
	}
	for id, r := range cfg.Rules {
		d.Rules[id] = digestRule(r)
	}
	return d
}

func digestRule(r config.Rule) ruleDigest {
	d := ruleDigest{
		Description: r.Description,
		Entropy:     r.Entropy,
		SecretGroup: r.SecretGroup,
		Tags:        strs(r.Tags),
		Keywords:    strs(r.Keywords),
		SkipReport:  r.SkipReport,
	}
	if r.Regex != nil {
		d.Regex = r.Regex.String()
	}
	if r.Path != nil {
		d.Path = r.Path.String()
	}
	d.Allowlists = digestAllowlists(r.Allowlists)
	for _, req := range r.RequiredRules {
		if req == nil {
			continue
		}
		d.Required = append(d.Required, requiredDigest{RuleID: req.RuleID, WithinLines: req.WithinLines, WithinColumns: req.WithinColumns})
	}
	return d
}

func digestAllowlists(allowlists []*config.Allowlist) []allowlistDigest {
	d := make([]allowlistDigest, 0, len(allowlists))
	for _, a := range allowlists {
		if a == nil {
			continue
		}
		// Allowlist.Validate() 把 Commits / StopWords 去重后用 maps.Keys 重新赋值,
		// 每次 Translate 的顺序都不同,两者语义上是集合,按排序后的内容比对
		ad := allowlistDigest{
			Description:    a.Description,
			MatchCondition: int(a.MatchCondition),
			Commits:        sortedCopy(a.Commits),
			RegexTarget:    a.RegexTarget,
			StopWords:      sortedCopy(a.StopWords),
		}
		for _, p := range a.Paths {
			ad.Paths = append(ad.Paths, p.String())
		}
		for _, re := range a.Regexes {
			ad.Regexes = append(ad.Regexes, re.String())
		}
		d = append(d, ad)
	}
	return d
}

func strs(s []string) []string {
	if s == nil {
		return []string{}
	}
	return append([]string(nil), s...)
}

func sortedCopy(s []string) []string {
	out := strs(s)
	sort.Strings(out)
	return out
}

func keysOf(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// describeDigestDiff 列出两份摘要的差异,便于定位是哪条合并语义偏离了 gitleaks。
func describeDigestDiff(got, want configDigest) string {
	var b strings.Builder
	top := func(name string, g, w interface{}) {
		if !reflect.DeepEqual(g, w) {
			fmt.Fprintf(&b, "%s:\n  grepom: %v\n  原生:   %v\n", name, g, w)
		}
	}
	top("Title", got.Title, want.Title)
	top("Description", got.Description, want.Description)
	top("MinVersion", got.MinVersion, want.MinVersion)
	top("Extend", got.Extend, want.Extend)
	top("OrderedRules", got.OrderedRules, want.OrderedRules)
	top("Keywords", got.Keywords, want.Keywords)
	top("全局 Allowlists", got.Allowlists, want.Allowlists)

	for _, id := range ruleIDs(want.Rules) {
		g, ok := got.Rules[id]
		if !ok {
			fmt.Fprintf(&b, "规则 %s: grepom 缺失\n", id)
			continue
		}
		if !reflect.DeepEqual(g, want.Rules[id]) {
			fmt.Fprintf(&b, "规则 %s:\n  grepom: %+v\n  原生:   %+v\n", id, g, want.Rules[id])
		}
	}
	for _, id := range ruleIDs(got.Rules) {
		if _, ok := want.Rules[id]; !ok {
			fmt.Fprintf(&b, "规则 %s: 原生缺失\n", id)
		}
	}
	if b.Len() == 0 {
		return "(无差异)"
	}
	return b.String()
}
