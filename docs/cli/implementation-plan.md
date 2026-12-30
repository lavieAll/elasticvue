# Elasticvue CLI (`esctl`) 实现方案

> 目标读者: 项目维护者、实施/交付工程师、需要在端口受限的 Linux 服务器上运维 Elasticsearch 的运维人员
>
> 依据: 本仓库现有代码与文档 (`src/`, `docs/`, `tests/`, `Makefile`, `docker/`, `src-tauri/`) 全量审查结果，以及对 `192.168.23.30` 三节点 Elasticsearch 7.10.2 集群的实测
>
> 版本: 1.0，状态: 待评审

---

## 0. 结论摘要

在不改动 Web、Docker、Desktop、浏览器扩展任何现有代码路径的前提下，新增一个独立的 Go 单文件静态 CLI：`esctl`。它通过 Elasticsearch REST API 提供与 Elasticvue 全量功能对等的查看、监控、操作、管理能力，并额外内置一个完全不依赖 Elasticsearch 的 Linux OS 监控子系统（本地、SSH 免 Agent、可选 Agent）。产物为 `linux/amd64` 与 `linux/arm64` 静态二进制，外加 `deb`、`rpm`、`tar.gz` 离线包，可在 Ubuntu 22.04、麒麟 V10 SP3、麒麟 V11 上直接运行。

| 决策项 | 结论 | 理由 |
|---|---|---|
| 实现语言 | Go (Go 1.23+) | 单文件静态二进制、交叉编译简单、无运行时依赖、`/proc` 采集无需 cgo、SSH 生态成熟 |
| 与现有代码关系 | 逻辑移植 + 黄金样本对等测试 | 现有逻辑是 Vue/TS 且深度绑定 Pinia/浏览器，无法直接复用；用测试锁定行为一致性 |
| 复用方式 | 能力矩阵与归一化输出由 TS 侧生成黄金样本，Go 侧断言 | 版本门控与解析规则只有一个事实来源，避免两套实现漂移 |
| 传输 | 自研 HTTP 客户端 + `x/crypto/ssh` | 支持 TLS/mTLS、代理、SSH 隧道、SigV4，全部纯 Go |
| 输出 | `table` 默认，另有 `json/yaml/ndjson/csv/tsv` + `--jq` | 人类可读与脚本可编排兼顾 |
| OS 监控 | `local`、`ssh`（免 Agent 批量读取 `/proc`）、`agent`（systemd 常驻） | 满足“任意非 ES 服务器”且不要求在客户环境装东西 |
| 分发 | GoReleaser + nfpm + 离线 `install.sh` | 与现有 GitHub Release 流水线一致，不破坏桌面端发布 |
| 联网行为 | 零遥测、零外联、无自动更新 | 遵循项目“只与配置的集群通信”原则，适配内网/离线客户 |

需求到章节映射:

| 需求 | 覆盖章节 | 交付命令 |
|---|---|---|
| R1 查看/监控/操作/管理集群 | 5, 6.1, 6.2, 6.12 | `esctl cluster`, `esctl health`, `esctl attention`, `esctl tui` |
| R2 索引数据增删改查、索引与集群配置 | 6.4, 6.6, 6.2 | `esctl doc`, `esctl search`, `esctl indices`, `esctl cluster settings` |
| R3 查看与管理集群任务 | 6.8 | `esctl tasks list/get/watch/cancel` |
| R4 查看与修改集群服务配置 | 6.2, 6.3 | `esctl cluster settings`, `esctl nodes settings`, 可选 `esctl nodes config` |
| R5 节点负载与健康 | 6.3 | `esctl nodes list/watch/get/stats/disk/top` |
| R6 任意服务器 OS 指标（不依赖 ES） | 7 | `esctl os snapshot/watch/top/disk/net`, `esctl os agent` |
| R7 与 Elasticvue 功能对等 | 2.3, 6, 19.2 | 全量命令树 |

---

## 1. 背景、目标与约束

### 1.1 真实使用场景

客户服务器只开放 SSH，未开放 Elasticvue Web 端口（如 8080），也无法安装桌面应用；运维人员只能在服务器上通过终端操作。CLI 必须在这种“只有出站 SSH、没有图形界面”的环境里完成全部工作。

```mermaid
flowchart LR
    subgraph NET["客户内网"]
        U["运维终端 / 跳板机<br/>Linux, 仅 SSH 出站"]
        B["ES 节点 kve-v11-30<br/>Kylin V11, 192.168.23.30"]
        N2["ES 节点 kve-v11-36<br/>192.168.23.36"]
        N3["ES 节点 kve-v11-39<br/>192.168.23.39"]
        ES["Elasticsearch 集群<br/>es-cluster, 7.10.2"]
        U -->|"SSH 22"| B
        B -->|"9200 回环 / 内网"| ES
        B -->|"9300"| N2
        B -->|"9300"| N3
        B -->|"SSH 22"| N2
        B -->|"SSH 22"| N3
    end
    WEB["浏览器 / Desktop App"] -.->|"8080, 9200 被防火墙拒绝"| ES
```

实测基线（用于后续验证）:

| 项 | 值 |
|---|---|
| 集群名 / 状态 | `es-cluster` / `green` |
| 节点数 / 数据节点 | 3 / 3 |
| 版本 | 7.10.2，`build_flavor: default` |
| 节点角色 | `cdhilmrstw`（全角色），`kve-v11-30` 为 master |
| 索引 | `.tasks` 等，副本正常分配 |
| 宿主 | Kylin Linux Advanced Server V11 (Swan25)，x86_64，Go 1.21.4 可用 |

### 1.2 目标

| 编号 | 目标 | 可验证结果 |
|---|---|---|
| G1 | 单文件、零依赖、可离线部署 | `ldd esctl` 输出 “not a dynamic executable”；断网环境 `scp` 后可运行 |
| G2 | 与 Elasticvue 功能对等 | 附录 B 中每条 Elasticvue 能力都有对应命令与验收用例 |
| G3 | 覆盖 ES 1 至 9、OpenSearch 1 至 3、serverless | 能力门控单元测试 + 版本容器矩阵集成测试 |
| G4 | 覆盖 x86_64 与 aarch64，Ubuntu 22.04、麒麟 V10 SP3、麒麟 V11 | 三环境冒烟脚本全部通过，产出证据文件 |
| G5 | 受限网络可用 | 四种接入模式（本机、跳板直连、SSH 隧道、HTTP/SOCKS 代理）均有集成用例 |
| G6 | 脚本友好 | 稳定退出码、stdout 只输出数据、`ndjson` 流式、`--jq` 过滤 |
| G7 | OS 监控不依赖 ES | `esctl os --target ssh://user@host` 在无 ES 的机器上可用 |
| G8 | 安全合规 | 凭据不落明文、不写日志、不拼 URL、破坏性操作必须确认 |

### 1.3 非目标

| 编号 | 非目标 | 说明 |
|---|---|---|
| NG1 | 不新增服务端组件 | CLI 不要求部署后端；Agent 仅为可选增强，用于 OS 采集 |
| NG2 | 不修改现有 Web/Desktop 行为 | 除文档、Makefile、CI 外，`src/` 不改动 |
| NG3 | 不提供图形界面 | TUI 为终端文本界面，不作为 Web 替代 |
| NG4 | 不做遥测、统计、自动更新检查 | 与项目现有隐私约定一致 |
| NG5 | 不实现 OpenSearch 独有功能 | 与 Elasticvue 策略一致，仅保证兼容可用 |
| NG6 | 不管理 ES 进程生命周期 | 不提供 start/stop/restart，避免误操作；仅给出 systemd 操作提示 |

### 1.4 硬约束

```mermaid
flowchart TB
    C1["必须支持 ES 1-9 与 OpenSearch 1-3"] --> D["能力门控 capabilities"]
    C2["不能在客户端要求图形环境"] --> D2["纯文本输出 + TUI"]
    C3["不能依赖 glibc 版本"] --> D3["CGO_ENABLED=0 静态编译"]
    C4["不能依赖外网"] --> D4["离线包 + 零外联"]
    C5["客户机可能是麒麟, 无 sysstat/iostat"] --> D5["直接解析 /proc 与 /sys"]
    C6["凭据可能出现在脚本/CI"] --> D6["env/stdin/文件 0600, 禁止 argv 明文密码"]
    C7["破坏性操作风险"] --> D7["确认 + destructive_requires_name + 通配符保护"]
```

---

## 2. 现有项目审查

### 2.1 架构总览

Elasticvue 是纯前端应用，没有后端。所有请求由 `ElasticsearchAdapter` 构造，经 `fetchMethod` 发出：浏览器用 `window.fetch`，桌面端用 Tauri 的 Rust `reqwest` 命令，从而绕开 CORS。

```mermaid
flowchart TB
    subgraph FE["前端 (Vue 3 + TS + Quasar)"]
        RT["router.ts<br/>16 个页面路由"] --> PG["components/*"]
        PG --> CP["composables/components/*<br/>页面逻辑"]
        CP --> ST["store/* (Pinia)<br/>connection / clusterSession / search / rest"]
        CP --> HP["helpers/*<br/>纯函数与解析"]
        CP --> CEA["CallElasticsearch.ts<br/>loading/error 状态"]
        CEA --> AD["services/ElasticsearchAdapter.ts<br/>唯一请求构造点 (60+ 方法)"]
        AD --> FH["helpers/fetch.ts<br/>buildConfig.tauri ? reqwest : fetch"]
    end
    FH -->|"浏览器 fetch"| ES[("Elasticsearch / OpenSearch")]
    FH -->|"Tauri invoke"| RS["src-tauri (Rust reqwest)"]
    RS --> ES
    ST --> DB["src/db (IndexedDB)<br/>搜索历史/保存查询/REST 历史"]
    ST --> LS["localStorage (pinia 持久化)"]
```

关键结论:

| 观察 | 对 CLI 的意义 |
|---|---|
| 所有 API 调用集中在 `ElasticsearchAdapter.ts` | CLI 可以照此实现一个同构的 API 端口层，方法名一一对应，便于审计与对等 |
| 版本差异全部收敛到 `helpers/capabilities.ts` | CLI 复用同一套门控规则，不把版本判断散落在命令里 |
| 解析逻辑集中在 `helpers/` 且已有 47 个单测文件 | 这些纯函数是最值得移植的部分，可用黄金样本对等测试锁定 |
| 分发渠道多、平台差异由 `buildConfig` 处理 | CLI 是新增分发渠道，不参与 `buildConfig`，但需遵守同样的安全与无外联规则 |
| 应用无后端、客户端直连 | CLI 天然适配，且比 Web 更适合受限网络（无 CORS、无浏览器证书限制） |
| `filter_path`、`h`、`detailed` 等按需取数 | CLI 必须沿用“不过度取数”原则，否则大集群下输出与内存不可控 |

### 2.2 目录职责

| 路径 | 职责 | CLI 复用方式 |
|---|---|---|
| `src/services/ElasticsearchAdapter.ts` | 唯一请求构造点，60+ API 方法 | 逐方法移植到 `cli/internal/api` |
| `src/services/errors.ts` | `EsApiError` / `EsNetworkError` / `EsAbortError` | 移植为 Go 错误类型，映射退出码 |
| `src/helpers/capabilities.ts` | 版本/发行版/serverless 能力矩阵 | Go 实现 + TS 黄金样本校验 |
| `src/helpers/clusterInfo.ts` | 版本、发行版、serverless 解析，OpenSearch 映射 | 直接移植 |
| `src/helpers/*.ts` | 任务、节点、分片、快照、安全、工具、索引、REST 的纯逻辑 | 直接移植，输出结构保持同名字段 |
| `src/helpers/json/` | 大整数安全的 `parseJson` / `stringifyJson` | Go 用 `json.Decoder.UseNumber` + 自定义大整数序列化 |
| `src/consts.ts` | 默认值、页大小、支持的版本、REST 示例 | 抽取为 Go 常量与内嵌示例 |
| `src/db/` | 搜索历史、保存查询、REST 历史 | CLI 用文件状态库替代 IndexedDB |
| `tests/e2e/mocks/elastic_{1,2,5,6,7,8}`、`opensearch` | 各版本文档形状 | 作为各版本响应形状参考，指导夹具制作 |
| `tests/unit/helpers/*.spec.ts` | 现有行为契约 | 黄金样本生成器的输入来源 |
| `src-tauri/` | 桌面端 reqwest 传输 | 不移植，CLI 直接用 Go TLS |
| `docs/` | 现有使用文档 | 新增 `docs/cli/` 子目录 |

### 2.3 Elasticvue 功能清单与 CLI 对等映射

路由来自 `src/router.ts`，行为来自各页面 composable 与 `ElasticsearchAdapter` 的方法调用。

| Elasticvue 页面/能力 | 关键 API | CLI 命令 | 版本门控 | 阶段 |
|---|---|---|---|---|
| 首页仪表盘、健康、概览 | `_cluster/health`, `_cluster/stats`, `_cat/indices`, `_nodes/stats` | `esctl health`, `esctl dashboard [--watch 5s]` | 全部 | M1 |
| 首页“需要关注”诊断 | 上述 + `_cluster/settings`, `_cat/shards`, `_cluster/pending_tasks` | `esctl attention` | `allocationExplain >= 5` | M1 |
| 集群列表、新增/编辑/删除/测试连接 | `GET /` + `_search` 探测 | `esctl config cluster add/list/use/edit/remove/test/import` | 全部 | M0 |
| 预定义集群导入（Docker） | 本地 JSON | `esctl config cluster import default_clusters.json` | 全部 | M0 |
| 集群设置查看与修改 | `_cluster/settings` | `esctl cluster settings get/set/reset/diff` | `include_defaults` 视版本降级 | M3 |
| 集群状态、待处理任务 | `_cluster/state`, `_cluster/pending_tasks` | `esctl cluster state/pending` | 全部 | M1 |
| 分片重路由、分配解释、重试失败分配 | `_cluster/reroute`, `_cluster/allocation/explain` | `esctl cluster reroute`, `esctl tools allocation-explain/retry-failed` | explain/retry `>= 5` | M3 |
| 投票排除（下线 master） | `_cluster/voting_config_exclusions` | `esctl cluster voting-exclusions` | `>= 7.8` | M3 |
| 节点列表与详情 | `_cat/nodes`, `_nodes`, `_nodes/stats`, `_cat/allocation` | `esctl nodes list/watch/get/stats/disk/top` | `_nodes/stats` 非 serverless | M1 |
| 节点属性、角色 | `_nodes/settings`, `_cat/nodes` | `esctl nodes attributes`, `esctl nodes roles` | 全部 | M1 |
| 节点静态配置查看 | `_nodes/settings` | `esctl nodes settings` | 全部 | M1 |
| 节点配置文件（yml/JVM options） | 无 API | `esctl nodes config get/diff/edit`（SSH，强保护） | 需 SSH | M6 |
| 索引列表、健康、别名、块状态 | `_cat/indices`, `_cat/aliases`, `_all/_settings` | `esctl indices list` | `expand_wildcards` 按版本 | M1 |
| 索引创建/删除/打开/关闭 | `PUT /{index}`, `DELETE`, `_open`, `_close` | `esctl indices create/delete/open/close` | open/close 非 serverless | M3 |
| 索引刷新/清缓存/flush/forcemerge | `_refresh`, `_cache/clear`, `_flush`, `_forcemerge` | `esctl indices refresh/flush/clear-cache/forcemerge` | forcemerge `>= 2` | M3 |
| 索引设置查看与修改 | `{index}/_settings` | `esctl indices settings get/set` | 全部 | M3 |
| 索引映射、字段能力 | `_mapping`, `_field_caps` | `esctl indices mappings get`, `esctl indices fields` | field_caps `>= 5` | M2 |
| 索引统计 | `_stats` | `esctl indices stats` | 非 serverless | M1 |
| 索引只读/可写/删除块 | `_settings` blocks | `esctl indices block/unblock` | 全部 | M3 |
| 别名增删查 | `_alias` | `esctl indices aliases list/add/remove` | 全部 | M3 |
| 重建索引、克隆索引 | `_reindex`, `_clone` | `esctl indices reindex/clone` | reindex `>= 2`, clone `>= 7` | M3 |
| 文档搜索、筛选、分页、排序、时间范围、直方图 | `_search`, `_field_caps`, `_msearch?` | `esctl search run/histogram` | 见 6.6 | M2 |
| SQL / ES&#124;QL 查询 | `_sql`, `_xpack/sql`, `_query`, `_plugins/_sql` | `esctl sql`, `esctl esql` | 6.3 / 7.0 / 8.11 / OpenSearch | M2 |
| 文档查看、编辑、删除、新增 | `GET/PUT/DELETE/POST {index}/_doc` | `esctl doc get/put/update/delete` | 类型参数 `< 7` | M2 |
| 批量删除文档、批量导入 | `_bulk`, `_delete_by_query` | `esctl doc bulk`, `esctl doc delete-by-query` | delete_by_query `>= 5` | M2 |
| 搜索历史与保存的搜索 | 本地状态 | `esctl search history/saved` | 全部 | M2 |
| REST 控制台、保存查询库、历史、curl 导出 | 任意路径 | `esctl rest` | 全部 | M1 |
| 任务列表、分类、进度、取消 | `_tasks` | `esctl tasks list/watch/cancel` | `>= 2.3` 非 serverless | M1 |
| 分片矩阵、未分配原因、重路由 | `_cat/shards`, `_cluster/reroute` | `esctl shards list/problems/explain`, `esctl cluster reroute` | 非 serverless | M1 |
| 分片恢复 | `_recovery` | `esctl shards recovery` | 非 serverless | M1 |
| 索引模板（legacy / composable / component）查看 | `_template`, `_index_template`, `_component_template` | `esctl templates list/get` | composable `>= 7.8` | M1 |
| 快照仓库、快照、SLM 策略 | `_snapshot`, `_slm` | `esctl snapshots ...` | repo verify `>= 1.4`, SLM `>= 7.4` ES | M3 |
| 用户、角色、角色映射 | `_security` / `_xpack/security` | `esctl security ...` | ES `>= 5`, 非 serverless 用户 | M3 |
| 集群工具：分配开关、排水、磁盘水位、只读、单节点副本 | `_cluster/settings`, `_cat/allocation`, `_cat/shards` | `esctl tools ...` | 见 6.11 | M3 |
| 数据流 | `_data_stream` | `esctl data-streams list` | `>= 7.9` | M1 |
| 应用设置：隐藏索引正则、隐藏节点属性、字段长度、时间本地化、分页 | 本地 | `esctl config set/get` 与命令参数 | 全部 | M0 |
| 备份导入导出 | 本地 localStorage/IndexedDB | `esctl config export/import`（自有格式） | 全部 | M5 |
| 主题、语言、编辑器 vim、拖拽布局、图表动画 | 纯 UI | 不适用，见 6.13 | - | - |
| 更新检查、CORS/SSL 提示 | 平台相关 | 不适用；`esctl doctor` 给出 TLS/代理诊断 | - | M5 |

### 2.4 可复用的核心资产

`ElasticsearchAdapter` 的方法即 CLI 的 API 清单，按组分列（共 60+）:

| 组 | 方法 |
|---|---|
| 基础 | `ping`, `request`, `test` |
| 集群 | `clusterHealth`, `clusterStats`, `clusterPendingTasks`, `clusterState`, `clusterGetSettings`, `clusterPutSettings`, `clusterReroute`, `clusterRetryFailedAllocations`, `clusterAllocationExplain`, `clusterGetVotingExclusions`, `clusterAddVotingExclusions`, `clusterClearVotingExclusions` |
| 节点 | `catNodes`, `nodes`, `nodesInfo`, `nodesStats`, `catAllocation` |
| 索引 | `catIndices`, `catIndicesFor`, `indexGet`, `indexCreate`, `indexDelete`, `indexOpen`, `indexClose`, `indexRefresh`, `indexFlush`, `indexClearCache`, `indexForcemerge`, `indexGetSettings`, `indexGetAllSettings`, `indexPutSettings`, `indexStats`, `indexMappings`, `fieldCaps`, `resolveIndex`, `indexGetAlias`, `indexAddAlias`, `indexDeleteAlias`, `reindex`, `clone` |
| 文档 | `search`, `get`, `index`, `indexDocument`, `delete`, `docsBulkDelete`, `deleteByQuery`, `sqlQuery` |
| 模板 | `template`, `indexTemplate`, `componentTemplate` |
| 分片 | `catShards`, `recovery` |
| 任务 | `tasks`, `taskCancel` |
| 快照 | `catRepositories`, `catSnapshots`, `getSnapshot`, `snapshotCreateRepository`, `snapshotDeleteRepository`, `snapshotVerifyRepository`, `snapshotStatus`, `snapshotCreate`, `snapshotDelete`, `snapshotRestore`, `catSlmPolicies`, `slmGetPolicy`, `slmPutPolicy`, `slmDeletePolicy`, `slmExecutePolicy` |
| 安全 | `securityUsers`, `securityRoles`, `securityRoleMappings`, `securityAuthenticate`, `securityRolePut`, `securityRoleDelete`, `securityUserPut`, `securityUserPutPassword`, `securityUserDelete` |
| 其他 | `dataStreams`, `catAliases`, `sqlQuery` |

