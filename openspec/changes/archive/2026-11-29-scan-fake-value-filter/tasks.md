## 1. 判定器

- [x] 1.1 新增 `scanner/fake.go`：`IgnoreReason` 与 `Classify(secret, file, rule)`，实现 T1 占位符、T2 五类假值证据、在用配置否决、永不排除条件；词表 / 前缀 / 在用配置清单内嵌
- [x] 1.2 新增 `scanner/fake_test.go`：真实排查值表驱动（43 个值）、在用配置否决、真格式值在任何位置保留、其他假值形态、`isLiveConfig`、固定种子随机压测、常见弱口令、永不排除条件
- [x] 1.3 端到端：真实 gitleaks 规则检出占位符与私钥，默认结果只含私钥且忽略项带原因，`Strict` 下恢复

## 2. 扫描层分流

- [x] 2.1 `scanner/scanner.go` 新增 `Result{Findings, Ignored}`、`Ignored`、`Options.Strict`
- [x] 2.2 新增 `ScanDirResult` / `ScanGitHistoryResult`，`ScanDir` / `ScanGitHistory` 保留旧签名改为薄封装
- [x] 2.3 `convertFindings` 按 `Classify` 分流为报告项与忽略项

## 3. CLI

- [x] 3.1 `cmd/scan.go` 新增 `--show-ignored` / `--strict`；三条扫描路径（`-p`、配置模式、当前目录）均收集报告项与忽略项
- [x] 3.2 表格汇总固定输出 `Ignored N obviously-fake value(s): <原因分布>.`，`--show-ignored` 时按仓库列出 `[ignored: <reason>]` 行且 secret 脱敏
- [x] 3.3 JSON 输出在 `--show-ignored` 下附带忽略项与 `ignored_reason` 字段
- [x] 3.4 `cmd/push.go` 新增 `--strict`；忽略项不拦截、打印计数
- [x] 3.5 `cmd/mcp_tools.go` 的 `grepom_scan` 改用 `ScanDirResult`，返回值新增 `ignored`
- [x] 3.6 新增 `cmd/scan_test.go`：工作区配置发现、表格忽略计数 / 列出 / 仅忽略项 / 无忽略项、JSON `ignored_reason`

## 4. 工作区 gitleaks.toml 自动加载

- [x] 4.1 `cmd/scan.go` 新增 `resolveGitleaksConfig`：显式 `--gitleaks-config` 优先，否则依次查找配置目录下的 `gitleaks.toml` / `.gitleaks.toml`，并在 stderr 提示
- [x] 4.2 新增 `scanner/workspace_config_test.go`：`[extend] useDefault = true` 叠加默认规则，自定义 allowlist 追加生效

## 5. 清理与验证

- [x] 5.1 全量验证：`go build ./...`、`go vet ./...`、`go test ./...` 通过；新增文件 `gofmt -s` 干净
- [x] 5.2 回放：165 条排查记录与独立原型逐条一致（排除 61：占位符 33、T2 28；9 个须保留值全部保留）
- [x] 5.3 真实仓库三方对比：6 个仓库均满足 `--strict` = 默认 + `--show-ignored`
- [x] 5.4 真实工作区：配置模式自动加载 `gitleaks.toml`（stderr 提示），显式豁免与内置过滤叠加生效

## 6. 文档同步

- [x] 6.1 更新 `README.md` 与 `README_en.md` 的 scan / push 用法（`--show-ignored`、`--strict`、工作区 `gitleaks.toml`）
- [x] 6.2 本次修改的三个主 spec（`secret-scanning` / `push-guard` / `mcp-tools`）首行由历史遗留的 delta 头 `## ADDED Requirements` 改为 `## Requirements`，并补上 openspec 2.2.0 归档要求的标题与 `## Purpose` 节；需求内容不变，其余历史 spec 不动
