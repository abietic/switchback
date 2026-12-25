# 模块边界与核心协议

以下条目约束对应范围的设计和实现。先在[源码导航](../agent-navigation.md)核对入口、profile 和版本，部署覆盖见[验收记录](../status/README.md)。

## 项目定位

平台设计目标是把中台能力、Agent、Skill、MCP、知识演进、飞书入口和交付流程整合起来。

按目标划分的模块如下。

- Gateway：后端入口，处理前端/内部 API 请求。
- Assistant：面向用户交互的轻量 Agent，负责澄清、规划、派发，不做重型开发执行。
- Worker：接收任务并装载实际 Coding Agent、Skill、MCP，在隔离环境中执行重型任务。
- Evolution：消费 Assistant/Worker 轨迹，在 PostgreSQL 中治理候选/修订/审核，把 active Truth 投影到 OpenViking，并提供读取和用户 Memory 看板。
- Inspiration：P2 experimental，以独立代码仓库维护外部知识源 URL、摘要和意图辅助上下文；未验证使用闭环前不进入 P0/P1 关键路径。
- Delivery：作为飞书通道适配器触发任务，承载中间选择/对话并渲染最终结果卡片，不拥有执行逻辑。
- EventCenter：统一处理 Switchback 相关事件，把异步执行状态、消息和统计数据传回 Gateway/Frontier/飞书。
- LLMProxy：统一代理模型请求，包括 Assistant 请求和 Worker 中 Coding Agent 的模型流量；P0 基于 LiteLLM co-process，未来可替换但不实现 LLMGateway。
- Frontier / Frontend：Frontier 提供前端读模型和实时 SSE；Frontend 渲染会话、中间过程和最终产物，二者与执行逻辑解耦。
- Skilling：连接 Skill Market，管理用户、项目和 Worker 可用 Skills/MCP。

## 第一性原则

- Assistant 的价值是降低需求不确定性，生成可执行任务规格；Worker 的价值是执行重任务。不要把两者职责混在一起。
- 异步是默认形态。用户入口应快速返回，长任务进展通过事件回传。
- 轨迹是事实来源。Assistant Turns、Worker Trace、模型调用、工具调用和产物引用应可审计、可复盘。
- 长期记忆必须可控。Evolution 生成的 Truth 需要来源、范围、置信度、版本和过期策略。
- Skill/MCP/模型/容器都是能力边界，必须显式权限、配置和审计。
- 文档是辅助，源码和运行证据优先。实现前先读相关代码、测试和配置。

## 工程技术栈假设

当前描述中的主要技术栈：

- Go / Golang 作为主后端语言。
- DDD 风格 monorepo。
- 关系数据库用于核心实体和状态。
- 消息队列用于异步命令、事件和重试。
- PostgreSQL 作为 P0 核心状态、Outbox、投影和灵活 JSONB 元数据存储；MongoDB 暂不进入 P0。
- 对象存储用于 JSONL 轨迹、日志片段和产物。
- P0 使用本地文件系统 ObjectStore adapter；P1 再对接公司对象存储或仍在维护的 S3-compatible endpoint。不要默认使用已归档的 MinIO。
- OpenViking 是已发布 Truth / Resource 的强依赖检索投影，但不是候选、修订、审批和审计的权威事实源；领域层仍通过端口访问。
- LiteLLM 是 P0 模型代理实现；LLMGateway 仅作为未来可替换基础设施，不进入 P0。
- P0 使用 PostgreSQL transactional outbox + polling dispatcher；P1 再增加 RocketMQ 5 integration profile，使用官方 Go 5.x client、FIFO message group、重试和 DLQ。
- Worker 通过 AgentProfile 选择控制协议。既有 API 模型 profile 使用 ACP，个人 Codex 订阅 profile 使用锁定版本的 Codex app-server。

如果仓库实际结构与上述不一致，优先跟随真实仓库。

## DDD 与模块边界建议

实现时优先保持清晰边界：

- `domain`：领域实体、值对象、领域服务、状态机、领域事件，不依赖基础设施。
- `application`：用例编排、命令处理、事务边界、权限检查、调用领域服务。
- `adapter` / `interfaces`：HTTP、RPC、飞书回调、MQ handler、ACP adapter、MCP adapter。
- `infrastructure`：数据库、对象存储、MQ、OpenViking、LiteLLM/LLMGateway、容器运行时。
- `pkg` / `shared`：只放稳定通用能力，避免把业务逻辑塞入公共包。

依赖方向应尽量保持：

```text
interfaces/adapter -> application -> domain
infrastructure -> application/domain ports
domain 不依赖 application、infrastructure、adapter
```

## 核心协议优先级

在代码和设计中优先稳定以下协议：

1. Task Spec：Assistant / Delivery 派发给 Worker 的结构化任务。
2. Lightweight Task：Task revision、TaskTransition、acceptance_mode、WorkerRun/result refs、同事务 Outbox 和 scheduled-command fencing。
3. Workspace/ChangeSet：WorkspaceRevision、WorkingCopy、ChangeSet、串行 Apply 和冲突语义。
4. WorkerControl/Recovery：RuntimeControlEnvelope、RuntimeHeartbeat、ChannelEpoch、RuntimeRecoveryIncident 和恢复幂等语义。
5. Event Schema：模块间异步通信和前端/飞书回传的统一事件。
6. Frontier View/Display Protocol：ProjectionSnapshot、ProjectionDelta、ProjectionControlEvent、DisplayCheckpoint、TransientDisplayDelta、ViewCursor 和 replay/resync 语义。
7. Trace JSONL / Manifest / Analytics：Assistant Turns 和 Worker 执行轨迹、segment 生命周期，以及排障/Evolution/效果看板的增量统计契约。
8. Governed Context Schema：Evolution 管理的 ContextCandidate、MemoryTruth、InstructionPolicy、ContentRevision、审核和 OpenVikingProjection。
9. Skill/MCP Manifest：可加载能力、权限、版本和依赖声明。
10. LLMProxy Request Metadata：模型路由、成本统计、审计、trace 关联。
