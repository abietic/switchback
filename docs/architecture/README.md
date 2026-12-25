# 架构与协议

找正在运行的代码先看[源码导航](../agent-navigation.md)。这里按设计问题索引文档。各阶段的设计、验收条件和实测结果分开维护，不能用一份设计推断某个部署已启用全部功能。

## 领域边界与契约

- [系统上下文](context-map.md) · [架构图](diagrams.md) · [领域术语](../../CONTEXT.md) · [核心契约草案](../contracts/core-protocols.md) · [线上传输类型](../../internal/contracts/v1/)
- [需求草稿](../../REQUIREMTENTS.md) · [技术设计](../../TECHNICAL_DESIGN.md) · [澄清记录](../grilling/0001-requirements-technical-design.md) · [需求矩阵](../requirements/requirements-matrix.md) · [架构决策](../adr/README.md)
- 按领域查 [Assistant](../domains/interaction-assistant.md)、[Task 与 Worker](../domains/task-worker-runtime.md)、[Evolution 与 Inspiration](../domains/evolution-inspiration.md)、[事件、模型与渠道](../domains/platform-event-llm-delivery-skilling.md)。

## 从对话到派发

| 问题 | 设计与边界 |
| --- | --- |
| 谁能把对话变成执行请求 | [M2 Assistant](m2-assistant-task-dispatch.md) · [授权](tenant-workspace-authorization-explainer.md) · [历史需求核对](m2-assistant-task-dispatch-requirement-audit.md) · [验收条件](m2-assistant-task-dispatch-manual-acceptance.md) |
| 飞书消息由谁处理 | [渠道交互](delivery-interaction-design.md) · [话题路由](channel-thread-binding-and-routing.md) · [卡片与回调](delivery-card-projection-and-callbacks.md) |
| 切换 Workspace 后哪些信息可以沿用 | [选择 Workspace](channel-workspace-resolution.md) · [派生新对话](conversation-rollover-on-workspace-rebind.md) · [共享与披露](workspace-channel-share-and-disclosure.md) |

## Worker 执行与故障处理

| 问题 | 设计与边界 |
| --- | --- |
| 交付路径如何组成 | [M1 运行手册](m1-worker-delivery-operations.md) · [需求核对](m1-worker-delivery-requirement-audit.md) · [交付验收条件](m1-worker-delivery-manual-acceptance.md) · [阶段验收条件](m1-post-iteration-manual-capability-acceptance.md) |
| 源码写入和外部仓库认证如何隔离 | [WorkingCopy 与 Apply](workspace-storage-and-apply-explainer.md) · [受管代码平台方案](codeplatform-managed-b2-explainer.md) · [当前的快照入口](../runbooks/repository-coding.md) |
| Worker 可以访问哪些网络 | [本地网络策略](m1-worker-network-operations.md) · [网络验收条件](m1-worker-network-manual-acceptance.md) |
| 谁负责超时和恢复 | [恢复手册](m1-worker-runtime-recovery-operations.md) · [故障验收条件](m1-worker-runtime-recovery-manual-acceptance.md) · [实测](../status/codex-recovery-2026-12-25.md) |
| 如何保留和检索执行证据 | [Trace 与保留期](trace-artifact-retention-and-analytics-explainer.md) · [观测与 YHC 设计](observability/harness.md) · [补充来源设计](observability/model-sources.md) |

## 从事件回到界面

- [事件顺序](event-ordering-explainer.md) → [Frontier 同步](frontier-projection-sync-protocol.md) → [展示流持久化](agent-display-stream-durability.md) → [DisplayPart 映射](display-part-schema-and-adapters.md)。
- [前端信息架构](frontend-information-architecture.md) · [运行时与状态归属](frontend-runtime-and-state-ownership.md) · [工作台与 Web IDE 设计](worker-workbench-and-web-ide.md) · [交付版本操作](../guides/delivery.md)。

## 查早期方案

[容器实验设计](m1-worker-runtime-spike.md)、[当时的执行拓扑](m1-worker-runtime-spike-execution.md)、[实验后路线](m1-worker-runtime-post-spike-roadmap.md)和[迁移矩阵](m1-worker-runtime-promotion-matrix.md)记录从实验到生产模块的取舍。旧 [TaskSaga 方案](postgresql-tasksaga-explainer.md)保留事务与定时唤醒的背景，P0 聚合边界见 [ADR 0048](../adr/0048-make-workersession-primary-and-task-lightweight-in-p0.md)。