值得移植的纯函数（对应 Go 包）:

| TS 文件 | 职责 | Go 包 | 对等测试 |
|---|---|---|---|
| `helpers/tasks.ts` | 任务解析、分类、进度、汇总 | `internal/parse/tasks` | 必备 |
| `helpers/nodes.ts` | 节点行、角色归一化、汇总、磁盘水位统计 | `internal/parse/nodes` | 必备 |
| `helpers/nodeStats.ts` | 水位、均值、峰值、FD、堆、分片均衡 | `internal/parse/stats` | 必备 |
| `helpers/shards.ts` | 分片矩阵、严重级别、未分配原因、汇总 | `internal/parse/shards` | 必备 |
| `helpers/indices.ts` | 块状态、别名、索引汇总 | `internal/parse/indices` | 必备 |
| `helpers/snapshots.ts` | 仓库、快照、策略、状态、汇总 | `internal/parse/snapshots` | 必备 |
| `helpers/security.ts` | 用户、角色、使用关系、汇总 | `internal/parse/security` | 必备 |
| `helpers/clusterTools.ts` | 生效设置、排水、水位校验、分配解释 | `internal/parse/tools` | 必备 |
| `helpers/homeDashboard.ts` | 仪表盘节点/索引/速率 | `internal/parse/dashboard` | 必备 |
| `helpers/homeAttention.ts` | 诊断发现项（严重级别） | `internal/parse/attention` | 必备（注入稳定翻译器） |
| `helpers/search/*` | 查询体、DSL、SQL、字段目录、时间范围 | `internal/parse/search` | 必备 |
| `helpers/rest.ts` | REST 历史、保存、curl 生成、建议 | `internal/parse/rest` | 必备 |
| `helpers/clusterInfo.ts` | 版本与发行版解析 | `internal/clusterinfo` | 必备 |
| `helpers/capabilities.ts` | 能力矩阵 | `internal/capabilities` | 黄金样本 |
| `helpers/json/*` | 大整数安全 JSON | `internal/jsonx` | 必备 |
| `helpers/*` 其余 | 字节格式化、时间、flatten、去重、URL 清理 | `internal/util` | 视情况 |

### 2.5 不能直接复用的部分

| 部分 | 原因 | 应对 |
|---|---|---|
| Vue 组件与 Pinia store | 依赖浏览器响应式、DOM、路由 | 用 Go 重新实现命令与状态 |
| `fetchMethod` | 浏览器 API 与 Tauri IPC | Go `net/http` + 自定义 TLS/代理 |
| IndexedDB 持久化 | 浏览器专有 | 文件状态库 + 原子写 + 文件锁 |
| i18n 资源 | 依赖 vue-i18n，且 CLI 面向脚本 | 首版英文输出，错误码稳定；中文 UI 文案非必需 |
| Quasar 组件与图表 | 图形渲染 | 文本表格、ASCII 迷你图、TUI |
| 浏览器 CORS/证书提示 | 无浏览器 | `esctl doctor` 输出 TLS/代理/连通性诊断 |

### 2.6 现有版本与平台策略（必须继承）

| 策略 | 现状 | CLI 落地 |
|---|---|---|
| 支持 ES 1-9 | `SUPPORTED_MAJOR_VERSIONS = ['7','8','9']`，更老版本“可用但有限支持” | 能力矩阵按 1-9 全覆盖；老版本降级而非报错 |
| OpenSearch 1-3 | 映射到 ES 7.10.2 能力 | `elasticsearchCompatibleVersion` 同规则移植 |
| serverless | `flavor === 'serverless'`，禁用节点/分片/工具/仓库等 | 同规则门控，命令直接返回“不可用”并给出退出码 6 |
| 未知发行版 | 仅保证版本解析与健康检查 | CLI 同样只保证基础命令，其他命令提示“尽力而为” |
| 请求不过度取数 | `filter_path`、`h`、指定 metrics | CLI 复用同一批参数常量，并做对等断言 |
| 批量索引上限 | 16 个索引/请求 | Go 侧同值分块，失败可续 |
| 破坏性操作需确认 | `askConfirm` | `--yes` 才跳过；非交互默认拒绝 |
| `action.destructive_requires_name` | 由能力默认值 + 集群设置决定 | 命令前读取设置，禁止通配符删除 |
| 大整数 | `lossless-json` 保留 long/id | Go 用 `json.Number` 与自定义编码，避免精度丢失 |

---

## 3. 技术选型

### 3.1 候选方案对比

| 维度 | Go | Rust | Node/TypeScript | Python |
|---|---|---|---|---|
| 单文件静态二进制 | 原生支持，`CGO_ENABLED=0` | 支持，musl 交叉编译较繁琐 | 需 SEA/bun 打包，体积大，仍可能带运行时 | 需 PyInstaller，跨架构复杂 |
| x86_64 + aarch64 交叉编译 | `GOARCH=arm64 go build` 一条命令 | 需 cross/zig 工具链 | 需在 arm 机器构建或 QEMU | 需目标机 Python |
| 运行时依赖 | 无 | 无 | Node 运行时或上百 MB 打包产物 | 解释器 + 库 |
| `/proc`、`statfs`、syscall | 标准库直接可用 | 直接可用 | 需 native 插件或调用外部命令 | 需 psutil 或解析 |
| SSH/隧道 | `golang.org/x/crypto/ssh` 成熟 | 成熟 | 需 npm 包 | paramiko |
| 与现有 TS 逻辑复用 | 需移植，但可用黄金样本锁定 | 同 | 可直接 import，但受运行时限制 | 不适用 |
| 当前服务器可用性 | Go 1.21.4 已装 | 未安装 rustc | Node 26 已装 | 未确认 |
| 交付体积 | 约 12-18 MB | 约 5-10 MB | 约 80-120 MB | 约 20-40 MB |
| 团队维护成本 | 低，单一工具链 | 中，需 Rust 经验 | 低，但打包链路复杂 | 中 |

### 3.2 决策

选择 Go，理由按权重排序:

1. 交付形态最符合“服务器上直接 scp 一个文件就能用”，且天然规避麒麟 V10/V11、Ubuntu 22.04 的 glibc 差异。
2. 交叉编译与 CI 最简单，`linux/amd64`、`linux/arm64` 在同一台 x86_64 构建机上产出。
3. OS 采集需要直接读 `/proc`、`/sys` 并调用 `statfs`，Go 标准库即可，无需任何 C 依赖。
4. SSH 既是采集通道也是隧道通道，`x/crypto/ssh` 与 `pkg/sftp` 可覆盖 exec、端口转发、文件推送。
5. 与现有前端完全解耦，避免把 Vue/Pinia 依赖带进 CLI，也避免 Node 运行时在客户环境缺失的问题。

Rust 作为备选：体积更小，但当前环境没有 Rust 工具链，且 Tauri 侧已有的 `fetch_reqwest` 是面向桌面 IPC 的，不能直接复用为 CLI 传输层，收益不足。

### 3.3 依赖清单（全部纯 Go，无 cgo）

| 依赖 | 用途 | 备注 |
|---|---|---|
| `github.com/spf13/cobra` + `pflag` | 命令树、参数、补全 | 生成 bash/zsh/fish/powershell 补全 |
| `github.com/jedib0t/go-pretty/v6` | 表格、进度、列表 | 支持宽字符与主题 |
| `github.com/itchyny/gojq` | `--jq` 过滤 | 纯 Go 的 jq 实现 |
| `gopkg.in/yaml.v3` | 配置与 `-o yaml` | 保留字段顺序需注意 |
| `golang.org/x/crypto/ssh` | SSH exec、端口转发 | 主机密钥校验 |
| `github.com/pkg/sftp` | 推送 Agent 二进制 | 可选路径 |
| `github.com/charmbracelet/bubbletea` + `lipgloss` | TUI | 纯 Go |
| `github.com/gofrs/flock` | 状态文件并发锁 | 防止多进程写坏历史库 |
| `golang.org/x/term` | 密码输入、终端尺寸 | 标准扩展 |
| `github.com/rogpeppe/go-internal/testscript` | CLI 行为测试 | 仅测试依赖 |
| `github.com/goreleaser/nfpm/v2` | deb/rpm 打包 | 构建期工具 |
| `golangci-lint` | 静态检查 | CI 工具 |

不引入 `gopsutil`：其指标口径与 Elasticvue 页面不完全一致，且需要为麒麟内核做兼容处理；自研解析器更可控、更易测试。

### 3.4 为什么不用“共享 TS 代码 + Node 打包”

| 方案 | 问题 |
|---|---|
| Node SEA 单文件 | 体积 80 MB 以上；SEA 对动态 `require` 有限制；arm64 产物需在 arm 构建机上产出或使用 QEMU；客户机无 Node 时排障困难 |
| Bun 编译 | 引入新的构建链与运行时，和项目现有 npm/vite 体系冲突 |
| 直接调用前端构建产物 | 前端产物依赖 DOM，无法在终端运行 |
| 用 TS 重写全部命令 | 仍受 Node 运行时约束，且失去静态二进制优势 |

因此采用“行为对等”而非“代码复用”：TS 侧继续作为事实来源，Go 侧通过黄金样本证明一致。

---

## 4. 总体架构

### 4.1 分层架构

```mermaid
flowchart TB
    subgraph PRES["表现层"]
        CMD["CLI 命令组 (cobra)"]
        TUI["TUI (bubbletea)"]
        RENDER["渲染器<br/>table / json / yaml / ndjson / csv"]
        JQ["--jq (gojq)"]
    end
    subgraph APP["应用层"]
        SVC["服务编排<br/>dashboard / tools / drain / snapshot / search"]
        GATE["能力门控<br/>capabilities"]
        PARSE["解析与归一化<br/>port of src/helpers"]
        STATE["配置与状态<br/>profiles / history / saved / audit"]
    end
    subgraph ADAPT["适配层"]
        API["ES API 端口<br/>mirror ElasticsearchAdapter"]
        OSC["OS 采集器<br/>/proc /sys statfs cgroup"]
        AGENT["Agent 服务端<br/>snapshot / stream / metrics"]
        SSHC["SSH 客户端<br/>exec / sftp / forward"]
    end
    subgraph TRANS["传输层"]
        HTTP["HTTP 客户端<br/>TLS / mTLS / proxy / retry / gzip"]
        SIG["SigV4 签名"]
    end
    ES[("Elasticsearch 1-9<br/>OpenSearch 1-3")]
    OS[("任意 Linux 服务器")]

    CMD --> SVC
    TUI --> SVC
    SVC --> GATE
    SVC --> PARSE
    SVC --> RENDER
    RENDER --> JQ
    CMD --> STATE
    SVC --> API
    API --> GATE
    API --> SIG
    SIG --> HTTP
    HTTP --> ES
    HTTP -. "SSH 隧道" .-> SSHC
    SVC --> OSC
    OSC --> OS
    SSHC --> OS
    AGENT --> OSC
    CMD --> AGENT
```

### 4.2 模块职责

| 模块 | 职责 | 关键约束 |
|---|---|---|
| `internal/cli` | 命令定义、参数校验、帮助、补全 | 只做参数到服务调用的编排，不写业务逻辑 |
| `internal/es` | 客户端、URL 构造、认证、TLS、代理、重试、分块 | 所有请求必须经此层，禁止命令内直接发 HTTP |
| `internal/api` | 与 `ElasticsearchAdapter` 一一对应的方法 | 方法签名与路径模板固定，便于审计 |
| `internal/capabilities` | 版本/发行版/serverless 门控 | 由 TS 黄金样本校验 |
| `internal/parse` | 响应解析、汇总、诊断 | 纯函数，无 IO，可单测 |
| `internal/model` | 稳定输出结构（字段名与 TS 类型一致） | 输出格式的契约层 |
| `internal/output` | 渲染、颜色、分页、`--jq` | 输出到 stdout，日志到 stderr |
| `internal/config` | profile、路径、权限、env 展开 | 文件 0600，目录 0700 |
| `internal/state` | 历史、保存查询、审计、缓存 | 原子写 + 文件锁 |
| `internal/oscollect` | `/proc`、`/sys`、cgroup 解析与采样 | 无外部命令依赖 |
| `internal/ossh` | SSH 连接、批量 exec、sftp、端口转发 | 主机密钥默认严格校验 |
| `internal/agent` | Agent 服务与一次性采集 | 默认只监听回环或 Unix socket |
| `internal/tui` | 多面板实时视图 | 只读优先，写操作需确认 |
| `internal/util` | 字节、时间、版本、字符串 | 无副作用 |

### 4.3 请求生命周期

```mermaid
sequenceDiagram
    autonumber
    participant U as 用户
    participant C as cobra 命令
    participant CFG as 配置/凭据
    participant T as 传输层
    participant E as Elasticsearch
    participant G as 能力门控
    participant P as 解析/模型
    participant R as 渲染器

    U->>C: esctl indices list -o json
    C->>CFG: 解析 --cluster/env/profile, 解析密钥
    CFG-->>C: uri, auth, tls, proxy, timeout
    C->>T: 建立连接
    C->>E: GET / (探测版本与发行版)
    E-->>C: version.number, distribution, build_flavor
    C->>G: buildCapabilities(version, distribution, flavor)
    G-->>C: capabilities
    C->>G: 校验命令所需能力
    alt 能力不足
        G-->>U: 退出码 6 + 明确提示
    end
    C->>T: GET /_cat/indices?h=...&bytes=b
    T->>E: HTTP(S)
    E-->>T: 200 + body
    T-->>C: body (大整数保真)
    C->>P: 解析为 model
    P-->>C: 归一化结果
    C->>R: Render(model, format, jq)
    R-->>U: stdout
    C->>CFG: 写历史/审计 (可选)
```

要点:

| 机制 | 设计 |
|---|---|
| 版本探测 | 每个进程只探测一次，结果缓存于运行时上下文；`--no-probe` 可跳过（已知版本时提速） |
| 能力门控 | 命令声明 `Requires`，执行前统一校验，避免每个命令重复写版本判断 |
| 超时 | 全局 `--timeout`（默认 30s），单请求可覆盖；连接、TLS、首字节分别计时 |
| 重试 | 仅对幂等请求与 429/502/503/504 重试，指数退避 + 抖动，尊重 `Retry-After` |
| 分块 | 多索引写操作按 16 个索引分块，与 `MAX_INDICES_PER_REQUEST` 一致，任一块失败返回退出码 8 并汇总 |
| 取消 | `SIGINT` 触发 `context` 取消，正在进行的请求立即中断，已完成的块保留结果 |
| 大响应 | 流式解析 `ndjson`，`search --all` 使用 `search_after`（`>= 5`）或 `scroll`（更老版本） |
| 输出隔离 | 数据只写 stdout，进度/警告只写 stderr，保证管道安全 |

### 4.4 并发与性能

| 场景 | 策略 |
|---|---|
| 多索引操作 | 索引名分块，块内串行或 `--parallel 4` 并发，默认 1 以保证可预测 |
| 批量导入 | `_bulk` 按 `--batch 1000` 或 5 MB 切分，逐批提交，失败项汇总后返回退出码 8 |
| 大搜索 | 默认 `size=100`，`--all` 才翻页；`--limit` 上限保护；`--source` 字段裁剪 |
| 大输出 | 表格流式写入；`ndjson` 边解析边输出，避免全量驻留 |
| 多集群 | 单进程单集群；`--cluster` 切换；不做跨集群并发聚合，避免语义混淆 |
| 连接复用 | `http.Transport` 连接池，keep-alive，压缩开启 |

### 4.5 错误模型与退出码

| 退出码 | 含义 | 触发示例 |
|---|---|---|
| 0 | 成功 | 命令完成且无部分失败 |
| 1 | 内部错误 | 渲染失败、未知异常 |
| 2 | 用法错误 | 参数缺失、互斥参数冲突 |
| 3 | 连接/网络错误 | DNS、连接拒绝、TLS 握手失败、超时 |
| 4 | 认证/授权失败 | 401、403 |
| 5 | 资源不存在 | 404、索引/仓库/用户不存在 |
| 6 | 能力/版本不支持 | ES 3 上执行 `tasks`，serverless 上执行 `nodes stats` |
| 7 | 健康阈值不满足 | `--fail-on critical` 且存在 critical 发现项 |
| 8 | 部分失败 | 批量写入部分 item 失败、分块操作部分失败 |
| 9 | 需要确认但非交互 | 未加 `--yes` 且 stdin 非 TTY |
| 10 | 配置错误 | profile 不存在、配置文件权限过宽、证书不可读 |

错误输出统一为 stderr 上的一行 JSON（`--error-format json`）或人类可读文本，包含 `code`、`kind`、`message`、`hint`，不包含凭据。

### 4.6 目录结构

```
elasticvue/
├── cli/
│   ├── go.mod
│   ├── go.sum
│   ├── Makefile
│   ├── .goreleaser.yaml
│   ├── cmd/esctl/main.go
│   └── internal/
│       ├── cli/            # root.go, config.go, cluster.go, nodes.go, indices.go,
│       │                   # templates.go, shards.go, tasks.go, search.go, doc.go,
│       │                   # rest.go, snapshots.go, security.go, tools.go, os.go,
│       │                   # agent.go, tui.go, doctor.go, capabilities.go
│       ├── es/             # client.go, transport.go, auth.go, awsv4.go, tls.go,
│       │                   # retry.go, chunk.go, errors.go
│       ├── api/            # cluster.go, nodes.go, indices.go, docs.go, templates.go,
│       │                   # shards.go, tasks.go, snapshots.go, security.go, misc.go
│       ├── capabilities/   # capabilities.go, generated.go
│       ├── clusterinfo/    # parse.go
│       ├── model/          # node.go, index.go, shard.go, task.go, snapshot.go, ...
│       ├── parse/          # tasks/, nodes/, stats/, shards/, indices/, snapshots/,
│       │                   # security/, tools/, dashboard/, attention/, search/, rest/
│       ├── output/         # render.go, table.go, json.go, yaml.go, ndjson.go, jq.go, color.go
│       ├── config/         # config.go, paths.go, permissions.go, env.go
│       ├── state/          # history.go, saved.go, audit.go, lock.go
│       ├── oscollect/      # cpu.go, mem.go, disk.go, net.go, pressure.go, process.go,
│       │                   # cgroup.go, snapshot.go, testdata/
│       ├── ossh/           # client.go, exec.go, sftp.go, tunnel.go, script.go
│       ├── agent/          # server.go, oneshot.go, protocol.go
│       ├── tui/            # app.go, views/
│       └── util/           # bytes.go, time.go, version.go, strings.go
│   └── testdata/
│       ├── fixtures/       # 各版本真实响应（脱敏）
│       ├── golden/         # TS 生成的期望输出
│       └── proc/           # 各发行版 /proc 采样
├── docs/cli/               # 本文档、命令速查、FAQ
├── scripts/cli/            # capture_fixtures.sh, gen_golden.ts, smoke.sh
└── .github/workflows/cli.yml
```

### 4.7 与主仓库的边界

| 事项 | 约定 |
|---|---|
| 代码位置 | 全部在 `cli/`，独立 Go module，不影响前端构建 |
| 前端改动 | 仅新增 `tests/unit/cli/*` 黄金样本生成用例（只读导入现有 helpers） |
| 根 `Makefile` | 新增 `cli_*` 目标，不改动现有目标 |
| `AGENTS.md` | 增加一节 CLI 约定（Go 风格、目录、测试命令），不改现有规则 |
| CI | 新增 `cli.yml`，按 `cli/**` 与 `tests/unit/cli/**` 路径触发，不阻塞前端 CI |
| 发布 | 在现有 `release.yml` 增加 CLI 构建 job 与制品 glob，桌面端流程不变 |
| 分发 | CLI 是独立分发渠道，不参与 `buildConfig` 的平台分支 |

---

## 5. 命令体系设计

### 5.1 命名与全局参数

