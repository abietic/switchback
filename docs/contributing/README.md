# 修改 Switchback

先按[源码导航](../agent-navigation.md)找到实际入口，确认当前部署使用哪个 profile，再选择下表对应的约束。跨领域变更同时检查两侧的事务边界和失败处理。

| 改动范围 | 核对内容 |
| --- | --- |
| [领域与模块](boundaries.md) | 依赖方向、协议责任、部署假设 |
| [Assistant 与 Task](task.md) | 创建意图、Workspace、排队、幂等和验收 |
| [Worker 与模型](worker.md) | 资源、恢复、权限、工作副本和模型路由 |
| [事件、前端与渠道](channels.md) | 顺序、读模型、回放、回调和披露范围 |
| [知识与能力](knowledge.md) | Truth 来源、审核与 Skill 授权 |

设计变化先核对 [OpenSpec](../../openspec/changes/) 和[架构决策](../adr/README.md)。按[风险选择场景](scenarios.md)，在[验证流程](verification.md)查命令、依赖及成功条件。

文档改动从[页面归属与核验](documentation.md)开始。使用 Agent 时可按[项目技能](../tooling/project-skills.md)选入口。公开内容按[发布检查](../ci-public-snapshot.md)处理。
