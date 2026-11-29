package scanner

import (
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// triage 用例来自一次真实的密钥排查。格式像真 key 的外部值用同形状的合成样本代替，
// 不把别的仓库里的值搬进本仓。
//
// 本文件里的值全部是合成样本或已确认的测试值。带厂商前缀的「必须照常报告」样本用
// keySample 在运行时拼出：源码里不留完整的真格式字面量（GitHub push protection 不认
// gitleaks:allow 注释）；仍会被本仓自己的密钥扫描命中的行逐行标注 `gitleaks:allow`。

// keySample 把真格式样本按片段拼回。
func keySample(parts ...string) string { return strings.Join(parts, "") }
func TestClassifyTriageValues(t *testing.T) {
	const (
		docs    = "docs/api/api_auth.md"
		goTest  = "internal/api/settings_test.go"
		source  = "relay/channel/task/jimeng/adaptor.go"
		tokenGo = "controller/token_test.go"
	)

	tests := []struct {
		name   string
		secret string
		file   string
		rule   string
		want   IgnoreReason // 空表示必须照常报告
	}{
		// ---- T1 占位符：任何位置 ----
		{"占位符 token", "sk-YOUR_TOKEN", "docs/seedance-video-api.md", "curl-auth-header", IgnorePlaceholder},
		{"占位符出现在 .env 也排除", "sk-YOUR_TOKEN", ".env", "curl-auth-header", IgnorePlaceholder},

		// ---- T2 顺序主体 ----
		{"AWS 顺序 key", "AKIAABCDEFGHIJKLMNOP", "internal/acp/config_credentials_test.go", "aws-access-token", IgnoreSequential},
		{"sk 顺序主体", "sk-1234567890abcdefghij", "platform/packages/tool-runtime/src/net-probe.test.ts", "generic-api-key", IgnoreSequential},
		{"tok 顺序主体", "tok_abcd1234", "tests/test_stats.py", "generic-api-key", IgnoreSequential},
		{"tok 交错顺序", "tok_a1b2c3d4", "platform/apps/agent-web/src/lib/mock.ts", "generic-api-key", IgnoreSequential},

		// ---- T2 测试标记 + key 形状 ----
		{"测试 key", "sk-test-key-12345678", goTest, "generic-api-key", IgnoreTestMarker},
		{"集成测试 key", "sk-integration-test-key-12345678", "internal/api/integration_test.go", "generic-api-key", IgnoreTestMarker},
		{"test 开头的 api key", "test-api-key-0123456789abcdef", "platform/apps/agent-api/src/mcp/auth.test.ts", "generic-api-key", IgnoreTestMarker},

		// ---- T2 前缀 + 纯词表主体 ----
		{"前缀 + secret", "sk-secret-123456", "src/api/providers.test.ts", "generic-api-key", IgnoreDictionary},
		{"前缀 + 全大写标识符", "sk-ADMIN_TOKEN", "docs/volc-asset-api.md", "curl-auth-header", IgnoreDictionary},
		{"access_token", "access_token", docs, "curl-auth-header", IgnoreDictionary},

		// ---- T2 多段顺序组合 ----
		{"顺序块 1", "abcd1234efgh5678", tokenGo, "generic-api-key", IgnoreSequence},
		{"顺序块 2", "ijkl1234mnop5678", tokenGo, "generic-api-key", IgnoreSequence},
		{"顺序块 3", "qrst1234uvwx5678", tokenGo, "generic-api-key", IgnoreSequence},
		{"顺序块 4（z→a 绕回）", "yzab1234cdef5678", tokenGo, "generic-api-key", IgnoreSequence},

		// ---- 口令形状：即使在测试文件里也不排除，和真人起的弱口令分不开 ----
		{"secret + 顺序数字", "secret_12345678", "platform/scripts/data-boundary/scanner.test.ts", "generic-api-key", ""},
		{"自定义前缀 + secret", "hela_sk_secret1234", "src/api/settings.test.ts", "generic-api-key", ""},                               // gitleaks:allow
		{"actual env secret", "actual-env-secret-123", "tests/test_dotf_core.py", "generic-api-key", ""},                          // gitleaks:allow
		{"actual environment secret", "actual-environment-secret-987", "tests/test_runner_state_retry.py", "generic-api-key", ""}, // gitleaks:allow
		{"resolved secret", "resolved-secret-12345", "platform/packages/tool-runtime/src/index.test.ts", "generic-api-key", ""},   // gitleaks:allow
		{"admission key", "admission-key-1", "platform/packages/agent-run-admission/src/index.test.ts", "generic-api-key", ""},    // gitleaks:allow
		{"write token", "write123", "README.md", "curl-auth-header", ""},
		{"8 位随机体 token", "tok_e5f60718", "platform/apps/agent-web/src/lib/mock.ts", "generic-api-key", ""}, // gitleaks:allow

		// ---- 不是 key：判定器不管，交给显式 allowlist ----
		{"模型名（测试文件）", "jimeng_ti2v_v30_pro", "plugins/jimeng_responses_test.go", "generic-api-key", ""},
		{"模型名（源码）", "jimeng_ti2v_v30_pro", source, "generic-api-key", ""},
		{"模型名 2", "jimeng_vgfm_t2v_l20", "plugins/jimeng_responses_test.go", "generic-api-key", ""},
		{"模型名 3", "jimeng_t2v_v30", "plugins/jimeng_responses_test.go", "generic-api-key", ""},
		{"模型名 4", "jimeng_t2v_v30_1080p", "plugins/jimeng_responses_test.go", "generic-api-key", ""},
		{"模型名 5", "jimeng_v30_pro", source, "generic-api-key", ""},
		{"模型名（kebab）", "claude-3-7-sonnet", "relay/helper/reasoning_suffix_test.go", "generic-api-key", ""},
		{"过滤条件名", "forbidden_403", "platform/apps/agent-api/src/api-stats/store.ts", "generic-api-key", ""},
		{"构建产物名", "nightly-amd64", ".github/workflows/docker-image-nightly.yml", "generic-api-key", ""},
		{"构建产物名 2", "nightly-arm64", ".github/workflows/docker-image-nightly.yml", "generic-api-key", ""},
		{"驼峰变量名", "pro25MinBudget", "relay/channel/gemini/relay-gemini.go", "generic-api-key", ""},
		{"驼峰变量名 2", "pro25MaxBudget", "relay/channel/gemini/relay-gemini.go", "generic-api-key", ""},

		// ---- 格式像真 key：一律保留 ----
		{"Google key 形状", keySample("AIz", "aBq7Xk2Wm9Tz4Rn6Lp3Vc8Yd5Fg1Hs0J"), "common/str.go", "gcp-api-key", ""},
		{"JWT", keySample("eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9", ".eyJzdWIiOiIxMjM0NTY3ODkwIn0",
			".dozjgNryP4J3jVmNHl0w5N0XgL0n3I9PlFUP0THsR8U"),
			".github/ISSUE_TEMPLATE/config.yml", "jwt", ""},
		{"32 位 hex 常量", "9b4f1c7e2a8d6035f1c4b9e7a2d80536", "middleware/auth.go", "generic-api-key", ""},
		{"sha256 指纹", "6f3a9c1e7b2d4850a9e6c1f3b7d2048e9a5c1f7b3d6e8a0c2f4b6d8e1a3c5f7b",
			"openspec/changes/x/evidence/promotion-dry-run.json", "generic-api-key", ""},
		{"base64 值", "c2lnbi1sb2NhbC1kZXYtbWFzdGVyLWtleQ==", "platform/scripts/smoke-local-stack.mjs", "generic-api-key", ""},
		{"PEM 头代码片段", `-----BEGIN PRIVATE KEY-----", "")` + "\n\t" + `privateKeyPEM = strings.ReplaceAll(`, // gitleaks:allow
			"relay/channel/vertex/service_account.go", "private-key", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Classify(tt.secret, tt.file, tt.rule)
			if !ok {
				got = ""
			}
			if got != tt.want {
				t.Errorf("Classify(%q, %s) = %q, %v; want %q", tt.secret, tt.file, got, ok, tt.want)
			}
		})
	}
}

