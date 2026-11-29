## Why

`grepom scan` / `grepom push` 把占位符和测试夹具里的假 key 与真实泄露一视同仁地报告。一次全量排查得到 165 条发现、43 个不同值，人工逐条核对后没有一条需要轮换，却要靠在各仓 `.gitleaksignore` 里按指纹（`file:rule:line` / `commit:file:rule:line`）逐条压制——行号一移就复发，new-api 一个仓写了 68 行。gitleaks 自身的 allowlist 只能写路径 / 正则 / stopword，表达不了「顺序键盘串」「主体全是字典词」这类结构特征。

而测试文件、README 恰恰是真实 secret 常被贴进去的地方，所以不能把「位于测试 / 文档位置」当作排除理由。

## What Changes

- **明显假值自动过滤（默认开启）**：`scanner` 包新增判定器，只凭值自身的证据把发现项分流为「报告项 + 忽略项」。
  - T1 占位符（`sk-YOUR_TOKEN`、`{{…}}`、`<…>`）：任何位置都忽略。
  - T2 假值证据（密钥前缀 + 顺序主体、密钥前缀 + 纯词表主体、测试标记 + key 形状 + 纯词表主体、整个值是标识符、多段顺序组合）：默认忽略，但出现在「在用配置」位置（`.env*`、compose、CI、IaC、运行时配置、凭据文件、Makefile）时否决。
  - 永不自动排除：`private-key` 规则、长度超过 120 的值、口令形状的值、任何含随机块的值。
- **位置只否决、不授予**：测试文件、README 等位置不构成排除理由。
- **审计与开关**：`scan --show-ignored` 逐条列出被忽略项及原因，汇总行固定打印忽略计数；`scan --strict` / `push --strict` 关闭过滤；JSON 输出在 `--show-ignored` 下附带 `ignored_reason` 字段。
- **push**：被忽略项不再拦截推送，打印计数。
- **MCP**：`grepom_scan` 返回值新增 `ignored` 计数。
- **工作区 `gitleaks.toml` 自动加载**：配置模式下未给 `--gitleaks-config` 时，加载 `.grepom.yml` 所在目录的 `gitleaks.toml`（其次 `.gitleaks.toml`），用于按值写稳定的显式豁免，替代按行号绑定的指纹；不从被扫描仓库内部加载配置。
- **文档同步**：README / README_en 的 scan、push 用法。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `secret-scanning`：新增「自动排除明显假值」「文件位置只否决、不授予自动排除」「自动排除可关闭、可审计」三个需求；表格汇总、JSON 输出、自定义 gitleaks 配置三个需求按新行为修改。
- `push-guard`：push 忽略明显假值并新增 `--strict`；「push 命令在推送前自动扫描当前目录」按新行为修改。
- `mcp-tools`：`grepom_scan` 返回值新增 `ignored` 计数。

## Impact

- **代码**：`scanner/fake.go`（判定器）、`scanner/scanner.go`（`Result` / `Ignored` / `Options.Strict`、`ScanDirResult` / `ScanGitHistoryResult`）、`cmd/scan.go`、`cmd/push.go`、`cmd/mcp_tools.go`。
- **兼容性**：`ScanDir` / `ScanGitHistory` 旧签名保留。默认行为变化——明显假值不再出现在报告里、不再拦截 push，可用 `--strict` 退回。
- **测试**：`scanner/fake_test.go`（真实排查值 + 合成样本 + 固定种子随机压测 + 常见口令 + 端到端）、`scanner/workspace_config_test.go`（`extend.useDefault` 叠加默认规则）、`cmd/scan_test.go`（输出与工作区配置发现）。
- **验证基线**：165 条排查记录回放与独立原型逐条一致（61 条排除，9 个须保留值全部保留）；真实仓库三方对比 `--strict` = 默认 + `--show-ignored`。
- **残余风险**：人起的、长得像假值且真在用的测试凭据，只要不在在用配置位置，仍会被排除；靠可列出的忽略项、`--strict` 和默认开启的计数行兜底。
