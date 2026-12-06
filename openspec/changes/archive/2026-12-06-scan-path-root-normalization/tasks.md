# Tasks: scan-path-root-normalization

- [x] 核对 `gitleaks/v8/sources` 接口与 `sources.Git` 路径口径，确认归一化落点
- [x] 实现 `scanner/files_source.go`（`repoFilesSource`）并在 `scanner/scanner.go` 切换使用
- [x] 移除 `cmd/push.go` 临时绕过 `resolvePushScanDir`
- [x] 在 `scanner/files_source_test.go` 补全路径一致性、自名 `.gitignore`、工作区 `.gitleaksignore`、`Classify` 路径隔离、单文件与 `--history` 单测
- [x] 9 个受影响仓回归验证（配置模式与 `-p <abs>` 均与 `-p .` 逐仓一致）
- [x] 更新 `openspec/specs/secret-scanning/spec.md` 并归档本变更