// 在用配置位置只否决、不授予：弱证据的假值在这里必须保持报告，字面占位符除外。
func TestClassifyLiveConfigVeto(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		file   string
		want   IgnoreReason
	}{
		{"test key 在 .env", "test-api-key-123456", ".env", ""},
		{"sk 测试 key 在 .env", "sk-test-key-12345678", ".env", ""},
		{"短 sk 在 .env", "sk-1234", ".env", ""},
		{"顺序 token 在 compose", "tok_abcd1234", "docker-compose.yml", ""},
		{"AWS 顺序 key 在 CI", "AKIAABCDEFGHIJKLMNOP", ".github/workflows/ci.yml", ""},
		{"顺序块在 config", "abcd1234efgh5678", "config/app.yaml", ""},
		{"测试 key 在 config 目录源码", "sk-test-key-12345678", "config/defaults.go", ""},
		{"占位符在 .env 仍排除", "sk-YOUR_TOKEN", ".env", IgnorePlaceholder},
		{"占位符在 .env.example 仍排除", "sk-YOUR_TOKEN", ".env.example", IgnorePlaceholder},
		{"短 sk 在 README 排除", "sk-1234", "README.md", IgnoreDictionary},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Classify(tt.secret, tt.file, "generic-api-key")
			if !ok {
				got = ""
			}
			if got != tt.want {
				t.Errorf("Classify(%q, %s) = %q, %v; want %q", tt.secret, tt.file, got, ok, tt.want)
			}
		})
	}
}

