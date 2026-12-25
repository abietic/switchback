# Assistant 与 Task 的开发约束

以下条目约束对应范围的设计和实现。先在[源码导航](../agent-navigation.md)核对入口、profile 和版本，部署覆盖见[验收记录](../status/README.md)。

## Assistant 开发约束

- Assistant 负责澄清、规划、总结、派发，不直接运行长时间开发任务。
- Conversation 可以在 Workspace 未解析时进行 tenant/user-scope 的脑暴和澄清；在加载 Workspace-scoped Truth/Inspiration/Repository/Trace/Artifact、提交 TaskSpec 或创建/复用 WorkerSession 前，必须取得显式且当前有效的 WorkspaceContextResolution。
- 首次 `unresolved -> Workspace` 可在原 Conversation 内完成；一旦 Conversation 已有 resolved Workspace 历史，`W1 -> W2`、`W1 -> cleared` 或 W1 Membership/Policy 撤销必须执行 Interaction-owned `ConversationRollover`，在同一飞书 topic 下创建 successor Conversation，并把 predecessor 标记为 `superseded` 只读。切回 W1 也创建新 generation，不得复活旧 Conversation。
- ConversationRollover 必须在一个事务中重验 binding/source revision 与幂等键，创建 target Conversation/WorkspaceContextResolution/ConversationHandoff，推进 ChannelThreadBinding、冻结 source 并写 Outbox；事务内禁止模型、对象存储、provider 或远程上下文调用。
- 默认 ConversationHandoff 只允许结构化 Workspace-neutral goal/constraint/assumption/blocker，不复制 raw Turns、旧 summary、Workspace Truth、Repository、Task/Worker/Trace/Artifact refs 或 Tool output。受保护跨 Workspace carry-over 是独立显式动作，逐 source 重验 W1 read、W2 target-context permission、classification 和 intent evidence；模型 summary 不授予携带权限。

### 澄清、就绪度与创建意图

- Assistant 负责用类似 brainstorming/clarify 的交互循环判断需求是否足够明确；TaskSpec validator 只做结构、权限和策略硬校验。
- Assistant 必须按版本化 TaskReadinessPolicy 生成 TaskReadinessAssessment，对 goal、deliverable/acceptance、scope/target、constraints、context/access、risk/approval 和 execution policy 标记 `known`、`assumed`、`blocking_unknown` 或 `not_applicable`。只有 validator 通过且不存在 `blocking_unknown` 时才能派发。
- 低风险、可逆细节可以使用策略允许且写入 TaskSpec 的显式 assumptions；权限、冲突目标、生产/外部/不可逆副作用、关键访问缺失和不可验证目标不能靠默认值绕过。Assistant 每次只问一个当前最高优先级阻塞问题；连续三次澄清问题后必须产生 ClarificationCheckpoint。用户选择继续后重置下一组三问预算，不形成整个会话硬上限。
- ClarificationCheckpoint 只有在无硬阻塞且 validator 通过时才允许向 TaskDraft initiator 展示绑定 exact revision 的“接受假设并创建”；该动作同时生成新 assessment 与 creation intent。否则只允许继续澄清、缩小范围或取消。用户要求“直接做”也不能豁免权限和硬阻塞。
- Prompt 构建需要有预算意识，不能无限加载历史、Truth、文档和 Skill。
- Assistant 输出给 Worker 的 Task Spec 必须包含目标、上下文、约束、验收标准、审批/副作用策略、可用能力和运行配置；不得携带用户可选的执行时长或预算字段。
- TaskSpec 还必须携带与 exact TaskDraft/spec digest/readiness/Workspace/actor 一致的 active `creation_intent_ref`。Ready assessment 不能单独授权创建；private/API 明确请求可按 TaskCreationTriggerPolicy 生成 intent，澄清导致实质变更后需确认最终 ready draft。
- 派发时 TaskSpec `workspace_id` 必填，并绑定 workspace-resolution 与 Membership evidence。Task Orchestration 不得为缺失 workspace 的 TaskSpec 静默推断或创建 Workspace；新 Workspace 必须先经独立、幂等、显式的 CreateWorkspace/选择动作。
- 对话 Turns 应在阶段性完成或窗口达到阈值后写入对象存储 JSONL；归档必须记录 Conversation generation、Workspace scope snapshot、resolution revision 和 rollover lineage。ContextCompiler、搜索/导出与 Evolution 不得仅因同一 provider topic/lineage 合并不同 Workspace generation 的受保护内容。
- Assistant 使用 Truth 时，应能追踪 Truth 来源，避免把不可靠记忆当事实。

