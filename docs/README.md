# Switchback 文档

## 使用工作台

| 手上的材料或问题 | 从这里开始 |
| --- | --- |
| 只有一份代码 | [离线重放一份补丁](guides/first-run.md)，先看一次成功和一次摘要不符 |
| 准备启动服务 | [选部署](guides/README.md) · [默认本地栈](guides/local-stack.md) · [连接个人订阅](runbooks/codex-subscription.md) |
| 需要 Worker 读仓库或改代码 | [绑定原提交](runbooks/repository-coding.md#准备只读快照) → [创建任务](guides/delivery.md#创建任务) |
| 收到一份交付 | [核对版本](guides/delivery.md#核对这一版) · [查看 Argus 评审](runbooks/delivery-review-feedback.md) · [验收或返工](guides/delivery.md#验收或返工) |
| 任务停住或结果不明 | [按提示和症状排查](guides/troubleshooting.md) · [判断 Worker 是否恢复](guides/troubleshooting.md#怎样判断恢复走到哪一步) |
| 从项目版本回看交付并发起迭代 | [项目迭代说明（单页入口）](guides/project-iteration.md) · [项目迭代目录与配置（多版本入口）](guides/project-iterations.md) |

## 修改和验证

- 要解释具体行为，从[一次建单](agent-navigation.md#建单成功后为什么还没开始执行)追到实现。要动代码，按[改动范围](contributing/scenarios.md)选回归场景。
- [参与开发](contributing/README.md) · [本地验证](contributing/verification.md) · [公开 CI](ci.md) · [维护文档](contributing/documentation.md) · [项目技能](tooling/project-skills.md)

## 核实进度与设计

- 哪一版真的跑过，查[按场景整理的验收记录](status/README.md)。尚在推进的约束和任务见 [OpenSpec](../openspec/changes/)。
- 术语和设计边界见[词汇表](../CONTEXT.md)与[架构和协议](architecture/README.md)。为什么这样选，查[架构决策](adr/README.md)、[实施历史](history/README.md)与[早期调研](research/README.md)。

[项目首页](../README.md) · [协作约定](../AGENTS.md)
