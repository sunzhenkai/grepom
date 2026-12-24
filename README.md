# grepom

[English](./README_en.md) | 简体中文

Git 仓库编排器与管理器 — 通过单个 YAML 配置文件管理 GitLab 组和 GitHub 组织中的多个 Git 仓库。

## 功能特性

- **声明式配置** — 在 YAML 中定义 GitLab 组和 GitHub 组织，grepom 自动发现仓库
- **批量操作** — 一次性克隆、拉取和检查所有仓库的状态
- **分层布局** — 在本地保留组/子组的目录结构
- **多提供者** — 同时支持 GitLab、GitHub、Codeup 和 Generic
- **灵活过滤** — 按名称、组、虚拟分组或提供者过滤
- **虚拟分组** — 将多个真实 group 组织为命名集合，通过 `--vgroup` 批量操作
- **敏感信息扫描** — 内置 gitleaks 引擎，支持工作区和 git 历史扫描
- **推送保护** — 推送前自动检测敏感信息，防止泄露
- **统一 TUI 工作台** — 在终端直接运行 `grepom`（或 `grepom tui`）进入键盘驱动全屏工作台，整合仓库筛选/搜索/批量操作、密钥扫描、推送保护、MR/PR、CI 管道与本地服务管理，内置命令面板（`:`）和快捷键帮助（`?`）
- **交互式模式** — 菜单驱动的交互式操作界面（`grepom interactive`）
- **MR/PR 创建** — 在 CLI 中直接创建 GitHub Pull Request、GitLab Merge Request 或 Codeup 合并请求，已有 MR/PR 时自动返回地址
- **服务进程管理** — 后台启动本地开发服务，查看状态、日志、停止进程，并提供 TUI 管理界面

## 安装

### 一键安装（推荐）

从 GitHub Release 下载预编译二进制：

```bash
curl -fsSL https://raw.githubusercontent.com/sunzhenkai/grepom/master/scripts/install.sh | bash
```

默认安装到 `~/.local/bin`。安装到系统目录：

```bash
curl -fsSL https://raw.githubusercontent.com/sunzhenkai/grepom/master/scripts/install.sh | sudo INSTALL_DIR=/usr/local/bin bash
```

安装指定版本（含预发布版本）：

```bash
VERSION=v0.2.0-rc.1 curl -fsSL https://raw.githubusercontent.com/sunzhenkai/grepom/master/scripts/install.sh | bash
```

> `latest` 仅安装最新正式版，不会安装 `-rc` 或 `-beta` 预发布版本；安装预发布版需通过 `VERSION` 显式指定。

### 通过 Go 安装

```bash
go install github.com/wii/grepom@latest
```

### 从源代码构建

```bash
make install
```

### Agent skill（可选）

仓库自带 [`skills/grepom-cli/SKILL.md`](./skills/grepom-cli/SKILL.md)，供 agent 在执行 grepom 多仓任务时按 CLI、配置发现与安全门禁操作。

当前项目安装：

```bash
npx skills add sunzhenkai/grepom -s grepom-cli -y
```

全局安装到用户级：

```bash
npx skills add sunzhenkai/grepom -s grepom-cli -g -y
```

先查看可用 skill：

```bash
npx skills add sunzhenkai/grepom --list
```

skill 只提供 CLI 使用指导；配置 MCP 工具请另行运行 `grepom mcp install <agent>`，两者互不替代。远程安装需在该 skill 已进入远程仓库后执行；当前分支可用 `npx skills add . --list` 做本地发现验证。

## 快速开始

```bash
grepom init                     # 初始化配置文件
grepom example -o .grepom.yml   # 导出示例配置（含完整字段说明）
grepom add resource ...         # 添加认证资源
grepom add group ...            # 添加远程组
grepom sync                     # 发现仓库并更新配置
grepom clone                    # 克隆所有仓库
```

## 使用方法

