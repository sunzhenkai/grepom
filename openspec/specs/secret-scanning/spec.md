# secret-scanning Specification

## Purpose

基于内嵌 gitleaks 引擎扫描已克隆仓库或指定目录中的敏感信息，支持工作区与 git 历史两种范围，并自动排除明显假值。

## Requirements

### Requirement: 用户可以执行 scan 命令扫描仓库敏感信息
系统 SHALL 提供 `grepom scan` 命令，对配置中已克隆的仓库执行敏感信息扫描。命令的 cobra 描述（Short、Long、Example）、flag 帮助文本、错误信息和用户可见输出 SHALL 全部使用英文。命令 SHALL 支持 `--group` 和 `--resource` 标志过滤扫描范围，支持通过位置参数指定单个 repo 名称。命令 SHALL 支持 `-p/--path` 标志直接指定扫描目录路径（此时忽略配置文件和位置参数）。系统 SHALL 仅在当前目录查找 `.grepom.yml` 配置文件（不沿父目录链向上遍历）。未克隆的仓库 SHALL 被跳过并提示。当配置文件不存在时，系统 SHALL 自动回退到扫描当前工作目录模式。扫描开始时 SHALL 打印扫描目标摘要信息。

#### Scenario: scan 命令帮助信息为英文
- **WHEN** 用户运行 `grepom scan --help`
- **THEN** 系统显示英文的命令描述、flag 说明（包括 `-p/--path`）和示例

#### Scenario: 扫描所有仓库
- **WHEN** 用户执行 `grepom scan`（当前目录有 `.grepom.yml`）
- **THEN** 系统扫描配置中所有已克隆的仓库的工作区文件，输出发现结果

#### Scenario: 按组扫描
- **WHEN** 用户执行 `grepom scan --group frontend`
- **THEN** 系统仅扫描属于 "frontend" 组的已克隆仓库

#### Scenario: 按资源扫描
- **WHEN** 用户执行 `grepom scan --resource work-gl`
- **THEN** 系统仅扫描使用 "work-gl" 资源的已克隆仓库

#### Scenario: 扫描单个仓库
- **WHEN** 用户执行 `grepom scan web-app`
- **THEN** 系统仅扫描名称为 "web-app" 的仓库

#### Scenario: 仓库未克隆时跳过
- **WHEN** 用户扫描的某个仓库尚未克隆到本地
- **THEN** 系统跳过该仓库并在输出中标注 "not cloned"

#### Scenario: 无配置文件时扫描当前目录
- **WHEN** 用户执行 `grepom scan` 且当前目录没有 `.grepom.yml`
- **THEN** 系统扫描当前工作目录下的所有文件，在 stderr 输出英文提示信息

#### Scenario: 使用 -p 指定路径扫描
- **WHEN** 用户执行 `grepom scan -p /some/path`
- **THEN** 系统忽略配置文件，直接扫描 `/some/path` 目录

### Requirement: 扫描支持工作区和 git 历史两种模式
系统 SHALL 默认扫描工作区文件（当前 checkout 的代码）。当用户指定 `--history` 标志时，系统 SHALL 扫描 git 历史记录中所有提交的变更内容。

#### Scenario: 默认工作区扫描
- **WHEN** 用户执行 `grepom scan`（不带 `--history`）
- **THEN** 系统扫描每个仓库工作目录下的文件内容

#### Scenario: git 历史扫描
- **WHEN** 用户执行 `grepom scan --history`
- **THEN** 系统扫描每个仓库的 git 历史（所有分支的所有提交）

#### Scenario: 组合使用历史扫描和组过滤
- **WHEN** 用户执行 `grepom scan --group backend --history`
- **THEN** 系统仅扫描 backend 组仓库的 git 历史

### Requirement: 扫描结果以终端表格形式展示

