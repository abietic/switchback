# Worker 的连接、替换与结算

## 一个断线信号可能对应两条路径

早期[容器实验](../architecture/m1-worker-runtime-spike-execution.md)把 Backend、Worker 和 ACP 子进程串起来。[迁移矩阵](../architecture/m1-worker-runtime-promotion-matrix.md)随后划分可沿用的机制和需要重写的部分。生产装配由 Backend 负责。原型的镜像、模型代理和两轮对话结果仅适用于当时的实验。

如果 Shim 仍存活，控制流需要从已确认的游标重连。传输重放必须区分命令已收到和执行效果已发生，避免把同一个 prompt 发两次。若实例确实丢失，先确认旧实例不能再写 WorkingCopy，才能为同一 Run 分配下一代。初次绑定先确立 Runtime 与 Run 的关系。首次心跳也要单独检查，避免把通道建连当作进程持续健康。

[恢复计划](../superpowers/plans/2026-07-26-single-runtime-recovery.md)保留故障矩阵与启用条件。[OpenSpec](../../openspec/changes/single-runtime-recovery/tasks.md)区分活跃执行、Backend 重启、旧事件和隔离失败。具体版本的[两次中断对照](../status/codex-recovery-2026-12-25.md)说明了哪些条件实际通过。

## 先判终态归属，再处理迟到事件

固定 deadline 需要跨 Backend 重启保留。启动阶段要等租约与未完结算收敛，避免新派发越过旧结果。Backend 已判超时后，迟到的 Agent terminal 可补充停止证据，但不能改写业务终态。正常心跳推进与已冻结的 Turn 证据也要区分，以免进度变化阻塞下一条排队命令。

核对[结算入口](../../internal/workerruntime/application/turn_settlement.go)、[启动收敛](../../internal/localproduct/runtime_startup.go)与[风险场景](../contributing/scenarios.md)。切回关闭自动恢复的配置时仍须处理已有事件，保留原 Trace 和产物。

## 网络与执行器

[ADR 0066](../adr/0066-trust-full-worker-network-in-single-user-local-profile.md)改变了单用户本地部署的出站假设。容器挂载、凭据与预览入口依然独立受限。早期 ACP 整理限定 Codex 调用方，后来接入的 [YHC ACP](../../internal/workerruntime/adapter/yhcacp/) 和[原生订阅](../../internal/workerruntime/adapter/codexnative/)需要各自的运行证据。

## 固定版本原文

- [2026-07-17 · 初次容器实验](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-17-m1-worker-runtime-spike.md)
- [2026-07-22 · LiteLLM 1.93 与 DeepSeek 路由](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-22-litellm-1.93-deepseek-route.md)
- [2026-07-26 · Backend 截止时间与终态来源](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-26-backend-deadline-source-union.md)
- [2026-07-26 · 恢复开关与发布限制](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-26-release-guardrails.md)
- [2026-07-26 · 存活 Worker 的控制流重连](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-26-runtime-control-resume.md)
- [2026-07-26 · 单用户出站网络](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-26-trusted-full-network-profile.md)
- [2026-07-27 · 迟到终态的证据](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-27-fenced-terminal-evidence.md)
- [2026-07-27 · 首次心跳超时](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-27-first-heartbeat-watchdog.md)
- [2026-07-27 · 首次绑定实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-27-initial-runtime-ownership-fix.md)
- [2026-07-27 · 首次绑定设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-07-27-runtime-ownership-control-bind-fix-design.md)
- [2026-07-27 · 启动时的租约与截止时间](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-27-startup-deadline-lease-barrier.md)
- [2026-09-29 · 结算期间的进度变化设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-09-29-settlement-runtime-progress-design.md)
- [2026-09-29 · 结算与排队修复](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-29-settlement-runtime-progress-repair.md)
- [2026-10-05 · ACP 分层设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-10-05-codex-only-acp-deepening-design.md)
- [2026-10-05 · ACP 分层实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-05-codex-only-acp-deepening.md)
- [2026-10-05 · 终态观测时钟](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-05-terminal-observer-backend-clock.md)