## Task Orchestration 开发约束

- P0 采用“轻量 Task + WorkerSession 主交互面”。Task 是交付跟踪记录，不是第二个重型工作流产品；其最小字段包括不可变 TaskSpec snapshot、TaskInitiator、Workspace、可选 requested/assigned WorkerSession、current WorkerRun、result refs、`acceptance_mode`、status 和 revision。
- Task 状态固定为 `queued`、`running`、`waiting_user`、`delivered`、`completed`、`failed`、`cancelled`。不要增加 drafted/validated/starting/succeeded/timed_out 等与 TaskDraft 或 WorkerRun 重叠的状态。
- `acceptance_mode=auto|manual`。report-only 且验收证据可确定时可自动完成；patch 默认 manual。manual Task 的阶段结果进入 `delivered`，initiator 可 accept 或通过 Worker 反馈要求 rework，后者创建新 WorkerRun 并回到 `running`。
- P0 不建立 TaskSaga、TaskAttempt、FollowUpTaskProposal 或 TaskActionGrant 公开聚合/协议。Task 状态是唯一业务权威；实现内部可以复用 state-machine helper，但不能形成第二套 revision/terminality。
- Task Orchestration 接受 TaskSpec 时必须重验显式 `workspace_id`、WorkspaceContextResolution revision、Tenant/WorkspaceMembership、creation intent 和策略，并写入不可变 snapshot；缺失、stale、revoked 或跨 Tenant 时不得创建 Task/Transition/Outbox。
- Task 创建、状态推进、TaskTransition 和 owner-stream Outbox 必须在一个 PostgreSQL 事务内按 expected revision/idempotency key 收敛。事务内禁止网络、容器、模型、文件复制和外部 provider 调用。
- retry、deadline、reminder、reconciliation 可使用通用 ScheduledCommand。Poller 使用 `FOR UPDATE SKIP LOCKED`、短 lease、单调 fencing token 和 expected Task/Run revision，只提交幂等应用命令；它不直接执行副作用，也不形成新的领域聚合。

### 返工与会话复用

- Task 非终态或 `delivered` 时，对该交付的直接 Worker 反馈保持同一 Task 并创建/加入新 WorkerRun。RuntimeInstance 崩溃恢复仍属于原 WorkerRun，只递增 generation，不能伪装成返工或重试。
- Task 终态后的直接 AgentTurn 形成 standalone WorkerRun，可带 `origin_task_id`，不得改写旧 Task。新的可跟踪交付只接受认证用户的明确创建指令或显式 TaskSpec；Agent 可以建议，但模型推断、生成文本和范围扩大不能作为授权。
- 复用既有 WorkerSession 必须有认证用户对 exact `worker_session_id` 的显式 WorkerSessionTargetIntent；Workspace 相同、最近活动、唯一 idle Session、related ref 或模型推断都不能触发复用。没有精确目标的新 Task 默认在同一授权 Workspace 分配新 WorkerSession；busy session 不被隐式 interrupt，expired session 不能被复活。Workspace 访问撤销时 fail closed。
- 显式复用默认 `inherit_current`：继承目标 Session 当前 WorkingCopy、持久 Agent state/context、AgentSession 和未提交变更，禁止静默 reset/clean/stash/checkout。要求 clean/exact base 时必须新建 Session 或阻塞等待显式动作，不得原地清理被复用 Session。

### 终态会话与派生续作

