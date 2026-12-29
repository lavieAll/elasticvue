# M4 OS 监控清单

> 优先级: P0
>
> 目标: 提供完全不依赖 Elasticsearch 的 Linux 主机监控，覆盖本地、SSH 免 Agent、Agent 三种模式。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 7 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [x] | M4-1 | `/proc/stat`、`meminfo`、`loadavg`、`uptime`、`os-release` 解析 | P0 | `cli/internal/oscollect/cpu.go`、`mem.go` | 三发行版夹具解析出主机名、系统名、核数、内存、负载 | `go test ./internal/oscollect -run Fixtures` 通过；实机 `os snapshot` 输出 Kylin V11 数据 |
| [x] | M4-2 | `/proc/diskstats`、`statfs`、`/proc/mounts` | P0 | `cli/internal/oscollect/disk.go` | 设备吞吐、IO 利用率、分区容量正确 | `os disk`、`os disk --filesystems` 输出设备与挂载点容量 |
| [x] | M4-3 | `/proc/net/dev`、`snmp`、`sockstat` | P0 | `cli/internal/oscollect/disk.go` | 速率与两次采样差分一致 | `os watch --count 2` 第二帧输出 rx/tx 速率；`os net` 输出累计流量与 TCP 连接数 |
| [x] | M4-4 | PSI 与降级 | P0 | `cli/internal/oscollect/mem.go`、`disk.go` | 无 `/proc/pressure` 时不报错，标记不可用 | Kylin V10 夹具无 pressure 文件，`pressure.available=false`，解析仍成功 |
| [x] | M4-5 | 进程 Top 与 FD | P1 | `cli/internal/oscollect/process.go` | 排序正确，权限不足标注 partial | `os top --limit 3` 按 CPU 排序并输出 fds；非 root 的 partial 分支未实机验证 |
| [ ] | M4-6 | cgroup v1/v2 | P1 | `cli/internal/oscollect/process.go` | 容器内限制可见 | 解析代码已实现，缺少自动化用例与容器环境验证 |
| [x] | M4-7 | 采样器与速率计算 | P0 | `cli/internal/oscollect/sampler.go` | warm-up 丢弃首次采样，回绕与抖动用例通过 | `go test ./internal/oscollect -run SampleRates` 通过，第二帧速率大于 0 |
| [x] | M4-8 | `os snapshot/watch/top/disk/net/process/inventory` | P0 | `cli/internal/cli/os.go` | 单机与多目标均可输出 table/ndjson | 本地与 SSH 目标均输出 table；`os inventory --from-cluster` 列出三节点 |
| [x] | M4-9 | SSH 免 Agent 采集 | P0 | `cli/internal/ossh/client.go`、`collect.go` | 单次往返采集，主机密钥严格校验 | `os snapshot --target ssh://root@192.168.23.36` 严格 known_hosts 成功；`--ssh-insecure` 亦可用 |
| [x] | M4-10 | targets 配置与 `inventory` | P1 | `cli/internal/cli/config.go`、`cli/internal/cli/os.go` | 从 ES `_cat/nodes` 发现节点并标注可达性 | `config targets add node36 --ssh ...` 后 `os snapshot --target node36` 成功；`inventory --from-cluster` 三节点 reachable |
| [x] | M4-11 | Agent 安装/服务/协议 | P1 | `cli/internal/agent/server.go`、`cli/internal/cli/os.go` | `/v1/snapshot` 可读，默认只监听回环 | `os agent serve` 后 `agent status`、`agent collect`、`os snapshot --target http://127.0.0.1:19977` 通过；`agent install --unit-dir ... --apply --yes` 写出 unit |
| [x] | M4-12 | 阈值与 `--fail-on` | P1 | `cli/internal/oscollect/thresholds.go`、`cli/internal/cli/os.go` | 超阈值返回退出码 7 | 临时配置 cpu_crit=2 后 `os watch --count 1 --fail-on critical` 退出 7 |
| [x] | M4-13 | 各发行版 `/proc` 夹具 | P0 | `cli/internal/oscollect/testdata/{ubuntu2204,kylin-v10,kylin-v11}.json` | 三份样本解析通过 | `go test ./internal/oscollect` 全部通过 |

## 输出与可用性

- [x] 默认 2 秒采样间隔，watch 支持 `--count` 与 `--interval`
- [x] CPU、内存、磁盘、网络速率均为差分值，首帧标记 `warmup`
- [ ] 非 root 用户读取受限字段时输出 `partial: true`（代码路径存在，未在受限用户下实机验证）
- [x] `--fail-on warning/critical` 映射到退出码 7

## 备注

- SSH 采集脚本只使用 `cat`、`printf`、`stat`，兼容麒麟最小化安装。
- Agent 为可选增强，未安装时本地与 SSH 模式仍然可用。
- `/proc/pressure` 不存在时（麒麟 V10、部分容器）不视为错误。
- `os disk` 摘要使用 `PrimaryFilesystems`，已排除只读、tmpfs、iso9660、overlay，避免把挂载的 ISO 显示为 100%。