命令名采用 `资源 动词` 形式，与 Elasticvue 页面术语一致：`cluster`、`nodes`、`indices`、`shards`、`tasks`、`search`、`doc`、`rest`、`templates`、`snapshots`、`security`、`tools`、`os`。动词用 `list/get/create/update/delete/set/reset/...`，避免 `show`、`rm` 等不一致的别名（保留少量常见别名）。

全局参数:

| 参数 | 说明 | 默认 |
|---|---|---|
| `-c, --cluster <name>` | 选择 profile | 当前 profile |
| `-o, --output <fmt>` | `table/json/yaml/ndjson/csv/tsv` | `table`（TTY）或 `json`（非 TTY） |
| `--fields <a,b,c>` | 表格列裁剪 | 按命令预设 |
| `--no-headers` | 表格不输出表头 | false |
| `--no-color` | 关闭颜色，自动遵循 `NO_COLOR` | false |
| `--jq <expr>` | 结果过滤/投影 | 无 |
| `--timeout <dur>` | 单请求超时 | 30s |
| `--max-retries <n>` | 重试次数 | 2 |
| `--proxy <url>` | `http://`、`https://`、`socks5://` | 环境变量 |
| `--ca-cert <path>` | 自定义 CA | 系统信任库 |
| `--client-cert/--client-key` | mTLS | 无 |
| `--insecure` | 跳过证书校验（明确警告） | false |
| `--yes` | 跳过确认（自动化为前提） | false |
| `--quiet` | 抑制非数据输出 | false |
| `--verbose` | 打印请求方法与路径（脱敏） | false |
| `--watch <dur>` | 周期刷新 | 无 |
| `--count <n>` | 采样次数 | 无限 |
| `--fail-on <level>` | `warning/critical` 退出码 7 | 无 |
| `--error-format <fmt>` | `text/json` | text |

### 5.2 命令树

```mermaid
flowchart LR
    ROOT["esctl"]
    ROOT --> CFG["config<br/>profile/targets/导出"]
    ROOT --> CLU["cluster<br/>health/stats/settings/reroute"]
    ROOT --> NOD["nodes<br/>list/stats/disk/top/config"]
    ROOT --> IDX["indices<br/>CRUD/settings/aliases/blocks"]
    ROOT --> TPL["templates<br/>legacy/index/component"]
    ROOT --> SHD["shards<br/>list/problems/recovery"]
    ROOT --> TSK["tasks<br/>list/watch/cancel"]
    ROOT --> SCH["search<br/>run/histogram/saved"]
    ROOT --> DOC["doc<br/>get/put/update/delete/bulk"]
    ROOT --> SQL["sql / esql"]
    ROOT --> RST["rest<br/>raw/saved/history"]
    ROOT --> SNP["snapshots<br/>repo/snapshot/policy"]
    ROOT --> SEC["security<br/>user/role/mapping"]
    ROOT --> TLS["tools<br/>allocation/watermark/drain"]
    ROOT --> OS["os<br/>snapshot/watch/top/agent"]
    ROOT --> UI["tui"]
    ROOT --> OPS["doctor / capabilities / version / completion"]
```

完整命令表（`[...]` 表示可选参数，`<...>` 表示必填）:

| 组 | 命令 | 说明 | 阶段 |
|---|---|---|---|
| 基础 | `esctl version` | 版本、提交、构建时间、Go 版本 | M0 |
| 基础 | `esctl capabilities` | 打印当前集群能力矩阵 | M1 |
| 基础 | `esctl doctor` | 连通性、TLS、代理、认证、版本诊断 | M5 |
| 基础 | `esctl completion <shell>` | 生成补全脚本 | M5 |
| 配置 | `esctl config init` | 交互式创建配置文件 | M0 |
| 配置 | `esctl config cluster add <name> --uri ...` | 新增 profile | M0 |
| 配置 | `esctl config cluster list` | 列出 profile，标记当前 | M0 |
| 配置 | `esctl config cluster use <name>` | 切换当前 profile | M0 |
| 配置 | `esctl config cluster edit <name>` | 修改 URI/认证/TLS/代理 | M0 |
| 配置 | `esctl config cluster remove <name>` | 删除 profile 与保存的密钥 | M0 |
| 配置 | `esctl config cluster test [name]` | 连接测试（等同 Elasticvue 的 test） | M0 |
| 配置 | `esctl config cluster import <file>` | 导入 Docker 的 `default_clusters.json` | M0 |
| 配置 | `esctl config set/get/unset` | CLI 偏好（列、颜色、阈值） | M0 |
| 配置 | `esctl config export/import` | 备份与恢复 CLI 状态 | M5 |
| 配置 | `esctl config targets add/list/remove` | OS 监控目标清单 | M4 |
| 集群 | `esctl health [--wait-for green]` | 健康状态，可等待 | M1 |
| 集群 | `esctl dashboard` | 单屏概览：健康、节点压力、索引、任务 | M1 |
| 集群 | `esctl attention` | 诊断发现项，支持 `--fail-on` | M1 |
| 集群 | `esctl cluster info` | 集群名、UUID、版本、节点数 | M1 |
| 集群 | `esctl cluster stats` | 集群统计（按需 `filter_path`） | M1 |
| 集群 | `esctl cluster state [metrics]` | 集群状态子集 | M1 |
| 集群 | `esctl cluster pending` | 待处理任务与等待时长 | M1 |
| 集群 | `esctl cluster settings get [key] [--search] [--fuzzy] [--defaults] [--flat]` | 单个设置、key 搜索与模糊搜索、生效/持久/默认视图 | M1 |
| 集群 | `esctl cluster settings set k=v... [--persistent]` | 修改动态设置 | M3 |
| 集群 | `esctl cluster settings reset k...` | 重置为默认 | M3 |
| 集群 | `esctl cluster settings diff` | 持久 vs 临时 vs 默认对比 | M1 |
| 集群 | `esctl cluster reroute --move .../--allocate .../--cancel ...` | 分片重路由 | M3 |
| 集群 | `esctl cluster voting-exclusions list/add/clear` | 投票排除 | M3 |
| 集群 | `esctl cluster read-only on/off [--allow-delete]` | 集群只读块 | M3 |
| 集群 | `esctl cluster reload-secure-settings` | 重载密钥库设置 | M3 |
| 节点 | `esctl nodes list [--watch]` | 节点表（角色、CPU、堆、磁盘、分片），可定时刷新 | M1 |
| 节点 | `esctl nodes watch [node]` | 持续刷新全部节点或单个节点的负载与健康 | M1 |
| 节点 | `esctl nodes get <node>` | 节点详情（`_nodes`） | M1 |
| 节点 | `esctl nodes stats [--metrics jvm,fs,os]` | 节点统计 | M1 |
| 节点 | `esctl nodes settings` | 静态设置（脱敏） | M1 |
| 节点 | `esctl nodes attributes` | 属性列表 | M1 |
| 节点 | `esctl nodes roles` | 角色分布与协调节点识别 | M1 |
| 节点 | `esctl nodes disk` | 磁盘使用与水位线对照 | M1 |
| 节点 | `esctl nodes top [--by <field>]` | 压力排序，字段取 cpu、heap、disk | M1 |
| 节点 | `esctl nodes hot-threads <node>` | 热点线程（扩展） | M6 |
| 节点 | `esctl nodes drain/undrain <node>` | 排水/恢复 | M3 |
| 节点 | `esctl nodes config get/diff/edit <node>` | SSH 读取/修改 elasticsearch.yml（强保护） | M6 |
| 索引 | `esctl indices list [--pattern] [--hidden]` | 索引表 | M1 |
| 索引 | `esctl indices get <index>` | 索引详情（设置、映射、别名、统计） | M1 |
| 索引 | `esctl indices create <index> [--shards --replicas --mapping]` | 创建索引 | M3 |
| 索引 | `esctl indices delete <index>...` | 删除，遵循 `destructive_requires_name` | M3 |
| 索引 | `esctl indices open/close <index>...` | 打开/关闭 | M3 |
| 索引 | `esctl indices refresh/flush/clear-cache/forcemerge` | 维护操作 | M3 |
| 索引 | `esctl indices settings get/set <index>` | 索引设置 | M3 |
| 索引 | `esctl indices mappings get <index>` | 映射 | M1 |
| 索引 | `esctl indices fields <index>` | 字段能力（`_field_caps`） | M2 |
| 索引 | `esctl indices stats <index>` | 索引统计 | M1 |
| 索引 | `esctl indices block/unblock <index>` | 只读/写块/删除块 | M3 |
| 索引 | `esctl indices aliases list/add/remove` | 别名 | M3 |
| 索引 | `esctl indices reindex --source <a> --dest <b>` | 重建索引 | M3 |
| 索引 | `esctl indices clone --source <a> --dest <b>` | 克隆（需只读） | M3 |
| 模板 | `esctl templates list [--type <type>]` | 模板列表，类型取 legacy、index、component | M1 |
| 模板 | `esctl templates get <name> [--type]` | 模板详情 | M1 |
| 模板 | `esctl templates delete <name> [--type]` | 删除（扩展） | M6 |
| 数据流 | `esctl data-streams list/get` | 数据流 | M1 |
| 分片 | `esctl shards list [--index] [--node]` | 分片表 | M1 |
| 分片 | `esctl shards problems` | 未分配/初始化/迁移中的分片 | M1 |
| 分片 | `esctl shards recovery [--index]` | 恢复进度 | M1 |
| 分片 | `esctl shards explain <index> <shard> [--primary]` | 未分配原因 | M3 |
| 任务 | `esctl tasks list [--category --type --long-running]` | 任务列表与进度 | M1 |
| 任务 | `esctl tasks get <taskId>` | 单任务详情 | M1 |
| 任务 | `esctl tasks watch [--interval 2s]` | 实时任务视图 | M1 |
| 任务 | `esctl tasks cancel <taskId>...` | 取消任务 | M3 |
| 搜索 | `esctl search [query] --index <pattern>` | 查询（query_string） | M2 |
| 搜索 | `esctl search --dsl <file>` | 原生 DSL，`-` 表示 stdin | M2 |
| 搜索 | `esctl search --filter f=v --filter 'f>=n' --not` | 结构化筛选 | M2 |
| 搜索 | `esctl search --time-field @timestamp --from now-1h --to now` | 时间范围 | M2 |
| 搜索 | `esctl search --columns a,b --source-only` | 列裁剪 | M2 |
| 搜索 | `esctl search --all --limit N --batch 1000` | 翻页导出 | M2 |
| 搜索 | `esctl search histogram --field @timestamp --interval 1h` | 时间直方图 | M2 |
| 搜索 | `esctl search saved list/save/run/remove` | 保存的搜索 | M2 |
| 搜索 | `esctl search history list/clear` | 搜索历史 | M2 |
| 搜索 | `esctl sql "<query>" [--format <fmt>]` | SQL，格式取 json、csv、tsv、txt | M2 |
| 搜索 | `esctl esql "<query>"` | ES&#124;QL | M2 |
| 文档 | `esctl doc get <index> <id> [--routing]` | 读取文档 | M2 |
| 文档 | `esctl doc put <index> <id> --file <json>` | 新增/覆盖 | M2 |
| 文档 | `esctl doc update <index> <id> --file <json>` | 部分更新 | M2 |
| 文档 | `esctl doc delete <index> <id>` | 删除 | M2 |
| 文档 | `esctl doc bulk --file <ndjson> [--batch 1000]` | 批量导入/删除 | M2 |
| 文档 | `esctl doc delete-by-query <index> --query <dsl>` | 按查询删除 | M2 |
| REST | `esctl rest [METHOD] <path> [--body <json>] [--body-file <f>]` | 原生 REST | M1 |
| REST | `esctl rest --curl` | 打印等价 curl（脱敏） | M1 |
| REST | `esctl rest saved list/save/run/remove` | 保存的查询 | M1 |
| REST | `esctl rest history list/clear` | 请求历史 | M1 |
| 快照 | `esctl snapshots repo list/create/delete/verify` | 仓库管理 | M3 |
| 快照 | `esctl snapshots list/create/delete/restore/status` | 快照管理 | M3 |
| 快照 | `esctl snapshots policy list/get/create/delete/execute` | SLM 策略 | M3 |
| 安全 | `esctl security whoami` | 当前身份 | M3 |
| 安全 | `esctl security user list/get/create/update/delete/passwd` | 用户管理 | M3 |
| 安全 | `esctl security role list/get/create/delete` | 角色管理 | M3 |
| 安全 | `esctl security role-mapping list/get` | 角色映射 | M3 |
| 工具 | `esctl tools allocation-explain [--index --shard --primary]` | 分配解释 | M3 |
| 工具 | `esctl tools retry-failed` | 重试失败分配 | M3 |
| 工具 | `esctl tools index-blocks list/set` | 索引块批量管理 | M3 |
| 工具 | `esctl tools watermarks show/set` | 磁盘水位 | M3 |
| 工具 | `esctl tools single-node-replicas [--apply]` | 单节点副本建议 | M3 |
| 工具 | `esctl tools drain <node>` | 排水并展示进度 | M3 |
| OS | `esctl os snapshot [--target]` | 单次快照 | M4 |
| OS | `esctl os watch [--interval 2s] [--count N]` | 周期采样 | M4 |
| OS | `esctl os top/disk/net/process` | 分项视图 | M4 |
| OS | `esctl os inventory [--from-cluster]` | 目标清单发现 | M4 |
| OS | `esctl os agent install/status/serve/collect` | Agent 管理 | M4 |
| 界面 | `esctl tui` | 多面板实时 TUI | M7 |

### 5.3 输出管线

```mermaid
flowchart LR
    M["model (稳定字段)"] --> F{格式}
    F -->|table| T["go-pretty 表格<br/>宽度自适应, 字节/百分比格式化"]
    F -->|json| J["JSON<br/>大整数保真, 缩进 2"]
    F -->|ndjson| N["逐行 JSON<br/>流式, 可无限"]
    F -->|yaml| Y["yaml.v3"]
    F -->|csv/tsv| V["表格数据<br/>RFC4180 转义"]
    T --> Q["--jq"]
    J --> Q
    N --> Q
    Y --> Q
    V --> Q
    Q --> O["stdout 或 --out 文件"]
```

| 规则 | 说明 |
|---|---|
| 默认格式 | TTY 下 `table`，重定向/管道下 `json`，避免表格污染脚本 |
| 颜色 | 仅 TTY 且未设置 `NO_COLOR`；`--no-color` 强制关闭 |
| 大整数 | 使用 `json.Number`，序列化时保持原样，防止 `_id`、`version` 等 long 精度丢失 |
| 排序 | 与 Elasticvue 页面一致（如索引按体积降序、任务按运行时长降序），保证跨端一致 |
| 空结果 | 表格输出表头与 0 行；JSON 输出空数组而非 `null` |
| 错误 | 只写 stderr，格式 `error: <kind>: <message>` + `hint:` |
| 分页 | 交互式 TTY 使用 `less -R`（可用 `--no-pager` 关闭）；管道不启用 |

`--jq` 示例:

```bash
esctl nodes list -o json --jq '.[] | select(.heapPercent > 80) | {name, heapPercent}'
esctl tasks list -o ndjson --jq 'select(.runningMs > 60000)'
```

### 5.4 脚本化契约

```bash
# 监控系统每分钟采集一次, 失败即告警
esctl attention -o json --fail-on critical || alert "cluster needs attention"

# 采集 5 分钟 OS 指标, 输出 NDJSON 供时序库消费
esctl os watch --interval 2s --count 150 -o ndjson --target ssh://root@192.168.23.36 >> os.ndjson

# 导出索引数据, 不落全量内存
esctl search --index 'logs-*' --all --limit 100000 -o ndjson --out logs.ndjson

# 批量导入, 部分失败返回 8
esctl doc bulk --file bulk.ndjson --batch 2000 || echo "partial failure"
```

### 5.5 交互、确认与 TUI

| 场景 | 行为 |
|---|---|
| 破坏性命令 | 默认弹出确认；非 TTY 直接退出码 9；`--yes` 跳过 |
| 需输入密码 | `--password-stdin` 或 `ESCTL_PASSWORD`；TTY 下隐藏输入 |
| `--watch` | TTY 下原地重绘；非 TTY 下等价 `ndjson` 逐行输出 |
| 长任务 | 显示进度条（分块、批量、排水、恢复），完成后输出汇总 |
| TUI | 面板：Overview、Nodes、Indices、Shards、Tasks、OS；默认只读，写操作需二次确认 |

### 5.6 帮助与补全

- 每个命令都有 `--help` 示例、所需能力、对应 ES API 与文档链接。
- `esctl completion bash|zsh|fish|powershell` 生成补全；补全中索引名、节点名可动态获取（带 1 秒超时，失败则退化为文件补全）。
- `esctl <group> --help` 输出该组的能力要求与版本范围，便于排障。

---

## 6. ES 功能对等设计

本章逐个功能域说明命令行为、对应 API、参数裁剪、版本门控与输出模型。所有命令的解析逻辑与 Elasticvue 页面保持一致，差异只允许出现在“渲染形态”。

### 6.1 仪表盘、健康与诊断

对应 `HomePage`、`HomeCharts`、`HomeAttention`、`ClusterHealth.ts`。

```bash
esctl health
esctl health --wait-for green --timeout 120s
esctl dashboard
esctl attention --fail-on critical
esctl attention -o json --jq '.[] | select(.severity=="critical")'
```

| 指标 | 请求 | 说明 |
|---|---|---|
| 集群健康 | `GET _cluster/health` | 状态、分片计数、待处理任务数 |
| 集群统计 | `GET _cluster/stats?filter_path=...` | 节点/索引/分片/文档/存储 |
| 节点压力 | `GET _nodes/stats/jvm,fs,os,process,thread_pool,breaker,indices/search,indexing` + `filter_path` | 与 `HOME_NODES_STATS` 完全一致 |
| 索引概览 | `GET _cat/indices?h=index,health,docs.count,store.size,pri,rep&bytes=b` | 与 `HOME_INDEX_PARAMS` 一致 |
| 磁盘水位 | `GET _cluster/settings?include_defaults=true&filter_path=*watermark,*allocation.enable` | 与 `CLUSTER_SETTINGS_PARAMS` 一致 |
| 未分配分片 | `GET _cat/shards?h=index,shard,prirep,state,node,docs,store,unassigned.reason&bytes=b` | 诊断输入 |
| 待处理任务 | `GET _cluster/pending_tasks` | 仅当健康指示超过阈值时请求，避免过度取数 |
| 阻塞索引 | `GET _all/_settings?filter_path=*.settings.index.blocks&expand_wildcards=all` | 与 `INDEX_BLOCKS_PARAMS` 一致 |

诊断发现项（`attention`）规则与 `homeAttention.ts` 对齐:

| 发现项 | 触发条件 | 严重级别 |
|---|---|---|
| 未分配主分片 | `unassigned_primary_shards > 0` 或状态 red 且字段缺失 | critical |
| 未分配副本 | 未分配数减主分片数 > 0 | warning |
| 单节点副本不可分配 | 数据节点数为 1 且分片为副本 | info |
| 磁盘接近/超过水位 | 节点磁盘使用率与 low/high/flood 比较 | warning/critical |
| 分配被禁用 | `cluster.routing.allocation.enable != all` | warning |
| 索引被只读块锁定 | `index.blocks.read_only*` | warning |
| 待处理任务积压 | 数量超过阈值且最老任务超时 | warning |
| 堆内存持续高压 | 5 分钟窗口内持续 > 85% | warning |
| 文件描述符接近上限 | > 90% | warning |
| 分片分布倾斜 | 最忙节点分片数 / 平均 >= 1.5 且差值 >= 5 | info |

输出模型（JSON）:

```json
{
  "cluster": "es-cluster",
  "status": "green",
  "nodes": 3,
  "dataNodes": 3,
  "unassignedShards": 0,
  "findings": [
    { "id": "disk-high", "severity": "warning", "title": "...", "detail": "...", "action": "nodes" }
  ]
}
```

### 6.2 集群信息、设置与协调