- `closed/expired` WorkerSession 是不可重开的终态 identity，只提供权限过滤后的只读 Timeline/Trace/Artifact/checkpoint。继续工作必须由真实用户显式 `CreateWorkerSessionContinuation`，绑定 source Session revision 与 exact durable checkpoint，创建新的 WorkerSession/WorkingCopy/AgentSession，并记录 `continued_from_worker_session_id` 与 `continued_from_checkpoint_ref`。
- P0 必须区分 LiveWorkerState 与 WorkerSessionContinuationCheckpoint：非终态 WorkingCopy、Agent state、Trace/control cursor 持续保存在 WorkspaceStorage，用于同 Session Runtime generation 恢复；不可变 continuation checkpoint 只在 AgentTurn terminal、进入 `waiting_user`、阶段结果和 graceful close 等语义边界 best-effort 生成。P0 不提供周期/字节阈值或数值 RPO；强制 host/storage failure 只展示 latest proven checkpoint 的 capture time、digest 和 coverage warning。
- WorkerSessionContinuation 必须重新校验 Tenant/WorkspaceMembership、policy、checkpoint readability 和 continuity quota。新 Session 不继承旧 Runtime generation、ChannelEpoch、dispatch permit、queue position、ApprovalGrant、RepositoryAccessGrant、SecretLease 或其他 Session-scoped authority；允许带入的 ContextPack/Artifact refs 必须显式选择并重新鉴权。
- 每个 WorkerRun 在首次 Agent prompt、Tool 调用或 WorkingCopy 写入前必须持久化 WorkerRunStartSnapshot，记录 resolved context policy、AgentSession refs、WorkingCopy checkpoint/manifest digest、base WorkspaceRevision、dirty state、前序 Task/Run refs 和服务端时间。

### 执行占用和绝对到期

- P0 以 WorkerSession 串行化顶层执行：同一时刻最多一个 `bound_task_id` 和一个 `active_worker_run_id`。Task 可在 `queued` 时引用目标 Session，但只有 Worker Runtime 幂等接受 StartWorkerRun 后才取得 execution slot；冲突返回 `session_busy`，由 Task Orchestration 保持排队或显式分配另一 Session。
- `running/waiting_user/delivered` Task 通常保持 Session binding，直到 `completed/failed/cancelled` 才释放；唯一 P0 非终态例外是 WorkerSession 14 天 absolute expiry。此时旧 Run 终态、current binding 清空并写入 TaskSessionLineage；manual delivered 结果仍可接受，返工必须显式派生新 Session/Run。standalone WorkerRun 只能在无 bound Task 和无 active Run 时启动。
- WorkerSession absolute expiry 必须先 fencing 新命令/lease 并证明旧 Runtime 已失去 WorkingCopy 写权限；无法证明时 Session 保持 `lost` 且继续占 quota，禁止创建可写 continuation。确认后 active Run 以 `timed_out:worker_session_absolute_expired` 终止，Session `expired`，晚到结果只写 Trace。
- WorkerSessionExpiryOutcome 必须携带 exact Session/Run revisions、latest proven checkpoint、Artifact 完整性、cancel/fencing 证据、外部副作用不确定性和 bound Task ref。Task Orchestration 幂等消费：queued/running/waiting_user 进入或保持 `waiting_user:worker_session_expired`，delivered 保持 delivered，terminal Task no-op。
- Task 维护一个可空 current `worker_session_id` 与有序 `worker_session_lineage`。expiry 清空 current Session/Run 并追加 lineage；只有 TaskInitiator 的 `ContinueTaskInNewWorker` 可把 waiting_user/delivered Task 转回 queued、提交 Task-owned continuation allocation request，并在新 Session 正常 dispatch 后创建新 WorkerRun。Workspace owner 仍只有 emergency cancel。
- `ContinueTaskInNewWorker` 必须携带真实 TaskInitiator、exact Task revision、expiry outcome、durable checkpoint 和 idempotency key；P0 没有续作预算、Task 累计时长或时间授权。新 Session/Run 仍重新校验当前权限、配额、checkpoint 与 14 天 Session 生命周期。
- 外部 non-idempotent/unknown effect 未核查时不得 continuation/retry。旧 partial report/patch 保留 source Run/checkpoint provenance，不得单独触发 auto acceptance；delivered 前已提交的完整结果不因 Session expiry 降级。

### 队列、配额与派发许可