系统 SHALL 将扫描结果按仓库名称分组展示。每个仓库作为分组标题，其下的发现项以缩进列表形式展示，每行包含文件路径（过长时自动截断）、行号、规则 ID 和严重程度。表格后 SHALL 输出汇总统计（按严重程度计数）。敏感信息 SHALL 脱敏显示（前 8 个字符 + `...`）。汇总统计 SHALL 只统计需要报告的发现项；存在被自动排除项时 SHALL 另行输出忽略计数与原因分布。

#### Scenario: 发现敏感信息时的输出
- **WHEN** 扫描发现敏感信息
- **THEN** 系统按仓库分组输出，每行一个发现项，包含文件路径（过长截断）、行号、规则 ID、严重程度和脱敏后的 secret 片段

#### Scenario: 无发现时的输出
- **WHEN** 扫描完成且未发现任何敏感信息
- **THEN** 系统输出 "No secrets found."

#### Scenario: 汇总统计
- **WHEN** 扫描完成后存在发现项
- **THEN** 系统在所有分组后输出总计行，格式为 "Found N findings in M repos." 并附按严重程度的统计

#### Scenario: 同时存在报告项与被排除项
- **WHEN** 扫描得到 1 条需要报告的发现项和 3 条被自动排除的发现项
- **THEN** 系统输出 "Found 1 findings in 1 repos."，随后输出 "Ignored 3 obviously-fake value(s): 1 dictionary-key, 1 placeholder, 1 test-marker-key."

### Requirement: 支持 JSON 格式输出

系统 SHALL 支持 `--format json` 标志，将扫描结果以 JSON 数组形式输出。每个 JSON 对象 SHALL 包含 repo（仓库名）、file（文件路径）、line（行号）、rule_id（规则 ID）、description（规则描述）、secret（脱敏后的密钥片段）、severity（严重程度）字段。默认 SHALL 只输出需要报告的发现项；同时指定 `--show-ignored` 时 SHALL 把被自动排除的发现项一并输出，并在这些对象上附带 `ignored_reason` 字段（原因标识，如 `placeholder`）。

#### Scenario: JSON 格式输出
- **WHEN** 用户执行 `grepom scan --format json`
- **THEN** 系统以 JSON 数组形式输出所有需要报告的发现项

#### Scenario: JSON 输出包含被排除项
- **WHEN** 用户执行 `grepom scan --format json --show-ignored`，存在被自动排除的发现项
- **THEN** JSON 数组同时包含报告项与被排除项，被排除项带 `ignored_reason` 字段，报告项不带该字段

### Requirement: 扫描自动感知 .gitignore
系统 SHALL 在扫描工作区文件时自动读取每个仓库根目录下的 `.gitignore` 文件，跳过被 `.gitignore` 排除的文件和目录。

#### Scenario: 跳过 .gitignore 中的文件
- **WHEN** 仓库的 `.gitignore` 包含 `node_modules/` 和 `*.log`
- **THEN** 系统不扫描 `node_modules/` 目录下的文件和 `.log` 后缀的文件

#### Scenario: 无 .gitignore 时不影响扫描
- **WHEN** 仓库根目录没有 `.gitignore` 文件
- **THEN** 系统扫描所有工作区文件（仍跳过 `.git/` 目录）

### Requirement: 支持 .gitleaksignore 白名单
系统 SHALL 识别仓库根目录下的 `.gitleaksignore` 文件，跳过其中列出的发现项。文件格式与 gitleaks 原生格式一致（每行一个 fingerprint）。

#### Scenario: 使用 .gitleaksignore 排除已知发现
- **WHEN** 仓库根目录存在 `.gitleaksignore` 且包含某发现项的 fingerprint
- **THEN** 系统不在结果中报告该发现项

### Requirement: 扫描路径统一归一化到仓库根

