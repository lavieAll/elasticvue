# M5 体验、分发与安装清单

> 优先级: P1
>
> 目标: 让 CLI 可交付给客户：诊断、补全、打包、离线安装、CI、文档。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 11、13、15、18.3 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [x] | M5-1 | `doctor` 诊断 | P1 | `cli/internal/cli/misc.go` | 覆盖 DNS/TCP/TLS/认证/代理/版本问题并给出修复建议 | `esctl doctor` 输出 config/profile/uri/dns/tcp/tls/http/version 八步，7.10.2 全 ok |
| [x] | M5-2 | Shell 补全 | P2 | `cli/internal/cli/misc.go` | bash/zsh/fish 补全可用 | `esctl completion bash` 输出 cobra 补全脚本 |
| [x] | M5-3 | `config export/import` | P1 | `cli/internal/config/backup.go`、`cli/internal/cli/config.go` | 往返一致，默认不含密钥 | `config export /tmp/esctl-export.yaml` 后在新 XDG 目录 `config import`，集群与 targets 均恢复 |
| [x] | M5-4 | 打包配置与 Makefile | P1 | `cli/Makefile` | `make build-all` 产出 amd64/arm64 静态二进制 | `make build-all` 产出 `dist/esctl-linux-amd64` 与 `dist/esctl-linux-arm64`，`file` 显示 statically linked |
| [x] | M5-5 | 离线安装脚本与校验 | P1 | `cli/packaging/install.sh` | 断网环境可安装到指定目录 | `packaging/install.sh --binary dist/esctl-linux-amd64 --prefix /tmp/esctl-install` 后版本命令可用 |
| [x] | M5-6 | CI 工作流 | P1 | `.github/workflows/cli.yml` | 按 `cli/**` 触发，执行 gofmt/vet/test/build | 工作流文件已创建，YAML 可解析；未在 GitHub 实际运行 |
| [ ] | M5-7 | 发布流水线接入 | P1 | `.github/workflows/release.yml` | tag 构建产出 CLI 制品 | 未改动现有发布流水线，避免影响桌面端签名与发布 |
| [x] | M5-8 | 冒烟脚本与证据目录 | P1 | `cli/scripts/cli/smoke.sh` | 本机可执行只读冒烟并输出结果 | `ESCTL_BINARY=./bin/esctl sh scripts/cli/smoke.sh --write` 全部命令通过 |
| [x] | M5-9 | 文档: 安装、快速开始、FAQ | P1 | `docs/cli/install.md`、`quickstart.md`、`troubleshooting.md` | 示例命令与实现一致 | 文档已按 `--help` 校对，覆盖 config/os/indices/search/rest 等命令 |
| [x] | M5-10 | `AGENTS.md` 增补 CLI 约定 | P2 | `AGENTS.md` | 说明 Go 目录、测试命令、边界 | 已新增 CLI 章节 |

## 打包与平台

- [x] `CGO_ENABLED=0` 交叉编译 linux/amd64 与 linux/arm64
- [x] 二进制版本信息通过 `-ldflags -X` 注入
- [x] tar.gz 包含二进制、LICENSE、install.sh、README
- [ ] deb/rpm 包（本地无 nfpm 与网络工具链，未产出）
- [ ] Ubuntu 22.04、麒麟 V10 SP3、麒麟 V11 三环境实机冒烟（当前仅在麒麟 V11 实机验证）
- [ ] arm64 实机冒烟（已交叉编译，无 arm64 机器）

## 备注

- 未接入 `release.yml`，因为该文件同时负责桌面端签名与制品上传，改动风险高于收益，留待维护者确认。
- `install.sh` 支持 `--prefix`、`--binary`、`--checksum`，默认安装到 `/usr/local/bin`。
- `make pack` 产出 `dist/esctl-<version>-linux-{amd64,arm64}.tar.gz`。