- 只有已分配 WorkerSession 的 Task 才进入该 SessionTaskQueue 并获得 `session_queue_sequence`。未携带 exact Session target intent 的新 Task 保持 queued，并先分配新 Session；不得进入任意既有 Session 队列。
- P0 WorkerSessionContinuityQuota 按 `(tenant_id, user_id)` 计数，默认上限 10。`allocating/interactive/running/recovering/waiting_user/idle` 各占一个槽位；`lost` 在 reconciliation 完成前继续占用；只有 `closed/expired` 完成终态与 quota release 提交后不再计数。queued/unassigned Task 与 pending WorkerSessionContinuation 不占槽位。
- 配额满时，合法新 Session 请求按 Tenant/User 单调 `session_allocation_sequence` 进入 SessionAllocationQueue。Task 保持 `queued`、`worker_session_id=null`、`allocation_wait_reason=session_capacity`；WorkerSessionContinuation 保持 pending allocation。不得自动复用、reset、close 或 evict 既有 Session；用户可关闭可终止 Session、显式复用 exact Session 或取消请求。
- SessionAllocationQueue 与 SessionTaskQueue 是两个协议。前者在分配 Session 前按 Tenant/User FIFO 等容量，后者在分配后按 Session FIFO 等 execution slot。容量释放事件丢失必须由 reconciliation 恢复，且一个合法 allocation head 不得被后到请求越过。
- Worker Runtime 的 WorkerSessionAllocator 是 SessionAllocationQueue sequence/FIFO 与 continuity quota 的单 owner。Task Orchestration 只提交 Task-owned allocation request，Continuation application 只提交 source/checkpoint-bound request；二者不能各自分配序号或绕过统一队头。
- Worker Runtime 必须在同一事务中按 expected quota revision/idempotency key 预留连续性槽位并创建 `allocating` WorkerSession；并发分配不能超过上限，响应丢失返回原 Session identity。Session 终态与 quota release 同事务，容器/存储清理可异步。
- SessionTaskQueue 按 WorkerSession 独立使用服务端单调 `session_queue_sequence` 做稳定 FIFO。重复 enqueue 返回原序号；P0 只允许取消、显式把 queued Task 改派到另一 exact Session 尾部，或改派到新建 Session，不实现 priority、reorder 或 preemption，Task 展示 priority 不影响执行顺序。
- 所有新顶层 Run 都需要短期单次 SessionDispatchPermit。Task 只为当前 queue head 取得 permit；standalone prompt 仅在队列为空时取得 permit，因此不能抢占更早 queued Task。slot-release event 丢失必须由 reconciliation 恢复。

### 操作权限和副作用

- Task 创建时固化 TaskInitiator。P0 只有 initiator 可继续交互、accept、rework、cancel 和 reassign queued session；current Workspace owner 只有 emergency cancel。可见性、Conversation controller、Workspace editor/reviewer、群披露和 Artifact review 都不产生这些权限。
- accept/rework/cancel/reassign-queued-session command 必须携带真实 actor、exact target、expected Task revision 和 idempotency key。ApprovalGrant 只授权受保护 Tool/外部操作；P1 若增加 TaskActionGrant，也不得将可见性误作权限。
- `waiting_user` 的 TaskTransition 同事务记录 reason 和允许动作。48 小时 WorkerSession idle clock 按既有规则暂停，但当前 AgentTurn 的固定 24 小时 hard deadline 与 WorkerSession 14 天 absolute lifetime 均不暂停。
- 外部副作用效果未知时安排 reconciliation 或进入 `waiting_user`，禁止 ScheduledCommand 盲重试。补偿是显式、可审计且幂等的业务动作，不是数据库回滚。
- ADR 0048 是 P0 Task 产品与领域基线，ADR 0049 定义单 WorkerSession 顶层执行串行化，ADR 0050 定义显式复用与启动基线，ADR 0051 定义连续性配额与容量等待，ADR 0052 定义终态不可复活与派生续作，ADR 0053 定义 absolute expiry 下 Task identity/Session lineage/新 Run 收敛，ADR 0055 定义固定 24 小时 AgentTurn hard deadline，ADR 0056 定义失败 Workspace bootstrap 的保留/重试边界，ADR 0057 定义 repository ref 到 exact SHA 的服务端选择快照，ADR 0058 定义 M1 本地单用户范围，ADR 0059 定义 M1 RuntimeSupervisor 与 Docker 部署拓扑，ADR 0060 保留旧公网 Web/私网拒绝策略的历史背景，ADR 0061 定义 M1 live WorkerSession 的 Runtime 驻留策略，ADR 0062 定义 M1 单 Runtime 资源上限与 aggregate admission，ADR 0063 定义跨 Turn 后台进程只能成为显式受管 SessionProcess，ADR 0064 定义 accepted SessionProcess 跨所有 AgentTurn terminal reason 存活，ADR 0065 定义通过 Backend PreviewProxy 访问声明端口且不发布 host port，ADR 0066 为 SingleUserLocalProfile 启用受信任完整公网/私网直通并取代 ADR 0060 的现行决策；ADR 0020/0054 已被取代，ADRs 0031/0032/0033/0034/0047 仅保留历史、底层可靠性机制或 P1 备选，不得覆盖本节。