// 全部为随手编造的格式样本，不是任何真实服务的凭据。
// 重点覆盖：真 secret 写在测试 / 文档位置时必须保留（位置不授予排除）。
func TestClassifyKeepsRealLookingSecretsAnywhere(t *testing.T) {
	cases := []struct {
		name   string
		secret string
		file   string
		rule   string
	}{
		// 真格式 key 出现在测试 / 文档位置
		{"openai 形状", keySample("sk-pr", "oj-Xq7Tz2Wm9Rv5Kp3Ln8Bc4Df6Gh1J0sEy"), "internal/api/openai_test.go", "openai-api-key"},
		{"anthropic 形状", keySample("sk-an", "t-api03-Xq7Tz2Wm9Rv5Kp3Ln8Bc4Df6Gh1J0sEy"), ".env.example", "anthropic-api-key"},
		{"github pat 形状", keySample("gh", "p_Xk3Qm9vT2Lp7wRz5nBc8yHd4fJ6aG1sE"), "src/auth.test.ts", "github-pat"},
		{"stripe test 形状", keySample("sk_te", "st_51J2Lk9xLKjFzqQv3mN8pR2sT4uV6wXyZ"), "tests/payment_spec.rb", "stripe-access-token"},
		{"stripe live 形状", keySample("pk_li", "ve_Xk3Qm9vT2Lp7wRz5nBc8yHd4fJ6aG1sE"), "README.md", "stripe-access-token"},
		{"AWS 文档示例 key", "AKIAIOSFODNN7EXAMPLE", ".env.example", "aws-access-token"},
		{"AWS 文档示例 secret", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", ".env.example", "aws-access-token"},
		{"google 形状", keySample("AIz", "aBq7Xk2Wm9Tz4Rn6Lp3Vc8Yd5Fg1Hs0J"), "docs/quickstart.md", "gcp-api-key"},
		{"slack 形状", keySample("xox", "b-1234567890123-1234567890123-Km7Xp2Qr9Zt4Wn6Lb"), "tests/slack_test.go", "slack-access-token"},
		{"hf 形状", keySample("h", "f_RrTzXcVbNaSdFfGhJkLpOiUyTrEwQzXcVbNmAsDfGh"), "tests/hf_test.go", "huggingface-access-token"},
		{"test_ 开头的真格式 key", keySample("test_s", "k_Xk3Qm9vT2Lp7wRz5nBc8yHd4fJ"), "tests/checkout_test.go", "generic-api-key"},
		{"JWT", keySample("eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9", ".eyJzdWIiOiIxMjM0NTY3ODkwIn0",
			".dozjgNryP4J3jVmNHl0w5N0XgL0n3I9PlFUP0THsR8U"),
			"src/auth.test.ts", "jwt"},
		{"私钥", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEAxq7Tz2Wm9Rv5Kp3Ln8Bc4Df6Gh1J0sEy\n-----END RSA PRIVATE KEY-----",
			"testdata/jwt.pem", "private-key"},
		{"通用 key", "Kq8Zt3Xw7Rv5Nm2Jh9Bc4Df6Gp1Ls0Ye", "src/config.test.ts", "generic-api-key"}, // gitleaks:allow
		{"base64", "c2FnZS1sb2NhbC1kZXYtc2VjcmV0LW1hc3Rlci1reTE=", "tests/smoke.test.ts", "generic-api-key"},
		// 假词 + 随机尾巴：尾巴可能是真 key
		{"fake + 随机尾巴", "fake-key-Xk3Qm9vT2Lp7", "tests/a.ts", "generic-api-key"},
		{"test 前缀 + 随机尾巴", "sk-test-Xq7Tz2Wm9Rv", "tests/a.ts", "generic-api-key"},
		// 人起的口令写在测试 / 文档里
		{"test 库口令", "postgres_test_pass_2024", "tests/conftest.py", "generic-api-key"},
		{"redis test 口令", "redis-test-2024", "tests/conftest.py", "generic-api-key"},
		{"e2e 配置里的 key", "Kq8Zt3Xw7Rv5Nm2Jh9Bc4Df6Gp1Ls0Ye", "tests/e2e/config.json", "generic-api-key"}, // gitleaks:allow
		{"README 里的内部 token", "deploy-secret-2024", "README.md", "generic-api-key"},
		{"docs 里的 token", "deploy-token-9f3k2m7q", "docs/ops.md", "generic-api-key"},
		{"连接串", "postgres://app:S3mPl3!x@db:5432/app", "tests/a.test.ts", "generic-api-key"},
		{"test 口令", "test-password-2024", "tests/a.test.ts", "generic-api-key"},
		{"test123", "test123", "tests/a.test.ts", "generic-api-key"},
		{"test + 数字", "test_12345678", "tests/a.test.ts", "generic-api-key"},
		{"弱口令 admin", "admin12345678", "src/auth.ts", "generic-api-key"},
		{"弱口令 abcdef", "abcdef123456", "src/auth.ts", "generic-api-key"},
		{"mock + 非顺序尾巴", "mock-key-qz7x", "tests/a.test.ts", "generic-api-key"},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if reason, ok := Classify(tt.secret, tt.file, tt.rule); ok {
				t.Errorf("Classify(%q, %s, %s) = %q; 真格式的值必须照常报告", tt.secret, tt.file, tt.rule, reason)
			}
		})
	}
}

