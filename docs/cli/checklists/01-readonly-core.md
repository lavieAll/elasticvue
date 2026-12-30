# M1 只读核心清单

> 优先级: P0
>
> 目标: 覆盖 Elasticvue 首页、节点、索引、分片、任务、REST 控制台的全部只读能力，并完成版本能力门控。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 5、6.1-6.5、6.7-6.8、10 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [x] | M1-1 | 版本探测与能力门控 | P0 | `cli/internal/clusterinfo/parse.go`、`cli/internal/capabilities/capabilities.go` | 与 `src/helpers/capabilities.ts` 规则一致，单测表驱动 | `go test ./internal/capabilities ./internal/clusterinfo` 通过 |
| [x] | M1-2 | 集群健康、统计、状态、待处理任务 | P0 | `cli/internal/cli/cluster.go`、`cli/internal/api/api.go` | 对 7.10.2 输出与 `curl` 一致 | `esctl health` 输出 green/3 nodes/100%；`esctl cluster pending` 输出空表而非报错 |
| [x] | M1-3 | 仪表盘与诊断发现项 | P0 | `cli/internal/parse/attention.go`、`cli/internal/cli/cluster.go` | 主要规则覆盖，`--fail-on` 退出码 7 | 设置索引 `read_only` 后 `esctl attention --fail-on warning` 输出 critical 并退出 7 |
| [x] | M1-4 | 节点列表、watch、详情、统计、属性、角色、磁盘、top | P0 | `cli/internal/cli/nodes.go`、`cli/internal/parse/nodes.go` | 三节点输出与 `_cat/nodes` 一致，磁盘百分比可回退计算；watch 可持续刷新并可聚焦单节点 | `nodes list` 三节点 heap/disk/ram/uptime 正常；`nodes watch --count 2 --interval 1s` 两帧数据变化；`nodes watch kve-v11-36 --count 1` 只显示单节点；`nodes list --watch 1s --count 2` 正常 |
| [x] | M1-5 | 索引列表、详情、映射、统计、字段 | P0 | `cli/internal/cli/indices.go`、`cli/internal/parse/parse.go` | 列与页面一致，隐藏索引正则生效 | `esctl indices list` 默认隐藏点索引，`indices list --hidden` 显示 `.tasks`；`indices fields` 可用 |
| [x] | M1-6 | 分片列表、问题分片、恢复 | P0 | `cli/internal/cli/shards.go`、`cli/internal/parse/shards.go` | 汇总、严重级别排序、倾斜阈值与 `shards.ts` 一致 | `esctl shards list` 4 分片 STARTED；`shards problems` 空；`shards recovery` 可用 |
| [x] | M1-7 | 任务列表、详情、watch | P0 | `cli/internal/cli/shards.go`、`cli/internal/parse/tasks.go` | 分类、父子任务、进度、长任务阈值正确 | `esctl tasks list` 空表；`tasks watch --count 2 --interval 1s` 输出两帧 |
| [x] | M1-8 | REST 直通、保存查询、历史、curl | P0 | `cli/internal/cli/rest.go`、`cli/internal/state/state.go` | 任意 GET 可用，历史上限 1000，`--curl` 脱敏 | `rest GET _cluster/health`、`rest saved save/run`、`rest history list` 均通过 |
| [x] | M1-9 | 模板与数据流查看 | P1 | `cli/internal/cli/templates.go` | 7.10.2 上 legacy/index/component 均可读，数据流列出 | `templates list`、`templates list --type legacy`、`--type component` 均返回数据；`data-streams list` 返回空数组 |
| [x] | M1-10 | 集群设置查看、单 key 查询与 key 搜索 | P0 | `cli/internal/cli/cluster.go`、`cli/internal/parse/parse.go` | 持久/临时/默认三视图合并正确，来源标注正确；单 key 与搜索可用 | `settings get cluster.routing.allocation.enable` 返回 effective 值；`--search watermark` 返回 4 个 key；`--fuzzy alloc.enable` 返回 4 个 key；`go test ./internal/cli -run Setting` 通过 |

## 命令覆盖核对

| 完成 | 命令 | 说明 |
|---|---|---|
| [x] | `esctl health [--wait-for]` | 支持等待到指定状态 |
| [x] | `esctl dashboard [--watch]` | 健康 + 节点压力 + 索引 + 任务摘要 |
| [x] | `esctl attention [--fail-on]` | 诊断发现项 |
| [x] | `esctl capabilities` | 打印能力矩阵 |
| [x] | `esctl cluster info/stats/state/pending` | 集群只读信息 |
| [x] | `esctl cluster settings get/diff` | 设置三视图, 单 key, `--search` 子串, `--fuzzy` 模糊 |
| [x] | `esctl nodes list/watch/get/stats/settings/attributes/roles/disk/top` | 节点只读视图, watch 支持间隔、次数、单节点过滤 |
| [x] | `esctl indices list/get/mappings/stats/fields` | 索引只读视图 |
| [x] | `esctl templates list/get` | 模板 |
| [x] | `esctl data-streams list/get` | 数据流（7.9+） |
| [x] | `esctl shards list/problems/recovery` | 分片 |
| [x] | `esctl tasks list/get/watch` | 任务 |
| [x] | `esctl rest [METHOD] <path>` | 原生 REST |
| [x] | `esctl rest saved list/save/run/remove` | 保存查询 |
| [x] | `esctl rest history list/clear` | 请求历史 |

## 已知偏差

- `attention` 的线程池拒绝与 breaker 触发使用节点 stats 中的累计值，未做 5 分钟窗口差分；结果按 `info` 级别提示。
- 堆内存压力为单次采样，没有时间窗口均值，因此不产生 critical 结论。
- 这两项不影响告警可用性，但阈值敏感度低于 Web UI，后续可在状态文件中保存采样历史后对齐。

## 备注

- 所有请求使用 `filter_path`/`h` 裁剪，遵循 AGENTS.md 的"不过度取数"原则。
- 字段缺失一律降级显示 `-`，不报错。
