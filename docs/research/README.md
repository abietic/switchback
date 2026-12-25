# 早期选型对今天还有什么用

2026 年 7 月的调研记录了当时可选的方案。下面保留会改变决策的条件和验证结果，原文链接固定在整理前的公开提交。查当前用法看[部署指南](../guides/README.md)，查实现看[源码导航](../agent-navigation.md)。

## 为什么任务和执行会话分开

[产品与开源平台对照](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/market-and-open-source-landscape.md)讨论了从需求到结果的责任归属。[需求澄清 0001](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/grilling/0001-requirements-technical-design.md)要求真实 Agent 在容器内交付，而且能追溯工具调用和产物。对话入口负责消除歧义，执行端保留工作副本。一个任务可以有多轮执行，不能把某次 Run 结束直接当成交付已被接受。后续决定见[轻量 Task 与 WorkerSession](../adr/0048-make-workersession-primary-and-task-lightweight-in-p0.md)。

## Worker 的启动和恢复

| 当时的问题与原文 | 保留的结论 | 后续采用或限制 |
| --- | --- | --- |
| [借鉴 CI 容器](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/ci-container-runtime-landscape.md) | 执行器可替换，工作目录、权限、回收和退出证据由调度端管理 | [ADR 0059](../adr/0059-embed-m1-runtime-supervisor-in-switchback-backend.md) 把 Supervisor 放在 Backend，Docker Socket 不交给 Worker |
| [Go、ACP 与基础设施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/go-acp-and-infrastructure-selection.md) · [Codex 与 LiteLLM](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/codex-acp-litellm-runtime-notes.md) | 分开控制协议、模型请求和后端控制流，分别验证版本兼容性 | [运行时入口](../agent-navigation.md#执行器与模型通道)区分 Codex ACP、YHC ACP 和原生订阅 |
| [进程活性与会话恢复](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/acp-codex-runtime-liveness-and-session-recovery.md) | 心跳、会话可恢复和工具执行进度是三类证据。先证明原实例丧失写权限 | [故障对照](../status/codex-recovery-2026-12-25.md)中，已结算交付可以恢复，活跃 Turn 未续跑 |
| [分层执行预算](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/execution-budget-defaults.md) | 旧方案试图分别限制任务、单轮和工具 | [ADR 0055](../adr/0055-use-a-fixed-agentturn-hard-deadline.md) 改为每个 AgentTurn 固定 24 小时，等待也不暂停 |
| [Git 凭据与续期](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/codeplatform-worker-git-auth-tradeoffs.md) | 长驻会话需要处理凭据过期和撤权。保留[受管 B2 方案](../architecture/codeplatform-managed-b2-explainer.md)作为设计参考 | [M1 范围](../adr/0058-use-single-user-local-profile-for-m1.md)更窄。使用[提交快照](../runbooks/repository-coding.md)时，Worker 不需要宿主 GitHub 凭据 |

## 两种模型的补丁实测

2026 年 7 月 22 日的两个实验均在真实 Worker 上完成两轮。以下结论只适用于当时的镜像与路由。

| 路由与原文 | 实际观察 | 仍缺的证据 |
| --- | --- | --- |
| [Kimi Coding](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/kimi-coding-codex-litellm-compatibility.md) | Anthropic 兼容路由在 LiteLLM 1.92.0 解除 `unknown variant custom` 阻塞，1.93.0 两轮回归通过。改动经 `exec_command` 写入 | 没有单独证明原生 `apply_patch` 在该路由上可用 |
| [DeepSeek Chat](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/litellm-1.93-deepseek-codex-compatibility.md) | LiteLLM 1.93.0 加上历史消息顺序修正，实际调用了 `apply_patch` | rollout 记为 `function_call`，未保留完整上游请求，不能由此还原线上编码 |

[Langfuse 部署调研](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/langfuse-self-hosted-runtime-spike.md)选定 v3 六服务实验拓扑，写入和查询异步完成。定位缺失观测时从[本地采集](../runbooks/local-observability.md)追到[发布与回读](../operations/durable-observability-projection.md)。接收端成功仍可能看不到晚到的模型结果。

## 用户看见的状态从哪里来

[GraphQL 与 SSE](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/graphql-sse-client-server-basics.md)和[前端框架对照](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/agent-frontend-technology-landscape.md)把用户命令、快照查询、增量推送与产物下载分开。采用[自有投影状态](../adr/0038-react-vite-spa-with-owned-projection-store.md)后，断流要按[游标和版本](../architecture/frontier-projection-sync-protocol.md)恢复。界面组件保留了文本，不能证明服务端已提交。

## 谁能发布长期知识

[OpenViking 调研](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/openviking-memory-governance.md)区分检索、审批、版本与审计。[Inspiration 仓库方案](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/research/inspiration-context-repository-design.md)曾把外部知识目录列为 P0。后续[领域设计](../domains/evolution-inspiration.md)把它列为 P2 实验。外部摘要不能自行成为已批准的 Truth，检索结果也不能覆盖 PostgreSQL 中的审核版本。
