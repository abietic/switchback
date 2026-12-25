# Switchback 协作约定

默认用中文。用户用英文提问或明确要求英文时用英文，保留标识符。按用户最新要求主动完成并验证，保护已有改动。低风险假设在交付时说明。影响架构、兼容性、权限或生产行为的歧义先澄清。

## 按任务找依据

- 新任务从[源码导航](docs/agent-navigation.md)找入口，按[改动范围](docs/contributing/scenarios.md)核对领域约束与失败分支。判断现状查当前源码、测试、实际配置和对应 [OpenSpec](openspec/changes/)。计划、旧授权和历史实跑都不能替代本次证据。
- 查符号、调用路径或影响范围，先 `make codegraph-status`。已安装 CodeGraph 但索引缺失或落后时，用 `make codegraph-init`。优先 MCP `codegraph_explore`，不可用再用 `codegraph explore`。没有 CLI 时按[源码导航](docs/agent-navigation.md#查调用路径)用 `git grep` 和测试核对。不要手改索引库。
- 涉及新能力或协议时，先核对[贡献流程](docs/contributing/README.md)。改文档或核对验收时，按[任务选技能](docs/tooling/project-skills.md)，只读相关页面。

## 不能越过的边界

- Gateway 快速返回，Assistant 澄清和派发，Worker 隔离执行。领域层不依赖具体基础设施。状态、revision、Transition 与 Outbox 原子提交，事务内没有外部副作用。事件带版本、追踪字段和幂等依据。
- 复用会话要有明确目标。返工新建 Run，故障恢复保留原 Run，终态会话不复活。不得绕过授权、向 Worker 挂载 Docker Socket 或让模型输出未经审核成为长期 Truth。
- 区分本地、测试、预发和生产。Skill、MCP、模型和容器权限声明默认值。密钥、内部地址和私有回执不入库。创建栈、镜像或候选时记录 Engine、运行标识、资源归属和借用项。成功、失败或取消后按清单回收并读回。保留项注明用途、维护人和复查时间，发布与回滚引用由发布维护方解除。

按[验证流程](docs/contributing/verification.md)选择命令。先报告结果，再列失败、跳过和未测项。按版本与环境分别说明模拟上游、真实模型、部署和浏览器证据。
