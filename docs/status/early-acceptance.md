# 早期验收记录

这些结果对应 2026 年当时的代码和环境。复测当前版本请用[验证流程](../contributing/verification.md)。后续的[单任务正式首报](first-report-acceptance-2026-11-23.md)和[故障恢复](codex-recovery-2026-12-25.md)各有独立的部署和验收范围。

## 7 月的工作台和模型调用

| 日期与环境 | 实测结果 | 当时未覆盖的范围 |
| --- | --- | --- |
| 7 月 27 日，本地 Compose 新卷 | 冷构建和重启通过，9 个常驻服务启动，迁移 `000001` 至 `000018` 完成。`make verify`、54 项 Web 测试、Demo 构建和 lint、两组 Python 回调测试（25 和 23 项）、容器实验的非端到端测试及源码导航检查通过 | 未调用外部模型。单 Runtime 恢复开关关闭，实施清单完成 43/58。Web IDE 与 SessionProcess 当时完成 0/35 |
| 7 月 29 日，生产 Web 与本地 Compose | 首页读模型、创建对话、绑定 Workspace、四个页面的桌面与移动布局和明暗主题通过。旧模型入口返回 HTTP 400，澄清前停止 | 该次没有创建 Task，无法判断后续交付 |
| 7 月 29 日，Kimi Code revision 1 | 使用 `kimi-code-assistant-openai-v1` 完成真实交付，无备用路由 | 未验证下一版的严格结构化输出 |
| 7 月 30 日，revision 2 | 保持 `temperature=1`，加上严格 JSON Schema。确认后只建一单。同一 Task 的初次执行、直接对话、返工以及终态后独立对话分别产生 4 组 Run 和 Turn。8 份产物均可读，任务最终为 `completed`、revision 9 | 后续加强了浏览器命令回执、批量快照对账和副本结算，这次结果不覆盖新约束 |

**禁用自动重试后的对照。** 第一次调用以 `model_policy_conflict` 失败，只尝试一次，未发布验收摘要。沿请求链路复现了模型可见 ContextPack 缺少顶层 `policy_revision`，无法据此认定它是供应商拒绝的唯一原因。修复后，服务端将同一版本写入 ContextPack 和 ModelRequest，发送前核对一致性。新对话的一次真实复测通过。

随后对 `event.v2`、命令回执和迁移 `000022` 做了离线验证。PG16 覆盖了写入与迁移分别先取得锁的情形。数据库已有 v2 事件时回滚会拒绝执行。这轮没有重跑真实供应商验收。核对当前流程见[交付验收](../architecture/m1-worker-delivery-manual-acceptance.md)。

## 11 月的运行时容量与首启

[问题表](runtime-issues.tsv)保留 RUN-001 至 RUN-053 的问题、处理和验证边界。一个编号可以涉及多次运行，同一次运行也能暴露多个问题。下表按检查顺序说明各层需要什么证据。

| 阶段 | 当时取得的证据 | 仍待确认 |
| --- | --- | --- |
| G0 控制器与 G1 候选校验 | RUN-049 暴露提前建目录的问题。调整后校验通过，随后 RUN-051 停在读取回执。排除读取会改变的 `atime` 后，9 项离线回归通过 | 修改后的控制器与新候选未完成同一轮实跑 |
| G2 归属与 G3 保存 | 曾核对进程归属，停止 Engine 并在不覆盖原文件的条件下保存状态。约 4.84 GB、111,631 个节点的离线演练通过 | 离线演练使用模拟的虚拟机行为。部分现场窗口的收尾效果未知 |
| G4 Engine 与网络 | 一次现场观察到 containerd 和 Engine 就绪。读取进程文件描述符时遇到 `ENOENT`，中断网络核验 | 默认桥地址分配及进程归属修订后的整体验收未完成 |
| G5 容量资格与 Core | macOS 原生 PostgreSQL 17.10 的 43 项顶层测试和 88 项子测试通过。RUN-052 修正了 Go 和 Python 所检查的文件集合。新候选完成构建与校验 | 未取得该候选在 Linux 上的完整采样、签名容量、数据库预留与首次启动证据 |
| G6 Worker 与 G7 页面验收 | 明确了预留、按容器 ID 验配额、再次鉴权、单次启动和 ACP 连通的顺序 | 本轮未证明整条链路及同一 Task 的正式报告、发起人接受、刷新后状态和观测关联 |

11 月 5 日的[主线提交](https://github.com/abietic/switchback/commit/53f767437042314aafb0b6683d030f272737a38f)通过[六项 CI 检查](https://github.com/abietic/switchback/actions/runs/42055615324)。容量集成另见 [PR #1](https://github.com/abietic/switchback/pull/1)。当时该分支五个包的测试结果为 622 项通过、34 项失败、0 项跳过，后续 Turn、返工、续作和恢复仍可能被拒绝。11 月 6 日的[实跑记录](https://github.com/abietic/switchback/issues/3#issuecomment-6675681504)也停在完整验收之前。11 月 23 日在独立环境完成的首报只覆盖一项任务。
