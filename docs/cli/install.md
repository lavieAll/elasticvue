# esctl 安装

> `esctl` 是 Elasticvue 的命令行工具, 单文件静态二进制, 无运行时依赖, 不要求浏览器, 不要求开放 Elasticsearch 的 Web 端口.

## 支持的平台

| 架构 | 操作系统 | 状态 |
|---|---|---|
| x86_64 (amd64) | Ubuntu 22.04 | 支持 |
| x86_64 (amd64) | Kylin Linux Advanced Server V10 SP3 | 支持 |
| x86_64 (amd64) | Kylin Linux Advanced Server V11 (Swan25) | 支持 |
| aarch64 (arm64) | 同上 | 支持, 交叉编译产物 |

二进制使用 `CGO_ENABLED=0` 编译, 不依赖 glibc 版本, 可以在最小化安装的系统上运行.

## 从发布包安装

```bash
tar -xzf esctl-<version>-linux-amd64.tar.gz
cd esctl-<version>-linux-amd64
sudo ./install.sh --prefix /usr/local/bin
esctl version
```

`install.sh` 支持:

| 参数 | 说明 |
|---|---|
| `--prefix DIR` | 安装目录, 默认 `/usr/local/bin` |
| `--binary PATH` | 指定二进制路径 |
| `--checksum FILE` | 使用 sha256 文件校验 |

离线环境只需把 tar.gz 复制到目标机器, 不需要访问外网.

## 手工安装

```bash
sudo install -m 0755 esctl /usr/local/bin/esctl
esctl version -o json
```

## 从源码构建

需要 Go 1.21 或更新版本. 项目位于 `cli/` 目录, 与前端代码互不影响.

```bash
cd cli
make build          # 当前架构
make build-all      # linux/amd64 与 linux/arm64
make test
make lint
```

网络受限时指定代理:

```bash
GOFLAGS=-mod=mod GOPROXY=https://goproxy.cn,direct make build-all
```

产物:

| 文件 | 说明 |
|---|---|
| `cli/bin/esctl` | 本地调试二进制 |
| `cli/dist/esctl-linux-amd64` | x86_64 静态二进制 |
| `cli/dist/esctl-linux-arm64` | aarch64 静态二进制 |

## 目录与文件

| 路径 | 用途 | 权限 |
|---|---|---|
| `~/.config/esctl/config.yaml` | 集群配置, 默认值, 阈值 | 0600 |
| `~/.local/state/esctl/` | 请求历史, 保存的查询, 审计日志 | 0700 |
| `~/.cache/esctl/` | 预留缓存目录 | 0700 |

`XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME` 会被遵循, 也可以用 `--config` 指定配置文件.

配置文件中出现 `${VAR}` 时会读取环境变量, 推荐把密码放在环境变量里:

```yaml
clusters:
  - name: prod
    uri: https://es.example.com:9200
    auth:
      type: basic
      username: elastic
      password: ${ESCTL_PROD_PASSWORD}
```

## 凭据来源

按优先级从高到低:

1. `--password-stdin` 与 `--api-key-stdin`
2. 环境变量 `ESCTL_PASSWORD`, `ESCTL_API_KEY`
3. AWS: `ESCTL_ACCESS_KEY`, `ESCTL_SECRET_KEY`
4. 配置文件中的值或 `${VAR}` 展开结果

`esctl` 不接受在命令行参数中直接传密码, 避免出现在进程列表和 shell 历史里.

## 可选 Agent

Agent 仅用于在被监控主机上常驻采集, 不安装也可以使用本地和 SSH 模式.

```bash
sudo install -m 0755 esctl /usr/local/bin/esctl
sudo esctl os agent install --apply
sudo systemctl daemon-reload
sudo systemctl enable --now esctl-agent
esctl os agent status
```

Agent 默认只监听 `127.0.0.1:9977`, 不对外暴露. 如果需要跨主机访问, 请自行加防火墙或反向代理并启用认证.

## 卸载

```bash
sudo rm -f /usr/local/bin/esctl
rm -rf ~/.config/esctl ~/.local/state/esctl
sudo systemctl disable --now esctl-agent
sudo rm -f /etc/systemd/system/esctl-agent.service
```
