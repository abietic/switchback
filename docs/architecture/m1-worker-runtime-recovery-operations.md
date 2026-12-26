# M1 Worker Runtime 单次恢复运行手册

> 隔离 Codex relay 有额外条件。先看[专用入口](#隔离-relay-的-codex-冷恢复)与[修复前后实跑](../status/README.md#为什么两次都是-waiting_user)。启用通用开关不保证活跃 Turn 可以续跑。

_适用于 loopback-only `SingleUserLocalProfile`。该能力只替换失效的 Runtime generation，不创建新 Task、WorkerRun 或 AgentSession。_

## 结论与边界

M1 对明确的 Runtime 硬故障最多自动替换一次。恢复必须先证明旧 generation 已失去控制、SecretLease 和 WorkingCopy 写权限，再为同一 WorkerSession 预留 generation `N+1`。ACP 只能恢复或加载 exact AgentSession，禁止自动重放旧 prompt 或 Tool 调用。

仅 WorkerControl 断开时，先检查原 Shim 和容器能否重连。`worker_control_closed` 只用于处理旧记录，不能单独创建新恢复事件。

按 [RuntimeRecoveryTrigger.Eligible](../../internal/workerruntime/domain/recovery.go) 和[对应测试](../../internal/workerruntime/domain/recovery_test.go)，新事件接受四种触发。是否允许替换还取决于实际 profile 和隔离结果。

| 观察 | 触发值 |
| --- | --- |
| 容器确认退出 | `container_exit` |
| 容器确认丢失 | `container_missing` |
| ACP 标准流结束 | `acp_eof` |
| 按服务端接收时间，45 秒无有效心跳进入 `suspect`，90 秒进入 `unhealthy` | `heartbeat_unhealthy` |

用户取消、Session idle/absolute expiry、授权/策略/schema/protocol 错误、已知资源耗尽和未知外部副作用不授予自动重试权限。模型无 token、Tool 长时间运行或 `active_quiet` 本身也不是 Runtime 故障。

## 默认部署如何处理退出

`SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED=0` 禁用自动替换。[Backend](../../internal/localproduct/runtime_live_loss.go) 仍每 2 秒检查正在执行的 Worker。等待重连和首次新心跳时也检查退出。这个间隔不含 Docker 调用、事务、清理和页面刷新时间。

1. 从「运行诊断」取 Session、Run、代次。对照 [Engine 归属记录](../../migrations/000033_runtime_engine_identity.sql) 和容器 ID。改名后仍查原 ID。查询出错、Engine 不符或旧记录缺少归属且看不到容器时，保留现场并核对原 Engine。
2. 容器退出、在所属 Engine 上确认消失，或当前 Turn 已接收并按序处理 `acp_eof`，才进入[退出处理](../../internal/workerruntime/adapter/postgres/runtime_loss.go)。Codex 子进程先退出时，[Worker 镜像](../../images/worker/codex-acp-lifecycle.cjs)让 Shim 也能收到 EOF。升级这条路径需更新 Backend 和 Worker 镜像。已接收的正常终态和截止时间处理仍有各自的归属。
3. 核对 `RuntimeLost.v1`、原 Run 和 Turn 的 `failed`、Session 的 `lost` 及 Task 的 `waiting_user`。若发起人已先取消，Task 保持 `cancelled`。同一代次不重放 prompt 或工具。按[执行中断](../guides/troubleshooting.md#执行中断)处理原单。
4. 在同代 Runtime 核对 `cleanup_confirmed`、`cleanup_diagnostic` 中的 Engine 与隔离结果。清理和关闭是两个动作。原任务解绑且清理已确认后，所有者可手动关闭，核对 `WorkerSessionClosed.v1` 和槽位释放。升级不会代替用户修改旧任务或释放无归属证明的预留。

升级后若日志出现 `defer Runtime until Backend restarts on verified Docker Engine`，按日志中的 Runtime ID 查原部署。旧记录缺少 Engine 归属且找不到容器时，该任务可能仍显示 `running`。Backend 保留槽位，其他会话和报告仍可访问。核实原 Engine 和数据目录后再在原环境重启 Backend。只有容器 ID、管理标签和代次都匹配，才会补记归属。不要手填 Engine ID 或手动释放槽位。

## 所有权与状态机

```mermaid
stateDiagram-v2
    accTitle: 单次 Runtime 恢复
    accDescr: 确认旧实例失去写权限后才能替换。恢复原会话并通过健康检查才算成功，任一环节无法证明安全则耗尽本次恢复。
    [*] --> open: "one eligible hard signal"
    open --> fencing: "persist phase intent"
    fencing --> provisioning: "old write authority proven absent"
    provisioning --> reattaching: "generation N+1 container recorded"
    reattaching --> verifying: "exact AgentSession continuity proven"
    verifying --> recovered: "healthy for 30s or durable progress"
    open --> exhausted: "lifecycle preemption"
    fencing --> exhausted: "fence unproven"
    provisioning --> exhausted: "single replacement failed"
    reattaching --> exhausted: "AgentSession identity or capability unproven"
    verifying --> exhausted: "health regression"
```

PostgreSQL 是 incident、phase intent、replacement identity、mount fence、heartbeat 和 idempotency result 的唯一权威。Docker、文件系统、Runtime secret 和 ACP 是事务外副作用；Backend 重启后按已持久化 phase 与 exact resource identity 继续 reconciliation，不重新分配 generation。

关键不变量：

- 一个 WorkerSession 同时最多一个非终态 `RuntimeRecoveryIncident`
- 同一连续 incident 的 `attempt_count` 只能从 0 变为 1
- Task、WorkerSession、WorkerRun、AgentSession、WorkingCopy 和原 AgentTurn deadline 不变
- replacement 使用更高 generation、ChannelEpoch 和全新 Runtime secret
- old-generation control/event、Display mutation 和 Artifact publication 不得成为当前权威
- deadline 或 absolute expiry 到达时，既有生命周期规则优先并 fencing 当前恢复资源
- fencing、provision、reattach 或 verify 任一步失败即 `exhausted`，不 crash loop

## 配置与启停

| 配置 | 默认 | 含义 |
|---|---:|---|
| `SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED` | Compose `0`；裸 Backend `0` | 是否允许创建新的自动恢复 incident；完整 fixed-image fault gate 通过前只在受控验收中显式设为 `1` |
| `SWITCHBACK_M1_WORKER_DELIVERY_ENABLED` | Compose `1` | recovery 依赖完整 Worker delivery，关闭时不能单独开启 |

当前稳定窗口是服务端固定 30 秒，不接受 Task/Agent 输入。AgentTurn 24 小时 hard deadline 与 WorkerSession 14 天 absolute expiry 在恢复期间继续流逝。

在默认部署关闭新事件前，先检查[密钥路径和部署归属](../guides/local-stack.md#先检查配置)。下面的命令会重新构建镜像并更新服务。专用部署须沿用自己的 Compose 覆盖和数据根，在原部署中更新 Backend 配置。

```bash
SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED=0 make local-up
```

关闭后不会再从新故障创建 incident；已经持久化的非终态 incident 仍会继续收敛为 `recovered` 或 `exhausted`，避免留下双写 authority。回滚不会删除 migration `000013`、incident、Trace 或 Artifact 数据。

### 隔离 relay 的 Codex 冷恢复

在独立验收库和原 Engine 上启动专用 Backend，保留原 WorkingCopy、Agent 状态和容量预留。先停止旧 Backend，确认旧 Worker 已退出。不要将这个入口用于常驻多 Session 服务。默认 Compose 不传递这个开关。

- 在 Backend 显式设置 `SWITCHBACK_RELAY_CODEX_RECOVERY_SESSION` 为目标 `worker-session-<32 位小写十六进制>`，并启用 `SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED=1`。使用已验证的仓库快照、固定 Engine 和隔离 relay 的 token 文件。关闭 YHC 和 Assistant，不挂载供应商密钥。
- 仅处理指定 Session 下发起人、当前 Task、Run、原 Engine 预留和仓库快照均匹配的 `deepseek-codex-first-report-v1` 手动验收任务。专用 Backend 不派发排队任务或新 Turn。
- 已交付场景要求当前 Run 和 Turn 均已结算，Task 仍为 `delivered`。返工缺少独立快照时，最多沿同一 Task、Session、Runtime 和 AgentProfile 的 64 条连续返工关系追溯初始摘要。核对任务版本、产物和评审回执不变。
- 活跃场景要求当前 Run 有自己的工作副本基线，Task 和 Run 均为 `running`，原 Turn 已 `consumed`、未到期且未进入结算。ACP 恢复原 AgentSession 后，若无法确认旧请求的执行结果，保留健康的新 Runtime，原 Turn 以 `recovery_continuity_unproven` 终止。Task、Run 和 Session 一起进入 `waiting_user`。此时 incident 的 `recovered` 只表示 Runtime 已恢复，`continuity_status` 仍为 `unproven`。由发起人核对已有改动和外部副作用后再决定后续操作。
- 两种场景均须核对原通道已被隔离、generation 只增加一次、原 AgentSession 身份不变，且没有重发 prompt、重复工具调用、增加 relay 请求或再次预留容量。
- 等目标 incident 收敛后，停止专用 Backend 并移除 Session 变量，再按原配置启动普通 Backend。开关不改变数据表或原有连续性配额。

## 运行检查

先按[工作台的可见字段](../guides/troubleshooting.md#怎样判断恢复走到哪一步)取得 Session、Run 和故障时间。以下命令适用于维护者管理的默认栈。先确认 Engine 和项目，使用覆盖文件的栈沿用原清单。日志留在本地，避免复制凭据或原始请求。

```bash
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml ps
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml logs --tail=200 switchback-backend
docker ps -a --filter label=com.switchback.managed=worker-runtime
docker volume ls --filter label=com.switchback.managed=runtime-secret
```

核对故障前后的容器 ID、generation 和心跳。原容器、原代次重新接入属于热重连。若出现新容器，核对旧通道被拒、代次只增加一次、Session 与 Run 不变以及 AgentSession 连续性。对工具写入另查目标回执。

[WorkerDetail 投影](../../internal/eventingprojection/adapter/postgres/materializer.go)只取 Session 最新事件，不返回 `incident_id`。[页面](../../web/src/features/worker/WorkerDetailPage.tsx)在当前代次恢复、原 Turn 结果未知且仍等待用户输入时保留提示。其他已恢复事件可在「运行诊断」查看最新状态。

查历史事件时，在支持绑定参数的只读客户端把 `$1` 绑定到目标 Session ID。按发生时间、代次和 `evidence_at` 找到对应行，核对 `incident_id`、`trigger` 与 `fence_status`。用该行的 `worker_run_id`、`agent_turn_id` 追踪当时的执行记录。两列都[允许为空](../../migrations/000013_single_runtime_recovery.sql)，不要用工作台当前的 ID 补填。

```sql
SELECT incident_id, worker_session_id, worker_run_id, agent_turn_id, opened_at,
       failed_runtime_instance_id, failed_generation, replacement_runtime_instance_id,
       replacement_generation, trigger, phase, attempt_count,
       fence_status, continuity_status, outcome_reason,
       evidence_ref, evidence_at, revision, updated_at
FROM runtime_recovery_incidents
WHERE worker_session_id = $1
ORDER BY opened_at DESC, incident_id DESC;
```

## 故障处置

| 现象 | 判断 | 动作 |
|---|---|---|
| 长时间无模型输出但 heartbeat 新鲜 | `active_quiet`，不是恢复条件 | 保持 Turn，等待原 deadline 或明确 hard signal |
| `suspect` | 45 秒未收到有效 heartbeat | 暂停新 dispatch，检查 control/container/process |
| `recovering_runtime` 停在 fencing | 旧容器或 mount 独占未证明 | 不手工启动 replacement；修复 Docker 后让 reconciliation 收敛 |
| `recovery_continuity_unproven` | ACP 能连接但旧 Turn/Tool effect 不可证明 | 保持同一 Run/Session waiting_user，由用户明确决定后续 |
| `runtime_fencing_failed` 且 `attempt_count=0` | 旧实例尚未确认隔离，未发起重建 | 先查 [relay 权限与隔离步骤](../../internal/localproduct/runtime_recovery.go)，再查容器和挂载证据 |
| Turn 终止为 `runtime_recovery_failed` | 恢复已终止，尝试次数要看 incident | 对照 `attempt_count`、`outcome_reason` 与[结算逻辑](../../internal/workerruntime/adapter/postgres/recovery_advance.go)，核查清理作业。禁止自动再次重建 |
| `agent_turn_deadline` | 原始 deadline 在恢复中到达 | deadline 结果权威，不延长或新建 Turn |
| `worker_session_absolute_expired` | Session 14 天边界到达 | 按 expiry contract 终止 Session；续作只能派生新 Session |
| replacement 有容器/secret 残留 | cleanup 尚未确认 | 保留 waiting state，运行 durable cleanup reconciliation，直至精确资源不存在 |

不要通过删除数据库行、手工递增 generation、复活 closed/expired Session、重放 prompt 或复用旧 SecretLease 修复恢复失败。

## 自动验收

[固定镜像验收](m1-worker-runtime-recovery-manual-acceptance.md#自动基线)会使用真实 DeepSeek 额度。先核对独立 Engine、数据库和密钥权限。

`make runtime-recovery-acceptance` 收集两类证据。

- PostgreSQL integration suite 的实际通过 test 名称；
- 固定镜像下由 acceptance driver 手工编排的 `idle_between_turns_manual_replacement`，包括 generation 1 清理、generation 2 启动、exact AgentSession 保留、两次独立 prompt、源测试文件不变、已知 token 不落盘和零容器/secret 残留。

后者不经过生产 `RuntimeRecoveryService`/Backend ownership coordinator，因此报告会明确记录 `production_recovery_path=false`。`outcome=passed` 只表示本次已执行证据通过；只有 `enablement_ready=true` 且 `missing_enablement_scenarios=[]` 才表示完整启用门禁通过。当前 Backend restart、active-turn、failed fencing/replacement、stale-event fixed-image 与 security termination preemption 尚未闭环，默认 gate 必须保持关闭。

报告路径以命令最后输出的 `runtime_recovery_acceptance=` 为准。字段见[人工验收](m1-worker-runtime-recovery-manual-acceptance.md#自动基线)与[协议](../contracts/core-protocols.md#runtimerecoveryincident-v1)。