系统在工作区扫描与历史扫描中 SHALL 将所有参与 `.gitignore` 排除、allowlist 匹配、`.gitleaksignore` 指纹匹配、明显假值位置否决以及结果输出（表格、JSON、MCP）的文件路径统一归一化为相对扫描根的 `/` 分隔路径（单文件扫描目标取文件名）。无论通过配置模式（`grepom scan <repo>`）、绝对路径（`-p /abs/path`）还是相对路径（`-p .`）扫描同一仓库，报告项与被自动排除项 SHALL 逐字段完全一致。

#### Scenario: 绝对路径与相对路径扫描结果一致
- **WHEN** 用户分别以绝对路径（含配置模式 `grepom scan <repo>`）与仓库内 `-p .` 扫描同一仓库
- **THEN** 两次扫描产出的报告项与被排除项逐字段一致，且每条记录的 `file` 均为相对仓库根的 `/` 分隔路径

#### Scenario: .gitignore 包含仓库自身名称或上级目录名时不误排除整仓
- **WHEN** 仓库目录名为 `itoolkit`（或其上级目录名为 `data`），且 `.gitignore` 包含 `itoolkit` 或 `data/`
- **THEN** 绝对路径或配置模式扫描仍正常检出仓内其他文件，仅排除仓库根下真正匹配 `itoolkit` 或 `data/` 的路径

#### Scenario: 无 commit 的 .gitleaksignore 工作区指纹在绝对路径下生效
- **WHEN** 仓库 `.gitleaksignore` 包含相对路径指纹（如 `docs/api.md:private-key:1`）
- **THEN** 绝对路径与 `-p .` 扫描均跳过该发现项

#### Scenario: 上级目录名不影响明显假值的在用配置否决
- **WHEN** 仓库位于名为 `config/` 或 `deploy/` 的上级目录下，且仓内普通文件（如 `notes.md`）包含可被自动排除的假值
- **THEN** 系统按相对仓库根路径 `notes.md` 判定，不因上级目录名而误否决自动排除

### Requirement: 并行扫描多个仓库
系统 SHALL 对多个仓库并行执行扫描，提高扫描效率。系统 SHALL 显示扫描进度（已扫描/总计仓库数）。

#### Scenario: 扫描多个仓库时显示进度
- **WHEN** 用户扫描包含 10 个仓库的 group
- **THEN** 系统显示进度信息，如 "Scanning... 3/10 repos"

### Requirement: 敏感信息在输出中脱敏
系统 SHALL 对输出中的 secret 字段进行部分脱敏，仅显示前几个字符，其余用 `...` 替代。完整 secret 不得出现在终端表格输出中。

#### Scenario: 表格输出中的密钥脱敏
- **WHEN** 发现项的 secret 为 `ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890`
- **THEN** 表格输出中该字段显示为 `ghp_ABCDE...`（前 8 个字符 + 省略号）

### Requirement: 支持自定义 gitleaks 配置

系统 SHALL 支持 `--gitleaks-config` 标志，允许用户指定自定义的 gitleaks.toml 配置文件路径。在配置模式下未指定该标志时，系统 SHALL 自动加载 `.grepom.yml` 所在目录下的 `gitleaks.toml`（不存在时依次尝试 `.gitleaks.toml`），并在 stderr 提示所使用的配置路径；系统 SHALL NOT 加载被扫描仓库内部的配置文件。未找到任何自定义配置时，系统 SHALL 使用 gitleaks 默认规则集。自定义配置中的 `[extend]` SHALL 由系统自行展开并与自定义配置合并，合并语义与 gitleaks 一致（`disabledRules`、新增规则、同 ID 规则按字段覆盖、放行追加），且结果 SHALL NOT 随同一进程内加载配置的次数或并发度变化。

#### Scenario: 使用自定义配置
- **WHEN** 用户执行 `grepom scan --gitleaks-config ./my-rules.toml`
- **THEN** 系统使用指定的配置文件中的规则进行扫描

#### Scenario: 自动加载工作区配置
- **WHEN** 用户在含 `.grepom.yml` 的目录执行 `grepom scan`，且同目录存在 `gitleaks.toml`
- **THEN** 系统加载该 `gitleaks.toml`，并在 stderr 输出 "Using gitleaks config: <路径>"

