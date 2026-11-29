## 现状与证据

- `scanner/scanner.go` 内嵌 gitleaks v8.30.1；此前的过滤只有 `.gitignore` → allowlist 与各仓 `.gitleaksignore`。
- `.gitleaksignore` 指纹 = `file:rule:line`（工作区）/ `commit:file:rule:line`（历史），行号一移即失效。
- gitleaks allowlist 只有 paths / regexes / stopwords，表达不了结构特征；`[extend] useDefault = true` 在库模式下可用（`config.extendDefault` → `defaultViperConfig.Translate()`，allowlists 为追加）。
- 一次真实排查：165 条 / 43 个不同值。带「测试 / 文档位置即排除」的初版方案被否决——自检发现带随机尾巴的真格式 key（`fake-key-Xk3Qm9vT2Lp7`、`hf_RrTz…`）会被误判；改成严格字典切分后，合成样本 47/47、随机压测 76 万条 0 误杀。

## 契约

### 判定器（`scanner` 包）

```go
// Classify 判断一条发现项的值是否「明显不可能是真实凭据」。
// 排除只凭值自身的证据；file 只用来否决（在用配置位置），绝不用来授予。
func Classify(secret, file, rule string) (IgnoreReason, bool)
```

`IgnoreReason` 取值：`placeholder`（T1）；`sequential-key`、`dictionary-key`、`test-marker-key`、`identifier`、`sequence-blocks`（T2）。

### 结果结构

```go
type Result struct {
    Findings []Finding  // 需要报告的发现项
    Ignored  []Ignored  // 被自动过滤的发现项，仅供审计
}
type Ignored struct {
    Finding
    Reason IgnoreReason `json:"ignored_reason"`
}
```

- `Options.Strict` 为 true 时关闭过滤，`Ignored` 恒为空。
- `ScanDirResult` / `ScanGitHistoryResult` 返回 `*Result`；`ScanDir` / `ScanGitHistory` 保留旧签名，只返回 `Findings`。

### CLI

- `grepom scan [--show-ignored] [--strict]`、`grepom push [--strict]`。
- 表格：汇总后固定一行 `Ignored N obviously-fake value(s): <原因分布>.`；`--show-ignored` 时按仓库列出 `[ignored: <reason>]` 行，secret 仍脱敏。
- JSON：默认只有报告项；`--show-ignored` 时忽略项一并输出并带 `ignored_reason`。
- `push`：忽略项不拦截，只打印计数。

### 工作区 gitleaks.toml

配置模式下未给 `--gitleaks-config` 时，加载 `.grepom.yml` 所在目录的 `gitleaks.toml`（其次 `.gitleaks.toml`），stderr 提示 `Using gitleaks config: …`。不从被扫描仓库内部加载，避免第三方仓库自带配置削弱扫描。

## 判定规则

- **T1 占位符（任何位置）**：含模板语法 `<…>` / `{{`；或含占位词（your / here / changeme / replace / insert / todo / redacted …）且其余部分可完全切分。
- **T2 假值证据（在用配置位置否决）**：
  1. 密钥前缀 + 顺序主体（总长 ≥ 8；字母 / 数字各自严格单调，允许 z→a 绕回；字母数字交错时取两个子序列）
  2. 密钥前缀 + 纯词表主体
  3. 测试 / 假值标记 + key 形状（有密钥前缀，或含 key / token / secret / credential 名词）+ 纯词表主体
  4. 整个值是标识符（≥ 2 个含字母的连续段、无数字、含 key / token / secret / api / access）
  5. 多段顺序组合（≥ 2 个字母块 + ≥ 2 个数字块且均 ≥ 4 位；或单个字母块与单个数字块均 ≥ 8 位）
- **纯词表主体**：按驼峰与字母 / 数字边界拆块后，每个字母块恰好切成词表词或顺序串（字母 ≥ 3 位），每个数字块 ≤ 4 位或顺序串（≥ 4 位）。不允许任意短碎片。
- **永不自动排除**：`private-key` 规则；长度 > 120；口令形状（含 password / passwd / pwd，或 test + 数字且无 key 名词）；任何含随机块的值。
- **在用配置否决**：`.env*`（`.example` / `.sample` / `.template` 等除外）、Dockerfile / compose、CI（`.github/workflows/`、`.gitlab-ci.yml`、Jenkinsfile 等）、IaC（`*.tf`、k8s、helm、deploy、ansible、infra）、运行时配置（`config/`、`src/main/resources/`、`application*.yml`、`settings.py`）、凭据文件（`.npmrc` / `.pypirc` / `.netrc`、credentials、secrets.*、pem / key / p12 / pfx）、Makefile / justfile。

## 取舍

- **后置过滤而不是只写 gitleaks TOML**：TOML 表达不了结构特征；后置过滤还能保留被排除项供审计。TOML 留给「不是 key」的显式豁免（模型名、变量名、指纹）。
- **不用路径授予排除**：真 secret 常被贴进测试文件和 README。位置只在「在用配置」处否决弱证据。
- **口令形状不处理**：`secret_12345678`、`hela_sk_secret1234` 与真人起的弱口令无法区分（`test123` 是常见真口令），留给 `.gitleaksignore`。
- **密钥前缀清单保持很短**：`sk` / `pk` / `tok` / `ghp` / `AKIA` 等常见格式，只用来表达「这是 key 不是口令」。

## 兼容性、取舍与回滚

- 默认行为变化：占位符 / 假值不再出现在报告里，`push` 不再因此拦截；`--strict` 可退回，被排除项始终可列出。
- 旧 `ScanDir` / `ScanGitHistory` 签名不变，MCP 仅新增字段。
- 回滚：revert 本 change；日常使用 `--strict`。

## 验证策略

- 单测：真实排查值表驱动 + 合成样本（真格式 key 在测试 / 文档 / `.env.example`、人起的口令在测试与 README）+ 固定种子随机压测（26 种真实格式 × 2000 × 3 种位置）+ 常见弱口令 + 端到端（真实 gitleaks 规则）。
- 回放：165 条排查记录与独立 Python 原型逐条一致。
- 集成：真实仓库三方对比，`--strict` = 默认 + `--show-ignored`。
