# esctl 实施清单索引

> 配套方案: [implementation-plan.md](../implementation-plan.md)
>
> 使用方式: 每项任务有唯一 ID、优先级、交付物、完成定义 (DoD)。完成后把 `[ ]` 改为 `[x]`，并在"证据"列填写可复核的命令输出、文件路径或日期。未实现或未验证的项保持 `[ ]`，不允许提前勾选。

## 清单文件

| 文件 | 里程碑 | 范围 | 优先级 |
|---|---|---|---|
| [00-foundation.md](./00-foundation.md) | M0 | Go module、命令骨架、配置、HTTP 客户端、认证、输出、退出码 | P0 |
| [01-readonly-core.md](./01-readonly-core.md) | M1 | 版本探测、能力门控、集群/节点/索引/分片/任务/REST/模板只读命令 | P0 |
| [02-data-plane.md](./02-data-plane.md) | M2 | 搜索、DSL、翻页、直方图、文档 CRUD、批量、SQL、历史 | P0 |
| [03-write-security.md](./03-write-security.md) | M3 | 确认守卫、索引写操作、集群设置写、工具、快照、安全 | P1 |
| [04-os-monitoring.md](./04-os-monitoring.md) | M4 | `/proc` 采集、本地/SSH 目标、阈值、inventory、agent | P0 |
| [05-distribution.md](./05-distribution.md) | M5 | doctor、补全、打包、安装脚本、CI、文档 | P1 |
| [06-hardening.md](./06-hardening.md) | M6 | 版本矩阵、OpenSearch、serverless、大响应、节点配置、审计 | P1 |
| [07-tui-extensions.md](./07-tui-extensions.md) | M7 | TUI、报告、Prometheus、可选平台 | P2 |

## 状态总览

更新日期: 2026-12-29，基于测试集群 192.168.23.30/36/39 (Elasticsearch 7.10.2)。

| 里程碑 | 任务数 | 已完成 | 未完成 | 备注 |
|---|---|---|---|---|
| M0 基础设施 | 9 | 9 | 0 | 宿主机 Go 1.21 验证，`go test ./...` 全绿 |
| M1 只读核心 | 10 | 10 | 0 | 7.10.2 实机冒烟，attention 有已知偏差说明 |
| M2 数据面 | 9 | 9 | 0 | 1200 文档验证 scroll/search_after、bulk、SQL |
| M3 写操作与安全 | 11 | 8 | 3 | 快照 CRUD、安全用户、任务取消缺少测试环境 |
| M4 OS 监控 | 13 | 12 | 1 | 本地、SSH、Agent 均验证；cgroup 缺用例 |
| M5 分发与体验 | 10 | 9 | 1 | deb/rpm、三环境、arm64 实机受环境限制 |
| M6 兼容加固 | 8 | 6 | 2 | 节点配置读写、性能基线未做 |
| M7 TUI 与扩展 | 7 | 0 | 7 | 非本期范围 |
| 合计 | 77 | 63 | 14 | |

## 验证命令

```bash
cd cli
make lint
make test
make build-all
ESCTL_BINARY=./bin/esctl sh scripts/cli/smoke.sh --write
sh scripts/cli/leak_scan.sh
```

等价的手工命令:

```bash
cd cli
gofmt -l .
GOFLAGS=-mod=mod GOPROXY=https://goproxy.cn,direct go vet ./...
GOFLAGS=-mod=mod GOPROXY=https://goproxy.cn,direct go test ./...
```

## 约定

- 证据必须是可复现的命令或文件，不接受"已验证"这类无依据描述。
- 依赖环境不可用的任务（Docker、麒麟实机、arm64 机器）标注"环境受限"，保留 `[ ]` 并写明阻塞原因。
- 完成定义中的"与 Elasticvue 一致"指字段名、排序、阈值与 `src/helpers/` 中同名函数一致。
- 文档入口: [安装](../install.md), [快速开始](../quickstart.md), [故障排查](../troubleshooting.md)。
