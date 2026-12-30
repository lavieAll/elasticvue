# esctl 快速开始

> 所有命令都可以加 `-o json`, `-o yaml`, `-o ndjson`, `-o csv`, `-o tsv`, 默认在终端输出表格, 管道输出 json.

## 1. 添加集群

```bash
esctl config cluster add prod --uri https://es.example.com:9200 --auth-type basic --username elastic --set-current
read -r -s ESCTL_PASSWORD && export ESCTL_PASSWORD
esctl config cluster test
```

无认证集群:

```bash
esctl config cluster add local --uri http://192.168.23.30:9200 --set-current
```

查看配置:

```bash
esctl config cluster list
esctl config get
```

## 2. 健康与概览

```bash
esctl health
esctl health --wait-for green --wait-timeout 120s
esctl dashboard
esctl dashboard --watch 5s
esctl attention
esctl attention --fail-on critical
```

`attention` 会把问题按 `critical`, `warning`, `info` 排序, 覆盖未分配分片, 索引写块, 磁盘水位, 分配开关, 待处理任务, 文件描述符, 版本不一致, 线程池拒绝等.

## 3. 节点

```bash
esctl nodes list
esctl nodes list --attributes
esctl nodes watch
esctl nodes watch kve-v11-36 --count 5 --interval 2s
esctl nodes list --watch 5s
esctl nodes get kve-v11-30
esctl nodes stats kve-v11-30 --metrics jvm,fs,os
esctl nodes settings
esctl nodes attributes
esctl nodes roles
esctl nodes disk
esctl nodes top --by heap
```

## 4. 索引

```bash
esctl indices list
esctl indices list --hidden
esctl indices get logs-2026.12.29
esctl indices mappings get logs-2026.12.29
esctl indices fields logs-2026.12.29 --field message
esctl indices stats logs-2026.12.29
esctl indices aliases list
```

写操作, 默认需要确认, 非交互环境必须显式 `--yes`:

```bash
esctl indices create logs-test --shards 1 --replicas 0
esctl indices block set logs-test --kind read_only --yes
esctl indices block unset logs-test --kind read_only --yes
esctl indices refresh logs-test
esctl indices forcemerge logs-test --max-segments 1 --yes
esctl indices delete logs-test --yes
```

## 5. 搜索

```bash
esctl search --index 'logs-*' --query 'error'
esctl search --index 'logs-*' --filter 'status=active' --filter 'latency>=500' --sort '@timestamp:desc'
esctl search --index 'logs-*' --time-field @timestamp --from 'now-1h' --to now
esctl search --index 'logs-*' --columns '@timestamp,message,status' --size 50
esctl search --index 'logs-*' --dsl query.json
esctl search --index 'logs-*' --all --limit 5000 -o ndjson > logs.ndjson
esctl search histogram --index 'logs-*' --field @timestamp --interval 1h --time-field @timestamp --from 'now-24h' --to now
```

`--filter` 支持 `=`, `!=`, `>`, `>=`, `<`, `<=`, `field:exists`, 前缀 `!` 表示取反.

## 6. 文档

```bash
esctl doc get logs-2026.12.29 42
echo '{"message":"hello","count":1}' | esctl doc put logs-2026.12.29 42 --file -
echo '{"count":2}' | esctl doc update logs-2026.12.29 42 --file -
esctl doc delete logs-2026.12.29 42 --yes
esctl doc bulk --file data.ndjson --batch 500
esctl doc delete-by-query 'logs-*' --query '{"range":{"@timestamp":{"lt":"now-30d"}}}' --yes
```

## 7. 任务, 分片, REST

```bash
esctl tasks list
esctl tasks list --long-running
esctl tasks watch
esctl tasks get <task_id>
esctl tasks cancel <task_id> --yes

esctl shards list
esctl shards problems
esctl shards recovery --watch 2s

esctl rest GET _cluster/health
esctl rest POST _search --body '{"query":{"match_all":{}},"size":1}'
esctl rest GET _cat/indices --param v=true --param h=index,docs.count
esctl rest GET _cluster/health --curl
```

## 8. 集群设置与工具

```bash
esctl cluster settings get --defaults --flat
esctl cluster settings get cluster.routing.allocation.enable
esctl cluster settings get --search watermark
esctl cluster settings get --fuzzy alloc.enable
esctl cluster settings diff
esctl cluster settings set cluster.routing.allocation.enable=all --yes
esctl cluster settings reset cluster.routing.allocation.enable --yes
esctl cluster read-only on --yes
esctl cluster reroute --move logs:0:node-a:node-b --dry-run
esctl cluster voting-exclusions list
esctl tools watermarks show
esctl tools allocation-explain --index logs --shard 0 --primary
esctl tools retry-failed --yes
esctl tools single-node-replicas --apply
```

`get` 传入 key 时只显示该配置及其生效值、来源和三个视图; `--search` 按 key 子串匹配, `--fuzzy` 按字符顺序松散匹配。单个 key 与搜索都会自动包含默认值, 搜索结果始终输出过滤后的设置, 不会返回全量。

## 9. 快照与安全

```bash
esctl snapshots repo list
esctl snapshots repo create backup --type fs --settings repo.json
esctl snapshots list --repository backup
esctl snapshots create snap-2026-12-29 --repository backup
esctl snapshots status --repository backup
esctl snapshots restore snap-2026-12-29 --repository backup --yes
esctl snapshots policy list

esctl security whoami
esctl security user list
esctl security role list
esctl security role-mapping list
```

## 10. 操作系统监控

不依赖 Elasticsearch, 可以监控任意 Linux 主机.

```bash
esctl os snapshot
esctl os watch --interval 2s
esctl os top --by cpu --limit 10
esctl os disk
esctl os net
esctl os process --pattern java

esctl os snapshot --target ssh://root@192.168.23.36
esctl os watch --target ssh://root@192.168.23.36 --count 5 --interval 2s
esctl os snapshot --target ssh://root@192.168.23.36 --identity ~/.ssh/id_ed25519
esctl os snapshot --target ssh://root@192.168.23.36 --jump root@bastion
```

目标也可以写入配置:

```bash
esctl config targets add node36 --ssh root@192.168.23.36 --identity ~/.ssh/id_ed25519
esctl os snapshot --target node36
esctl os inventory --from-cluster
```

阈值在配置文件中:

```yaml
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

```bash
esctl os watch --fail-on critical
```

## 11. 输出与脚本化

```bash
esctl nodes list -o json
esctl nodes list -o table --fields name,cpu,heap
esctl nodes list -o json --jq '.nodes[] | {name, heapPercent}'
esctl indices list -o ndjson > indices.ndjson
esctl indices list -o csv > indices.csv
```

退出码:

| 退出码 | 含义 |
|---|---|
| 0 | 成功 |
| 1 | 内部错误 |
| 2 | 参数错误 |
| 3 | 网络错误 |
| 4 | 认证或权限错误 |
| 5 | 资源不存在 |
| 6 | 当前集群或版本不支持 |
| 7 | 健康检查未通过 |
| 8 | 部分成功 |
| 9 | 需要确认, 加 `--yes` |
| 10 | 配置错误 |

## 12. 能力矩阵

```bash
esctl capabilities
```

`esctl` 支持 Elasticsearch 1 到 9, OpenSearch 1 到 3 和 serverless. 不适合当前集群的命令会返回退出码 6, 并提示所需版本.
