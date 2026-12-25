# 设计与实施历史

从问题进入主题，查当时的约束、决定与后续证据。正文中的版本号属于各自的记录。文末的原文链接固定到整理前的公开提交，旧步骤、技能指令及授权仅作追溯。操作请用[当前指南](../guides/README.md)，判断进度查[验收记录](../status/README.md)。

| 问题 | 主题 | 当前依据 |
| --- | --- | --- |
| 断线何时重连，何时替换 Worker | [运行时、网络与结算](worker.md) | [单次恢复计划](../superpowers/plans/2026-07-26-single-runtime-recovery.md) · [恢复变更](../../openspec/changes/single-runtime-recovery/tasks.md) |
| 为什么前端不直接消费原始事件 | [Assistant 和生产 Web](clients.md) | [源码入口](../agent-navigation.md) |
| 晚到的模型观测如何补投 | [观测来源与故障验证](observability.md) | [持久投影](../operations/durable-observability-projection.md) · [观测任务](../../openspec/changes/local-observability-stack/tasks.md) |
| 为什么回归通过仍要单独验收 | [工程工具、CI 和现场证据](verification.md) | [验证流程](../contributing/verification.md) |
| 如何证明候选接了下一单 | [仓库编码与订阅](repository-coding.md) | [仓库编码与自举记录](../status/repository-coding-2026-12-03.md) |

恢复计划仍在联调中，保留原路径。观测总设计与模型补充设计由 OpenSpec 引用，在[架构目录](../architecture/README.md)保留全文。
