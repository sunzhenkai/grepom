# Proposal: scan-path-root-normalization

## Why

`grepom scan` 在配置模式（`grepom scan <repo>`）或绝对路径模式（`grepom scan -p /abs/path`）下直接把带完整前缀的 `repoPath` 交给 `gitleaks/v8/sources.Files`。`sources.Files` 在遍历和产出 `Fragment.FilePath` 时保留该前缀，导致：

1. `.gitignore` 含仓库同名二进制或上级目录名（如 `grepom`、`itoolkit`、`data/`）时，`gitignoreToRegex` 产出的 `(.*/)?<name>($|/.*)` 匹配到整仓路径，导致整仓被静默排除并误报干净。
2. `.gitleaksignore` 中不带 commit 的工作区指纹（`<rel-path>:<rule>:<line>`）在绝对路径扫描下因 `finding.File` 带绝对前缀而失效。
3. `Classify` 的在用配置路径否决受上级目录名（如 `config/`、`deploy/`）影响；表格/JSON/MCP 输出的 `file` 字段口径与 `-p .` 及 `--history` 不一致。

## What Changes

- 在 `scanner/` 新增 `repoFilesSource` 实现 `sources.Source`，工作区遍历时统一将路径归一化为相对扫描根的 `/` 分隔路径（单文件目标取文件名），再做 allowlist 剪枝并复用 `sources.File` 进行分块读取、二进制跳过与归档处理。
- `Scanner.ScanDirResult` 改用 `repoFilesSource`；移除 `cmd/push.go` 中临时绕过 `resolvePushScanDir`。
- 补充单测覆盖绝对路径 vs `-p .` 一致性、自名 `.gitignore`、工作区 `.gitleaksignore` 指纹、父目录名不误否决 `Classify`、单文件扫描及 `--history` 相对路径回归。
- 更新 `openspec/specs/secret-scanning/spec.md`，明确工作区与历史扫描的路径归一化要求。
