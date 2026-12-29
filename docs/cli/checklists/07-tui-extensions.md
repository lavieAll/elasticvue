# M7 TUI 与可选扩展清单

> 优先级: P2
>
> 目标: 提供终端多面板视图与可选增强，不阻塞主线交付。
>
> 关联方案: [implementation-plan.md](../implementation-plan.md) 第 5.5、7.7、20 章

## 任务

| 完成 | ID | 任务 | 优先级 | 交付物 | 完成定义 (DoD) | 证据 |
|---|---|---|---|---|---|---|
| [ ] | M7-1 | TUI 框架与全局刷新 | P2 | `cli/internal/tui/app.go` | 固定终端尺寸下快照测试通过 | 未实现 |
| [ ] | M7-2 | 面板: Overview/Nodes/Indices/Shards/Tasks/OS | P2 | `cli/internal/tui/views/*` | 数据与同名命令一致 | 未实现 |
| [ ] | M7-3 | TUI 中的只读守卫与确认 | P2 | `cli/internal/tui/actions.go` | 写操作必须确认 | 未实现 |
| [ ] | M7-4 | `os report` | P2 | `cli/internal/cli/os.go` | 生成文本报告，含峰值与异常 | 未实现 |
| [ ] | M7-5 | Prometheus exporter | P2 | `cli/internal/agent/metrics.go` | `/metrics` 可被抓取 | 未实现 |
| [ ] | M7-6 | macOS/Windows 产物 | P2 | `cli/Makefile` | 冒烟通过 | 未实现，非发布阻断项 |
| [ ] | M7-7 | `--lang` 多语言 | P3 | `cli/internal/i18n/*` | 不阻塞主线 | 未实现 |

## 说明

本期交付以脚本化输出为主线，TUI 与扩展功能按方案排期放在 M7，未开始实现。清单保持未勾选，便于后续迭代继承。
