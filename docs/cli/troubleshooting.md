# esctl 故障排查

## 先运行 doctor

```bash
esctl doctor
```

它会依次检查配置文件, 集群配置, URI, DNS, TCP, TLS, HTTP, 版本和 SSH 目标的连通性, 并给出失败原因.

## 无法连接

| 现象 | 原因 | 处理 |
|---|---|---|
| `cannot resolve host` | DNS 不可用或主机名错误 | 改用 IP, 检查 `/etc/resolv.conf` |
| `connection refused` | 端口未监听或被防火墙拒绝 | 在服务器上执行 `curl http://127.0.0.1:9200` |
| `connection timed out` | 网络策略拦截 | 使用 SSH 隧道, 见下文 |
| `tls handshake failed` | 证书不受信任或协议不匹配 | 使用 `--ca-cert` 指定 CA, 或临时 `--insecure` |
| `server certificate` | 证书主机名不匹配 | 配置 `tls.server_name`, 或使用正确域名 |

只开放 SSH 的客户环境:

```bash
ssh -N -L 9200:127.0.0.1:9200 root@192.168.23.30
esctl config cluster add tunnel --uri http://127.0.0.1:9200 --set-current
```

也可以在配置里声明隧道, `esctl` 会自行建立:

```yaml
clusters:
  - name: tunneled
    uri: http://127.0.0.1:9200
    ssh_tunnel:
      host: root@192.168.23.30
      remote: 127.0.0.1:9200
```

## 认证失败

```bash
esctl config cluster list
ESCTL_PASSWORD='***' esctl health
```

| 现象 | 说明 |
|---|---|
| 401 | 用户名密码或 api key 错误 |
| 403 | 用户权限不足, 需要对应 index 或 cluster 权限 |
| `api key authentication requires an api key` | 使用 `ESCTL_API_KEY` 或 `--api-key-stdin` |

密码不要写在命令行参数里, 使用环境变量或 stdin:

```bash
printf '%s' "$PASSWORD" | esctl --password-stdin health
```

## 版本不支持

```bash
esctl capabilities
```

返回退出码 6 表示当前集群缺少该 API. 例如 serverless 不支持节点统计, 索引开关和 force merge. 使用 `esctl capabilities` 查看具体能力.

## 响应过大

```bash
esctl search --index 'logs-*' --all --limit 1000 -o ndjson
esctl --max-response-size 1073741824 nodes stats
```

默认上限 512 MB, 超过会报 `response_too_large`. 优先使用 `--limit`, `--fields`, `--filter` 缩小范围.

## 请求被限流

`429` 与 `503` 会自动重试, 默认重试 2 次. 可以调整:

```bash
esctl --max-retries 5 --timeout 60s health
```

## 配置文件权限

配置文件必须只有属主可读写:

```bash
chmod 600 ~/.config/esctl/config.yaml
chmod 700 ~/.config/esctl
```

否则会返回退出码 10.

## SSH 采集失败

| 现象 | 处理 |
|---|---|
| `host key verification failed` | `ssh-keyscan host >> ~/.ssh/known_hosts`, 或临时 `--ssh-insecure` |
| `ssh authentication failed` | 检查 `--identity`, ssh-agent, 或目标用户 authorized_keys |
| `remote collection returned no data` | 目标主机缺少 `/proc`, 或 shell 不是 POSIX sh |
| 进程列表为空 | SSH 模式不采集进程, 使用 `esctl os agent serve` 后通过 agent 采集 |

```bash
esctl os snapshot --target ssh://root@192.168.23.36 --identity ~/.ssh/id_ed25519
esctl os inventory
```

## 部分成功

退出码 8 表示批量操作中有失败项. 例如 `doc bulk` 会输出失败条数, 以及每条失败的原因. 修正数据后可以只重跑失败部分.

## 需要确认

非交互环境执行删除, 关闭, reroute 等操作时必须加 `--yes`:

```bash
esctl indices delete logs-test --yes
```

否则返回退出码 9, 不会执行任何修改.

## 收集诊断信息

```bash
esctl version -o json
esctl doctor -o json
esctl capabilities -o json
esctl --verbose health 2> debug.log
```

`--verbose` 只输出请求方法, 路径和状态码, 不包含凭据.
