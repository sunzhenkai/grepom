# Design: scan-path-root-normalization

## 决策

- **归一化落点（D-1）**：在 `scanner/files_source.go` 实现 `repoFilesSource`（实现 `sources.Source` 接口），而非仅包装 `sources.Files.Fragments` 或在 `.gitignore` / `.gitleaksignore` / `Classify` 三处分别打补丁。
  - 原因：`sources.Files.scanTargets` 在 `WalkDir` 阶段即以带前缀原始路径调用 `shouldSkipPath`，在 `Fragments` 回调层包装无法阻止目录被提前 `filepath.SkipDir`。
  - 复用：`sources.File` 是 gitleaks 公开类型，直接接收 `Content io.Reader` 与独立 `Path`，无需重实现二进制检测、100KB 分块安全切分与归档解压逻辑。
- **根目录与单文件边界（D-2）**：目录扫描时跳过 `rel == "."`（不拿根目录自身匹配 allowlist）；目录剪枝同时检查 `relSlash` 与 `relSlash + "/"` 以支持 `.gitignore` 目录规则提前剪枝；单文件目标以 `filepath.Base(root)` 作为归一化路径。
- **AND 条件放行（D-3）**：带有 `regexes` / `stopwords` / `commits` 的 `AllowlistMatchAnd` 规则不在遍历阶段按路径剪枝，留交 detector 完整求值。
- **历史扫描（D-4）**：`sources.Git` 的 `Fragment.FilePath` 取自 `git diff` 头 `gitdiffFile.NewName`，天然相对仓库根，保持不变并用单测锁定。
