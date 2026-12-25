# 从读者的问题找到源码

先确定要解释的入口、部署和 revision。下面列的是排查起点。决定当前行为的是工作树中的实际装配、源码、schema、migration、测试和运行配置。用[未归档的变更](../openspec/changes/)核对设计目标，用[实跑记录](status/README.md)确认某个版本的结果。

## 建单成功后为什么还没开始执行

例如在 `/tasks` 看到 `Task accepted`，列表暂时没有新行。先保留这次请求的响应。沿下面这条路径排查，可以区分创建、显示和执行三个问题。

1. **服务端选了什么。** [创建表单](../web/src/features/tasks/TasksPage.tsx)读 `GET /api/v1/tasks/create-options`。[请求编码](../web/src/api/taskCommands.ts)把项目、Workspace、revision、执行器与幂等键发到 `POST /api/v1/tasks`。固定仓库版本由服务端决定，改 Goal 不会切换快照。
2. **Task 是否已经创建。** [`createTask`](../internal/gateway/http/handler.go)解码后，[`CommandService.CreateTask`](../internal/gateway/adapter/postgres/commands.go)核对目标并查重，再做准入。[`Store.CreateTask`](../internal/taskorchestration/adapter/postgres/store.go)把 Task、首次 Transition、排队请求、Outbox 与幂等结果一起提交。成功响应为 `202`，用 `view_ref` 定位对应 `task_summary`。
3. **是否仅列表落后。** 详情已有该 Task 而列表没有时，先看列表筛选，再查[投影生成](../internal/eventingprojection/adapter/postgres/materializer.go)和[客户端副本](../web/src/state/clientViewReplica.ts)。若连请求结果都没收到，沿用表单的 `Retry creation`。同一幂等键的[响应丢失与内容冲突测试](../internal/taskorchestration/adapter/postgres/create_task_integration_test.go)分别覆盖重试和改写。
4. **为什么仍是 `queued`。** 还没拿到 Session 时查[分配与容量](../internal/workerruntime/application/allocation.go)。已有 Session 时查会话队头、执行槽和 [`IssueTaskPermit`](../internal/taskorchestration/application/session_dispatch.go)。本地 [`startNextQueuedTask`](../internal/localproduct/runtime_runner.go)拿到许可后才尝试启动。看到 `202` 就重发新请求有重复建单的风险。

以上路径对应工作台直接创建。由 Assistant 发起时还要检查草稿确认和创建意图。只想完成一次交付可直接看[用户操作](guides/delivery.md)。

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

先用 `make codegraph-status` 核对当前工作树。若系统找不到 `codegraph`，初始化目标也无法安装它。全新克隆可以直接查 Git 跟踪的定义和调用点。例如查 Worker 在哪里接单，先运行下面的命令，再沿[交付路径](#沿一次交付定位)核对实际装配和拒绝分支。

```sh
git grep -n -e StartWorkerRunService -e IssueTaskPermit -- internal
```

已装 CodeGraph 但缺索引或索引落后时，运行 `make codegraph-init`。优先用 MCP `codegraph_explore` 并传本工作树的绝对路径。CLI 可用下面的查询。

```sh
codegraph explore "CreateTask IssueTaskPermit StartWorkerRun internal/taskorchestration/application/session_dispatch.go"
codegraph explore "FenceFailedRuntime checkRelayOwner internal/localproduct/runtime_recovery.go"
codegraph explore "ViewContinuityReader ReadSnapshot Resume internal/eventingprojection/application/view_continuity_reader.go"
```

索引只帮助定位。精确字符串和未索引内容可用 `rg` 搜索。按[验证流程](contributing/verification.md)选择检查。