func TestClassifyOtherFakeShapes(t *testing.T) {
	tests := []struct {
		secret string
		want   IgnoreReason
	}{
		{"mock-key-abc", IgnoreTestMarker},
		{"fake-secret-key-1", IgnoreTestMarker},
		{"example-api-key", IgnoreTestMarker},
		{"test-token-123", IgnoreTestMarker},
		{"sk-api-key-123456", IgnoreDictionary},
		{"ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890", IgnoreSequential},
		{"1234567890abcdefghij", IgnoreSequence},
		{"abcdefgh12345678", IgnoreSequence},
		{"api-key-123456", IgnoreDictionary},
		{"{{OPENAI_KEY}}", IgnorePlaceholder},
		{"sk-<your-key>", IgnorePlaceholder},
		{"Bearer {{ .Values.token }}", IgnorePlaceholder},
		{"pk_test_dummy", IgnoreTestMarker},
	}
	for _, tt := range tests {
		t.Run(tt.secret, func(t *testing.T) {
			got, ok := Classify(tt.secret, "tests/x.test.ts", "generic-api-key")
			if !ok || got != tt.want {
				t.Errorf("Classify(%q) = %q, %v; want %q", tt.secret, got, ok, tt.want)
			}
		})
	}
}

func TestIsLiveConfig(t *testing.T) {
	tests := []struct {
		file string
		want bool
	}{
		{".env", true},
		{".env.local", true},
		{".env.production", true},
		{".env.example", false},
		{".env.sample", false},
		{"deploy/.env.staging", true},
		{"Dockerfile", true},
		{"docker-compose.yml", true},
		{".github/workflows/ci.yml", true},
		{".gitlab-ci.yml", true},
		{"main.tf", true},
		{"k8s/app.yaml", true},
		{"deploy/infra/app.yml", true},
		{"src/main/resources/application.yml", true},
		{"config/app.yaml", true},
		{"settings.py", true},
		{".npmrc", true},
		{"Makefile", true},
		{"server.pem", true},
		{"tests/a.test.ts", false},
		{"README.md", false},
		{"internal/acp/config_credentials_test.go", false},
		{"src/lib/mock.ts", false},
	}

	for _, tt := range tests {
		if got := isLiveConfig(tt.file); got != tt.want {
			t.Errorf("isLiveConfig(%q) = %v; want %v", tt.file, got, tt.want)
		}
	}
}

