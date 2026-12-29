# M3 写操作与安全清单

> 优先级: P1
>
> 目标: 在保证安全的前提下提供索引、集群、快照、安全、工具类写操作。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 6.2-6.5、6.9-6.11、9.4 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [x] | M3-1 | 确认机制、`--yes`、非交互退出码 9 | P0 | `cli/internal/cli/root.go` | TTY 提示确认；非 TTY 无 `--yes` 返回 9；`--yes` 直接执行 | `go test ./internal/cli -run Confirm` 通过；`indices delete` 无 `--yes` 退出 9 |
| [x] | M3-2 | `destructive_requires_name` 与通配符保护 | P0 | `cli/internal/cli/root.go` | 设置为 true 时通配删除被拒，退出码 2 | `go test ./internal/cli -run Guard` 通过 |
| [x] | M3-3 | 索引创建/删除/开关/刷新/flush/清缓存/forcemerge | P1 | `cli/internal/cli/indices_write.go`、`cli/internal/api/api.go` | 在测试索引全流程通过，serverless 门控 | `esctl-smoke-*` 上 create/close/open/refresh/flush/clear-cache/forcemerge/delete 全部成功 |
| [x] | M3-4 | 索引设置、块、别名 | P1 | `cli/internal/cli/indices_write.go` | 设置写入与页面 `writableSettingsBody` 语义一致 | `indices settings set refresh_interval=5s` 后 `settings get` 读到 5s；block set/unset、alias add/list/remove 通过 |
| [x] | M3-5 | 重建索引与克隆 | P1 | `cli/internal/cli/indices_write.go`、`cli/internal/api/api.go` | 返回任务 ID，可跟踪到完成，版本门控 | `indices reindex --wait` 复制 1200 文档；`indices clone` 在 write block 下完成 1200 文档克隆 |
| [x] | M3-6 | 集群设置写、重置、只读、重路由 | P1 | `cli/internal/cli/cluster_write.go` | 持久/临时语义正确，重置同时清理两处 | `settings set allocation.enable=all`、`reset`、`read-only on/off`、`reroute --dry-run` 均通过 |
| [x] | M3-7 | 集群工具: 水位、索引块、单节点副本、排水 | P1 | `cli/internal/cli/tools.go` | 容量校验与拒绝路径覆盖 | `tools watermarks show/set`、`index-blocks list`、`single-node-replicas`、`drain --undrain` 在三节点集群通过 |
| [ ] | M3-8 | 快照仓库、快照、SLM | P1 | `cli/internal/cli/snapshots.go`、`cli/internal/api/api.go` | 仓库/快照 CRUD 可用，SLM 版本门控 | 仅验证 `snapshots repo list` 与 `snapshots list`；测试集群未配置 `path.repo`，无法创建仓库 |
| [ ] | M3-9 | 用户、角色、角色映射 | P1 | `cli/internal/cli/security.go`、`cli/internal/api/api.go` | 路径按版本选择 `_security` 与 `_xpack/security`，密码不回显 | 测试集群 `xpack.security.enabled=false`，`security whoami` 正确返回退出码 6；用户/角色写入路径未在启用安全的集群验证 |
| [ ] | M3-10 | 任务取消与投票排除 | P1 | `cli/internal/cli/shards.go`、`cluster_write.go` | 取消后状态为 cancelled，7.8 以下投票排除返回 6 | `voting-exclusions list` 通过；取消需要可控长任务，测试集群无足够大的索引 |
| [x] | M3-11 | 安全回归用例 | P0 | `cli/internal/cli/guard_test.go`、`cli/internal/es/*_test.go` | 无明文泄漏，危险操作被拦截 | `go test ./...` 与 `scripts/cli/leak_scan.sh` 通过 |

## 安全核对

- [x] 破坏性命令必须经过 `confirm` 或 `--yes`
- [x] 密码、API Key、AWS Secret 只从 stdin、环境变量或配置读取，已移除 argv 明文参数
- [x] `--verbose` 只输出方法、路径、状态码，不打印任何请求头
- [x] 审计日志默认关闭，开启后记录动作与集群名，不含凭据（`audit.log` 已验证）
- [x] 错误信息不包含请求头与凭据

## 备注

- 集群只读块需要 `cluster.blocks.read_only`，6.0 以下不支持，命令返回能力错误。
- 排水（drain）为组合操作：设置分配排除 -> 等待分片迁出 -> `--undrain` 恢复。
- 克隆要求源索引只读，使用 `indices block set <source> --kind write`，不要用 `read_only`，否则目标索引会继承只读块导致克隆失败。
- M3-8、M3-9、M3-10 的代码路径已实现并接入能力门控，但缺少对应测试环境，保持未勾选。
