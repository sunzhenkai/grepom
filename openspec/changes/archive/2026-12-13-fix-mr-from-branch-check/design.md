# Design

## Context

动机见 proposal.md 的「Why」。现状：

- `git.HasUnpushedCommits(path, branch)` 执行 `git log origin/<branch>..HEAD`；`origin/<branch>` 不存在时退回 `rev-list --count HEAD`。
- `cmd/mr.go` 的 `resolveTitleAndBody` 通过 `git.GetHeadCommitMessage` 读取 `HEAD` 的提交信息。
- 仓库识别（含 linked worktree）已由 `RepoRoot` / `IsCloned` 解决，本变更不涉及。

约束：`--web` 模式跳过未推送检测，但仍然需要标题；`HasUnpushedCommits` 目前只被 `mr` / `pr` 命令调用。

## Goals / Non-Goals

**Goals:**
- 源分支不是当前检出分支时，未推送检测与默认标题/正文都以源分支为准。
- 源分支不存在时给出可操作的错误，而不是基于 `HEAD` 的误导性结论。

**Non-Goals:**
- 改变 `--from` 缺省为当前分支时的行为。
- 改变「从未推送的分支」的计数口径（仍为该分支 tip 可达的全部提交）。
- 依据分支的上游配置（`branch.<name>.remote` / `branch.<name>.merge`）选择远端；推送目标仍固定为 `origin`。

## Decisions

1. **源分支 tip 只按分支名解析：`refs/heads/<branch>`，其次 `refs/remotes/origin/<branch>`。**
   MR 的 source 必须是远端上的分支；用完整引用路径避免分支与 tag、其他远端引用同名时的歧义。备选「沿用 git 的任意 revision 解析」被否决：`HEAD`、SHA、tag 都无法作为 MR 的 source branch，解析成功只会把错误推迟到 API 调用。本地分支不存在而远端跟踪引用存在时落到远端引用，此时没有可推送的本地提交，等价于「无未推送提交」。

2. **未推送计数用 `rev-list --count origin/<branch>..<tip>`；远端引用缺失时计数 `<tip>`。**
   与原来的两段式逻辑（先 `log`，失败再数 `HEAD`）保持同一口径，只是把右端从 `HEAD` 换成源分支 tip，并去掉按输出行数计数的实现。备选「从未推送时相对默认分支计数」被否决：提示的数字会随本地是否存在 `origin/HEAD` 而变化，且超出本变更范围。

3. **`runMR` 在确定 `from` / `to` 之后立即解析 tip，并把 tip 传给 `resolveTitleAndBody`。**
   标题来源与未推送检测共用同一个 tip；分支不存在在探测 provider 之前就报错。备选「让 `resolveTitleAndBody` 自己解析分支」会多一次 git 调用，且两条路径可能解析到不同提交。

4. **新增 `git.GetCommitMessage(path, ref)`，`GetHeadCommitMessage` 保留为其封装。**
   不改动已有调用方与用例依赖的签名。

## Risks / Trade-offs

- [`--from` 传入非分支名] → 此前会静默按 `HEAD` 处理且同样无法成功创建 MR；现在报错并指明分支在本地与 `origin` 上均不存在。
- [本地分支落后于 `origin` 同名分支] → 没有未推送提交，标题取自本地 tip（较旧的提交），而 MR 实际内容以远端分支为准；可用 `--title` 覆盖。
- [从未推送的分支计数包含整条历史] → 口径与变更前一致，属于已知限制，见 Non-Goals。
