# 技术调研

这里记录各自调研时的版本、候选方案和取舍。采用情况查[架构决策](../adr/README.md)，实际运行条件查[使用指南](../guides/README.md)。

| 想追溯的选择 | 当时的材料 |
| --- | --- |
| 产品定位与工程基础 | [产品和开源方案](market-and-open-source-landscape.md) · [CI 容器](ci-container-runtime-landscape.md) · [Go、ACP 与基础设施](go-acp-and-infrastructure-selection.md) |
| Worker 生命周期 | [存活检测与恢复](acp-codex-runtime-liveness-and-session-recovery.md) · [代码平台凭据](codeplatform-worker-git-auth-tradeoffs.md) · [旧预算方案](execution-budget-defaults.md)，后由 [ADR 0055](../adr/0055-use-a-fixed-agentturn-hard-deadline.md) 取代 |
| 模型与观测 | [Codex ACP 和 LiteLLM](codex-acp-litellm-runtime-notes.md) · [Kimi 工具兼容](kimi-coding-codex-litellm-compatibility.md) · [DeepSeek 工具兼容](litellm-1.93-deepseek-codex-compatibility.md) · [Langfuse 部署实验](langfuse-self-hosted-runtime-spike.md) |
| 交互与同步 | [Agent 前端选型](agent-frontend-technology-landscape.md) · [GraphQL 与 SSE](graphql-sse-client-server-basics.md) |
| 记忆与知识来源 | [OpenViking 治理](openviking-memory-governance.md) · [Inspiration 仓库](inspiration-context-repository-design.md) |