创建配置文件（默认为 `.grepom.yml`）。grepom 会从当前目录沿父目录链自动向上查找配置文件（类似 git 查找 `.git` 的行为），因此你可以在任意子目录中执行命令。

```yaml
base: ~/projects

resources:                             # 正式格式为 map（key 为资源名）；list+name 写法仍可加载
  my-gitlab:
    provider: gitlab
    url: gitlab.example.com            # 纯 host，或带 https:// 前缀
    token: ${GITLAB_TOKEN}
    ssh_key: ~/.ssh/id_work            # 建议显式配置；未配置时会尝试常见默认私钥

  my-github:
    provider: github
    url: github.com
    token: ${GITHUB_TOKEN}

groups:
  - name: frontend
    resource: my-gitlab
    path: my-org/frontend
    recursive: true
    exclude_repos:                     # 可选：排除指定仓库
      - archived-repo

  - name: my-org
    resource: my-github
    path: my-github-org

virtual_groups:                        # 可选：虚拟分组（可同时引用真实 groups 与独立 repos）
  work:
    groups:
      - frontend
      - my-org
    repos:                             # 可选：引用顶层独立仓库
      - dotfiles

repos:                                 # 独立仓库（不属于任何组）
  - name: dotfiles
    resource: my-github
    url: example/dotfiles.git          # 相对路径：与 resource.host 拼接
  - name: public-demo
    resource: my-github
    url: https://github.com/example/public-demo.git  # 完整 HTTPS：不再二次拼接，可匿名克隆公开仓

services:                              # 可选：本地开发服务定义
  api:
    cwd: ./backend
    command: make dev
  web:
    cwd: ./frontend
    command:
      - pnpm
      - dev
```

#### URL 写法与克隆协议

绑定 `resource` 的独立仓：

| `repo.url` 形态 | 行为 |
|-----------------|------|
| 相对路径（如 `org/app.git`） | 与 `resource.url` 拼成 HTTPS/SSH；**SSH 优先** |
| 完整 `https://` / `http://` | **原样使用**，优先 HTTPS（含匿名公开仓） |
| 完整 `git@` / `ssh://` | **原样用于 SSH**，不再拼到 resource host 后 |

未配置 `ssh_key` 时，默认 SSH 失败后会依次尝试 `~/.ssh/id_ed25519`、`id_rsa`、`id_ecdsa`、`id_ed25519_sk`（存在才试）。克隆失败时错误信息会带上脱敏后的 git stderr；加 `-v` 可看每步完整原因。

> GitLab `group.path` 支持组织/子组路径（如 `my-org/frontend`），也支持个人命名空间（如 `sunzhenkai`）。当配置为个人命名空间时，`grepom sync` 会自动走用户仓库接口同步可见仓库。

> **回收站/计划删除仓库**：Codeup（云效）删除仓库时会进入回收站，仓库名/路径被重命名为含 `deletion_scheduled` 的形式（如 `repo-deletion_scheduled-499`），这类仓库已不可克隆。`grepom sync`、`grepom list --remote` 默认跳过这些仓库（verbose 模式 `-v` 会输出跳过数量），已写入配置的也会在运行时自动跳过，避免产生误导性的鉴权错误。如需保留，使用 `--include-deleted` 标志。

### 命令