| 命令 | API | 关键参数 | 门控 |
|---|---|---|---|
| `cluster info` | `GET /` | 无 | 全部 |
| `cluster stats` | `GET _cluster/stats` | `filter_path` 默认只取展示字段 | 全部 |
| `cluster state [metrics]` | `GET _cluster/state/{metrics}` | 默认 `metadata`，`--metrics` 可指定 | 全部 |
| `cluster pending` | `GET _cluster/pending_tasks` | 无 | 全部 |
| `cluster settings get [key]` | `GET _cluster/settings` | 单个 key、`--search` 子串与 `--fuzzy` 模糊搜索会自动携带 `include_defaults`，列表模式默认关闭，`--defaults` 打开 | `include_defaults` 在极老版本可能不支持，失败自动降级 |
| `cluster settings set` | `PUT _cluster/settings` | `persistent`/`transient` | 全部 |
| `cluster settings reset` | `PUT _cluster/settings` + `null` | 同时清理 persistent 与 transient | 全部 |
| `cluster settings diff` | 同上 | 合并持久、临时、默认三视图 | 全部 |
| `cluster reroute` | `POST _cluster/reroute` | `move/allocate_replica/cancel` | 全部 |
| `cluster voting-exclusions` | `_cluster/voting_config_exclusions` | `node_ids` | `>= 7.8` |
| `cluster read-only` | `PUT _cluster/settings` | `cluster.blocks.read_only*` | `>= 6.0`（更老版本无此块，提示） |
| `cluster reload-secure-settings` | `POST _nodes/reload_secure_settings` | 可选 `secure_settings_password` | 全部 |

设置修改的语义与 `clusterSettingsUpdate` 一致:

```bash
# 只改持久设置
esctl cluster settings set cluster.routing.allocation.enable=primaries

# 同时覆盖临时设置, 避免临时值遮蔽持久值
esctl cluster settings set cluster.routing.allocation.enable=all --override-transient

# 重置, 同时清理 persistent 与 transient
esctl cluster settings reset cluster.routing.allocation.enable
```

`cluster settings diff` 输出:

| 设置项 | persistent | transient | default | effective | 来源 |
|---|---|---|---|---|---|
| `cluster.routing.allocation.enable` | `all` | `none` | `all` | `none` | transient |
| `cluster.routing.allocation.disk.watermark.low` | - | - | `85%` | `85%` | default |

### 6.3 节点与节点配置

```bash
esctl nodes list
esctl nodes list --fields name,ip,roles,cpu,heapPercent,diskPercent,shards
esctl nodes stats --metrics jvm,fs,os,process
esctl nodes disk --watermarks
esctl nodes top --by heap --limit 5
esctl nodes settings
esctl nodes config get kve-v11-30 --path /etc/elasticsearch/elasticsearch.yml
```

| 能力 | API | 说明 |
|---|---|---|
| 节点表 | `GET _cat/nodes?h=ip,id,name,version,heap.*,ram.*,node.role,master,cpu,disk.*,shards&bytes=b&full_id=true` | 与 `CAT_NODES_PARAMS` 一致；老版本无 `disk.used_percent` 时用 `disk.used/disk.total` 计算 |
| 节点详情 | `GET _nodes/{node}` | 按 `--fields` 裁剪 |
| 节点统计 | `GET _nodes/stats/{metrics}?filter_path=...` | 默认 `jvm,fs,os,process,thread_pool,breaker` |
| 节点属性 | `GET _nodes/settings?filter_path=nodes.*.settings.node.attr` | 与 `NODE_ATTRIBUTES_PARAMS` 一致 |
| 节点静态设置 | `GET _nodes/settings` | 输出前脱敏 `xpack.security.*`、`bootstrap.*`、`*.password` |
| 分片分布 | `GET _cat/allocation?format=json&bytes=b&h=node,shards,disk.avail,disk.percent` | 与 `ALLOCATION_PARAMS` 一致 |
| 热点线程 | `GET _nodes/{node}/hot_threads` | 扩展能力，默认只读 |

节点配置文件（M6，强保护）:

| 步骤 | 行为 |
|---|---|
| 读取 | 通过 SSH 读取 `elasticsearch.yml`、`jvm.options`、`log4j2.properties` |
| 脱敏 | 任何包含 `password`、`secret`、`key`、`token` 的行替换为 `***` |
| 校验 | YAML 解析失败则拒绝写入 |
| 差异 | 写入前展示 unified diff |
| 备份 | 写前生成 `<file>.bak.<timestamp>` |
| 写入 | 必须同时提供 `--write`、`--yes`、`--node <name>`，缺一不可 |
| 生效 | 不自动重启，只提示需要重启的节点与建议命令；动态设置引导使用 `cluster settings set` |

### 6.4 索引、别名、模板、数据流

索引列表与详情:

```bash
esctl indices list --pattern 'logs-*' --hidden
esctl indices list -o json --jq '.[] | select(.health=="red")'
esctl indices get my-index
esctl indices stats my-index
esctl indices mappings get my-index
esctl indices fields my-index
```

| 操作 | API | 参数/门控 |
|---|---|---|
| 列表 | `GET _cat/indices/{pattern}?h=...` + `GET _all/_settings?filter_path=*.settings.index.blocks` + `GET _cat/aliases?h=alias,index` | 与页面三请求一致 |
| 创建 | `PUT /{index}` | 支持 `--shards`、`--replicas`、`--mapping`、`--settings` |
| 删除 | `DELETE /{index}` | 名称必填；`destructive_requires_name` 为 true 时拒绝通配 |
| 打开/关闭 | `POST /{index}/_open` 或 `_close` | 非 serverless |
| 刷新/flush/清缓存 | `POST /{index}/_refresh`、`_flush`、`_cache/clear` | 非 serverless |
| forcemerge | `POST /{index}/_forcemerge?max_num_segments=` | `>= 2` 且非 serverless |
| 只读/可写 | `PUT /{index}/_settings` + blocks | 与 `writableSettingsBody` 一致 |
| 别名 | `GET/PUT/DELETE /{index}/_alias/{alias}` | 全部 |
| 重建索引 | `POST _reindex?wait_for_completion=false` | `>= 2`；返回任务 ID，可 `tasks get` 跟踪 |
| 克隆 | `POST /{source}/_clone/{dest}` | `>= 7` 且非 serverless；克隆前检查源索引只读与副本 |
| 统计 | `GET /{index}/_stats` | 非 serverless |

模板:

| 类型 | API | 门控 |
|---|---|---|
| legacy | `GET _template/{name}` | 全部 |
| composable | `GET _index_template/{name}` | `>= 7.8` |
| component | `GET _component_template/{name}` | `>= 7.8` |

Elasticvue 仅提供查看，CLI 首版保持查看；删除与写入作为 M6 扩展，默认需要 `--yes`。

数据流: `GET _data_stream`（`>= 7.9`），用于识别 `.ds-*` 后备索引，与工具页的 `dataStreamBacking` 判断一致。

### 6.5 分片、恢复与重路由

```bash
esctl shards list
esctl shards problems
esctl shards recovery
esctl shards explain my-index 0 --primary
esctl cluster reroute --move my-index:0 --from kve-v11-36 --to kve-v11-39
```

| 输出列 | 来源 |
|---|---|
| 索引、分片号、主/副、状态、节点、文档数、存储 | `_cat/shards` |
| 未分配原因 | `unassigned.reason`（版本缺失时显示 `UNKNOWN`） |
| 迁移目标 | 解析 `node` 字段中的 `a -> b` |
| 严重级别 | 未分配主分片 critical、未分配副本 warning、初始化/迁移中 moving |
| 倾斜 | 复用 `nodeSpread` 的阈值（1.5 倍且差值 >= 5） |

汇总模型: 总分片、主分片、副本、索引数、初始化、迁移中、未分配、未分配原因分布、最大分片、平均主分片大小、超大分片数（> 50 GB，与 `OVERSIZED_SHARD_BYTES` 一致）。

### 6.6 文档、搜索、SQL 与批量操作

这是使用频率最高的功能域，设计目标是“在受限网络里替代 Kibana Discover 的常用能力”。

#### 6.6.1 查询模式

| 模式 | 参数 | 请求 | 门控 |
|---|---|---|---|
| query_string | `esctl search 'level:error AND service:api'` | `query.bool.must.query_string` | 全部 |
| DSL | `--dsl body.json` 或 `--dsl -`（stdin） | 原样作为请求体 | 全部 |
| 筛选器 | `--filter field=value`、`--filter 'field>=10'`、`--filter field=*`、`--not` | `bool.filter` + `match_phrase`/`range`/`exists` | bool filter `>= 2` |
| 时间范围 | `--time-field @timestamp --from now-1h --to now` | `range` + 时间格式 `strict_date_optional_time` 或 `epoch_millis` | 全部，格式参数 `>= 7` 时附加 |
| SQL | `esctl sql 'SELECT ...'` | `_sql` / `_xpack/sql` / `_plugins/_sql` | 6.3 / 7.0 / OpenSearch |
| ES&#124;QL | `esctl esql 'FROM logs-*'` | `_query` | `>= 8.11` ES |
| 保存的搜索 | `esctl search saved run <name>` | 还原目标、查询、筛选、时间、列 | 全部 |

查询体构造与 `buildSearchBody` 完全一致: `must` 放查询串，`filter` 放筛选与时间，`must_not` 放否定筛选，空条件退化为 `match_all`，`track_total_hits` 仅在版本支持且用户要求精确总数时设置。

#### 6.6.2 字段、列与排序

```bash
esctl indices fields 'logs-*' --fields '@timestamp,level,service'
esctl search --index 'logs-*' --columns @timestamp,level,message --sort '@timestamp:desc'
esctl search --index 'logs-*' --source-only        # 只返回 _source
esctl search --index 'logs-*' --columns _id,_index,level
```

| 行为 | 说明 |
|---|---|
| 列裁剪 | 通过 `_source` 包含字段实现，等价于页面 `sourceFilter` |
| 动态字段发现 | `_field_caps`（`>= 5`），老版本回退到 `_mapping` |
| 排序 | `_` 开头字段（`_id`、`_score`）不加 `unmapped_type`；其余按字段类型添加，规则与 `unmappedTypeFor` 一致 |
| `_id` 排序 | `>= 8` 或 `5.x` 不支持，命令提示并回退到默认排序 |
| 分页 | `from + size`，上限由 `index.max_result_window` 决定；`--all` 改用 `search_after`/`scroll` |

#### 6.6.3 导出与翻页

```bash
# 全量导出, 流式 NDJSON
esctl search --index 'logs-*' --query '*' --all --limit 500000 --batch 1000 -o ndjson --out logs.ndjson

# 导出 CSV, 指定列
esctl search --index 'orders-*' --columns orderId,status,amount --all -o csv --out orders.csv
```

| 版本 | 翻页机制 | 说明 |
|---|---|---|
| `>= 7.10` | PIT + `search_after` | 快照一致，适合大导出 |
| `>= 5.0` | `search_after` | 需要稳定排序，默认追加 `_shard_doc` 或用户排序列 |
| `< 5.0` | `scroll` | 自动 `scroll=2m`，完成后清理 |

保护措施: `--all` 必须同时给 `--limit`（默认 10000，硬上限可配置），避免误拉全库；每批输出后 flush，保证管道消费方实时收到。

#### 6.6.4 直方图

```bash
esctl search histogram --index 'logs-*' --field @timestamp --interval 1h --from now-24h --to now
```

- 使用 `date_histogram`，`fixed_interval`（`>= 7.2`）或 `interval`（更老版本），与 `capabilities.search.fixedInterval` 一致。
- 时间字段从 `_field_caps` 的 date 类型推断，与 `timeFieldFor` 规则一致。
- 输出为 `bucket, from, to, count`，可 `-o csv` 供绘图。

#### 6.6.5 文档 CRUD 与批量

```bash
esctl doc get my-index 42 --routing user-1
esctl doc put my-index 42 --file doc.json --refresh
esctl doc update my-index 42 --file patch.json --retry-on-conflict 3
esctl doc delete my-index 42 --refresh
esctl doc bulk --file actions.ndjson --batch 1000
esctl doc delete-by-query 'logs-2024-*' --query '{"range":{"@timestamp":{"lt":"now-90d"}}}' --yes
```

| 场景 | 设计 |
|---|---|
| 类型参数 | ES `>= 7` 固定 `_doc`；`< 7` 支持 `--type`，与 `capabilities.indices.mappingTypes` 一致 |
| 路由 | `--routing` 透传到 URL 参数，读/写/删一致 |
| 刷新 | `--refresh` 控制 `refresh=true`、`wait_for`、`false` |
| 乐观并发 | `--if-seq-no`、`--if-primary-term`（扩展，`>= 6`） |
| 批量 | `_bulk?refresh=`；按行解析 action，遇到格式错误立即中止并指出行号 |
| 部分失败 | 解析 `items`，统计成功/失败，失败明细输出到 stderr，退出码 8 |
| 按查询删除 | 先展示命中数并要求确认；`--dry-run` 只统计不删除 |
| 大整数 | `_id`、`_version`、`_seq_no` 按字符串处理，禁止经过 float |

#### 6.6.6 SQL / ES|QL

| 版本/发行版 | 路径 | 格式 | 备注 |
|---|---|---|---|
| ES `>= 7.0` | `_sql` | `json` | 7.x 默认 `json`，`jdbc` 用于驱动 |
| ES `6.3 - 6.8` | `_xpack/sql` | `json` | 自动附带 `field_multi_value_leniency`（`>= 6.8`） |
| ES `>= 8.11` | `_query` | `json` | ES&#124;QL，列式返回 |
| OpenSearch | `_plugins/_sql` | `jdbc` | 与 `sqlApi` 规则一致 |
| 其他 | 不支持 | - | 命令退出码 6，提示可用版本 |

输出统一为二维表，支持 `--format` 覆盖服务端格式，支持 `-o csv`、`-o ndjson`。

### 6.7 REST 控制台、保存查询与历史

对应 `RestQuery` 页面与 `src/db/types.ts` 中的 `restQueryHistory`、`restQuerySavedQueries`。

```bash
esctl rest GET /_cat/indices?v
esctl rest POST /_search --body-file query.json
esctl rest DELETE /logs-2024-01 --yes
esctl rest --curl GET /_cluster/health
esctl rest saved save daily-health GET /_cluster/health
esctl rest saved run daily-health
esctl rest history list --limit 20
```

| 能力 | 设计 |
|---|---|
| 任意路径 | 允许 `/` 开头或相对路径；自动与 profile 的 URI 拼接 |
| 方法 | `GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS`，与 `HTTP_METHODS` 一致 |
| 请求体 | `--body`、`--body-file`、stdin；`GET/HEAD` 默认不带体 |
| 查询参数 | 支持完整 URL；`--param k=v` 追加 |
| 响应 | 原样输出，`--raw` 不做美化；JSON 自动缩进；大整数保真 |
| 状态码 | 非 2xx 仍输出响应体，退出码按 4/5/1 区分 |
| curl 导出 | 生成可直接粘贴的 curl，`Authorization` 显示为 `***` |
| 历史 | 默认最多 1000 条，超长请求体（> 100 KB）不记录，与 `HISTORY_MAX_BODY_LENGTH` 一致 |
| 保存 | 命名、方法、路径、请求体；支持 `--replace` |
| 危险方法 | 非 GET/HEAD 默认需要确认；`--yes` 跳过 |

### 6.8 任务

```bash
esctl tasks list
esctl tasks list --category reindex --long-running
esctl tasks watch --interval 2s
esctl tasks get 'kve-v11-30:12345'
esctl tasks cancel 'kve-v11-30:12345' --yes
```

请求参数与 `TASKS_PARAMS` 一致:

| 字段 | 说明 |
|---|---|
| `detailed=true` | 仅在列表需要进度时开启；`watch` 默认关闭以降低开销 |
| `filter_path` | 只取 `action,type,description,start_time_in_millis,running_time_in_nanos,cancellable,cancelled,parent_task_id,status.*` |
| 排除自身 | 过滤 `cluster:monitor/tasks/lists`，避免“查询任务本身”出现在结果中 |
| 分类 | 与 `CATEGORY_PREFIXES` 一致: reindex、update_by_query、delete_by_query、forcemerge、snapshot、search、write、indices、monitor、cluster、other |
| 进度 | `status.total` 与 created/updated/deleted/noops/version_conflicts 之和；分片任务用子任务聚合 |
| 默认隐藏 | `persistent` 类型与 `monitor` 分类，可用 `--include-hidden` 打开 |
| 汇总 | 运行中、子任务、分类分布、最长运行、超 60 秒数量、后台任务总进度、慢查询 |

### 6.9 快照、仓库与生命周期策略

```bash
esctl snapshots repo list
esctl snapshots repo create backup --type fs --settings '{"location":"/mnt/backups"}'
esctl snapshots repo verify backup
esctl snapshots list backup
esctl snapshots create backup snap-2026-12-29 --indices 'logs-*' --include-global-state
esctl snapshots status
esctl snapshots restore backup snap-2026-12-29 --indices 'logs-*' --rename-pattern
esctl snapshots policy list
esctl snapshots policy execute nightly
```

| 能力 | API | 门控 |
|---|---|---|
| 仓库列表 | `GET _snapshot` | 非 serverless |
| 仓库创建/删除/校验 | `PUT/DELETE _snapshot/{repo}`、`POST _snapshot/{repo}/_verify` | 校验 `>= 1.4` |
| 快照列表 | `GET _snapshot/{repo}/_all` + `SNAPSHOTS_PARAMS` | 非 serverless |
| 快照创建/删除/恢复 | `PUT/DELETE _snapshot/{repo}/{snap}`、`.../_restore` | 非 serverless |
| 状态 | `GET _snapshot/_status` 或 `_snapshot/{repo}/_status` | 404 时降级为空 |
| SLM 策略 | `_slm/policy` | ES `>= 7.4` 且非 serverless |

解析字段与 `mapSnapshots`、`mapRepositories`、`mapSlmPolicies` 一致: 状态、起止时间、时长、索引、分片成功/失败、失败原因、可恢复标记、策略最近成功/失败、下次执行时间。

### 6.10 安全：用户、角色、角色映射

```bash
esctl security whoami
esctl security user list
esctl security user get elastic
esctl security user create ops --roles viewer,monitoring --password-stdin
esctl security user passwd ops --password-stdin
esctl security user delete ops --yes
esctl security role list
esctl security role create logs-reader --cluster monitoring --indices 'logs-*:read'
esctl security role-mapping list
```

| 能力 | API | 门控 |
|---|---|---|
| 当前身份 | `GET _security/_authenticate` | ES，`_xpack/security` 用于 `< 6.6` |
| 用户列表/详情 | `GET _security/user` | ES `>= 5`，非 serverless 用户 |
| 用户创建/更新 | `PUT _security/user/{name}` | `enabled` 字段 `>= 6` |
| 修改密码 | `PUT _security/user/{name}/_password` | 全部安全版本 |
| 删除用户 | `DELETE _security/user/{name}` | 全部 |
| 角色列表/详情 | `GET _security/role` | 同上 |
| 角色创建/删除 | `PUT/DELETE _security/role/{name}` | `applications` `>= 6.4`，`allow_restricted_indices` `>= 6.7`，`description` `>= 8.15` |
| 角色映射 | `GET _security/role_mapping` | 同上 |

安全约束:

- 统一 `securityBasePath(version)`，`< 6.6` 使用 `_xpack/security`。
- 401/403 返回退出码 4，并提示可能是 license 或权限不足。
- 用户密码只从 stdin/env 读取，输出中永不回显；创建成功后只打印用户名。
- 删除、禁用、改密均需确认；`--yes` 才可用于自动化。

### 6.11 集群工具

对应 `ClusterTools` 页面，逻辑来自 `clusterTools.ts`。

| 工具 | 命令 | 行为 |
|---|---|---|
| 分配解释 | `tools allocation-explain` | 取 `_cluster/allocation/explain`，汇总 deciders 中所有 `NO` 的原因，识别“单节点副本”特例 |
| 重试失败分配 | `tools retry-failed` | `POST _cluster/reroute?retry_failed=true`，需确认 |
| 分配开关 | `tools allocation enable/disable` | 读写 `cluster.routing.allocation.enable`，展示生效来源 |
| 索引块 | `tools index-blocks list/set` | 批量设置只读/写/删除块，默认跳过隐藏与数据流后备索引 |
| 磁盘水位 | `tools watermarks show/set` | 校验百分比或字节模式，low <= high <= flood；展示是否越过 flood |
| 单节点副本 | `tools single-node-replicas` | 数据节点为 1 时列出副本数 > 0 的用户索引，`--apply` 才修改 |
| 排水 | `tools drain <node>` | 逐步添加 `cluster.routing.allocation.exclude._id`，展示剩余分片与容量；`--wait` 直到 0 |
| 集群只读 | `cluster read-only on/off` | `cluster.blocks.read_only` / `read_only_allow_delete` |
| 数据流 | `data-streams list` | `>= 7.9` |

排水流程:

