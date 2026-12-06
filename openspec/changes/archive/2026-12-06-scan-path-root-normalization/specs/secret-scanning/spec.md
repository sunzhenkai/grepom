## ADDED Requirements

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