```bash
# 统一 TUI 工作台（推荐）
grepom                              # 在交互式终端（TTY）无参数启动全屏 TUI；非 TTY 管道/脚本下仍输出 help
grepom tui                          # 显式打开 TUI 工作台
grepom tui --tab services           # 直接打开 Services 视图（repos / groups / services / activity）
eval "$(grepom tui --shell)"        # 启用 gtui 快捷函数：在 TUI 中按 G 选中仓库退出后自动 cd 跳转

# TUI 常用快捷键
# 1/2/3/4 或 Tab  切换 Repos / Groups / Services / Activity 视图
# /               实时模糊搜索仓库        g / f       切换 Scope（组/虚拟分组/资源）与状态过滤
# Space / a       多选 / 全选可见仓库     p / P       安全拉取 / 强制拉取（二次确认）
# c / s           克隆 / 同步远程元数据   S / u       密钥扫描 / 安全推送（先扫后推）
# m / w / t       创建 MR/PR / 查看监控 CI / 预览创建版本 Tag
# : 或 Ctrl+P     打开命令面板（搜索全部操作及等效 CLI，含 prune / dedup / init / add）
# ?               查看完整快捷键帮助      Ctrl+X / q  取消运行中任务 / 退出

# 初始化与配置
grepom init                         # 初始化配置文件
grepom example                      # 导出完整示例配置
grepom interactive                  # 进入旧版菜单式交互模式（向后兼容）

# 同步与发现
grepom sync                         # 发现仓库并更新配置元数据
grepom sync --resource my-gitlab     # 按资源名同步
grepom sync --group frontend        # 按组同步
grepom sync --vgroup work           # 同步虚拟分组包含的所有真实 group
grepom sync --include-deleted       # 包含回收站（deletion_scheduled）中的仓库

# 克隆与拉取
grepom clone                        # 克隆所有已发现的仓库
grepom clone web-app                # 克隆特定仓库
grepom clone --group frontend       # 克隆组中的所有仓库
grepom clone --vgroup work          # 克隆虚拟分组包含的所有真实 group
grepom clone --concurrency 8        # 8 个 worker 并行克隆

grepom pull                         # 拉取所有已克隆仓库的更新
grepom pull web-app                 # 拉取特定仓库
grepom pull --vgroup work           # 拉取虚拟分组包含的所有真实 group
grepom pull --force                 # 跳过安全检查强制拉取
grepom pull --concurrency 8         # 8 个 worker 并行拉取

# 并行进度展示
# 当并发 clone/pull 时（`-j N`），终端（TTY）模式下会实时渲染多行进度区域：
# 第一行是 `[已完成/总数] cloning...` 摘要，后续每行显示一个进行中的仓库名。
# 进度渲染并发安全：计数 `[N/M]` 单调不减，行数缩减时旧仓库名会被空行清除，
# 不会出现错位/重叠/回退；非 TTY（管道、CI）模式下则逐行打印 `✓ repo` / `✗ repo: err`。

# 查询与过滤
grepom list                         # 列出需要关注的仓库（未推送/未提交）
grepom list --all                   # 列出所有仓库及状态
grepom list --no-push               # 仅显示有未推送提交的仓库
grepom list --no-commit             # 仅显示有未提交更改的仓库
grepom list --group frontend        # 按真实 group 过滤
grepom list --vgroup work           # 按虚拟分组过滤（展开为多个真实 group）
grepom list --group infra --vgroup work  # --group 与 --vgroup 取并集
grepom list --resource my-gitlab    # 按资源过滤（与 group 选择取交集）
grepom list groups                  # 列出已配置的真实 group 和虚拟分组
grepom list resources               # 列出已配置的资源
grepom list --remote                # 从远程 API 查询仓库列表
grepom list --remote --vgroup work  # 查询虚拟分组包含的所有真实 group
grepom list --remote --type groups  # 从远程 API 查询组列表
grepom list --remote --include-deleted  # 远程列表中包含回收站仓库

grepom status                       # 检查所有已克隆仓库的状态
grepom status web-app               # 特定仓库的状态
grepom status --vgroup work         # 检查虚拟分组包含的所有真实 group

grepom search web                   # 按名称模糊搜索仓库
grepom search web --group frontend  # 在指定组内搜索
grepom search web --vgroup work     # 在虚拟分组包含的所有真实 group 内搜索

grepom dir                          # 输出配置文件所在目录路径
grepom dir web-app                  # 输出仓库的本地路径
grepom dir web --group fe           # 在指定组内搜索并输出路径
cd "$(grepom dir web-app)"          # 快速跳转到仓库目录

# 敏感信息扫描
grepom scan                         # 扫描所有已克隆仓库的工作区
grepom scan -p /path/to/project     # 直接扫描指定目录（无需配置文件）
grepom scan --group frontend        # 仅扫描 frontend 组
grepom scan --vgroup work           # 仅扫描虚拟分组包含的所有真实 group
grepom scan --history               # 扫描工作区 + git 历史
grepom scan --format json           # JSON 格式输出
grepom scan --output results.txt    # 输出到文件
grepom scan --gitleaks-config rules.toml  # 使用自定义规则（默认自动加载 .grepom.yml 同目录的 gitleaks.toml；[extend] useDefault 保留默认规则，由 grepom 合并）
grepom scan --show-ignored          # 列出被自动排除的明显假值（占位符、测试 key）及原因
grepom scan --strict                # 关闭假值过滤，报告全部发现

# 推送保护
grepom push                         # 扫描后推送（无敏感信息时）
grepom push -f                      # 发现敏感信息仍强制推送
grepom push --strict                # 明显假值也拦截
grepom push -- origin main          # 透传参数给 git push
grepom push --gitleaks-config rules.toml  # 使用自定义规则（默认与 scan 一致：自动加载 .grepom.yml 同目录的 gitleaks.toml）

# MR/PR 创建（支持 GitLab / GitHub / Codeup；Codeup 需在 resource 中配置 organization_id）
grepom mr                           # 自动检测并创建 MR/PR（已有则返回地址）
grepom mr --from feat-x --to main   # 指定源分支和目标分支
grepom mr --title "Add dark mode"   # 自定义标题
grepom mr --draft                   # 创建草稿 MR/PR
grepom mr --web                     # 在浏览器中打开创建页面
grepom pr                           # 'mr' 的别名
                                     # 未指定 --title/--body 时取源分支（--from，缺省为当前分支）最新提交的信息，未推送提交检测也以源分支为准

# CI/CD 管道（支持 GitLab / GitHub；Codeup 经云效 Flow 查询，需配置 organization_id）
grepom watch                        # 自动推断当前仓库，监控最新管道
grepom watch web-app                # 监控指定仓库的最新管道
grepom watch --id 1234              # 监控指定管道 ID
grepom pipeline list <repo-name>    # 列出仓库的管道
grepom pipeline watch <repo-name>   # 实时监控管道状态
grepom tag -w                       # 创建版本标签后自动监控该标签对应的管道（按 commit SHA 绑定，最多等待 60 秒，超时报错）

# 服务进程管理
grepom svc run -- make dev         # 在当前目录后台启动服务（默认服务名为目录名）
grepom svc run api                  # 从 .grepom.yml 读取 api 服务定义并启动
grepom svc                          # 直接打开 TUI 管理界面（无参数时默认启动 TUI）
grepom svc list                     # 紧凑表格：服务名、状态、PID、路径
grepom svc list -v                  # 完整表格：额外显示命令和日志路径
grepom svc status api               # 查看单个服务完整状态
grepom svc logs -f api              # 持续查看服务日志
grepom svc logs --open api          # 用编辑器打开日志文件
grepom svc kill api                 # 停止服务
grepom svc kill -9 api              # 强制停止服务
grepom svc restart api              # 重启服务
grepom svc clean                    # 清理已退出服务的记录
grepom svc dir api                  # 输出服务工作目录
grepom svc tui                      # 显式打开 TUI 管理界面
eval "$(grepom svc --shell)"        # 启用 gsvc 快捷跳转服务目录

# TUI 快捷键（列表视图）
# j/k 或 ↑/↓  移动光标
# l            查看服务日志
# s            停止服务（SIGTERM）
# S            强制停止服务（SIGKILL）
# R            重启服务
# c            清理已退出的服务记录
# p            显示服务路径
# r            刷新列表
# d            查看服务详情
# q            退出

# Shell 补全
eval "$(grepom completion bash)"    # bash 补全（或 source <(grepom completion bash)）
eval "$(grepom completion zsh)"   # zsh 补全

# 维护
grepom prune                        # 删除配置中不存在的已克隆仓库
grepom prune --vgroup work          # 仅清理虚拟分组包含的所有真实 group
grepom dedup                        # 检查所有组的组内重复和跨组警告
grepom dedup --group core-team      # 仅检查 core-team 组
grepom dedup --vgroup work          # 仅检查虚拟分组包含的所有真实 group
grepom dedup --group core-team --reference infra-team  # 额外执行按名称跨组去重
grepom dedup --apply                # 执行实际写入

# 添加资源/组/仓库
grepom add resource --name my-gl --provider gitlab --url https://gitlab.com --token '${GITLAB_TOKEN}'
grepom add group --name frontend --resource my-gl --path my-org/frontend --recursive
grepom add repo --name special --url https://gitlab.com/other/special.git

# MCP（AI Agent 集成）
grepom mcp serve                    # 启动 stdio MCP Server（供 Agent 调用）
grepom mcp list-tools               # 列出所有 MCP 工具
grepom mcp install cursor           # 将 MCP Server 配置写入 Cursor
grepom mcp install claude-code      # 写入 Claude Code
grepom mcp install --all            # 写入所有支持的 Agent
grepom mcp install cursor --print   # 仅打印配置片段（dry-run）
```

