# Tasks

## 1. 未推送提交检测

- [x] 1.1 `git.HasUnpushedCommits` 改为按 `origin/<分支>..<分支>` 统计并新增 `git.BranchTip`，验证 `go test ./git/ -run 'HasUnpushed|BranchTip'` 通过
- [x] 1.2 补齐 `git` 包用例（HEAD 与源分支状态相反、从未推送、仅远端存在、分支不存在、worktree 分支），验证把比较对象改回 `HEAD` 时这些用例失败
- [x] 1.3 原 `HasUnpushedCommits` 用例改为显式 `git init -b main`，验证在 `init.defaultBranch=master` 的环境下仍通过

## 2. 标题与正文

- [x] 2.1 新增 `git.GetCommitMessage(path, ref)`，`GetHeadCommitMessage` 改为其封装，验证 `go test ./git/ -run 'CommitMessage'` 通过
- [x] 2.2 `runMR` 解析源分支 tip，`resolveTitleAndBody` 取该 tip 的提交信息，验证 `go test ./cmd/ -run 'RunMR|ResolveTitleAndBody'` 通过
- [x] 2.3 补齐 `cmd` 包 `runMR` 级用例（假 provider）：主仓跨分支 `--from`、linked worktree 根目录与子目录、源分支有未推送提交被拒绝、源分支不存在

## 3. 文档与规格

- [x] 3.1 更新 `mr` / `pr` 帮助文本与 README（中/英），验证 `grepom mr --help` 的描述与实现一致
- [x] 3.2 更新 `openspec/specs/mr-pr-command/spec.md` 并归档本变更

## Workflow follow-up

- 归档后确认 `openspec validate mr-pr-command --type spec` 通过。
