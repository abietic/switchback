# 修改 Switchback

先确定要改变哪一次操作的结果。用生产入口和当前配置复现，再挑一个只改变关键条件的反例。例如修复备用密钥被清空时，分别验证「文件不存在」「已有空文件」「已有内容但未配置」与「已有显式路径」。

| 你在改什么 | 先查什么 | 用什么验收 |
| --- | --- | --- |
| 行为、状态机或边界 | [沿一次交付定位](../agent-navigation.md#沿一次交付定位) | [按改动选择反例](scenarios.md) · [跑相关测试](verification.md) |
| 新能力或跨模块协议 | 下方的设计与兼容流程 | 对应的 schema、序列化测试、迁移与旧数据回读 |
| 运行手册、示例、项目技能 | [页面归属](documentation.md)与[技能选择](../tooling/project-skills.md) | `make docs-check`，再试走改动的路径 |
| 发布与部署 | [公开 CI](../ci-public-snapshot.md)和[部署条件](../guides/README.md) | 在目标版本上分别核对构建、运行和[验收结果](../status/README.md) |

## 设计与兼容

新增核心术语先更新[词汇表](../../CONTEXT.md)。非平凡能力变更优先按 [OpenSpec](../../openspec/changes/) 的 proposal、design、specs、tasks 明确目标、边界和验收，再实施与归档。同步变更涉及的[模块边界](../architecture/context-map.md)、[决策](../adr/README.md)和[协议](../contracts/core-protocols.md)。旧设计中的候选方案须查当前装配。

- **领域层**定义实体、不变量和状态转换。端口隔离数据库、模型、编码器、Skill Market 和 OpenViking。共享包只承载稳定通用机制。
- **应用层**重验真实身份、授权、版本和幂等键。事务提交后再执行模型、容器、文件复制或外部服务调用。结果不明先对账。
- **适配层**校验传输格式及来源。协议变化按[版本化类型](../../internal/contracts/v1/)、[公开 schema](../../api/schema/v1/)和[迁移](../../migrations/README.md)逐项核对。生产页面在 `web/`，`web-demo/` 仅供原型参考。

提交前检查暂存差异。只纳入本次改动，记录实际测试命令和环境限制。
