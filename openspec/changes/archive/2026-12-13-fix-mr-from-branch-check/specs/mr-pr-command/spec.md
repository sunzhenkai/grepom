# Spec Delta

## MODIFIED Requirements

### Requirement: MR/PR 标题和正文
系统 SHALL 自动从源分支（`--from` 指定的分支，缺省为当前分支）tip 的 commit message 中提取 title（第一行）和 body（后续行）。用户可通过 `--title` 和 `--body` 覆盖。系统 SHALL 支持 `--body-file` 从文件读取正文。

#### Scenario: 自动提取 commit message
- **WHEN** 用户执行 `grepom mr`，HEAD commit message 为 "feat: add dark mode\n\nImplement dark mode toggle"
- **THEN** 系统 SHALL 使用 title="feat: add dark mode"，body="Implement dark mode toggle"

#### Scenario: 手动指定标题
- **WHEN** 用户执行 `grepom mr --title "Custom PR title"`
- **THEN** 系统 SHALL 使用 title="Custom PR title"

#### Scenario: 从文件读取正文
- **WHEN** 用户执行 `grepom mr --body-file pr-description.md`
- **THEN** 系统 SHALL 读取 `pr-description.md` 文件内容作为 MR 正文

#### Scenario: --from 指定其他分支时取该分支 tip 的提交信息
- **WHEN** 当前检出的 `HEAD` 位于 `main`，用户执行 `grepom mr --from feature-x`，`feature-x` tip 的 commit message 为 "feat: add search\n\nSearch body"
- **THEN** 系统 SHALL 使用 title="feat: add search"，body="Search body"，不使用 `HEAD` 的提交信息

#### Scenario: 源分支检出在 linked worktree
- **WHEN** 用户在主仓目录执行 `grepom mr --from feature-x`，`feature-x` 检出在一个 linked `git worktree` 中
- **THEN** 系统 SHALL 使用 `feature-x` tip 的 commit message 提取 title 和 body

#### Scenario: --from 指定其他分支时显式标题仍然优先
- **WHEN** 用户执行 `grepom mr --from feature-x --title "Custom title"`
- **THEN** 系统 SHALL 使用 title="Custom title"

### Requirement: 未推送 commit 交互提示
当检测到 `from` 分支有未推送到远端的 commit 时，系统 SHALL 提示用户是否先 push。在非 TTY 环境下 SHALL 直接报错。未推送 commit 的判定 SHALL 以 `from` 分支自身的 tip 相对 `origin/<from>` 为准，与当前检出的 `HEAD` 无关。

#### Scenario: 有未推送 commit，用户确认 push
- **WHEN** `feature-x` 分支有 3 个未推送 commit，用户在 TTY 环境下执行 `grepom mr`
- **THEN** 系统 SHALL 提示 "分支 feature-x 有 3 个未推送的 commit，是否先 push?"
- **WHEN** 用户选择 Yes
- **THEN** 系统 SHALL 先执行 `git push origin feature-x`，然后创建 MR

#### Scenario: 有未推送 commit，用户拒绝 push
- **WHEN** 用户选择 No
- **THEN** 系统 SHALL 报错退出，提示用户先手动 push

#### Scenario: 无 TTY 环境下有未推送 commit
- **WHEN** stdin 不是 TTY，且分支有未推送 commit
- **THEN** 系统 SHALL 报错 "分支有未推送 commit，请先 push 或在 TTY 环境下运行"

#### Scenario: 无未推送 commit
- **WHEN** `feature-x` 分支所有 commit 都已推送到远端
- **THEN** 系统 SHALL 直接创建 MR，不提示 push

#### Scenario: --from 指定其他分支且 HEAD 有未推送 commit
- **WHEN** 当前检出的 `HEAD` 有未推送到远端的 commit，用户执行 `grepom mr --from feature-x`，且 `feature-x` 的所有 commit 均已推送到远端
- **THEN** 系统 SHALL 直接创建 MR，不提示 push，也不因 `HEAD` 的未推送 commit 报错

#### Scenario: --from 指定的分支有未推送 commit 且 HEAD 没有
- **WHEN** 当前检出的 `HEAD` 的所有 commit 均已推送到远端，用户执行 `grepom mr --from feature-x`，且 `feature-x` 有 2 个未推送到远端的 commit
- **THEN** 系统 SHALL 按 `feature-x` 的 2 个未推送 commit 进入推送确认（非 TTY 环境下直接报错），不得直接创建 MR

#### Scenario: --from 指定的分支从未推送
- **WHEN** 用户执行 `grepom mr --from feature-x`，远端不存在 `feature-x` 分支
- **THEN** 系统 SHALL 将 `feature-x` tip 可达的全部 commit 计为未推送 commit

#### Scenario: --from 指定的分支仅存在于远端
- **WHEN** 用户执行 `grepom mr --from feature-x`，本地不存在 `feature-x` 分支但 `origin` 上存在，且本地已有其远端跟踪引用
- **THEN** 系统 SHALL 视为没有未推送 commit，直接创建 MR

#### Scenario: --from 指定的分支不存在
- **WHEN** 用户执行 `grepom mr --from feature-x`，本地与 `origin` 上均不存在 `feature-x`
- **THEN** 系统 SHALL 报错并指明该分支在本地与 `origin` 上均不存在，不创建 MR