// 固定种子随机生成多种真实格式的 key，一条都不能被判成假值。
// 全部为随机样本，不对应任何真实凭据。
func TestClassifyRandomRealFormatKeysAreKept(t *testing.T) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	const hex = "0123456789abcdef"
	const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	rnd := rand.New(rand.NewSource(20261129))
	pick := func(alphabet string, n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rnd.Intn(len(alphabet))]
		}
		return string(b)
	}
	uuid := func() string {
		return pick(hex, 8) + "-" + pick(hex, 4) + "-" + pick(hex, 4) + "-" + pick(hex, 4) + "-" + pick(hex, 12)
	}
	formats := []struct {
		name string
		gen  func() string
	}{
		{"openai", func() string { return "sk-" + pick(letters, 48) }},
		{"sk-proj", func() string { return "sk-proj-" + pick(letters, 164) }},
		{"sk-ant", func() string { return "sk-ant-api03-" + pick(letters, 95) }},
		{"github", func() string { return "ghp_" + pick(letters, 36) }},
		{"github_pat", func() string {
			return "github_pat_" + pick(letters, 11) + "_" + pick(letters, 59) + "_" + pick(letters, 82)
		}},
		{"slack", func() string {
			return "xoxb-" + pick("0123456789", 12) + "-" + pick("0123456789", 12) + "-" + pick(letters, 24)
		}},
		{"hf", func() string { return "hf_" + pick(letters, 34) }},
		{"gitlab", func() string { return "glpat-" + pick(letters, 20) }},
		{"aws", func() string { return "AKIA" + pick("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", 16) }},
		{"google", func() string { return "AIza" + pick(letters, 35) }},
		{"shopify", func() string { return "shpat_" + pick(hex, 32) }},
		{"npm", func() string { return "npm_" + pick(letters, 36) }},
		{"stripe_live", func() string { return "sk_live_" + pick(alnum, 24) }},
		{"stripe_test", func() string { return "sk_test_" + pick(alnum, 24) }},
		{"base62_8", func() string { return pick(letters, 8) }},
		{"base62_12", func() string { return pick(letters, 12) }},
		{"base62_16", func() string { return pick(letters, 16) }},
		{"base62_20", func() string { return pick(letters, 20) }},
		{"base62_32", func() string { return pick(letters, 32) }},
		{"base62_48", func() string { return pick(letters, 48) }},
		{"base62_64", func() string { return pick(letters, 64) }},
		{"hex32", func() string { return pick(hex, 32) }},
		{"hex64", func() string { return pick(hex, 64) }},
		{"uuid", uuid},
		{"jwt", func() string {
			return pick(letters+"-_", 36) + "." + pick(letters+"-_", 36) + "." + pick(letters+"-_", 43)
		}},
		{"short_sk", func() string { return "sk-" + pick(letters, 16) }},
	}

	const perFormat = 2000
	for _, f := range formats {
		for i := 0; i < perFormat; i++ {
			secret := f.gen()
			for _, file := range []string{"tests/x.test.ts", "README.md", "internal/acp/config_credentials_test.go"} {
				if reason, ok := Classify(secret, file, "generic-api-key"); ok {
					t.Fatalf("%s 格式的随机 key 被误判为假值: %q (%s) in %s", f.name, secret, reason, file)
				}
			}
		}
	}
}

