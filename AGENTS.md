# Switchback 协作约定

默认用中文，用户用英文提问或明确要求英文时用英文。保留标识符。先说结论、改动和验证缺口。在授权范围内主动执行并验证，保护未提交内容。低风险细节可按现有惯例处理并说明假设。影响架构、数据兼容、权限或生产行为的歧义先澄清，或给出推荐方案和依据。

新任务先读[源码导航](docs/agent-navigation.md)。从用户目标、当前源码、测试和配置出发，核对相关 [OpenSpec change](openspec/changes/)。[文档首页](docs/README.md)按操作和读者分流。[验收记录](docs/status/README.md)说明具体版本跑过什么。历史计划、勾选框和旧授权都不能代替当前运行证据或用户指令。

## 修改前按范围读取约束

以下页面延续本仓库的开发约束，改动涉及多个领域时逐项核对。区分设计目标与当前 profile 支持的行为。

| 改动 | 需核对的边界 |
| --- | --- |
| [模块与协议](docs/contributing/boundaries.md) | 依赖指向领域层。数据库、模型、Agent、Skill Market 和 OpenViking 通过端口接入。Gateway 快速返回，长任务异步执行。 |
| [Assistant 与 Task](docs/contributing/task.md) | Assistant 澄清和派发。创建前重验 Workspace、成员权限、readiness 和真实意图。Task 状态、revision、Transition 和 Outbox 同事务提交，事务内无外部调用。 |
| [Worker 与模型通道](docs/contributing/worker.md) | 同一 Session 串行顶层 Run。复用要指定确切目标。返工新建 Run，恢复保留原 Run，终态 Session 不复活。每次连续故障至多自动替换一次，隔离旧写权限，外部效果未知时禁止盲重试。 |
| [事件、前端与渠道](docs/contributing/channels.md) | 事件有版本、追踪与幂等依据。快照与增量要能重放和重同步。可见性不授予操作权限。生产界面在 `web/`，`web-demo/` 只供原型参考。 |
| [知识与能力](docs/contributing/knowledge.md) | 模型输出经过验证和范围审核才能成为 Truth。平台 Skill 安装、MCP 与模型授权独立于本仓库的开发技能。 |

## 开发与验证

- 查询符号、调用路径和影响范围先运行 `make codegraph-status`。索引缺失或落后用 `make codegraph-init`，不要手改数据库。先用 MCP `codegraph_explore`，不可用时用 `codegraph explore`。精确文本和未索引文件用 `rg`。回到源码和实际装配确认结果。
- 非平凡能力变更优先走 OpenSpec 的 proposal、design、specs、tasks、apply 和 archive 流程。新协议补齐 schema、版本和兼容策略，变更模块边界时同步上表与相应约束。新增核心术语先更新[领域词汇](CONTEXT.md)，再同步实现和设计。
- 按[回归场景](docs/contributing/scenarios.md)选风险，再按[验证流程](docs/contributing/verification.md)跑相关命令。区分通过、失败、跳过、未测。按环境分开记录模拟上游、真实模型和浏览器结果。
- 本地、测试、预发与生产配置分开。显式说明容器和能力权限默认值。Worker 不得挂 Docker Socket、privileged、接受任意宿主路径或绕过权限。密钥、Token、内部地址、数据库密码及原始私有回执不得入库。
- 创建验收栈、临时镜像或候选时记录 Engine、运行标识、资源身份和借用项。成功、失败或取消均按清单回收并读回。保留项写清用途、维护方和复查时间。发布和回滚引用由发布维护方解除。

## 项目技能

按任务选择[仓库内技能](docs/tooling/project-skills.md)。`write-docs` 负责事实、示例和页面归属，`human-agent-docs` 负责改稿与试读，`review-acceptance` 核对跨版本实跑结果。可直接阅读[文档维护规则](docs/contributing/documentation.md)。不要假定锁文件中的外部技能已安装。