#### Scenario: 工作区配置叠加默认规则
- **WHEN** 工作区 `gitleaks.toml` 声明 `[extend] useDefault = true` 并定义 allowlist
- **THEN** 默认规则仍然生效，自定义 allowlist 追加生效

#### Scenario: 带 [extend] 的工作区配置在一次扫描多个仓时保持生效
- **WHEN** 工作区 `gitleaks.toml` 声明 `[extend] useDefault = true`，用户执行一次 `grepom scan` 扫描 3 个及以上的仓
- **THEN** 每个仓都按「默认规则 + 自定义配置」扫描，检出结果与逐仓执行 `grepom scan <repo>` 一致，`--history` 同样

#### Scenario: 不含 [extend] 的自定义配置只用自身规则
- **WHEN** 自定义配置未声明 `[extend]`
- **THEN** 系统只用该配置自身的规则扫描，不合并默认规则

#### Scenario: targetRules 放行指向默认规则
- **WHEN** 自定义配置声明 `[extend] useDefault = true`，且某个 `[[allowlists]]` 的 `targetRules` 指向默认规则
- **THEN** 该放行挂到对应的规则上并在扫描中生效

#### Scenario: [extend] path 递归展开
- **WHEN** 自定义配置声明 `[extend] path` 指向另一个 gitleaks 配置文件
- **THEN** 系统加载该文件并递归展开其自身的 `[extend]`（相对路径以声明它的配置文件所在目录为基准），再按 gitleaks 的 extend 语义与自定义配置合并

#### Scenario: [extend] 无法展开时报错
- **WHEN** 自定义配置只声明 `[extend] url`、同时声明 `path` 与 `useDefault`、`path` 指向不存在的文件、或 `path` 形成循环引用
- **THEN** 系统报错退出，不输出扫描结果

#### Scenario: 不加载被扫描仓库内部的配置
- **WHEN** 被扫描仓库根目录存在 `gitleaks.toml`，而配置目录没有
- **THEN** 系统使用 gitleaks 默认规则集，不读取该仓库内的配置

#### Scenario: 使用默认配置
- **WHEN** 用户执行 `grepom scan`（不带 `--gitleaks-config`，配置目录下也没有 `gitleaks.toml`）
- **THEN** 系统使用 gitleaks 内置的默认规则集（100+ 规则）

### Requirement: 自动排除明显假值

系统 SHALL 自动把「明显不可能是真实凭据」的发现项移出扫描结果，该行为默认开启。判定 SHALL 只依据发现项的值本身：值是字面占位符（如含 `YOUR_`、`{{…}}`、`<…>`）时 SHALL 在任何文件位置忽略；值自身带假值证据（密钥前缀 + 顺序主体、密钥前缀 + 纯词表主体、测试 / 假值标记 + key 形状 + 纯词表主体、整个值是标识符、多段顺序组合）时 SHALL 忽略。`private-key` 规则、长度超过 120 的值、口令形状的值（含 password / passwd / pwd，或 test + 数字且不含 key 名词）、以及任何含随机块的值 SHALL NOT 被自动排除。

#### Scenario: 占位符被忽略
- **WHEN** 扫描发现 `sk-YOUR_TOKEN`
- **THEN** 该发现项不出现在报告里，并计入忽略项（原因 placeholder）

#### Scenario: 密钥前缀 + 顺序主体被忽略
- **WHEN** 扫描发现 `AKIAABCDEFGHIJKLMNOP` 或 `sk-1234567890abcdefghij`
- **THEN** 该发现项不出现在报告里，并计入忽略项（原因 sequential-key）

#### Scenario: 测试标记 + key 形状被忽略
- **WHEN** 扫描发现 `sk-test-key-12345678` 或 `test-api-key-0123456789abcdef`
- **THEN** 该发现项不出现在报告里，并计入忽略项（原因 test-marker-key）