func TestClassifyCommonPasswordsAreKept(t *testing.T) {
	common := strings.Fields(`123456 password 12345678 qwerty abc123 monkey letmein dragon 111111 iloveyou
trustno1 sunshine master welcome shadow superman qazwsx michael football baseball welcome1 1q2w3e4r
princess admin123 passw0rd hello123 charlie zaq12wsx password1 passwd123 qwerty123 abcd1234 123456789
abcdefgh 1234qwer asdf1234 a1b2c3d4 1qaz2wsx test123 testpass testpassword secret123 admin123456
root1234 toor pass1234`)
	for _, p := range common {
		if reason, ok := Classify(p, "tests/x.test.ts", "generic-api-key"); ok {
			t.Errorf("常见口令 %q 被误判为假值 (%s)", p, reason)
		}
	}
}

func TestClassifyNeverRules(t *testing.T) {
	if _, ok := Classify("sk-YOUR_TOKEN", "tests/a.test.ts", "private-key"); ok {
		t.Error("private-key 规则即使值是占位符也不应自动排除")
	}
	long := "sk-" + strings.Repeat("test-key-", 20)
	if _, ok := Classify(long, "tests/a.test.ts", "generic-api-key"); ok {
		t.Error("超过长度上限的值不应自动排除")
	}
}

// 端到端：真实 gitleaks 规则检出占位符后，默认结果里不出现，Strict 下恢复。
func TestScanDirResultFiltersFakeValues(t *testing.T) {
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

	res, err := NewScanner(Options{}).ScanDirResult(context.Background(), dir)
	if err != nil {
		t.Fatalf("ScanDirResult error: %v", err)
	}
	if len(res.Ignored) != 1 || res.Ignored[0].Reason != IgnorePlaceholder || res.Ignored[0].Secret != "sk-YOUR_TOKEN" {
		t.Fatalf("期望忽略 1 条占位符，实际: %+v", res.Ignored)
	}
	if len(res.Findings) != 1 || res.Findings[0].RuleID != "private-key" {
		t.Fatalf("期望只报告 private-key，实际: %+v", res.Findings)
	}

	strict, err := NewScanner(Options{Strict: true}).ScanDirResult(context.Background(), dir)
	if err != nil {
		t.Fatalf("ScanDirResult (strict) error: %v", err)
	}
	if len(strict.Ignored) != 0 || len(strict.Findings) != 2 {
		t.Fatalf("Strict 下应报告全部 2 条且不忽略，实际: findings=%d ignored=%d", len(strict.Findings), len(strict.Ignored))
	}
}
