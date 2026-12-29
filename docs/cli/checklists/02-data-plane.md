# M2 数据面清单

> 优先级: P0
>
> 目标: 覆盖 Elasticvue 搜索页与文档编辑能力，包括 query_string、DSL、筛选、时间范围、翻页导出、直方图、文档 CRUD、批量、SQL。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 6.6 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [x] | M2-1 | 查询构建: query_string、筛选、时间、排序、列 | P0 | `cli/internal/parse/search.go` | 与 `buildSearchBody` 语义一致，单测覆盖 | `go test ./internal/parse -run Search` 通过 |
| [x] | M2-2 | DSL 模式与 stdin | P0 | `cli/internal/cli/search.go` | `--dsl -` 从 stdin 读取，原样透传 | `echo '{"query":{"match_all":{}},"size":1}' \| esctl search --index .tasks --dsl -` 返回 1 条 |
| [x] | M2-3 | 翻页与导出: search_after/scroll | P0 | `cli/internal/cli/search.go` | 1000 条以上导出无重复遗漏，`--limit` 生效 | 1200 文档索引：`--all --limit 2000 -o ndjson` 导出 1200 行，唯一 `_id` 1200；`--search-after n --batch 300` 同样 1200 |
| [x] | M2-4 | 直方图 | P1 | `cli/internal/cli/search.go` | 与页面时间范围、间隔语义一致 | 1200 文档同一小时：`search histogram --field ts --interval 1h` 返回单桶 `doc_count=1200` |
| [x] | M2-5 | 文档 get/put/update/delete | P0 | `cli/internal/cli/doc.go`、`cli/internal/api/api.go` | 大整数 `_id` 无损，`--type` 按版本门控 | `doc put/update/get/delete` 在测试索引通过，version 递增，非对象 JSON 返回退出码 2 |
| [x] | M2-6 | 批量导入与部分失败 | P0 | `cli/internal/api/api.go`、`cli/internal/cli/doc.go` | 失败明细输出，退出码 8 | 1200 条 bulk 成功；映射冲突样本输出 `failed index id=2 status=400 reason=...` 并退出 8 |
| [x] | M2-7 | 按查询删除 | P0 | `cli/internal/cli/doc.go` | `--dry-run` 与确认生效，返回删除数 | `doc delete-by-query ... --yes` 返回 deleted=1；无 `--yes` 退出 9 |
| [x] | M2-8 | SQL 与 ES\|QL | P1 | `cli/internal/cli/sql.go`、`cli/internal/api/api.go` | 7.10.2 上 SQL 可用，8.11+ 才暴露 ES\|QL | `esctl sql 'SELECT count(*) FROM "esctl-bulk"'` 返回 1200 |
| [x] | M2-9 | 搜索历史与保存 | P1 | `cli/internal/state/state.go`、`cli/internal/cli/search.go` | 跨进程可读，损坏文件可恢复 | `search saved save/list/run` 与 `search history list/clear` 通过；状态单测覆盖损坏文件改名 |

## 数据安全

- [x] `doc put/update` 从 `--file` 或 stdin 读取 JSON，拒绝非对象输入
- [x] `doc delete`、`delete-by-query` 走统一确认守卫，非 TTY 未加 `--yes` 返回 9
- [x] 批量导入逐批提交，单批失败不丢失已成功统计
- [x] 搜索默认 `size=100`，`--all` 才翻页，`--limit` 默认上限 10000

## 备注

- `search --all` 默认使用 scroll，并在首次请求携带 `scroll=1m`；`--search-after` 需要排序字段，两者都支持 `--batch` 分页。
- SQL 能力来自 `capabilities.search.sql`，路径按版本选择 `_sql`、`_xpack/sql` 或 `_plugins/_sql`。
- 搜索历史最多保留 50 条，保存在 `~/.local/state/esctl/search-history-<profile>.json`。