#### Scenario: 多段顺序组合被忽略
- **WHEN** 扫描发现 `abcd1234efgh5678`
- **THEN** 该发现项不出现在报告里，并计入忽略项（原因 sequence-blocks）

#### Scenario: 真格式 key 在测试文件里照常报告
- **WHEN** 测试文件 `src/auth.test.ts` 中出现一个随机主体的真实格式 GitHub PAT
- **THEN** 系统照常报告该发现项

#### Scenario: 带测试字样但带随机尾巴的值照常报告
- **WHEN** 扫描发现 `sk-test-Xq7Tz2Wm9Rv`（test 字样后的主体是随机串）
- **THEN** 系统照常报告该发现项

#### Scenario: 口令形状的值不被自动排除
- **WHEN** 扫描发现 `secret_12345678` 或 `test-password-2024`，即使位于测试文件
- **THEN** 系统照常报告该发现项

#### Scenario: 私钥规则永不自动排除
- **WHEN** `private-key` 规则命中一个位于 `testdata/` 的私钥
- **THEN** 系统照常报告该发现项

### Requirement: 文件位置只否决、不授予自动排除

文件位于测试、夹具或文档位置 SHALL NOT 构成自动排除的理由。当带假值证据的值位于「在用配置」位置（`.env` 系列，`.example` / `.sample` / `.template` 等示例文件除外；Dockerfile 与 compose 文件；CI 流水线定义；IaC 与部署目录；运行时配置目录与文件；凭据文件；Makefile / justfile）时，系统 SHALL 否决自动排除并照常报告。字面占位符不受该否决影响。

#### Scenario: 在用配置里的假值保持报告
- **WHEN** `.env` 中出现 `sk-test-key-12345678`
- **THEN** 系统照常报告该发现项

#### Scenario: 在用配置里的占位符仍然忽略
- **WHEN** `.env` 中出现 `sk-YOUR_TOKEN`
- **THEN** 该发现项不出现在报告里，并计入忽略项

#### Scenario: .env.example 不算在用配置
- **WHEN** `.env.example` 中出现 `sk-test-key-12345678`
- **THEN** 该发现项不出现在报告里

#### Scenario: 测试文件位置不构成排除理由
- **WHEN** 测试文件 `tests/conftest.py` 中出现人起的口令 `postgres_test_pass_2024`
- **THEN** 系统照常报告该发现项

### Requirement: 自动排除可关闭、可审计

系统 SHALL 提供 `--strict` 标志，关闭自动排除并报告 gitleaks 的全部发现项。系统 SHALL 提供 `--show-ignored` 标志，按仓库逐条列出被排除的发现项及原因，secret 仍按脱敏规则显示。存在被排除项时，表格汇总 SHALL 固定输出忽略计数与原因分布；被排除项数量 SHALL NOT 被静默省略。

#### Scenario: 使用 --strict 关闭过滤
- **WHEN** 用户执行 `grepom scan --strict`，仓库中存在 `sk-YOUR_TOKEN`
- **THEN** 系统照常报告该发现项，且不输出忽略计数

#### Scenario: 使用 --show-ignored 列出被排除项
- **WHEN** 用户执行 `grepom scan --show-ignored`，存在被排除的占位符
- **THEN** 系统在汇总后按仓库列出该发现项，行首为 `[ignored: placeholder]`，并包含脱敏后的 secret 片段

#### Scenario: 忽略计数始终可见
- **WHEN** 扫描存在被排除项但未指定 `--show-ignored`
- **THEN** 汇总输出 `Ignored N obviously-fake value(s): <原因分布>.` 并提示可用 `--show-ignored` 查看

#### Scenario: 只有被排除项时仍输出计数
- **WHEN** 扫描结果只有被排除项、没有需要报告的发现项
- **THEN** 系统输出 `No secrets found.` 以及忽略计数行