```mermaid
stateDiagram-v2
    state "检查容量" as Check
    state "拒绝" as Refuse
    state "设置排除" as Exclude
    state "等待迁移" as Wait
    state "完成" as Done
    state "超时" as Timeout
    state "提示未迁移分片" as Hint
    [*] --> Check
    Check --> Refuse: 目标节点可用空间不足
    Check --> Exclude: 容量充足
    Exclude --> Wait: 写入 exclude._id
    Wait --> Done: 剩余分片为 0
    Wait --> Timeout: 超过 timeout
    Timeout --> Hint: 展示原因
    Done --> [*]
    Refuse --> [*]
```

### 6.12 连接、凭据与预定义集群

```bash
esctl config cluster add prod --uri https://192.168.23.30:9200 --auth basic --username elastic
esctl config cluster add prod --uri https://es:9200 --auth api-key --api-key-stdin
esctl config cluster add aws --uri https://search-domain:443 --auth aws-iam --region eu-west-1
esctl config cluster import ./default_clusters.json
esctl config cluster test prod
```

兼容 README 中 Docker 预定义集群的字段:

| 字段 | CLI 映射 |
|---|---|
| `name` | profile 名 |
| `uri` | `uri` |
| `username` / `password` | basic 认证 |
| `apiKey` | api key 认证 |
| `S3accessKeyId` / `S3secretAccessKey` / `S3sessionToken` / `S3region` | AWS IAM |
| `secretStorage: session` | CLI 中对应“不落盘，运行时询问”，或引用环境变量 |

`test` 行为与 `ElasticsearchAdapter.test()` 一致: 先 `GET /` 获取版本，再对不存在索引执行一次 `size=0` 的搜索，用于区分“连接正常但搜索受限”和“真正不可用”；对非 ES 兼容发行版放宽。

### 6.13 应用设置与“不适用项”

Elasticvue 的 `settings` 页面是**应用级**设置，不是 ES 集群设置。CLI 映射:

| Elasticvue 设置 | CLI 对应 | 说明 |
|---|---|---|
| 隐藏索引正则 | `config set hide_indices_regex` | 列表默认过滤，`--hidden` 显示 |
| 隐藏节点属性正则 | `config set hide_node_attributes_regex` | `nodes attributes` 过滤 |
| 文档字段最大长度 | `config set document_field_max_length` | 表格单元格截断 |
| 时间戳本地化 | `config set localize_timestamps` | 时间输出时区 |
| 每页行数 | `--limit` / `config set page_size` | 命令参数优先 |
| 编辑器 vim 模式 | 不适用 | 终端编辑器由用户环境决定 |
| 换行、粘性表头、拖拽布局 | 不适用 | 纯 UI 行为 |
| 主题、语言切换 | 不适用 | CLI 输出英文，`--lang` 可作为后续扩展 |
| 备份导入导出 | `config export/import` | CLI 自有格式，不与浏览器 IndexedDB 互通，文档明确说明 |
| 断开并重置 | `config reset --yes` | 清空 profile 与状态 |
| 更新检查、CORS/SSL 提示 | 不适用 | `doctor` 提供 TLS/代理诊断 |

---

## 7. 独立 OS 监控子系统

### 7.1 定位与边界

该子系统的目标是“不依赖 Elasticsearch，也能看任意 Linux 服务器的负载、健康、CPU、内存、磁盘 IO”。它与 ES 功能完全解耦:

| 维度 | ES 监控 | OS 监控 |
|---|---|---|
| 数据源 | ES REST API | `/proc`、`/sys`、`statfs`、cgroup |
| 目标对象 | 集群/节点/索引/分片 | 任意 Linux 主机，包括非 ES 机器 |
| 采集方式 | HTTP | 本地读取 / SSH 执行 / Agent |
| 依赖 | 需要 ES 端口可达 | 只需本机或 SSH 22 |
| 输出复用 | 是 | 是（同一套渲染与退出码） |

### 7.2 拓扑

```mermaid
flowchart TB
    subgraph HOST["esctl 所在主机（运维机 / 跳板机 / ES 节点）"]
        CLI["esctl os ..."]
        COL["本地采集器<br/>/proc /sys statfs"]
        CLI --> COL
    end
    subgraph REMOTE1["目标 A：任意 Linux（免 Agent）"]
        SSH1["sshd"]
        PROC1["/proc /sys"]
        SSH1 --> PROC1
    end
    subgraph REMOTE2["目标 B：安装了 esctl-agent"]
        AGT["esctl-agent<br/>systemd"]
        SOCK["unix socket 或 127.0.0.1<br/>/v1/snapshot /v1/stream /metrics"]
        AGT --> SOCK
    end
    subgraph ESC["ES 集群"]
        ES["3 节点 9200"]
    end
    CLI -->|"SSH exec, 单次批量读取"| SSH1
    CLI -->|"SSH sftp 推送 + systemd"| AGT
    CLI -->|"HTTP 读取"| SOCK
    CLI -->|"HTTP + SSH 清单发现"| ES
    ES -->|"_cat/nodes, _nodes/http"| CLI
    INV["targets.yaml<br/>name/ssh/identity/jump"] --> CLI
```

### 7.3 指标模型

采样间隔默认 2 秒，速率类指标使用两次采样的差分；首次采样丢弃（warm-up），避免出现虚假尖峰。

| 类别 | 指标 | 数据来源 | 计算方式 | 单位 |
|---|---|---|---|---|
| CPU | 总体使用率 | `/proc/stat` | `1 - Δidle / Δtotal` | % |
| CPU | 用户/系统/软中断/steal/iowait | `/proc/stat` 各行 | 各项 Δ / Δtotal | % |
| CPU | 每核使用率 | `/proc/stat` `cpuN` | 同上 | % |
| CPU | 核数、型号、频率 | `/proc/cpuinfo`, `/sys/devices/system/cpu` | 解析 | - |
| 负载 | 1/5/15 分钟 | `/proc/loadavg` | 原值 | - |
| 负载 | 每核负载 | load1 / 核数 | 派生 | - |
| 内存 | 总量、可用、空闲、缓存、缓冲 | `/proc/meminfo` | `MemAvailable` 优先 | bytes |
| 内存 | 使用率 | `/proc/meminfo` | `(MemTotal - MemAvailable) / MemTotal` | % |
| 内存 | Swap 使用率、换入换出速率 | `/proc/meminfo`, `/proc/vmstat` | `pswpin/pswpout` 差分 | %、pages/s |
| 内存 | Dirty、Writeback | `/proc/meminfo` | 原值 | bytes |
| PSI | CPU/Memory/IO some avg10/60/300 | `/proc/pressure/*` | 原值（内核 >= 4.20） | % |
| 磁盘 | 每设备读写次数、扇区、耗时 | `/proc/diskstats` | 差分 | ops/s、bytes/s、ms |
| 磁盘 | IO 利用率 | `/proc/diskstats` | `Δio_ticks / Δinterval` | % |
| 磁盘 | 平均等待 await、队列深度 | `/proc/diskstats` | `Δ(ms_reading+ms_writing)/Δ(ops)`、`Δweighted_ms/Δinterval` | ms、- |
| 分区 | 容量、已用、可用、inode | `statfs` + `/proc/mounts` | 系统调用 | bytes、% |
| 网络 | 收发字节/包/错误/丢包 | `/proc/net/dev` | 差分 | B/s、pps |
| 网络 | TCP 重传率、连接数 | `/proc/net/snmp`, `/proc/net/sockstat` | 差分比值 | %、个 |
| 进程 | Top CPU / RSS / IO | `/proc/<pid>/stat`、`status`、`io` | 排序 | %、bytes |
| 进程 | 句柄使用 | `/proc/<pid>/limits`, `/proc/sys/fs/file-nr` | 解析 | % |
| 系统 | 运行时长、内核、发行版 | `/proc/uptime`, `/proc/version`, `/etc/os-release` | 解析 | s、字符串 |
| 容器 | cgroup CPU/内存/IO 限制 | cgroup v1/v2 文件 | 解析 | - |

进程自动识别: 若目标主机运行 ES，且 `--detect-es` 开启，扫描 `/proc/*/cmdline` 识别 `org.elasticsearch.bootstrap.Elasticsearch` 或 `java` + `elasticsearch` 路径，输出 ES 进程的 RSS、CPU、句柄、启动时长，并与 ES API 的 `_nodes/stats` 做对照（进程视角 vs 集群视角）。

### 7.4 三种采集模式

#### 模式 A: 本地

```bash
esctl os snapshot
esctl os watch --interval 2s
esctl os top --by cpu --limit 10
```

- 直接读取本机 `/proc`、`/sys`，调用 `statfs`。
- 不依赖 `sysstat`、`iostat`、`vmstat`、`free`、`df` 等外部命令（麒麟最小化安装常常没有）。
- 不需要 root；读取其他用户进程的 `io`、`fd` 可能受限，输出会标注 `partial: true` 而非报错。

#### 模式 B: SSH 免 Agent

```bash
esctl os snapshot --target ssh://root@192.168.23.36
esctl os watch --target ssh://root@192.168.23.36 --interval 5s
esctl os --target ssh://root@host --identity ~/.ssh/id_ed25519 --jump user@bastion
```

实现要点:

| 要点 | 设计 |
|---|---|
| 一次往返 | 把需要读取的文件列表拼成一个 POSIX shell 脚本，经 `ssh ... sh -s` 从 stdin 一次执行，输出带分隔符的原始内容，本地解析 |
| 兼容性 | 只用 `sh`、`cat`、`printf`，不依赖 bash 特性；文件不存在时输出空段而不是报错 |
| 权限 | 非 root 也能读取大部分 `/proc`；受限字段标注缺失 |
| 传输量 | 单次采样约 20-60 KB，远小于执行多次命令 |
| 稳定性 | 脚本静态生成，无用户输入拼接；主机名、路径做白名单校验 |
| 主机密钥 | 默认严格校验 `known_hosts`；`--ssh-insecure` 需显式开启 |
| 认证 | SSH Agent、私钥、密码（从 stdin）；禁止在 argv 中传密码 |

远端脚本形状（示意）:

```sh
echo '@@@stat'; cat /proc/stat 2>/dev/null
echo '@@@meminfo'; cat /proc/meminfo 2>/dev/null
echo '@@@diskstats'; cat /proc/diskstats 2>/dev/null
echo '@@@netdev'; cat /proc/net/dev 2>/dev/null
echo '@@@loadavg'; cat /proc/loadavg 2>/dev/null
echo '@@@uptime'; cat /proc/uptime 2>/dev/null
echo '@@@pressure_cpu'; cat /proc/pressure/cpu 2>/dev/null
echo '@@@mounts'; cat /proc/mounts 2>/dev/null
```

分区容量通过远端 `stat -f -c '%s %b %a %c %d' <mount>` 获取（POSIX `stat` 在麒麟与 Ubuntu 均可用），避免解析 `df` 的人类可读输出。

#### 模式 C: Agent 常驻

```bash
esctl os agent install --target ssh://root@192.168.23.36
esctl os agent status --target ssh://root@192.168.23.36
esctl os watch --target agent://192.168.23.36
```

| 项目 | 设计 |
|---|---|
| 安装 | 通过 SFTP 上传静态二进制到 `/usr/local/bin/esctl`，写入 `/etc/systemd/system/esctl-agent.service`，`systemctl enable --now` |
| 监听 | 默认 `unix:///run/esctl-agent.sock`（0660，属主 root:esctl）；可选 `127.0.0.1:19108` |
| 认证 | Unix socket 依赖文件权限；TCP 模式必须携带 `/etc/esctl/agent.token`（0600） |
| 协议 | `GET /v1/snapshot` 返回单次 JSON；`GET /v1/stream` 返回 NDJSON 流；`GET /metrics` 返回 Prometheus 文本 |
| 版本协商 | 请求头 `X-Esctl-Protocol: 1`，不匹配返回 426 并提示升级 |
| 资源占用 | 单进程目标 < 15 MB RSS，采样间隔最小 1s，按订阅者数量复用同一次采样 |
| 卸载 | `esctl os agent uninstall --target ...`，停止服务并删除单元文件 |
| 安全 | 不监听公网；不执行任意命令；只读 `/proc`、`/sys`；不采集命令行参数中的敏感信息 |

Agent 协议响应示例:

```json
{
  "protocol": 1,
  "host": { "name": "kve-v11-36", "kernel": "4.19.90", "os": "Kylin V10 SP3", "uptimeSec": 1234567 },
  "at": 1767000000000,
  "intervalMs": 2000,
  "cpu": { "totalPercent": 12.4, "iowaitPercent": 1.1, "perCore": [10.2, 14.6] },
  "memory": { "totalBytes": 33554432000, "availableBytes": 12582912000, "usedPercent": 62.5, "swapUsedPercent": 0 },
  "load": { "load1": 1.2, "load5": 1.0, "load15": 0.9, "perCore": 0.3 },
  "disk": { "devices": [{ "name": "sda", "utilPercent": 8.1, "readBytesPerSec": 102400, "writeBytesPerSec": 204800, "awaitMs": 1.2 }] },
  "filesystems": [{ "mount": "/", "totalBytes": 107374182400, "usedPercent": 38.2, "inodeUsedPercent": 12.0 }],
  "network": { "rxBytesPerSec": 1048576, "txBytesPerSec": 524288, "retransPercent": 0.02 },
  "pressure": { "cpuSome10": 2.1, "memorySome10": 0.0, "ioSome10": 3.4, "available": true },
  "partial": false
}
```

#### 模式 D: 从 ES 集群发现目标

```bash
esctl os inventory --from-cluster
esctl os inventory --from-cluster --write-targets
esctl os watch --targets-from-cluster --interval 5s
```

- 读取 `_cat/nodes?h=ip,name` 与 `_nodes/http`，得到节点名与 HTTP 地址。
- 注意容器化 ES 的 `ip` 可能是 Pod IP，需允许 `targets.yaml` 中的 `map` 覆盖。
- 发现结果只是候选，真正采集前做 SSH 连通性探测（2 秒超时），不可达的标记为 `unreachable`，不阻塞其他节点。
- 非 ES 服务器通过 `targets.yaml` 或 `--target` 直接指定，不经过 ES。

### 7.5 采样、计算与降级

| 场景 | 处理 |
|---|---|
| 首次采样 | 只记录基线，不输出速率；`--count 1` 时等待一个间隔后再输出 |
| 计数器回绕/重置 | 若 Δ 为负，视为重置，输出 `null` 并标注 |
| 采样间隔抖动 | 用实际 `Δt` 计算速率，不用名义间隔 |
| `/proc/pressure` 不存在 | `pressure.available=false`，改用 `load`、`iowait`、`vmstat` 的 `pgscan/pgsteal` 作为替代信号（麒麟 V11 实测也可能缺失） |
| `diskstats` 字段差异 | 老内核 14 字段，新内核 20 字段（含 discard/flush），按字段总数分支解析，缺失的 await/queue 输出 `null` |
| 设备过滤 | 默认排除 `loop`、`ram`、`dm-` 的重复统计，可用 `--devices` 指定 |
| 容器环境 | 检测 cgroup v1/v2，输出“容器视角”与“宿主视角”两组值 |
| 时钟漂移 | 输出本机单调时钟与墙钟时间，远程采样以本地接收时间为准并标注 |
| 非 UTF-8 locale | 所有解析按 ASCII/数字处理，不依赖 `LC_*` |
| 权限不足 | 标注 `partial`，退出码仍为 0（除非 `--strict`） |

### 7.6 健康阈值与告警

默认阈值（可在 `config.yaml` 覆盖，支持按目标覆盖）:

| 指标 | warning | critical | 持续时间 |
|---|---|---|---|
| CPU 使用率 | 70% | 85% | 连续 5 个采样 |
| 每核负载 | 1.0 | 2.0 | 连续 5 个采样 |
| 内存可用 | 15% | 8% | 连续 3 个采样 |
| Swap 换入换出 | > 0 | > 1 MB/s | 连续 3 个采样 |
| 磁盘使用率 | 85% | 90% | 立即（与 ES 水位对齐） |
| 磁盘 IO 利用率 | 80% | 95% | 连续 5 个采样 |
| await | 20 ms | 50 ms | 连续 5 个采样 |
| 文件描述符 | 85% | 95% | 立即 |
| TCP 重传率 | 0.5% | 1% | 连续 5 个采样 |
| PSI some avg10 | 10% | 25% | 立即 |

```bash
esctl os snapshot --fail-on warning     # 有 warning 即退出码 7
esctl os watch --interval 5s --fail-on critical --count 12
```

### 7.7 输出形态

| 形态 | 命令 | 用途 |
|---|---|---|
| 人类表格 | `esctl os snapshot` | 单机体检 |
| 多机表格 | `esctl os snapshot --targets a,b,c` | 横向对比 |
| NDJSON 流 | `-o ndjson` | 时序库、日志采集 |
| CSV | `-o csv` | Excel/报表 |
| Prometheus | `esctl os agent serve --listen 127.0.0.1:19108` + `/metrics` | 接入现有监控 |
| TUI | `esctl os watch --tui` | 实时观察 |
| 报告 | `esctl os report --last 5m` | 生成文本报告，摘要 + 峰值 + 异常项 |

### 7.8 非 ES 服务器接入

```yaml
# ~/.config/esctl/config.yaml
os_targets:
  - name: app-server-01
    ssh: deploy@10.0.8.11:22
    identity: ~/.ssh/id_ed25519
    jump: ops@10.0.0.5
  - name: db-server-02
    ssh: root@10.0.8.21
    known_hosts: ~/.ssh/known_hosts
```

```bash
esctl config targets add app-server-01 --ssh deploy@10.0.8.11 --identity ~/.ssh/id_ed25519
esctl os snapshot --target app-server-01
esctl os watch --target app-server-01 --interval 5s -o ndjson
```

若目标机不能安装任何东西、也没有 SSH，但能通过其他方式取到 `/proc`（例如已有采集脚本），CLI 支持离线导入:

```bash
esctl os parse --format bundle --file proc-bundle.txt
```

---

## 8. 网络受限场景与接入模式

### 8.1 四种接入模式

```mermaid
flowchart LR
    subgraph A["模式 A：在 ES 节点上直接运行"]
        A1["esctl (本机)"] --> A2["http://127.0.0.1:9200"]
    end
    subgraph B["模式 B：跳板机直连"]
        B1["esctl"] -->|"内网 9200"| B2["ES"]
    end
    subgraph C["模式 C：SSH 隧道"]
        C1["esctl"] -->|"SSH 22"| C2["bastion"]
        C2 -->|"本地转发"| C3["ES:9200"]
    end
    subgraph D["模式 D：HTTP / SOCKS 代理"]
        D1["esctl"] -->|"HTTPS_PROXY / --proxy"| D2["proxy"]
        D2 -->|"9200"| D3["ES"]
    end
```

| 模式 | 适用 | 配置 |
|---|---|---|
| A 本机 | 只能 SSH 登录 ES 服务器 | 安装 CLI 后 `--uri http://127.0.0.1:9200` |
| B 跳板直连 | 运维网段可达 9200 | 无需额外配置 |
| C SSH 隧道 | 只有 22 可达，9200 不可达 | `--ssh-tunnel user@host:22 --remote 127.0.0.1:9200 --local 127.0.0.1:19200` |
| D 代理 | 统一出口代理 | `--proxy socks5://127.0.0.1:1080` 或 `HTTPS_PROXY` |

### 8.2 隧道实现

```mermaid
sequenceDiagram
    participant CLI as esctl
    participant L as 本地监听端口 19200
    participant S as SSH 连接
    participant E as ES 127.0.0.1:9200
    CLI->>L: 请求 http://127.0.0.1:19200/_cluster/health
    L->>S: direct-tcpip 通道
    S->>E: 转发到远端回环
    E-->>S: 响应
    S-->>L: 回传
    L-->>CLI: HTTP 响应
```

要点:

| 项目 | 设计 |
|---|---|
| 生命周期 | 默认随命令结束关闭；`esctl tunnel` 可作为前台进程常驻 |
| 端口 | 默认 `127.0.0.1:0` 自动分配，避免冲突；`--local` 显式指定 |
| 认证 | 复用 SSH Agent/私钥；支持 `ProxyJump` 二级跳板 |
| 主机密钥 | 严格校验；首次连接要求 `--ssh-accept-host-key` 显式确认并写入 `known_hosts` |
| 复用 | 同一 profile 的隧道可被同进程多个请求共享 |
| 失败 | 隧道建立失败时回退直连（若配置允许），并给出明确提示 |

### 8.3 连通性诊断

```bash
esctl doctor
esctl doctor --target https://192.168.23.30:9200
```

检查项: DNS 解析、TCP 连接、TLS 握手与证书链、SNI、HTTP 状态、认证、版本解析、代理环境变量、SSH 可达性、时钟偏差。每项输出 `ok/warn/fail` 与修复建议，不输出任何凭据。

---

