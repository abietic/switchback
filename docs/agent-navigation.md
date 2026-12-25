# 从读者的问题找到源码

先确定要解释的入口、部署和 revision。下面列的是排查起点。决定当前行为的是工作树中的实际装配、源码、schema、migration、测试和运行配置。用[未归档的变更](../openspec/changes/)核对设计目标，用[实跑记录](status/README.md)确认某个版本的结果。

## 沿一次交付定位

| 问题 | 决定行为的入口 | 继续追踪 |
| --- | --- | --- |
| Backend 实际启用了什么 | [启动命令](../cmd/switchback-backend/)与 [LoadConfig](../internal/localproduct/config.go) | [App 装配](../internal/localproduct/app.go)、[Compose](../deploy/local/compose.yaml) |
| 用户消息是否足以创建 Task | [澄清](../internal/interaction/application/clarification.go)、[草稿确认](../internal/interaction/application/confirm_task.go) | [Assistant 契约](../internal/contracts/v1/assistant.go)、[M2 变更归档](../openspec/changes/archive/2026-07-28-m2-assistant-task-dispatch-vertical-slice/) |
| 指定的源码版本在哪里校验 | [导出 Git 对象](../scripts/repository_workspace.py)、[loadRepositorySnapshot](../internal/localproduct/repository_snapshot.go) | [快照挂载](../deploy/local/compose.repository.yaml)、[脚本与 Backend 联测](../internal/localproduct/repository_snapshot_test.go) |
| Task 为什么还没运行 | [Gateway 请求](../internal/gateway/http/handler.go)、[Task 创建](../internal/taskorchestration/application/create_task.go) | [Session 分配](../internal/workerruntime/application/allocation.go)、[队列与 permit](../internal/taskorchestration/application/session_dispatch.go)、[StartWorkerRun](../internal/workerruntime/application/start_run.go) |
| 同一任务为何多了一个 Run | [DecideStageResult、AcceptDelivered、RequestRework](../internal/taskorchestration/domain/acceptance.go) | [验收](../internal/taskorchestration/application/delivery.go)、[返工](../internal/taskorchestration/application/actions.go)、[状态测试](../internal/taskorchestration/domain/acceptance_test.go) |
| Worker 掉线或关闭后发生了什么 | [启动重连](../internal/localproduct/runtime_startup.go)、[checkRelayOwner](../internal/localproduct/runtime_recovery.go) | [恢复协调器](../internal/workerruntime/application/runtime_recovery_coordinator.go)、[Session 关闭](../internal/workerruntime/application/session_close.go)、[清理](../internal/workerruntime/adapter/docker/session_close.go) |
| 评审、产物和 Trace 是否属于同一版本 | [报告回执](../internal/taskorchestration/application/delivery_review.go)、[补丁回执](../internal/taskorchestration/application/patch_review.go) | [Artifact 与 Trace](../internal/artifacttrace/)、[冻结产物视图](../web/src/features/worker/workbench/ArtifactWorkbench.tsx) |
| 刷新前后为什么不一致 | [ViewContinuityReader](../internal/eventingprojection/application/view_continuity_reader.go)、[SSE](../internal/frontier/sse/handler.go) | [解码器](../web/src/projections/decoders/)、[本地副本](../web/src/state/clientViewReplica.ts)、[生产页面](../web/src/features/) |
| 字段是否真实存在、是否必填 | [版本化类型](../internal/contracts/v1/)、[JSON Schema](../api/schema/v1/) | 对应 handler、序列化测试、[迁移](../migrations/README.md)与实际响应 |

## 执行器与模型通道

从[服务端配置](../internal/platform/config/runtime_profiles.go)追到 [Shim](../internal/workerruntime/adapter/shimruntime/runtime.go)。profile 名称只能定位入口。还需查看部署是否启用、提供哪些凭据以及允许哪种 Task。

| 通道 | 执行入口 | 核验范围 |
| --- | --- | --- |
| Codex ACP | [通用 ACP 客户端](../internal/workerruntime/adapter/acpclient/)、[Codex 适配](../internal/workerruntime/adapter/codexacp/) | [首报](../test/acceptance/firstreport/README.md)与[隔离恢复](architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)分别核对 |
| YHC ACP | [YHC 适配](../internal/workerruntime/adapter/yhcacp/) | [兼容性测试](../test/acceptance/yhcacp/README.md)和[编码实单](status/repository-coding-2026-12-03.md#yhc-作为编码执行器)使用不同条件 |
| Codex 个人订阅 | [原生适配](../internal/workerruntime/adapter/codexnative/) | [app-server 与独立工具执行容器](runbooks/codex-subscription.md#已验的原生执行路径) |

## 查调用路径

先用 `make codegraph-status` 核对当前工作树，缺失或落后时运行 `make codegraph-init`。优先用 MCP `codegraph_explore` 并传本工作树的绝对路径。CLI 可用下面的查询。

```sh
codegraph explore "CreateTask IssueTaskPermit StartWorkerRun internal/taskorchestration/application/session_dispatch.go"
codegraph explore "FenceFailedRuntime checkRelayOwner internal/localproduct/runtime_recovery.go"
codegraph explore "ViewContinuityReader ReadSnapshot Resume internal/eventingprojection/application/view_continuity_reader.go"
```

索引只帮助定位。精确字符串、Markdown、YAML、SQL、生成物和未索引内容用 `rg`。确认生产调用者和失败分支后，按[验证流程](contributing/verification.md)选择检查。
