# 按问题查架构决策

先看适用范围和替代关系。P0 的 Task 归属以 0048 为准，预算看 0055，本地单用户网络看 0066。旧决策中仍有效的持久化与并发机制按继任决策核对。部署覆盖见[验收记录](../status/README.md)。

## Task、会话与接单

- [0048 轻量 Task 与 WorkerSession](0048-make-workersession-primary-and-task-lightweight-in-p0.md)
- [0049 顶层串行执行](0049-serialize-top-level-work-per-workersession.md)
- [0050 显式复用与启动快照](0050-require-explicit-workersession-reuse-and-snapshot-start-context.md)
- [0051 连续性配额](0051-count-continuity-holding-workersessions-against-user-quota.md)
- [0052 终态与派生续作](0052-make-terminal-workersessions-immutable-and-continue-by-derivation.md)
- [0053 到期后的 Task 身份](0053-preserve-task-identity-across-workersession-absolute-expiry.md)
- [0055 固定 Turn 截止时间](0055-use-a-fixed-agentturn-hard-deadline.md)
- [0003 用户级交互会话](0003-user-scoped-interactive-worker-session.md)
- [0009 Session 上限](0009-worker-session-limits.md)
- [0016 直接与 Agent 交互](0016-worker-detail-chat-is-direct-agent-interaction.md)
- [0023 就绪度与澄清](0023-structured-task-readiness-checkpoints.md)

## 执行器、运行与恢复

- [0002 P0 容器化执行](0002-real-containerized-agent-for-p0.md)
- [0007 首个执行器 Codex](0007-codex-as-first-worker-agent.md)
- [0008 Runner 式容器](0008-ci-cd-style-local-container-runtime.md)
- [0011 Codex ACP 与 LiteLLM](0011-acp-controlled-codex-with-litellm-sidecar.md)
- [0017 Worker 控制通道](0017-grpc-worker-control-with-https-fallback.md)
- [0018 单次自动恢复](0018-single-automatic-runtime-recovery.md)
- [0019 心跳与存活判定](0019-runtime-heartbeat-and-agent-liveness.md)
- [0021 工具取消升级](0021-risk-based-tool-cancellation-escalation.md)
- [0022 工具元数据](0022-layered-tool-metadata-authority.md)
- [0058 本地单用户](0058-use-single-user-local-profile-for-m1.md)
- [0059 RuntimeSupervisor](0059-embed-m1-runtime-supervisor-in-switchback-backend.md)
- [0061 常驻 Runtime](0061-keep-m1-runtime-resident-until-session-terminal.md)
- [0062 资源上限](0062-use-one-fixed-m1-runtime-resource-profile.md)
- [0063 受管后台进程](0063-manage-cross-turn-background-processes-explicitly.md)
- [0064 跨 Turn 存活](0064-preserve-sessionprocess-across-agentturn-terminal-reasons.md)
- [0065 PreviewProxy](0065-proxy-sessionprocess-preview-through-backend.md)
- [0066 受信任本地网络](0066-trust-full-worker-network-in-single-user-local-profile.md)

## 模块、数据与权限

- [0001 架构与领域边界](0001-ddd-platform-baseline.md)
- [0004 完整 Trace 记录](0004-full-fidelity-trace-jsonl-for-p0.md)
- [0005 Evolution 与 Inspiration](0005-evolution-and-inspiration-ownership.md)
- [0010 Langfuse 导出](0010-langfuse-trace-export.md)
- [0012 入口与读模型分工](0012-gateway-frontier-delivery-boundaries.md)
- [0013 审批边界](0013-p0-approval-boundary.md)
- [0014 最小基础设施](0014-minimal-p0-infrastructure-profile.md)
- [0015 多资源 Workspace](0015-workspace-is-a-multi-session-multi-resource-context.md)
- [0024 记忆自动发布](0024-deterministic-memory-auto-publication.md)
- [0025 记忆审核](0025-dual-surface-memory-governance.md)
- [0027 工作副本与修订](0027-host-working-copy-and-atomic-revision-pointer.md)
- [0028 成员与外部授权](0028-explicit-workspace-membership-and-separate-external-authorization.md)
- [0029 Trace 保留与统计](0029-tiered-trace-retention-and-incremental-analytics.md)
- [0030 受管代码平台](0030-managed-native-codeplatform-cli-with-fallbacks.md)
- [0056 Workspace 初始化重试](0056-preserve-failed-workspace-bootstrap-for-retry.md)
- [0057 仓库来源快照](0057-pin-repository-import-to-server-selection-snapshot.md)

## 前端与渠道

- [0006 渠道创建 TaskSpec](0006-delivery-can-create-taskspec-directly.md)
- [0026 事件序号与游标](0026-domain-stream-sequence-and-timeline-cursor.md)
- [0035 快照与 SSE](0035-frontier-snapshot-and-typed-sse.md)
- [0036 检查点与流式展示](0036-durable-checkpoints-and-transient-agent-stream.md)
- [0037 DisplayPart](0037-switchback-owned-display-part-schema.md)
- [0038 SPA 与投影存储](0038-react-vite-spa-with-owned-projection-store.md)
- [0039 渠道卡片](0039-channel-specific-delivery-card-projection.md)
- [0040 话题路由](0040-assistant-default-channel-thread-routing.md)
- [0041 显式选择 Workspace](0041-explicit-workspace-resolution-before-execution.md)
- [0042 共享授权](0042-explicit-workspace-channel-share-grant.md)
- [0043 切换对话](0043-rollover-conversation-on-workspace-boundary-change.md)
- [0044 共享对话控制](0044-channel-scoped-shared-conversation-with-explicit-controllers.md)
- [0045 共享渠道创建任务](0045-require-explicit-task-creation-surface-in-shared-channels.md)
- [0046 草稿确认与派生](0046-bind-taskdraft-confirmation-to-initiator-and-fork-on-adoption.md)

## 已被全部或部分取代

- [0020 旧分层预算](0020-layered-execution-budgets.md)
- [0031 旧 TaskSaga 与唤醒](0031-postgresql-tasksaga-with-durable-wakeups.md)
- [0032 旧 TaskSaga 归属](0032-one-task-one-tasksaga.md)
- [0033 早期后续任务创建](0033-explicit-follow-up-task-creation.md)
- [0034 早期双主界面](0034-task-worker-dual-primary-frontend.md)
- [0047 早期 Task 操作授权](0047-govern-task-actions-by-policy-and-scoped-grants.md)
- [0054 旧续作预算](0054-require-explicit-budget-for-task-continuation.md)
- [0060 旧公网策略](0060-allow-public-web-egress-and-deny-private-networks-in-m1.md)