## 9. 安全设计

### 9.1 认证矩阵

| 认证 | 参数 | 请求头 | 版本 |
|---|---|---|---|
| 无认证 | `--auth none` | 无 | 全部 |
| Basic | `--username`、密码从 stdin/env | `Authorization: Basic base64(user:pass)` | 全部 |
| API Key | `--api-key-stdin` | `Authorization: ApiKey <key>` | ES `>= 6.0`、OpenSearch |
| AWS IAM | `--access-key-id`、`--secret-key-stdin`、`--session-token`、`--region` | SigV4 `Authorization` + `X-Amz-*` | ES Service on AWS |
| mTLS | `--client-cert`、`--client-key` | TLS 层 | 支持 TLS 的版本 |

### 9.2 TLS 决策树

```mermaid
flowchart TB
    S["连接 https://"] --> Q1{"证书是否由系统信任的 CA 签发"}
    Q1 -->|是| OK["直接连接"]
    Q1 -->|否| Q2{"是否有集群 CA 文件"}
    Q2 -->|是| CA["--ca-cert /path/http_ca.crt"]
    Q2 -->|否| Q3{"是否内网自签名且可接受风险"}
    Q3 -->|是| INS["--insecure (每次警告)"]
    Q3 -->|否| FAIL["失败, 退出码 3, 提示导入 CA"]
    CA --> OK2["校验通过后连接"]
    INS --> OK3["跳过校验, 输出醒目警告"]
```

| 规则 | 说明 |
|---|---|
| 默认 | 校验证书与主机名，使用系统信任库 |
| CA | 支持 PEM 文件与目录；支持多 CA |
| 协议版本 | 默认 TLS 1.2+；连接 ES 1.x/2.x 时允许 `--tls-min-version 1.0`，并警告 |
| SNI | 默认按 URL 主机名发送；`--tls-server-name` 可覆盖 |
| mTLS | 客户端证书与私钥必须同时提供，私钥权限过宽时警告 |
| 失败信息 | 区分“证书过期”“主机名不匹配”“CA 未知”“协议不兼容”，并给出对应修复建议 |

### 9.3 凭据存储

| 方式 | 优先级 | 说明 |
|---|---|---|
| 命令行参数 | 最低 | 只允许非敏感项；密码类参数不提供明文形式 |
| 环境变量 | 中 | `ESCTL_PASSWORD`、`ESCTL_API_KEY`、`ESCTL_AWS_SECRET`，支持 `${VAR}` 引用 |
| stdin | 推荐 | `--password-stdin`、`--api-key-stdin`，适合管道与 CI |
| 配置文件 | 可选 | 默认只存用户名与引用；明文密码需 `--store-secret` 显式开启，文件 0600 |
| 系统密钥环 | 可选（M6） | `--use-keyring`，依赖 D-Bus Secret Service；不可用时回退文件 |

强制规则:

- 配置文件目录 0700，文件 0600；启动时检查权限，过宽则警告并在 `--strict-permissions` 下拒绝。
- 日志、错误、`--verbose`、`rest --curl`、审计日志中一律脱敏 `Authorization`、`X-Amz-Security-Token`、密码字段。
- 不把凭据拼进 URL；不写入 shell 历史（文档建议使用 stdin/env）。
- 导出配置默认剔除密钥，需 `--include-secrets` 且二次确认。

### 9.4 破坏性操作防护

```mermaid
flowchart TB
    CMD["删除/关闭/重路由/取消任务/改密"] --> Q1{"是否带 --yes"}
    Q1 -->|否| Q2{"stdin 是否 TTY"}
    Q2 -->|否| E9["退出码 9, 提示使用 --yes"]
    Q2 -->|是| CONFIRM["展示目标与影响, 要求输入确认词"]
    CONFIRM --> Q3{"确认通过"}
    Q3 -->|否| ABORT["取消, 退出码 1"]
    Q3 -->|是| GUARD
    Q1 -->|是| GUARD
    GUARD{"目标是否通配符"} -->|是| Q4{"destructive_requires_name 是否为 true"}
    Q4 -->|是| REFUSE["拒绝, 要求显式名称"]
    Q4 -->|否| Q5{"是否带 --allow-wildcard"}
    Q5 -->|否| REFUSE2["拒绝, 提示 --allow-wildcard"]
    Q5 -->|是| EXEC["执行"]
    GUARD -->|否| EXEC
```

| 操作 | 额外保护 |
|---|---|
| 删除索引 | 禁止 `_all`、`*`；需显式名称或 `--allow-wildcard` |
| 关闭索引 | 提示关闭后不可搜索 |
| 删除快照/仓库 | 展示仓库类型与位置，避免误删共享存储 |
| 恢复快照 | 默认不覆盖已有索引，需 `--rename-pattern` 或 `--include-existing` |
| 取消任务 | 展示任务动作与运行时长 |
| 排水节点 | 先做容量校验，容量不足拒绝执行 |
| 集群只读 | 提示会影响写入，展示受影响的索引数 |
| 修改用户密码 | 不回显，不记录 |

### 9.5 审计与脱敏

| 项目 | 设计 |
|---|---|
| 审计日志 | 可选开启，路径 `~/.local/state/esctl/audit.log`，0600，按天轮转 |
| 记录内容 | 时间、profile、命令、目标、退出码、耗时；不记录请求体与响应体 |
| 脱敏范围 | `Authorization`、密码、API Key、AWS 密钥、token、cookie |
| 校验 | CI 中加入“日志泄漏扫描”，用真实密钥样例跑一遍命令，断言输出不含密钥 |
| 关闭 | `audit: false` 默认关闭，避免在客户环境写额外文件 |

### 9.6 SSH 安全

| 项目 | 设计 |
|---|---|
| 主机密钥 | 默认 `known_hosts` 严格校验；首次连接需显式接受 |
| 私钥 | 支持 `--identity`、SSH Agent、`~/.ssh/config` 的 `IdentityFile` |
| 密码 | 仅 stdin/env；不支持 argv |
| 跳板 | 支持 `ProxyJump`，每跳都校验主机密钥 |
| 命令注入 | 远端脚本静态生成，变量只来自白名单校验后的路径 |
| Agent 安装 | 需 root 或 sudo；安装前展示将写入的文件与服务 |
| 卸载 | 停止并禁用服务，删除单元文件，保留二进制除非 `--purge` |

### 9.7 无外联保证

- 不包含任何遥测、崩溃上报、使用统计。
- 不检查更新，不访问 `update.elasticvue.com` 或任何 CDN。
- Agent 只监听回环或 Unix socket，不主动外连。
- 安装脚本为可选，离线场景直接使用 tar.gz 与校验和。

---

## 10. 兼容性设计

### 10.1 能力门控流程

```mermaid
flowchart TB
    START["命令启动"] --> PROBE["GET / 探测"]
    PROBE --> PARSE["parseClusterInfo<br/>version / distribution / flavor"]
    PARSE --> CAP["buildCapabilities"]
    CAP --> REQUIRE{"命令声明的能力是否满足"}
    REQUIRE -->|否| E6["退出码 6<br/>提示所需版本与替代命令"]
    REQUIRE -->|是| RUN["执行"]
    RUN --> RESP["响应归一化<br/>字段缺失用默认值"]
    RESP --> RENDER["输出"]
```

### 10.2 能力矩阵与黄金样本

`src/helpers/capabilities.ts` 是事实来源。为保证 Go 侧一致:

```mermaid
flowchart LR
    TS["src/helpers/capabilities.ts"] -->|"vitest 生成<br/>UPDATE_GOLDEN=1"| G["cli/testdata/golden/capabilities.json"]
    G -->|"go test"| GO["internal/capabilities"]
    TS2["src/helpers*/ 解析函数"] -->|"vitest 生成"| G2["cli/testdata/golden/*.json"]
    FIX["真实响应夹具<br/>各版本脱敏样本"] -->|"go test"| GO2["internal/parse"]
    G2 --> GO2
    GO2 -->|"不一致"| FAIL["CI 失败"]
    GO -->|"不一致"| FAIL
```

| 契约 | 内容 | 校验方式 |
|---|---|---|
| 能力 | 各版本/发行版/serverless 的能力布尔值 | 生成 `capabilities.json`，Go 逐字段对比 |
| 请求参数 | `TASKS_PARAMS`、`HOME_NODES_STATS`、`TOOL_SETTINGS_PARAMS`、`buildSearchBody` 等 | 生成参数 JSON，Go 断言构造出的查询参数完全一致 |
| 响应归一化 | 任务、节点、分片、索引、快照、安全、工具的模型输出 | 同一份夹具，TS 生成期望 JSON，Go 输出对比 |
| 版本解析 | `parseClusterInfo`、`versionAtLeast`、OpenSearch 映射 | 表驱动用例平移 |

生成器放在 `tests/unit/cli/`，只导入现有 helpers，不改动前端逻辑。CI 同时执行“生成后 git diff 必须为空”，防止有人只改一侧。

### 10.3 ES 1-9 差异处理

| 差异点 | 影响 | 处理 |
|---|---|---|
| 映射类型 `_type` | ES 7 前文档路径含 type | `capabilities.indices.mappingTypes` 决定是否接受 `--type`，默认 `_doc` |
| `_cat` 列差异 | `disk.used_percent`、`unassigned.reason` 可能缺失 | 缺失时用原始字段计算或显示 `-`，不报错 |
| `expand_wildcards` | 8.x 语义与取值变化 | `expandWildcardsAll` 决定传 `all` 还是 `open,closed` |
| `track_total_hits` | 7 前不存在 | 仅在支持时设置，否则使用 `hits.total` 原值 |
| 排序 `_id` | 8.x 与 5.x 不支持 | 检测后回退默认排序并提示 |
| 安全路径 | 6.6 前为 `_xpack/security` | `securityBasePath` 统一处理 |
| SQL 路径 | 6.3/7.0/8.11/OpenSearch 不同 | 按 `sqlApi` 规则选择 |
| 投票排除 | 7.8 前不存在 | 命令直接返回退出码 6 |
| SLM | 7.4 前不存在，OpenSearch 无 | 能力门控 |
| 克隆索引 | 7.0 前不存在 | 能力门控 |
| 打开/关闭、forcemerge、stats、flush、清缓存 | serverless 不支持 | `serverless` 能力直接禁用 |
| `_nodes/stats` | serverless 不支持 | 节点、仪表盘命令降级或提示 |
| `include_defaults` | 极老版本可能不支持 | 失败后自动不带该参数重试，并标注“默认值不可用” |
| 大整数 | 老版本 `_version`、`_id` 可能超长 | 全链路字符串/`json.Number` |
| 压缩与分块传输 | 老版本对 `Content-Encoding` 支持有限 | 默认不压缩请求体，仅接受压缩响应 |

### 10.4 OpenSearch

| 项目 | 处理 |
|---|---|
| 版本映射 | 按 `OPENSEARCH_ELASTICSEARCH_VERSION = 7.10.2` 计算能力 |
| 发行版识别 | `version.distribution === 'opensearch'` |
| 安全 | 不使用 ES 的用户/角色接口；相关命令直接提示“OpenSearch 不支持” |
| SQL | `_plugins/_sql` + `format=jdbc` |
| 快照策略 | 不使用 SLM；提示使用 OpenSearch ISM（不实现） |
| `_cat` 字段 | 兼容 `node.role` 简写与 `shards` 缺失 |
| 测试 | `tests/e2e/mocks/opensearch` 形状 + OpenSearch 2.x/3.x 容器 |

### 10.5 未知发行版

| 行为 | 说明 |
|---|---|
| 允许添加 | 只要求 `GET /` 可解析出版本 |
| 基础命令 | `health`、`cluster info`、`rest` 可用 |
| 其他命令 | 尝试执行，失败时提示“未官方支持”，不阻断 |
| 能力计算 | 按最新 ES 计算，避免误禁用 |

### 10.6 不支持时的用户体验

```bash
$ esctl tasks list
error: unsupported: task management requires elasticsearch >= 2.3
hint: this cluster reports version 2.2.1; run 'esctl capabilities' to see what is available
```

- 退出码固定 6，便于脚本判断。
- 提示中给出所需最小版本与实际版本。
- `esctl capabilities` 输出完整矩阵，便于实施人员快速确认。

---

## 11. 平台与架构支持

### 11.1 构建矩阵

| 目标 | 必需 | 产物 | 校验 |
|---|---|---|---|
| `linux/amd64` | 是 | `esctl_<ver>_linux_amd64.tar.gz`、`.deb`、`.rpm` | Ubuntu 22.04、麒麟 V10 SP3、麒麟 V11 |
| `linux/arm64` | 是 | `esctl_<ver>_linux_arm64.tar.gz`、`.deb`、`.rpm` | arm64 容器 + 麒麟 arm64 实机/虚机 |
| `darwin/amd64`、`darwin/arm64` | 可选 | `tar.gz` | macOS 冒烟 |
| `windows/amd64` | 可选 | `zip` | Windows Server 冒烟 |

### 11.2 静态编译

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X main.version=$VERSION -X main.commit=$COMMIT -X main.date=$DATE" \
  -o dist/esctl_linux_amd64 ./cmd/esctl
```

| 参数 | 作用 |
|---|---|
| `CGO_ENABLED=0` | 完全静态，不依赖 glibc，规避麒麟与 Ubuntu 的 libc 差异 |
| `-trimpath` | 去除构建路径，产物可复现 |
| `-s -w` | 去除符号与调试信息，减小体积 |
| `-buildvcs` | 默认写入 VCS 信息，便于追溯 |

仓库约定开发在 docker 中进行，因此 `make cli_*` 默认通过 Go 官方镜像执行构建与测试，不依赖宿主机 Go 版本（当前宿主机为 1.21.4，低于 CLI 目标版本）。这一点与现有 `make dev`、`make lint` 的做法保持一致。

不推荐 UPX：会增加杀毒误报与启动开销，收益有限。

### 11.3 目标环境验证清单

| 环境 | 内核 | glibc | systemd | 验证项 |
|---|---|---|---|---|
| Ubuntu 22.04 | 5.15 | 2.35 | 249 | 基础命令、PSI、cgroup v2、deb 安装 |
| 麒麟 V10 SP3 (Halberd) | 4.19 | 2.28 | 243 | 无 PSI 降级、cgroup v1、rpm 安装、无 sysstat 环境 |
| 麒麟 V11 (Swan25) | 6.6（实测 6.6.0-32.7.ky11） | 2.38（实测） | 249+ | 全量命令、静态二进制、SSH 采集、Agent 安装 |
| arm64 麒麟 | 同上 | 同上 | 同上 | 二进制架构、静态链接、性能基线 |

实测补充: 本机麒麟 V11 未挂载 `/proc/pressure`（即使内核为 6.6），因此 PSI 只能作为可选增强，降级路径必须在所有环境默认可用，不能假设“新内核就一定有 PSI”。

每个环境执行同一份冒烟脚本，产出:

```
evidence/<env>/<arch>/
  uname.txt
  ldd.txt            # 期望 not a dynamic executable
  os-release.txt
  esctl-version.txt
  os-snapshot.json
  es-health.json
  install.log
  smoke.exitcode
```

### 11.4 跨架构与跨发行版验证方式

```mermaid
flowchart LR
    BUILD["x86_64 构建机<br/>Go 交叉编译"] --> AMD["linux/amd64 产物"]
    BUILD --> ARM["linux/arm64 产物"]
    AMD --> U22["Ubuntu 22.04 容器/虚机"]
    AMD --> K10["麒麟 V10 SP3 虚机"]
    AMD --> K11["麒麟 V11 实机 192.168.23.30"]
    ARM --> QEMU["arm64 容器 + QEMU"]
    ARM --> KARM["麒麟 arm64 虚机"]
    U22 --> SMOKE["统一冒烟脚本"]
    K10 --> SMOKE
    K11 --> SMOKE
    QEMU --> SMOKE
    KARM --> SMOKE
```

补充说明:

- 麒麟镜像非公开，CI 中以 Ubuntu 22.04 与 openEuler 容器做近似验证，麒麟实机验证在交付环境执行并归档证据。
- 静态二进制不依赖 glibc，因此容器近似验证的主要目的是验证内核接口（`/proc` 字段、cgroup 版本、PSI 可用性）而非 libc。

### 11.5 系统调用与文件系统注意事项

| 项目 | 说明 |
|---|---|
| `statfs` | 使用 `golang.org/x/sys/unix.Statfs`，避免解析 `df` 输出 |
| `/proc` 字段 | 以“缺失即空”为原则解析，绝不因字段缺失 panic |
| cgroup | 同时支持 v1 与 v2 路径探测 |
| 麒麟安全 | kysec 可能限制执行 `/tmp` 下二进制，安装脚本默认放 `/usr/local/bin` |
| SELinux | 提供 `restorecon` 提示，不自动修改系统安全策略 |
| 时区 | 全部使用 UTC 存储，展示时按 `localize_timestamps` 转换 |
| 路径 | 不写死 `/home`、`/root`，遵循 XDG 与 `--config` |

---

## 12. 配置与状态

### 12.1 路径规范

| 类型 | 路径 | 权限 |
|---|---|---|
| 配置 | `$XDG_CONFIG_HOME/esctl/config.yaml`，默认 `~/.config/esctl/config.yaml` | 0600，目录 0700 |
| 状态 | `$XDG_STATE_HOME/esctl/`，默认 `~/.local/state/esctl/` | 0700 |
| 历史/保存查询 | `state/history-<profile>.json`、`state/saved-<profile>.json` | 0600 |
| 审计 | `state/audit.log` | 0600 |
| 缓存 | `$XDG_CACHE_HOME/esctl/` | 0700 |
| 系统级 | `/etc/esctl/config.yaml`（可选，Agent/多用户场景） | 0644 |

优先级: 命令行参数 > 环境变量 > profile > 系统级配置 > 内置默认值。

### 12.2 配置结构

```yaml
schema_version: 1
current: prod
defaults:
  output: table
  timeout: 30s
  max_retries: 2
  no_color: false
  hide_indices_regex: '^\..*'
  hide_node_attributes_regex: '^(ml|xpack|transform)\.'
  document_field_max_length: 200
  localize_timestamps: true
  page_size: 20
  confirm: true
  audit: false
clusters:
  - name: prod
    uri: https://192.168.23.30:9200
    auth:
      type: basic            # none | basic | api_key | aws_iam
      username: elastic
      password: ${ESCTL_PASSWORD}
    tls:
      ca: /etc/esctl/http_ca.crt
      insecure: false
      min_version: '1.2'
      server_name: ''
    proxy: ''
    ssh_tunnel:
      host: ops@10.0.0.5
      port: 22
      remote: 127.0.0.1:9200
      local: 127.0.0.1:0
      identity: ~/.ssh/id_ed25519
    timeout: 30s
os_targets:
  - name: kve-v11-36
    ssh: root@192.168.23.36:22
    identity: ~/.ssh/id_ed25519
    jump: ''
    known_hosts: ~/.ssh/known_hosts
thresholds:
  cpu_warn: 70
  cpu_crit: 85
  mem_avail_warn: 15
  mem_avail_crit: 8
  disk_warn: 85
  disk_crit: 90
  io_warn: 80
  io_crit: 95
```

### 12.3 凭据解析顺序

```mermaid
flowchart TB
    A["--password-stdin / --api-key-stdin"] --> CHOOSE
    B["ESCTL_PASSWORD / ESCTL_API_KEY 环境变量"] --> CHOOSE
    C["配置中的 ${VAR} 引用"] --> CHOOSE
    D["keyring (可选)"] --> CHOOSE
    E["配置文件明文 (需 --store-secret)"] --> CHOOSE
    CHOOSE["按优先级取第一个可用值"] --> USE["用于请求, 不落日志"]
