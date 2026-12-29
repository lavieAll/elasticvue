# M0 基础设施与配置清单

> 优先级: P0
>
> 目标: 建立可编译、可测试、可配置、可安全认证的 CLI 骨架，为后续所有功能提供统一入口。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 3、4、5、9、12 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [x] | M0-1 | 初始化 Go module 与目录骨架 | P0 | `cli/go.mod`、`cli/cmd/esctl/main.go`、`cli/internal/**` | `go build ./...` 通过，目录与方案 4.6 一致 | `cd cli && go build ./...` 退出码 0 |
| [x] | M0-2 | cobra 根命令、全局参数、版本信息注入 | P0 | `cli/internal/cli/root.go`、`cli/internal/cli/misc.go`、`cli/Makefile` | `esctl version -o json` 输出 version/commit/date/go/arch | `esctl version -o json` 输出 7 个字段 |
| [x] | M0-3 | 配置加载、路径、权限校验、env 展开 | P0 | `cli/internal/config/config.go`、`migrate.go` | 单测覆盖 `${VAR}` 展开、0600/0700 校验、XDG 路径 | `go test ./internal/config` 通过 |
| [x] | M0-4 | HTTP 客户端: TLS、mTLS、代理、超时、重试、gzip | P0 | `cli/internal/es/client.go` | 假服务端测试 401/429/503/超时/重试，TLS 自定义 CA 与 insecure | `go test ./internal/es -run 'TLS|Retry|Timeout'` 通过 |
| [x] | M0-5 | 认证: Basic、API Key、AWS SigV4 | P0 | `cli/internal/es/auth.go`、`sigv4.go` | Basic/API Key 头正确，SigV4 使用 AWS 测试向量通过 | `go test ./internal/es -run 'Auth|SigV4'` 通过 |
| [x] | M0-6 | 输出渲染: table/json/yaml/ndjson/csv/tsv + `--jq` | P0 | `cli/internal/output/output.go` | 单测覆盖转义、大整数保真、jq 过滤 | `go test ./internal/output` 通过 |
| [x] | M0-7 | 错误模型与退出码 | P0 | `cli/internal/es/errors.go`、`cli/internal/output/output.go` | 退出码 0/1/2/3/4/5/6/7/8/9/10 映射有测试 | `go test ./internal/es -run Exit` 通过 |
| [x] | M0-8 | `config cluster add/list/use/edit/remove/test` | P0 | `cli/internal/cli/config.go` | 对 7.10.2 集群 `config cluster test` 成功；列表标记当前 | `esctl config cluster add local --uri http://192.168.23.30:9200 --set-current && esctl config cluster test` 输出 `es-cluster 7.10.2 ok` |
| [x] | M0-9 | `default_clusters.json` 导入 | P0 | `cli/internal/config/import.go` | 与 README 字段一一对应，支持 `secretStorage`、重名跳过与 `--overwrite` | `go test ./internal/config -run Import` 通过 |

## 验收补充

- [x] 全局参数 `-c/--cluster`、`-o/--output`、`--fields`、`--timeout`、`--no-color`、`--yes`、`--quiet`、`--verbose`、`--jq` 可用
- [x] 配置文件默认路径 `~/.config/esctl/config.yaml`，目录 0700、文件 0600
- [x] 凭据支持 `ESCTL_PASSWORD`、`ESCTL_API_KEY`、`ESCTL_ACCESS_KEY`、`ESCTL_SECRET_KEY` 与配置内 `${VAR}` 引用
- [x] 凭据可通过 `--password-stdin`、`--api-key-stdin` 读取，不接受 argv 明文密码
- [x] 配置写入使用临时文件 + rename 原子替换
- [x] `config export/import` 备份恢复，默认不含密钥（M5-3）

## 备注

- 配置文件权限校验：读取时若为 group/other 可读，返回退出码 10 并提示 `chmod 600`。
- 由于构建环境无 Docker，`make lint` 不适用，改用 `gofmt`、`go vet`。
- `go test ./...` 覆盖 util、clusterinfo、capabilities、output、es、config、parse、oscollect、state、cli 共 10 个包。