### MCP 集成

grepom 通过 MCP（Model Context Protocol）stdio 传输协议暴露工具接口，让 AI Agent（Claude Code、Cursor、Codex 等）能直接管理多仓库。

**快速接入：**

```bash
grepom mcp install cursor   # 一键写入 Agent 配置
# 重启 Agent 后即可使用 grepom_* 工具
```

**可用工具：**

| 工具 | 说明 |
|------|------|
| `grepom_list` | 列出仓库（支持按组过滤） |
| `grepom_status` | 查询仓库 Git 状态 |
| `grepom_search` | 模糊搜索仓库 |
| `grepom_dir` | 获取仓库本地路径 |
| `grepom_pull` | 拉取指定仓库 |
| `grepom_clone` | 克隆指定仓库 |
| `grepom_groups` | 列出组信息 |
| `grepom_scan` | 密钥扫描 |

### Token 环境变量

Token 字段支持 `${ENV_VAR}` 占位符语法。实际值在运行时从环境变量中解析，并且在写入配置文件时保留占位符。

```yaml
resources:
  my-gitlab:
    provider: gitlab
    token: ${GITLAB_TOKEN}   # 在运行时从 $GITLAB_TOKEN 解析
```

```bash
export GITLAB_TOKEN=glpat-xxxxxxxxxxxx
grepom sync   # 使用解析后的 token 值
```

### 标志

| 标志 | 简写 | 默认值 | 描述 |
|------|------|--------|------|
| `--config` | `-c` | 自动查找 | 配置文件路径（默认从当前目录向上查找 `.grepom.yml`） |
| `--verbose` | `-v` | `false` | 启用详细输出 |

### 服务状态目录

服务 registry 和日志存放在 XDG 状态目录下：

- 已设置 `XDG_STATE_HOME` 时：`$XDG_STATE_HOME/grepom/services/<scope>/`
- 未设置时：`~/.local/state/grepom/services/<scope>/`

升级后不会自动迁移旧版 `Application Support`（macOS）或 `UserConfigDir` 路径下的数据。若 `grepom svc list` 显示为空，请对旧服务执行 `kill`/`clean` 后重新 `run`。

## 构建

```bash
make build    # 构建二进制文件
make test     # 运行测试
make lint     # 运行 vet 和格式检查
make install  # 构建并安装到 ~/.local/bin
make clean    # 删除二进制文件
```