```

### 12.4 状态库

| 文件 | 内容 | 上限 | 并发 |
|---|---|---|---|
| `history-<profile>.json` | REST 历史（方法、路径、请求体摘要、时间） | 1000 条 | 文件锁 + 原子替换 |
| `saved-<profile>.json` | 保存的 REST 查询 | 不限 | 同上 |
| `search-history-<profile>.json` | 搜索历史 | 100 条 | 同上 |
| `search-saved-<profile>.json` | 保存的搜索 | 不限 | 同上 |
| `audit.log` | 审计 | 按天轮转，保留 7 天 | 追加写 |

原子写流程: 写临时文件 → `fsync` → `rename` → 释放锁。进程崩溃不会留下半截 JSON。

### 12.5 版本迁移

| 变更 | 迁移 |
|---|---|
| `schema_version` 升级 | 启动时读取版本，执行迁移函数链，迁移前自动备份为 `config.yaml.bak` |
| 旧格式字段 | 例如早期使用 `host` 而非 `uri`，迁移到新字段并保留只读别名 |
| 未知字段 | 保留原样，避免降级时丢失配置 |

### 12.6 与 Elasticvue 预定义集群互通

`esctl config cluster import default_clusters.json` 支持 README 中列出的全部字段，并做:

| 校验 | 行为 |
|---|---|
| 缺少 `uri` | 跳过并报告 |
| `secretStorage: session` | 不导入密钥，标记 `prompt: true`，首次使用时询问 |
| 未知字段 | 忽略并警告 |
| 重名 | 默认跳过，`--overwrite` 覆盖 |

---

## 13. 打包、分发与安装

### 13.1 制品清单

| 制品 | 架构 | 说明 |
|---|---|---|
| `esctl_<ver>_linux_amd64.tar.gz` | x86_64 | 含二进制、LICENSE、README、示例配置 |
| `esctl_<ver>_linux_arm64.tar.gz` | aarch64 | 同上 |
| `esctl_<ver>_linux_amd64.deb` | x86_64 | Ubuntu 22.04 直接 `dpkg -i` |
| `esctl_<ver>_linux_arm64.deb` | aarch64 | 同上 |
| `esctl-<ver>-1.x86_64.rpm` | x86_64 | 麒麟 V10/V11 `rpm -ivh` |
| `esctl-<ver>-1.aarch64.rpm` | aarch64 | 同上 |
| `checksums.txt` | - | `sha256sum -c` 校验 |
| `sbom.spdx.json` | - | 依赖清单（可选） |
| `esctl_<ver>_darwin_*.tar.gz` | 可选 | macOS |
| `esctl_<ver>_windows_amd64.zip` | 可选 | Windows |

### 13.2 构建流水线

```mermaid
flowchart LR
    SRC["cli/ 源码"] --> LINT["golangci-lint<br/>gofumpt"]
    SRC --> TEST["go test<br/>unit + parity + testscript"]
    TEST --> BUILD["go build<br/>linux/amd64 + arm64"]
    BUILD --> SMOKE["冒烟: 容器 + 实机"]
    SMOKE --> NFPM["nfpm<br/>deb + rpm"]
    NFPM --> GR["GoReleaser<br/>归档 + 校验和 + 发布说明"]
    GR --> REL["GitHub Release"]
    REL --> MIRROR["客户内网制品库<br/>(人工同步)"]
```

### 13.3 离线安装流程（客户环境首选）

```bash
# 1. 在可联网环境下载对应架构的包并校验
sha256sum -c checksums.txt --ignore-missing

# 2. 复制到目标服务器
scp esctl_2.1.0_linux_amd64.tar.gz root@192.168.23.30:/tmp/

# 3. 解压安装
tar -xzf /tmp/esctl_2.1.0_linux_amd64.tar.gz -C /tmp
install -m 0755 /tmp/esctl /usr/local/bin/esctl
esctl version
```

deb/rpm 安装:

```bash
dpkg -i esctl_2.1.0_linux_amd64.deb     # Ubuntu 22.04
rpm -ivh esctl-2.1.0-1.x86_64.rpm       # 麒麟 V10/V11
```

### 13.4 安装脚本（可选，需外网）

```bash
curl -fsSL https://example.internal/esctl/install.sh | sh -s -- --version 2.1.0
```

脚本行为: 检测 `uname -m`、下载对应包、校验 sha256、安装到 `/usr/local/bin`、可选安装 Agent systemd 单元。脚本本身不含遥测。

### 13.5 容器镜像（可选）

```bash
docker run --rm -it -v ~/.config/esctl:/root/.config/esctl ghcr.io/cars10/elasticvue-cli:latest health
```

镜像基于 `scratch` 或 `distroless/static`，仅 15 MB 左右，适合 CI 流水线调用。

### 13.6 升级与回滚

| 方式 | 升级 | 回滚 |
|---|---|---|
| tar.gz | 覆盖 `/usr/local/bin/esctl` | 保留旧版本文件，软链切换 |
| deb/rpm | 包管理器升级 | 安装旧版本包 |
| 容器 | 拉取新 tag | 指定旧 tag |
| Agent | CLI 推送新二进制并重启服务 | `--rollback` 恢复上一版本 |

配置兼容: 升级前自动备份，`schema_version` 只增不减；新版本可读旧配置，旧版本遇到新字段忽略。

### 13.7 供应链校验

- 所有制品生成 `sha256`。
- 可选 `cosign` 签名与 `syft` SBOM，客户有要求时启用。
- 发布说明中列出变更、兼容性、已知问题。

---

## 14. 测试策略

### 14.1 测试金字塔

```mermaid
flowchart TB
    E2E["端到端冒烟<br/>真实 ES 版本矩阵 + 麒麟/Ubuntu"] --> INT["集成测试<br/>容器化 ES / OpenSearch"]
    INT --> CLI["CLI 行为测试<br/>testscript + 假 ES"]
    CLI --> PAR["对等测试<br/>TS 黄金样本 vs Go 输出"]
    PAR --> UNIT["单元测试<br/>解析/客户端/采集器"]
