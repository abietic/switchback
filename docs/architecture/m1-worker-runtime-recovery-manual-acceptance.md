# M1 Worker Runtime 单次恢复人工验收

> 下文是场景与通过标准。[Codex relay 实测](../status/codex-recovery-2026-12-25.md)区分已交付与执行中断。真实模型和故障注入需要与当前验收环境匹配的授权。

_目标：证明 Runtime generation 可以安全替换一次，同时逻辑执行 identity、原 deadline 和持久证据保持一致。_

## 默认部署如何复测退出

保持 `SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED=0`。按[独立测试库说明](../contributing/verification.md#postgresql-与完整-go-回归)运行集成测试并检查跳过项。[退出回归](../../internal/localproduct/runtime_live_loss_integration_test.go)用模拟容器状态核对任务、旧记录归属和清理。用 Node.js 24 从仓库根目录运行 `node --test images/worker/codex-acp-lifecycle.test.cjs`，核对哪些子进程退出会关闭 ACP。这两步不调用模型。

验证真实容器时，按[主线六单对照](../status/README.md#worker-退出后还会卡住吗)在独立 Engine 上使用测试占位密钥和隔离的模拟上游。每种故障单独创建 Task，让上游发出首段文本后暂缓结束。核对原容器 ID、Session、Run 和代次后再操作，保持 Backend 运行，按[默认部署退出处理](m1-worker-runtime-recovery-operations.md#默认部署如何处理退出)检查。健康单正常结束。最后重启测试 Backend，核对六单历史、报告摘要和请求总数。

这组手工对照不运行下方的真实 DeepSeek 基线。[首报模拟服务](../../test/acceptance/firstreport/stub_upstream.py)会在最多 25 秒后继续答复，首报脚本要求交付成功，不能据此判断异常退出。

## 通过标准

启用自动替换后，核对以下各项。

- 一个 eligible hard signal 只产生一个 incident 和一个 replacement
- WorkerSession、WorkerRun、AgentSession 与 WorkingCopy 不变
- Runtime 从 generation 1 变为 generation 2，ChannelEpoch 与 SecretLease 更新
- 旧容器和旧 secret volume 在 replacement 获得写权限前已确认清理
- 恢复不会自动重放 generation 1 的 prompt 或 Tool 调用
- 标记 `recovered` 前须确认 replacement 健康、原 AgentSession 已恢复，并单独记录原 Turn 的连续性结论
- deadline/absolute expiry 可以抢占恢复，且不会被重置
- 恢复耗尽时进入可操作的 waiting-user 状态，不启动 generation 3
- 旧 generation 不能发布当前 Artifact 或 Display mutation
- 最终没有本次 Runtime container/secret volume 残留，源测试文件保持不变，未在输出中发现已知 token

## 自动基线

[验收脚本](../../scripts/run-runtime-recovery-acceptance)先运行 PostgreSQL 集成测试，再启动[真实提供方测试](../../scripts/run-real-provider-acceptance)。后者会构建或复用镜像并消耗真实 DeepSeek 额度。此步骤不会启动本地产品栈。

- 使用专用 Docker Engine，核对本轮镜像、网络与测试容器的归属。需要 Go、Docker、jq 和 shasum。
- `SWITCHBACK_TEST_DATABASE_URL` 未设置时脚本会启动临时 PostgreSQL。已设置时核实指向本次允许改写的独立测试库。
- 把 `SWITCHBACK_DEEPSEEK_KEY_FILE` 设为该环境中权限 `0600` 的凭据文件绝对路径。确认有权使用后，从仓库根目录运行。

```bash
SWITCHBACK_DEEPSEEK_KEY_FILE="${SWITCHBACK_DEEPSEEK_KEY_FILE:?set the approved key file path}" \
make runtime-recovery-acceptance
```

成功时将最后一行 `runtime_recovery_acceptance=` 右侧的路径赋给 `REPORT`，再从同一工作目录核对本次报告。

```bash
jq '{
  outcome,
  enablement_ready,
  missing_enablement_scenarios,
  deterministic_integration,
  fixed_image: {
    outcome: .fixed_image.outcome,
    profiles: [.fixed_image.profiles[] | {
      recovery_attempted,
      recovery_scenario,
      production_recovery_path,
      replacement_runtime_generation,
      agent_session_preserved,
      no_prompt_replay,
      identity_cardinality,
      managed_container_residue,
      managed_secret_volume_residue
    }]
  }
}' "${REPORT:?use the reported acceptance path}"
```

当前自动基线预期 `outcome=passed`、`enablement_ready=false`，并显式列出尚缺的 enablement scenarios；fixed-image profile 必须是 `recovery_scenario=idle_between_turns_manual_replacement`、`production_recovery_path=false`。该 profile 的 identity cardinality 为 1 WorkerSession、1 WorkerRun、2 Runtime、1 AgentSession、2 AgentTurn，且两个 residue 字段均为 0。

不得把 `outcome=passed` 单独解释为生产自动恢复可启用。完整通过标准是 `enablement_ready=true`、`missing_enablement_scenarios=[]`，且所有 required scenario 都有 production/fixed-image evidence。

## 本地产品观察

以下是受控演练的预期结果。默认部署的恢复开关为 `0`。先检查[本地配置](../guides/local-stack.md#先检查配置)和[目标 profile 的恢复条件](m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)。隔离 relay 必须沿用专用部署配置，不能只打开通用开关。

1. 仅在已授权的独立测试部署启用 `SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED=1`。读回 Backend 实际配置，确认目标 Session 支持本次恢复。准备一个会执行两个独立 Turn 的任务。
2. 记录 Task、WorkerSession、WorkerRun、AgentSession、Runtime generation、AgentTurn `started_at/deadline_at`。
3. 第一个 Turn 完成后，在第二个 Turn 之前终止当前 Worker container；不要删除 Session 数据目录。
4. 打开 WorkerDetail，观察 `recovering_runtime` 及 phase 从 fencing 到 verifying。
5. 等 replacement 满足稳定窗口后发送一个新的显式 Turn。
6. 核对新 Turn 使用原 AgentSession 与 WorkingCopy，旧 prompt 没有再次执行。

记录本轮结果后，在原部署恢复之前的配置，确认开关、资源和清理结果。若已有未完成的恢复事件，关闭开关后继续核对该事件的最终状态。

将 `SESSION_ID` 设为详情页中本次的完整 WorkerSession ID。在同一 Engine 上只读检查容器和卷。

```bash
docker ps -a --filter "label=com.switchback.worker-session-id=${SESSION_ID:?set the test Session ID}"
docker volume ls --filter "label=com.switchback.worker-session-id=${SESSION_ID:?set the test Session ID}"
```

禁止把 `docker start` 旧容器、复制旧 secret、修改数据库 generation 或重发旧 prompt 当作验收步骤。

## 隔离 relay 的活跃 Turn 中断

此项只验证 [指定 Codex Session 的恢复路径](m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)，不改变默认开关或完整验收门禁。

1. 使用独立 Engine、空数据库和无外部路由的本地假上游。创建一个手动验收的编码 Task。让工具执行一次可计数的文件追加并运行测试，假上游收到工具结果后挂起最终响应。
2. 核对 Turn 为 `consumed`，记录原身份、deadline、文件摘要、请求数、工具执行次数、连续性配额与 revision、Engine 预留数。只对该测试 Worker 发送 SIGKILL，确认原容器以 137 退出。
3. 按运行手册切到指定 Session 的恢复 Backend。确认旧通道已隔离，只有一次替换，ACP 仅恢复原 AgentSession。观察至少 105 秒，覆盖心跳超时阈值和健康稳定窗口。
4. 核对原 Turn 以 `recovery_continuity_unproven` 终止。Task、WorkerRun 和 Session 同时处于 `waiting_user`。确认只有一条启动命令、一次 prompt 和一次文件追加，文件摘要、请求数、配额及预留均未变化。
5. 切回普通 Backend，确认同一 replacement 进程重连，ACK 和心跳继续推进。再次核对 Task 状态与身份，不提交新的 Turn 或 Accept。

## 负向矩阵

| 场景 | 注入方式 | 预期 |
|---|---|---|
| 重复 hard signal | 同一 failed generation 先后报告 container missing、authenticated ACP EOF、heartbeat unhealthy | 一个 incident、一个 Outbox 语义结果、一个 replacement |
| 仅 WorkerControl transport close | 断开 gRPC，但保持原 Shim/container 存活并让 exact generation/epoch 重新完成 resume | 只记录 disconnect/reconnect；不创建 incident、不替换 Runtime、不重置 first-heartbeat anchor |
| ResumeComplete 后无首心跳 | 记录首次 `ResumeComplete` anchor，分别推进服务端时间至 T+44.999、T+45、T+90 | T+45 前仍 awaiting；T+45 为 suspect；T+90 普通 Runtime 仅打开一个 `heartbeat_unhealthy` incident，replacement 则以 `replacement_first_heartbeat_timeout` 耗尽现有 incident 且不创建 nested incident |
| 首心跳与 suspect 竞态 | 在 T+45 evaluator 提交前后送达一条 sequence/control sequence 均合法且 receive time 早于 T+90 的真实 heartbeat | watchdog 最终 `satisfied`，保存真实 sequence 与 receive time；pending T+90 command 被取消，Runtime 不进入 unhealthy |
| first-heartbeat watchdog 期间 Backend restart | 首次 `ResumeComplete` 后、真实 heartbeat 前重启 Backend，并让原 due time 跨过 T+45 或 T+90 | startup 在开放普通 dispatch 前 drain 到期 watchdog；liveness 使用原 heartbeat/watchdog anchor，不按 restart/reconnect 时间重置 |
| journal/observation 崩溃或 backlog 窗口 | 在更早 business event 尚未 applied 时，让一条合法 heartbeat 以 `received` 留在 durable journal，并在 watchdog evaluator 前重启或停住 ordered pump | T+45/T+90 evaluator 在原 Session/Runtime/watchdog 锁内先补 observation、satisfy proof 与普通 liveness command，但保持 heartbeat `effect_status=received`、不推进 `event_applied_sequence`；ordered pump 后续按序 duplicate-safe apply |
| 多条 journal heartbeat 积压 | 在同一未 applied business event 后顺序写入两条 T+90 前的合法 heartbeat | 第一条冻结 first-heartbeat proof，普通 observation 推进到第二条的 sequence/receive time；只保留一个以最新 heartbeat 为 anchor 的 pending liveness command |
| 无效或边界 journal heartbeat | 分别写入无法严格解码的 heartbeat payload，以及 `created_at == unhealthy_due_at` 的合法 payload | 两者都不能 satisfy watchdog 或创建 observation；T+90 仍按原 anchor 收敛为 unhealthy/recovery |
| fencing 无法证明 | 让精确 cleanup 返回未确认 | incident exhausted，不创建 replacement，durable cleanup/reconciliation 可见 |
| replacement provision 失败 | 在 generation 2 容器创建处失败 | attempt=1，Session/Run/Task waiting_user，不创建 generation 3 |
| ACP 无法恢复 | replacement 无法 resume/load 原 AgentSession | incident `exhausted`，不重放 prompt |
| 隔离 Codex 活跃 Turn 结果未知 | 原 AgentSession 已恢复，无法确认在途请求的结果 | 健康稳定后 incident `recovered`，Turn 连续性仍为 `unproven`，等待用户操作 |
| stability window 内退化 | replacement heartbeat 失效或 runtime 非 active | incident exhausted，不再尝试 |
| deadline 抢占 | 把服务端时间推进至原 AgentTurn deadline | Turn/Run `timed_out:agent_turn_deadline`，Session/Task waiting_user |
| absolute expiry 抢占 | 把服务端时间推进至 Session absolute expiry | Session expired，Task 依 expiry contract 收敛，恢复资源被 fencing |
| 旧代际晚到 | 用 generation 1/旧 ChannelEpoch 提交 event 或 Artifact publication | current aggregate/Display/Artifact 不变 |
| 默认部署，自动替换关闭 | 在独立测试栈用模拟上游保持单个 Turn 执行，分别终止 Worker 容器、Codex 子进程和 ACP 进程 | 不重启 Backend。按[退出处理](m1-worker-runtime-recovery-operations.md#默认部署如何处理退出)核对原任务、隔离和清理。没有新增恢复事件或第二次请求，已有事件继续处理 |
| 重启与旧记录 | 在隔离库准备两条缺少 Engine 记录的任务。一条保留带原标签的容器，另一条已找不到容器。启动后在首个新心跳前移除刚重连的测试容器 | 已核实的一条补记 Engine，移除后转入 `waiting_user`。另一条保留状态和槽位。Backend 可用，已交付报告摘要不变 |
| EOF 前积压 | 用[数据库回归](../../internal/localproduct/runtime_live_loss_integration_test.go)在已接收、未应用时断连，覆盖心跳、ACK、模型观测和普通更新 | 保留接收时间和观测回执。无法扫描时只记缺失原因。未知消息、非法 ACK 或内容被改动时整批回滚 |
| 对照与竞争 | 保留健康容器，只改名。另测已接收正常终态时发生退出 | 改名不触发丢失，已有结果不被覆盖。按[集成测试](../../internal/localproduct/runtime_live_loss_integration_test.go)复核断连、截止时间与取消顺序 |

## 证据记录

每轮人工验收至少记录：

- exact incident/session/run/turn/runtime identities
- failed/replacement generation 与 ChannelEpoch
- incident phase/revision/attempt/outcome reason
- 原始 AgentTurn `started_at/deadline_at`
- first-heartbeat watchdog 的 immutable anchor/revision、T+45/T+90 due time、terminal status/reason，以及真实首心跳的 heartbeat/control sequence 与 server receive time
- fence/cleanup/continuity/health 的引用，不复制 secret 或 provider payload
- Task/Session/Run 的最终状态
- 本次容器和 secret volume residue 数量
- 自动报告路径和 checksum

发现任何 prompt 重放、generation 3、双容器可写、deadline 被延长、AgentSession identity 改变或残留未被 reconciliation 管理，均判定失败并保持功能 gate 关闭。
