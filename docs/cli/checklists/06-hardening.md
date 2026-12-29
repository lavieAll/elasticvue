# M6 兼容性加固清单

> 优先级: P1
>
> 目标: 确保 ES 1-9、OpenSearch 1-3、serverless 的行为可控，并在不支持时给出明确提示。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 10、17 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [x] | M6-1 | 版本兼容用例（1.7-9.x 规则） | P0 | `cli/internal/capabilities/capabilities_test.go` | 各版本能力布尔值与 TS 规则一致 | `go test ./internal/capabilities -run VersionMatrix` 通过 |
| [x] | M6-2 | OpenSearch 兼容 | P1 | `cli/internal/clusterinfo/parse.go`、`capabilities.go` | 识别 `distribution: opensearch`，按 7.10.2 计算能力 | `go test ./internal/clusterinfo -run OpenSearch` 与 `go test ./internal/capabilities -run OpenSearchSQL` 通过 |
| [x] | M6-3 | serverless 门控 | P1 | `cli/internal/capabilities/capabilities.go` | `build_flavor: serverless` 时禁用节点统计等命令，退出码 6 | `go test ./internal/capabilities -run Serverless` 通过 |
| [x] | M6-4 | 大响应与内存 | P1 | `cli/internal/es/client.go` | 超过 `--max-response-size` 明确报错 | `go test ./internal/es -run TestResponseSizeLimit` 通过 |
| [ ] | M6-5 | 节点配置文件读写（SSH） | P2 | 未实现 | diff、备份、脱敏、双确认 | 未实现，保留待办 |
| [x] | M6-6 | 审计日志与泄漏扫描 | P1 | `cli/internal/state/state.go`、`cli/internal/cli/root.go`、`scripts/cli/leak_scan.sh` | 扫描零命中，开启审计后有记录 | `sh scripts/cli/leak_scan.sh` 输出 `leak scan passed`；`config set audit true` 后写操作生成 `audit.log` |
| [x] | M6-7 | 配置迁移与 `schema_version` | P1 | `cli/internal/config/migrate.go` | 旧配置升级用例通过 | `go test ./internal/config -run Migrate` 通过 |
| [ ] | M6-8 | 性能基线 | P2 | `cli/testdata/perf/*` | 1000 索引、百万文档基线 | 环境受限，未采集 |

## 版本差异处理核对

- [x] 映射类型 `_type` 按 `capabilities.indices.mappingTypes` 决定
- [x] `_cat` 列缺失时降级为 `-` 或由原始字段计算
- [x] `expand_wildcards` 按 `capabilities.indices.expandWildcardsAll` 选择取值
- [x] `track_total_hits` 仅在 7+ 设置
- [x] 安全路径按 `securityBasePath` 选择 `_security` 或 `_xpack/security`
- [x] SQL 路径按 `sqlApi` 规则选择，OpenSearch 使用 `_plugins/_sql`
- [x] 投票排除、SLM、克隆、delete_by_query 等按能力返回退出码 6
- [x] 大整数使用 `json.Number` 全链路保真

## 备注

- 无 Docker 环境，无法启动 1.x-8.x 容器矩阵；已用表驱动单测覆盖版本规则，容器矩阵留待有 Docker 的 CI 执行。
- 节点配置文件读写涉及远程修改 `elasticsearch.yml`，风险高，本期未实现。
- 安全插件未启用时，`FromResponse` 会把 `Security must be explicitly enabled` 映射为退出码 6，而不是 500。