```

| 层级 | 目标 | 工具 | 是否阻断合并 |
|---|---|---|---|
| 单元 | 解析、计算、参数构造、错误映射 | `go test` | 是 |
| 对等 | 与 Elasticvue 行为一致 | `go test` + 生成的黄金 JSON | 是 |
| CLI 行为 | 参数、输出、退出码、交互 | `testscript` + `httptest` | 是 |
| 集成 | 真实版本差异 | Docker Compose + `go test -tags=integration` | 是（夜间/合并前） |
| 端到端 | 发行版与架构可用性 | 冒烟脚本 | 发版前 |
| 安全 | 凭据泄漏、危险操作 | 专项脚本 | 是 |

### 14.2 单元测试范围

| 包 | 用例 |
|---|---|
| `internal/capabilities` | 每个版本边界（2.3、5.0、6.3、6.6、7.0、7.4、7.8、7.9、8.11、serverless、OpenSearch） |
| `internal/clusterinfo` | 版本、发行版、serverless、OpenSearch 映射、未知发行版 |
| `internal/es` | URL 拼接、查询参数、认证头、SigV4 测试向量、TLS 配置、重试策略、分块 |
| `internal/parse/*` | 与 TS 单测等价的表驱动用例，含字段缺失、类型漂移、超大数据 |
| `internal/oscollect` | `/proc` 各发行版样本、计数器回绕、PSI 缺失、cgroup v1/v2 |
| `internal/ossh` | 脚本生成、分隔符解析、路径校验、主机密钥校验 |
| `internal/output` | 表格宽度、CSV 转义、JSON 大整数、`--jq` |
| `internal/state` | 原子写、并发锁、上限裁剪、迁移 |

### 14.3 对等测试（防漂移核心）

```mermaid
sequenceDiagram
    participant TS as TS helpers (事实来源)
    participant GEN as vitest 黄金生成器
    participant FIX as 夹具 (脱敏响应)
    participant GO as Go 对等测试
    participant CI as CI
    FIX->>GEN: 输入
    GEN->>GEN: 调用现有 helper 计算
    GEN-->>CI: 写 golden/*.json
    FIX->>GO: 同一份输入
    GO->>GO: Go 实现计算
    GO-->>CI: 输出
    CI->>CI: 深度比较, 不一致即失败
```

覆盖清单:

| 对等对象 | 输入夹具 | 输出 |
|---|---|---|
| `parseTasks` | `_tasks?detailed=true` 响应 | 任务树、进度、分类、汇总 |
| `summarizeNodes` | `_cat/nodes` + `_nodes/stats` + settings + allocation | 节点表与汇总 |
| `summarizeShards` | `_cat/shards` + `_cat/nodes` | 分片汇总与倾斜 |
| `summarizeIndices` | `_cat/indices` + blocks | 索引汇总 |
| `mapSnapshots` / `mapRepositories` / `mapSlmPolicies` | `_snapshot` 响应 | 快照模型 |
| `mapElasticsearchUsers` / `mapElasticsearchRoles` | `_security` 响应 | 用户/角色模型 |
| `effectiveSetting` / `clusterSettingsUpdate` | `_cluster/settings` | 生效设置与更新体 |
| `buildSearchBody` | 查询、筛选、时间、排序、分页 | 请求体 JSON |
| `TASKS_PARAMS` / `HOME_NODES_STATS` / `TOOL_*_PARAMS` | 常量 | 参数 JSON |
| `detectShardProblems` 等诊断 | 仪表盘输入 | 发现项（稳定 id/severity） |
| `parseClusterInfo` | 各版本 `GET /` | 版本/发行版 |
| `buildCapabilities` | 版本矩阵 | 能力 JSON |

CI 规则:

- `make cli_golden` 生成期望值，`git diff --exit-code` 校验。
- 若 TS 侧修改了 helper 但未更新黄金样本，Go 对等测试失败，强制同步。
- 若 Go 侧修改了实现但行为变了，同样失败。

### 14.4 CLI 行为测试

使用 `testscript`，每个用例一个目录:

```
cli/testdata/script/
  indices_list.txtar
  search_all.txtar
  tasks_cancel_confirm.txtar
  rest_dangerous.txtar
  os_snapshot.txtar
  config_import.txtar
```

假 ES 服务:

| 能力 | 实现 |
|---|---|
| 路由 | `httptest.Server` 按路径返回夹具 |
| 版本切换 | `ESCTL_TEST_VERSION=7.10.2` 控制 `GET /` 与能力 |
| 错误注入 | 401/403/404/429/503、超时、截断响应 |
| 请求断言 | 记录方法、路径、查询参数、请求头，断言与期望一致 |
| 大整数 | 夹具中包含 19 位 `_id`、`_version`，断言输出未被改写 |

覆盖重点:

- 参数互斥与必填校验。
- 输出格式与 `--jq`。
- 退出码矩阵。
- 确认与 `--yes`。
- 破坏性操作的拒绝路径。
- 版本不支持的提示。

### 14.5 集成测试矩阵

| 目标 | 版本 | 用途 |
|---|---|---|
| Elasticsearch | 1.7.6 | 最老版本兼容（需 `seccomp=unconfined`） |
| Elasticsearch | 2.4.6 | 2.x 行为 |
| Elasticsearch | 5.6.16 | 5.x 行为 |
| Elasticsearch | 6.8.23 | 6.x、安全路径切换 |
| Elasticsearch | 7.10.2 | 与现网一致 |
| Elasticsearch | 7.17.x | 7.x 末期 |
| Elasticsearch | 8.x | 默认安全、TLS |
| Elasticsearch | 9.x | 最新 |
| OpenSearch | 2.x、3.x | 兼容性 |
| serverless 模拟 | 假响应 | 能力门控 |

测试数据: 每个容器启动后由脚本写入固定索引、别名、模板、快照仓库（fs 类型，挂载临时目录），再执行只读命令断言。

### 14.6 真实集群验证

以 `192.168.23.30/36/39` 为验证环境，遵循“先只读、后隔离写”的原则:

| 阶段 | 内容 | 约束 |
|---|---|---|
| 只读 | `health`、`nodes`、`indices`、`shards`、`tasks`、`templates`、`rest`、`os` | 不影响业务 |
| 隔离写 | 创建 `esctl-test-*` 索引、写入文档、建别名、建快照到临时仓库、删除测试索引 | 全部带前缀，结束清理 |
| 破坏性 | 仅在测试索引上验证删除/关闭/重命名恢复 | 禁止触碰业务索引 |
| 故障 | 停止一个节点观察 red/yellow、未分配分片、诊断输出 | 需在维护窗口执行 |

### 14.7 跨架构与跨发行版

| 验证 | 方法 |
|---|---|
| amd64 | Ubuntu 22.04 容器、麒麟 V11 实机 |
| arm64 | `docker buildx` + QEMU 运行 arm64 镜像；麒麟 arm64 虚机 |
| 无 PSI 内核 | 麒麟 V10 SP3（4.19）实机或模拟文件 |
| 无 sysstat | 最小化镜像，断言不依赖外部命令 |
| cgroup v1/v2 | 分别用 `--cgroupns=host` 与默认模式验证 |
| 静态链接 | `ldd` 输出 `not a dynamic executable` |

### 14.8 性能与稳定性

| 场景 | 指标 | 目标 |
|---|---|---|
| 1000 个索引列表 | 首字节时间、内存 | 不使用 `_all` 全量设置；分页与字段裁剪生效 |
| 100 万文档导出 | 峰值内存 | 流式输出，内存不随总量增长 |
| 429 限流 | 重试行为 | 指数退避，最终成功或退出码 3 |
| 网络中断 | 错误信息 | 明确提示，不泄漏内部地址 |
| 大响应 50 MB | 内存 | 流式解析，不一次性读入 |
| 长时间 `watch` | 资源 | 采样间隔稳定，无 goroutine 泄漏 |

### 14.9 安全测试

| 用例 | 断言 |
|---|---|
| 密码来自环境变量 | 所有输出、日志、`--verbose`、审计中不出现明文 |
| 使用 API Key | `rest --curl` 中显示 `***` |
| 通配符删除 | `destructive_requires_name=true` 时拒绝 |
| 非交互删除 | 无 `--yes` 返回 9 |
| 配置权限 | 0644 时告警，`--strict-permissions` 拒绝 |
| SSH 主机密钥变更 | 拒绝连接并提示 |
| Agent TCP 模式 | 无 token 返回 401 |

---

## 15. CI/CD 设计

### 15.1 工作流

```mermaid
flowchart LR
    subgraph PR["push / pull_request"]
        P1["changes 检测<br/>cli/** tests/unit/cli/**"]
        P2["lint<br/>gofumpt + go vet + golangci-lint"]
        P3["test<br/>unit + parity + testscript"]
        P4["build<br/>amd64 + arm64"]
        P5["integration<br/>ES 版本矩阵"]
        P6["smoke<br/>ubuntu22.04 + openeuler 容器"]
        P1 --> P2 --> P3 --> P4 --> P5 --> P6
    end
    subgraph TAG["tag v*"]
        T1["goreleaser"]
        T2["tar.gz + deb + rpm + checksums"]
        T3["上传 GitHub Release"]
        T4["冒烟证据归档"]
        T1 --> T2 --> T3 --> T4
    end
    P6 -.-> T1
```

### 15.2 作业说明

| 作业 | 触发 | 内容 | 失败影响 |
|---|---|---|---|
| `cli-changes` | PR/push | 路径过滤，避免无关改动触发 | 无 |
| `cli-lint` | 有变更 | `gofumpt -l`、`go vet`、`golangci-lint run` | 阻断 |
| `cli-test` | 有变更 | `go test ./...`、黄金样本 diff | 阻断 |
| `cli-build` | 有变更 | 交叉编译 amd64/arm64，检查 `ldd` | 阻断 |
| `cli-integration` | 有变更，夜间全量 | Docker Compose 启动版本矩阵 | 阻断合并前 |
| `cli-smoke` | 有变更 | Ubuntu 22.04、openEuler 容器内跑冒烟 | 阻断 |
| `cli-release` | tag | GoReleaser 生成全部制品并附加到 Release | 阻断发布 |

### 15.3 与现有流水线的关系

| 现有工作流 | 影响 |
|---|---|
| `test.yml`（前端） | 不改动；新增 `cli.yml` 独立运行 |
| `release.yml`（发布） | 增加 `build_cli` job 与制品 glob，桌面端与扩展流程不变 |
| `make ci` | 不改动；新增 `make cli_ci` 供本地与流水线使用 |

### 15.4 本地命令

```bash
make cli_lint        # gofumpt + vet + golangci-lint
make cli_test        # 单元 + 对等 + testscript
make cli_golden      # 重新生成黄金样本
make cli_build       # 本地构建当前架构
make cli_build_all   # linux/amd64 + linux/arm64
make cli_package     # deb + rpm + tar.gz
make cli_smoke       # 容器冒烟
make cli_ci          # 以上全量
```

---

## 16. 里程碑与任务清单

### 16.1 阶段依赖

```mermaid
flowchart LR
    M0["M0 基础设施<br/>配置/客户端/输出"] --> M1["M1 只读核心<br/>健康/节点/索引/分片/任务/REST"]
    M1 --> M2["M2 数据面<br/>搜索/文档/批量/SQL"]
    M2 --> M3["M3 写操作与安全<br/>设置/工具/快照/用户角色"]
    M1 --> M4["M4 OS 监控<br/>local/ssh/agent"]
    M3 --> M5["M5 分发与体验<br/>补全/doctor/安装包/CI"]
    M4 --> M5
    M5 --> M6["M6 兼容加固<br/>版本矩阵/节点配置/安全审计"]
    M6 --> M7["M7 TUI 与扩展<br/>多面板/报告/可选平台"]
```

### 16.2 M0 基础设施与配置（P0）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M0-1 | 初始化 Go module 与目录骨架 | P0 | `cli/go.mod`、`cli/cmd/esctl/main.go`、`cli/internal/**` | `go build ./...` 通过 |
| M0-2 | cobra 根命令、全局参数、版本信息注入 | P0 | `cli/internal/cli/root.go` | `esctl version -o json` 输出 commit/date/go |
| M0-3 | 配置加载、路径、权限校验、env 展开 | P0 | `cli/internal/config/*` | 单测覆盖 0600/0700、`${VAR}`、优先级 |
| M0-4 | HTTP 客户端：TLS、mTLS、代理、超时、重试 | P0 | `cli/internal/es/{client,transport,tls,retry}.go` | 假服务端测试 401/429/503/超时 |
| M0-5 | 认证：Basic、API Key、AWS SigV4 | P0 | `cli/internal/es/{auth,awsv4}.go` | AWS 官方测试向量通过 |
| M0-6 | 输出渲染：table/json/yaml/ndjson/csv + `--jq` | P0 | `cli/internal/output/*` | 单测覆盖宽度、转义、大整数、jq |
| M0-7 | 错误模型与退出码 | P0 | `cli/internal/es/errors.go`、`cli/internal/output/errors.go` | 退出码矩阵用例通过 |
| M0-8 | `config cluster add/list/use/remove/test` | P0 | `cli/internal/cli/config.go` | 对 7.10.2 集群 `config cluster test` 成功 |
| M0-9 | `default_clusters.json` 导入 | P0 | `cli/internal/config/import.go` | 与 README 字段一一对应，含 `secretStorage` |

### 16.3 M1 只读核心（P0）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M1-1 | 版本探测与能力门控 | P0 | `cli/internal/capabilities/*`、`cli/internal/clusterinfo/*` | 黄金样本对比通过，`esctl capabilities` 可读 |
| M1-2 | 集群健康、统计、状态、待处理任务 | P0 | `cli/internal/cli/cluster.go`、`cli/internal/api/cluster.go` | 对 7.10.2 输出与 `curl` 一致 |
| M1-3 | 仪表盘与诊断发现项 | P0 | `cli/internal/parse/dashboard`、`parse/attention` | 对等测试通过，`--fail-on` 退出码正确 |
| M1-4 | 节点列表、详情、统计、属性、磁盘 | P0 | `cli/internal/cli/nodes.go`、`parse/nodes`、`parse/stats` | 三节点输出与 `_cat/nodes` 一致 |
| M1-5 | 索引列表、详情、映射、统计、字段 | P0 | `cli/internal/cli/indices.go`、`parse/indices` | 与页面列一致，隐藏索引正则生效 |
| M1-6 | 分片列表、问题分片、恢复 | P0 | `cli/internal/cli/shards.go`、`parse/shards` | 汇总与倾斜阈值一致 |
| M1-7 | 任务列表、详情、watch | P0 | `cli/internal/cli/tasks.go`、`parse/tasks` | 分类、进度、父子任务正确 |
| M1-8 | REST 直通、保存查询、历史、curl | P0 | `cli/internal/cli/rest.go`、`state/*`、`parse/rest` | 任意 GET 可用，历史上限 1000 |
| M1-9 | 模板与数据流查看 | P1 | `cli/internal/cli/templates.go` | 7.10.2 上 legacy/index/component 均可读 |
| M1-10 | 集群设置查看与 diff | P0 | `cli/internal/cli/cluster.go` | 三视图合并正确，来源标注正确 |

### 16.4 M2 数据面（P0）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M2-1 | 查询构建：query_string、筛选、时间、排序、列 | P0 | `cli/internal/parse/search/*` | 与 `buildSearchBody` 对等 |
| M2-2 | DSL 模式与 stdin | P0 | `cli/internal/cli/search.go` | 原样透传，语法错误由 ES 返回 |
| M2-3 | 翻页与导出：search_after/scroll/PIT | P0 | `cli/internal/es/paginate.go` | 1000 条以上导出完整，无重复/遗漏 |
| M2-4 | 直方图 | P1 | `cli/internal/cli/search.go` | 与页面时间范围一致 |
| M2-5 | 文档 get/put/update/delete | P0 | `cli/internal/cli/doc.go` | 大整数 `_id` 无损 |
| M2-6 | 批量导入与部分失败 | P0 | `cli/internal/api/docs.go` | 失败明细与退出码 8 |
| M2-7 | 按查询删除 | P0 | `cli/internal/cli/doc.go` | `--dry-run` 与确认生效 |
| M2-8 | SQL 与 ES&#124;QL | P1 | `cli/internal/api/docs.go`、`cli/internal/cli/sql.go` | 7.10.2 上 SQL 可用，8.11+ 模拟 ES&#124;QL |
| M2-9 | 搜索历史与保存 | P1 | `cli/internal/state/search.go` | 跨进程可读，损坏可恢复 |

### 16.5 M3 写操作与安全（P1）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M3-1 | 确认机制、`--yes`、非交互退出码 9 | P0 | `cli/internal/cli/confirm.go` | testscript 覆盖三条路径 |
| M3-2 | `destructive_requires_name` 与通配符保护 | P0 | `cli/internal/cli/guard.go` | 设置 true 时通配删除被拒 |
| M3-3 | 索引创建/删除/开关/刷新/flush/清缓存/forcemerge | P1 | `cli/internal/cli/indices.go` | 在测试索引上全流程通过 |
| M3-4 | 索引设置、块、别名 | P1 | `cli/internal/api/indices.go` | 与页面 `writableSettingsBody` 一致 |
| M3-5 | 重建索引与克隆 | P1 | `cli/internal/api/indices.go` | 返回任务 ID，可跟踪到完成 |
| M3-6 | 集群设置写、重置、只读、重路由 | P1 | `cli/internal/cli/cluster.go` | 持久/临时语义正确 |
| M3-7 | 集群工具：水位、索引块、单节点副本、排水 | P1 | `cli/internal/cli/tools.go`、`parse/tools` | 容量校验、进度、拒绝路径均覆盖 |
| M3-8 | 快照仓库、快照、SLM | P1 | `cli/internal/cli/snapshots.go`、`parse/snapshots` | 创建/恢复/删除在测试仓库通过 |
| M3-9 | 用户、角色、角色映射 | P1 | `cli/internal/cli/security.go`、`parse/security` | 7.10.2 上 CRUD 通过，密码不回显 |
| M3-10 | 任务取消与投票排除 | P1 | `cli/internal/cli/tasks.go`、`cluster.go` | 取消后状态为 cancelled |
| M3-11 | 安全回归用例 | P0 | `cli/testdata/script/security_*.txtar` | 无明文泄漏，危险操作被拦截 |

### 16.6 M4 OS 监控（P0）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M4-1 | `/proc/stat`、`/proc/meminfo`、`loadavg`、`uptime` 解析 | P0 | `cli/internal/oscollect/{cpu,mem,system}.go` | 麒麟 V11 实机数值与 `top` 一致（误差 < 2%） |
| M4-2 | `/proc/diskstats`、`statfs`、`/proc/mounts` | P0 | `cli/internal/oscollect/disk.go` | 与 `iostat` 对照（若有）或手工计算一致 |
| M4-3 | `/proc/net/dev`、`/proc/net/snmp`、`sockstat` | P0 | `cli/internal/oscollect/net.go` | 速率与 `/proc/net/dev` 差分一致 |
| M4-4 | PSI 与降级 | P0 | `cli/internal/oscollect/pressure.go` | 4.19 内核不报错，标记不可用 |
| M4-5 | 进程 Top 与 FD | P1 | `cli/internal/oscollect/process.go` | 排序正确，权限不足标注 partial |
| M4-6 | cgroup v1/v2 | P1 | `cli/internal/oscollect/cgroup.go` | 容器内限制可见 |
| M4-7 | 采样器与速率计算 | P0 | `cli/internal/oscollect/sampler.go` | 回绕、抖动、warm-up 用例通过 |
| M4-8 | `os snapshot/watch/top/disk/net` | P0 | `cli/internal/cli/os.go` | 单机与多目标均可输出 table/ndjson |
| M4-9 | SSH 免 Agent 采集 | P0 | `cli/internal/ossh/*` | 对 192.168.23.36 采集成功，单次往返 |
| M4-10 | targets 配置与 `inventory` | P1 | `cli/internal/config/targets.go`、`cli/internal/cli/os.go` | 从 ES 发现 3 节点并标注可达性 |
| M4-11 | Agent 安装/服务/协议 | P1 | `cli/internal/agent/*`、`packaging/esctl-agent.service` | 麒麟 V11 上 systemd 启动，`/v1/snapshot` 可用 |
| M4-12 | 阈值与 `--fail-on` | P1 | `cli/internal/oscollect/thresholds.go` | 构造超阈值样本返回退出码 7 |
| M4-13 | 各发行版 `/proc` 夹具 | P0 | `cli/internal/oscollect/testdata/{ubuntu2204,kylin-v10,kylin-v11}` | 三份样本解析通过 |

### 16.7 M5 体验、分发与安装（P1）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M5-1 | `doctor` 诊断 | P1 | `cli/internal/cli/doctor.go` | 覆盖 DNS/TCP/TLS/认证/代理/SSH |
| M5-2 | Shell 补全与 man 页 | P2 | `cli/internal/cli/completion.go` | bash/zsh/fish 补全可用 |
| M5-3 | `config export/import` | P1 | `cli/internal/config/backup.go` | 往返一致，默认不含密钥 |
| M5-4 | GoReleaser 与 nfpm 配置 | P1 | `cli/.goreleaser.yaml`、`cli/Makefile` | 本地生成 6 个制品 |
| M5-5 | 离线安装脚本与校验 | P1 | `cli/packaging/install.sh`、`checksums.txt` | 断网环境安装成功 |
| M5-6 | CI 工作流 | P1 | `.github/workflows/cli.yml` | PR 与 tag 均按预期运行 |
| M5-7 | 发布流水线接入 | P1 | `.github/workflows/release.yml` | tag 构建产出 CLI 制品 |
| M5-8 | 冒烟脚本与证据目录 | P1 | `scripts/cli/smoke.sh`、`evidence/` | 三环境证据齐全 |
| M5-9 | 文档：安装、快速开始、FAQ | P1 | `docs/cli/*` | 与实现一致，含命令示例 |
| M5-10 | `AGENTS.md` 增补 CLI 约定 | P2 | `AGENTS.md` | 说明 Go 目录、测试命令、边界 |

### 16.8 M6 兼容性加固与节点配置（P1）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M6-1 | ES 1.7/2.4/5.6/6.8/7.17/8.x/9.x 集成矩阵 | P0 | `cli/integration/*`、`compose.cli.yml` | 只读命令全绿，差异项有明确提示 |
| M6-2 | OpenSearch 2.x/3.x | P1 | 同上 | 基础与搜索可用，ES 独有功能提示 |
| M6-3 | serverless 门控 | P1 | `cli/internal/capabilities` | 不支持命令退出码 6 |
| M6-4 | 大响应与内存 | P1 | `cli/internal/es/paginate.go` | 50 MB 响应内存平稳 |
| M6-5 | 节点配置文件读写（SSH） | P2 | `cli/internal/cli/nodes.go`、`ossh/sftp.go` | diff、备份、脱敏、双确认齐全 |
| M6-6 | 审计日志与密钥泄漏扫描 | P1 | `cli/internal/state/audit.go`、`scripts/cli/leak_scan.sh` | 扫描零命中 |
| M6-7 | 配置迁移与 `schema_version` | P1 | `cli/internal/config/migrate.go` | 旧配置升级用例通过 |
| M6-8 | 性能基线 | P2 | `cli/testdata/perf/*` | 记录 1000 索引、百万文档基线 |

### 16.9 M7 TUI 与可选扩展（P2）

| ID | 任务 | 优先级 | 关联文件 | 完成定义 / 证据 |
|---|---|---|---|---|
| M7-1 | TUI 框架与全局刷新 | P2 | `cli/internal/tui/*` | 固定终端尺寸下快照测试通过 |
| M7-2 | 面板：Overview/Nodes/Indices/Shards/Tasks/OS | P2 | `cli/internal/tui/views/*` | 数据与同名命令一致 |
| M7-3 | TUI 中的只读守卫与确认 | P2 | `cli/internal/tui/actions.go` | 写操作必须确认 |
| M7-4 | `os report` | P2 | `cli/internal/cli/os.go` | 生成文本报告，含峰值与异常 |
| M7-5 | Prometheus exporter 增强 | P2 | `cli/internal/agent/metrics.go` | `/metrics` 可被 Prometheus 抓取 |
| M7-6 | macOS/Windows 产物 | P2 | `.goreleaser.yaml` | 冒烟通过（非发布阻断项） |
| M7-7 | `--lang` 多语言（可选） | P3 | `cli/internal/i18n/*` | 不阻塞主线 |

---

## 17. 风险登记

| 编号 | 风险 | 影响 | 概率 | 缓解措施 | 预警信号 |
|---|---|---|---|---|---|
| R-01 | Go 实现与 TS 逻辑漂移 | CLI 与页面结论不一致，用户困惑 | 中 | 黄金样本对等测试 + CI diff 校验 | 对等测试频繁失败 |
| R-02 | ES 1.x/2.x 容器在 CI 中无法启动 | 老版本兼容无法自动验证 | 中 | `seccomp=unconfined`、固定镜像、夜间任务；必要时降级为手工验证清单 | 容器启动失败日志 |
| R-03 | 麒麟环境无公开镜像 | 无法持续自动验证 | 高 | 静态二进制 + Ubuntu/openEuler 近似 + 交付环境实机证据 | 冒烟证据缺失 |
| R-04 | 客户机无 root，`/proc` 部分不可读 | OS 指标不完整 | 中 | 标注 `partial`，不失败；提供 `--strict` 选项 | 大量 partial 字段 |
| R-05 | SSH 采集被安全策略禁止 | OS 模式 B 不可用 | 中 | 提供 Agent 模式与本地模式；文档给出申请建议 | 连接被拒 |
| R-06 | 旧内核无 PSI | 压力指标缺失 | 高 | 用 load/iowait/pgsteal 替代并明确标注 | `pressure.available=false` |
| R-07 | 大集群全量导出超时/占内存 | 命令不可用 | 中 | 强制 `--limit`、流式、`search_after`/PIT | 内存曲线上升 |
| R-08 | 误删索引 | 数据丢失 | 低 | 通配符保护、确认、`destructive_requires_name`、审计 | 删除命令被拒日志 |
| R-09 | 凭据进入日志/脚本 | 安全事件 | 低 | 禁止 argv 明文、脱敏、泄漏扫描 | 扫描命中 |
| R-10 | 麒麟 kysec 阻止执行 | 无法运行 | 低 | 安装到 `/usr/local/bin`，提供授权指引 | 权限拒绝 |
| R-11 | 自签名证书导致连接失败 | 无法使用 | 中 | `--ca-cert`、`--insecure`、`doctor` 诊断 | TLS 握手错误 |
| R-12 | 版本门控遗漏 | 老版本报错难懂 | 中 | 能力矩阵 + 版本边界单测 + 集成矩阵 | 用户反馈“不支持”但无提示 |
| R-13 | 打包架构命名错误 | 麒麟无法安装 rpm | 低 | `nfpm` 模板校验 + 实机安装 | `rpm -ivh` 架构不匹配 |
| R-14 | 与现有桌面发布冲突 | 发布失败 | 低 | CLI 独立 job，失败不影响桌面制品 | Release 缺附件 |
| R-15 | TUI 范围膨胀 | 主线延期 | 中 | TUI 放 M7，P2；先保证脚本化输出 | 任务清单外需求 |

---

## 18. 验收标准

### 18.1 需求级验收

| 需求 | 验收方式 | 通过标准 |
|---|---|---|
| R1 集群管理 | 在 192.168.23.30 执行 `health/dashboard/attention/cluster settings/rest/tools` | 输出与 Elasticvue 页面结论一致，写操作在测试索引上成功 |
| R2 索引数据 CRUD 与配置 | 创建 `esctl-test-*` 索引，写入/查询/更新/删除文档，修改设置与块 | 全流程成功，清理后无残留 |
| R3 任务管理 | 触发 reindex 任务，`tasks list/watch/cancel` | 能看到进度并成功取消 |
| R4 服务配置 | `cluster settings get/set/reset`、`nodes settings` | 动态设置生效并可回滚；静态配置正确展示 |
| R5 节点健康 | `nodes list/stats/disk/top` | 三节点 CPU/堆/磁盘/分片与 `_cat/nodes` 一致 |
| R6 OS 监控 | 对 192.168.23.30/36/39 执行 `os snapshot/watch`，并在非 ES 机器验证 | 指标完整，不依赖 ES 与 sysstat |
| R7 功能对等 | 逐条执行附录 B 的命令 | 全部有输出且语义正确 |

### 18.2 工程级验收

- [ ] `make cli_lint`、`make cli_test`、`make cli_build_all`、`make cli_package` 全部通过。
- [ ] 对等测试与黄金样本在 CI 中双向校验，`git diff` 为空。
- [ ] `linux/amd64`、`linux/arm64` 产物 `file` 显示静态链接，`ldd` 显示非动态可执行。
- [ ] Ubuntu 22.04、麒麟 V10 SP3、麒麟 V11 冒烟证据归档到 `evidence/`。
- [ ] 断网环境从 tar.gz 安装并成功执行 `esctl health`。
- [ ] 凭据泄漏扫描零命中。
- [ ] 破坏性操作在非交互模式下返回 9，`--yes` 后按预期执行。
- [ ] 版本矩阵集成测试通过，老版本不支持项返回 6 且有清晰提示。
- [ ] `esctl doctor` 能定位 DNS、TCP、TLS、认证、代理、SSH 六类问题。
- [ ] 文档中的每条示例命令都可直接执行（在测试集群上）。

### 18.3 交付物清单

| 交付物 | 路径 |
|---|---|
| 实现方案（本文） | `docs/cli/implementation-plan.md` |
| 命令速查 | `docs/cli/cheatsheet.md` |
| 安装与部署指南 | `docs/cli/install.md` |
| 版本兼容说明 | `docs/cli/compatibility.md` |
| OS 监控指南 | `docs/cli/os-monitoring.md` |
| 故障排查 | `docs/cli/troubleshooting.md` |
| 源码 | `cli/` |
| CI | `.github/workflows/cli.yml` |
| 冒烟证据 | `evidence/<env>/<arch>/` |

---

## 19. 附录

### 19.1 命令速查

```bash
# 连接
esctl config cluster add prod --uri https://192.168.23.30:9200 --auth basic --username elastic
esctl config cluster test prod
esctl capabilities

# 集群与节点
esctl health
esctl dashboard
esctl attention --fail-on critical
esctl cluster settings get --defaults
esctl cluster settings get cluster.routing.allocation.enable
esctl cluster settings get --search watermark
esctl cluster settings get --fuzzy alloc.enable
esctl cluster settings diff
esctl nodes list
esctl nodes disk --watermarks
esctl nodes top --by heap

# 索引与数据
esctl indices list --pattern 'logs-*'
esctl indices get logs-2026-12-29
esctl doc get logs-2026-12-29 42
esctl search 'level:error' --index 'logs-*' --columns @timestamp,level,message
esctl search --index 'logs-*' --all --limit 100000 -o ndjson --out logs.ndjson
esctl sql 'SELECT level, COUNT(*) FROM "logs-*" GROUP BY level'

# 任务与分片
esctl tasks list --long-running
esctl tasks cancel 'kve-v11-30:12345' --yes
esctl shards problems
esctl shards recovery

# 快照与安全
esctl snapshots repo list
esctl snapshots create backup snap-2026-12-29 --indices 'logs-*'
esctl security user list
esctl security whoami

# OS 监控
esctl os snapshot
esctl os watch --interval 2s --count 10 -o ndjson
esctl os snapshot --target ssh://root@192.168.23.36
esctl os agent install --target ssh://root@192.168.23.36
esctl os inventory --from-cluster

# 受限网络
esctl --cluster prod --ssh-tunnel ops@10.0.0.5:22 --remote 127.0.0.1:9200 health
esctl --proxy socks5://127.0.0.1:1080 health
esctl rest GET /_cluster/health --curl
```

### 19.2 Elasticvue 能力与 ES API 对照

| 能力域 | Elasticvue 实现 | CLI 命令 | 主要 API |
|---|---|---|---|
| 首页 | `HomePage` + `homeDashboard` + `homeAttention` | `health/dashboard/attention` | `_cluster/health`, `_cluster/stats`, `_nodes/stats`, `_cat/indices` |
| 节点 | `ClusterNodes` + `nodes` | `nodes *` | `_cat/nodes`, `_nodes`, `_nodes/stats`, `_cat/allocation` |
| 索引 | `ClusterIndices` + `indices` | `indices *` | `_cat/indices`, `_settings`, `_alias`, `_stats`, `_mapping` |
| 模板 | `IndexTemplates` | `templates *` | `_template`, `_index_template`, `_component_template` |
| 分片 | `IndexShards` + `shards` | `shards *` | `_cat/shards`, `_cluster/reroute` |
| 恢复 | `ShardRecovery` | `shards recovery` | `_recovery` |
| 任务 | `ClusterTasks` + `tasks` | `tasks *` | `_tasks` |
| 搜索 | `SearchDocuments` + `search/*` | `search`, `doc`, `sql`, `esql` | `_search`, `_field_caps`, `_sql`, `_query`, `_bulk` |
| REST | `RestQuery` + `rest` | `rest *` | 任意 |
| 快照 | `SnapshotRepositories` + `snapshots` | `snapshots *` | `_snapshot`, `_slm` |
| 用户/角色 | `ClusterUsers` + `ClusterRoles` | `security *` | `_security/*` |
| 工具 | `ClusterTools` + `clusterTools` | `tools *`, `cluster settings` | `_cluster/settings`, `_cluster/reroute`, `_cluster/allocation/explain` |
| 集群管理 | `ClustersPage` + `connection` | `config cluster *` | 本地状态 + `GET /` |
| 应用设置 | `GlobalSettings` + stores | `config set/get` | 本地状态 |
| OS 监控 | 无 | `os *` | `/proc`, `/sys`, `statfs`, cgroup |

### 19.3 配置示例

见 12.2。最小可用配置:

```yaml
schema_version: 1
current: prod
clusters:
  - name: prod
    uri: http://192.168.23.30:9200
    auth:
      type: none
```

### 19.4 输出示例

```text
$ esctl nodes list
NAME         IP             ROLES        MASTER  CPU%  HEAP%  DISK%  SHARDS  VERSION
kve-v11-30   192.168.23.30  cdhilmrstw   *       3     42     28.4   2       7.10.2
kve-v11-36   192.168.23.36  cdhilmrstw   -       0     34     19.1   1       7.10.2
kve-v11-39   192.168.23.39  cdhilmrstw   -       0     22     20.5   1       7.10.2
```

```text
$ esctl attention
CRITICAL  none
WARNING   disk-watermark-high  kve-v11-39  disk 91.2% >= 90%
INFO      shard-skew           max/avg 1.8, gap 6
```

```json
{
  "cluster": "es-cluster",
  "status": "green",
  "findings": [],
  "checkedAt": "2026-12-29T10:34:00Z"
}
```

### 19.5 术语

| 术语 | 含义 |
|---|---|
| profile | 一组集群连接配置（URI、认证、TLS、代理、隧道） |
| target | 一个 OS 监控目标（本地或 SSH 主机） |
| 能力 / capability | 由版本、发行版、serverless 决定的功能可用性 |
| 黄金样本 | 由 TS 侧生成的期望输出，用于 Go 侧对等校验 |
| 免 Agent 采集 | 通过 SSH 一次性读取 `/proc`，不在目标机安装任何东西 |
| 部分失败 | 批量或分块操作中部分成功，退出码 8 |

---

## 20. 后续演进（非本期承诺）

| 方向 | 说明 |
|---|---|
| 多集群聚合 | `--clusters a,b` 横向汇总，需先定义一致性语义 |
| 告警规则引擎 | 本地规则文件 + `--fail-on`，不引入服务端 |
| OpenSearch ISM | 仅提示，不实现，遵循项目策略 |
| 插件式输出 | 自定义模板（Go text/template） |
| 与 Web 端备份互通 | 提供 IndexedDB 导出解析器（需先定义格式） |
| 中文界面 | `--lang zh`，不影响脚本输出契约 |

