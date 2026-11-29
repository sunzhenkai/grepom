## MODIFIED Requirements

### Requirement: 密钥扫描工具

系统 SHALL 提供 `grepom_scan` MCP Tool，对指定仓库执行密钥扫描。扫描 SHALL 采用与 `grepom scan` 相同的「明显假值」自动排除规则；返回值 SHALL 额外包含 `ignored` 字段，表示被判定为明显假值而移出发现列表的数量。

#### Scenario: 扫描无发现

- **WHEN** Agent 调用 `grepom_scan` 并传入仓库名，仓库无密钥泄露
- **THEN** 返回空发现列表，`ignored` 为 0

#### Scenario: 扫描有发现

- **WHEN** Agent 调用 `grepom_scan` 并传入仓库名，仓库存在密钥泄露
- **THEN** 返回发现列表，每项包含文件路径、行号、规则 ID

#### Scenario: 只有明显假值

- **WHEN** Agent 调用 `grepom_scan` 并传入仓库名，仓库只有占位符等明显假值
- **THEN** 返回空发现列表，`ignored` 为被自动排除的数量
