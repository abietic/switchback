# Codex relay 的两次 Worker 中断对照

2026-12-25，[`2cfa9fe`](https://github.com/abietic/switchback/commit/2cfa9fef848bb7e402e3788b49d6b22b33dc1540) 在隔离 Lima 中通过了已结算交付的冷恢复，**执行中的 Turn 未能自动恢复**。两轮都使用本地假上游和实际 Codex Worker，真实模型调用均为零。未覆盖原生订阅。

| 验收项 | 已交付，Run 与 Turn 已结算 | 工具写入后，Turn 尚未结算 |
| --- | --- | --- |
| Session、Task、当前 WorkerRun | 身份不变，`delivered@6` | 身份不变，Task 从 `running@3` 到 `waiting_user@4` |
| 恢复事件 | `container_exit`，`recovered`，尝试 1 次 | `heartbeat_unhealthy`，`exhausted`，尝试 0 次 |
| Runtime generation | `1 → 2`，旧通道返回 `stale_runtime` | 保持 `1`，没有新 Worker |
| ACP | 原 AgentSession 恢复一次 | 只见一次 prompt，无 resume，Turn 变为 `failed` |
| 工具或上游重复 | 两轮交付共收到 4 次响应，恢复后无新增请求。两版补丁及 Argus 回执一致 | 假上游收到 2 次请求，故障后无新增。工具执行标记仅 1 条。成功续跑后的幂等性未测 |
| 连续性配额 | `1/10`，revision 2 | `1/10`，revision 2 |
| 切回普通 Backend 并再重启 | 通过，两次均接回第二代 Worker，心跳从 3 到 5 再到 7 | 未进入此阶段 |

## 为什么检测到了故障，却没有替换

活跃组使用 Linux ARM64、PostgreSQL migration `000032`、Codex `0.144.1` 和 codex-acp `1.1.2`。工具已经写入文件并跑完测试，假上游暂缓最终答复。此时 Task、Run 为 `running`，Turn 为 `consumed`。终止该测试 Worker，再用同镜像为原 Session 启动恢复 Backend。

约 106 秒内采样 9 次。第 91 秒的样本已出现恢复事件。库中记录 `runtime_fencing_failed`，Session、Task、Run 均为 `waiting_user`，Turn 终止原因为 `runtime_recovery_failed`。没有执行 Accept、返工或重试。

在这一版本，[`checkRelayOwner`](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/internal/localproduct/runtime_recovery.go) 只允许指定会话中已经结算的手动交付。活跃 Run 或 Turn 在隔离旧实例之前就被拒绝。[`RuntimeRecoveryCoordinator.Reconcile`](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/internal/workerruntime/application/runtime_recovery_coordinator.go) 随即终止恢复。因此本轮观察到的单次写入不能证明续跑安全。

这是两次运行的公开摘要。原始采样、日志与身份记录保留在私有验收目录。验收资源已回收。当前操作条件见[恢复手册](../architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)。
