# Proposal

## Why

`grepom mr --from <branch>` 指定源分支后，未推送提交检测与默认标题/正文仍然以当前检出的 `HEAD` 为准，而不是 `--from` 指定的分支。当 `HEAD` 与源分支的状态不一致时，结论正好相反：源分支已全部推送，却被提示（非 TTY 下直接报错）有未推送提交；源分支有未推送提交而 `HEAD` 干净时，不提示就创建出缺少最新提交的 MR，标题还取成了 `HEAD` 的提交信息。

在 linked `git worktree` 中开发、回到主仓目录用 `--from` 发起 MR 时，这两个分支几乎总是不一致，因此该问题在该用法下稳定复现。

## What Changes

- 未推送提交检测改为比较 `origin/<源分支>..<源分支>`，不再使用当前 `HEAD`。源分支从未推送时，只统计该分支自身的提交；源分支本地不存在但 `origin` 上存在时，视为没有未推送提交；本地与 `origin` 均不存在时，报错并指明分支名。
- `mr` / `pr` 命令在确定源分支后立即解析其 tip，默认标题/正文取自源分支 tip 的提交信息；`--title`、`--body`、`--body-file` 仍然优先，`--web` 模式同样取源分支 tip。
- `--from` 只接受分支名（本地分支或 `origin` 上的分支）。此前传入 `HEAD`、提交 SHA 或 tag 同样无法成功创建 MR，现在会更早地报出明确错误。
- 命令帮助文本与 README（中/英）同步说明上述行为。
- 不改变 `--from` 缺省（当前分支）时的行为。

## Capabilities

### New Capabilities

无。

### Modified Capabilities

- `mr-pr-command`: 「MR/PR 标题和正文」改为取源分支 tip 的提交信息；「未推送 commit 交互提示」补充 `--from` 指定其他分支时以该分支为准的场景，以及源分支从未推送、仅远端存在、不存在时的行为。

## Impact

- 代码：`git/git.go`（`HasUnpushedCommits`，新增 `BranchTip` 与 `GetCommitMessage`）、`cmd/mr.go`（`runMR`、`resolveTitleAndBody` 与帮助文本）。
- 测试：`git/git_test.go`、`cmd/mr_test.go`。原 `HasUnpushedCommits` 用例依赖 `git init` 的默认分支名，改为显式 `git init -b main`。
- 文档：`README.md`、`README_en.md`；规格 `openspec/specs/mr-pr-command/spec.md`。
- 调用方：`HasUnpushedCommits` 在分支不存在时由「按 `HEAD` 统计」改为返回错误，目前唯一调用方是 `mr` / `pr` 命令。
