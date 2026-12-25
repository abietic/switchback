# 事件、前端与渠道的开发约束

以下条目约束对应范围的设计和实现。先在[源码导航](../agent-navigation.md)核对入口、profile 和版本，部署覆盖见[验收记录](../status/README.md)。

## EventCenter 约束

- 所有跨模块事件必须带 schema_version。
- 关键事件必须带 trace_id、correlation_id、causation_id、tenant_id、user_id 或可解释的空值原因。
- Handler 必须考虑幂等、乱序、重复投递、重试和死信。
- 同一事件流按 `stream_id + sequence` 排序，按 `event_id`/`idempotency_key` 去重；时间戳只用于审计和展示，不能单独作为可靠顺序依据。
- 每个 EventStream 必须有唯一 StreamOwner。Owner 在业务状态和 Outbox 的同一事务中分配 sequence；EventCenter 不生成或重写领域 sequence。不同 bounded context 不得直接向同一个 stream 并发写入，需要产生该 stream 事件时必须调用 owner command。
- 消费者遇到同 event id 重投时幂等忽略；遇到未来 sequence 时暂存并记录 gap，补齐后按序应用；同一 `(stream_id, sequence)` 出现不同 event id 是 integrity incident，不能 last-write-wins。
- 跨 stream 不存在全局业务顺序。`correlation_id + causation_id` 表达因果；TimelineProjection 另行分配 `timeline_epoch + TimelineCursor` 供 SSE resume、分页和稳定追加。普通 replay 必须复用 cursor；无法保留映射的全量重建递增 epoch 并要求客户端 resync。`occurred_at` 仅展示时间。
- 迟到用户事件必须追加新 TimelineCursor 并标记 `late=true`，不能插入或重写已发送 cursor。P1 RocketMQ 以 `stream_id` 作为 FIFO message group，但 payload sequence 仍是权威，broker 顺序不能替代消费幂等和 gap 检测。
- 区分用户可见事件与内部观测事件。
- 不要在事件 handler 里做不可控长阻塞操作；长任务应进入 Worker 或后台任务。

## Frontier / Frontend 约束

- P0 以 WorkerDetailView 为唯一主要执行交互面，其主键是 `worker_session_id`；不要把 Worker 页面误解为后端 Worker service instance。TaskList 是轻量交付索引，TaskDetail 只做摘要/抽屉和 Worker deep link。
- Home P0 聚合最近 Worker、waiting_user/approval 和近期交付即可，不要求完整 ActionInbox 产品。Workspaces 是持久上下文入口；P1 Memory 使用独立治理入口。
- WorkerDetailView 展示 chat/Activity/Approvals/Runtime/Artifacts/当前 Task 与历史 lineage。Task 终态不能关闭仍有效的 Worker 页面，standalone Run 不能伪造 Task。
- Artifact 使用 canonical ArtifactDetailView；Task/Worker/Workspace 只嵌入摘要和 deep link，不复制权限、生命周期或 action 状态。MemoryLibrary/ReviewInbox 独立存在，只通过 evidence refs 跳转 Task/Worker。

### 视图所有权与快照

- Frontend 只渲染 Frontier 的 page-optimized projections，并通过 Gateway 发命令；不得从 raw event/Trace 自行重建权威状态，也不得本地假定 command 已成功。
- 所有 View 必须携带 canonical identity、权限过滤后的 available actions 和 related refs。raw Trace 与用户可见 Activity summary 分离授权。
- P0 Frontier 同步固定为 HTTP ProjectionSnapshot + typed SSE ProjectionDelta。每个 ViewProjection 有独立 `view_epoch:view_cursor` 和 projection version；Snapshot cursor 与数据同版本提交，SSE 用 `Last-Event-ID` 从其后续传。
- ProjectionDelta 使用版本化语义 event type 和精确 base/result version，不暴露 raw IntegrationEvent、Trace、broker payload、数据库 CDC 或通用 JSON Patch。客户端只按兼容 reducer 应用连续 delta。
- cursor 超出 ProjectionReplayWindow、epoch 变化、gap 或 base version 不匹配时返回 `resync_required`，Frontend 丢弃该 View 缓存并重拉 Snapshot。协议版本不兼容使用 `client_upgrade_required`，不能靠无限 resync 掩盖。
- Gateway command 只快速返回 accepted + command_id；Frontend pending 是临时 UI 状态，必须由带 command/causation 的 ProjectionDelta 或后续 Snapshot 收敛。超时不等于失败，不得换新幂等键盲重放。
- Native EventSource 优先使用 same-origin Secure/HttpOnly cookie 或等价 BFF，不把 bearer token 放入 URL。Snapshot/stream 同时鉴权，撤权后 fencing delta 并清除不可访问 View。
- GraphQL 不进入 P0。未来只能作为相同 page projections 的可选 read adapter，不能替代 Gateway command、SSE cursor/resync 或 owner context。

### 流式展示与检查点

- Agent display 固定采用 durable/transient 双 lane。DisplayCheckpoint 是完整物化的用户可见 Parts，进入 ViewProjection、推进 projection version/ViewCursor 并可重放；TransientDisplayDelta 只做实时渲染，不推进 durable cursor/version。
- Transient delta 必须绑定 display_stream_id、part_id、base checkpoint version 和 stream-local sequence。重复可忽略；gap 时停止该 part 拼接并等待/获取新 Checkpoint，不得猜测缺失文本或改变 Task/Worker 状态。
- 每个 display stream 必须有 start checkpoint、策略限制的周期 checkpoint 和完整 terminal checkpoint；Tool/Approval/waiting_user/Artifact/error/cancel/timeout 等语义边界必须 durable。具体时间/字节阈值由版本化 DisplayDurabilityPolicy 经 Codex/ACP load spike 校准。
- Transient SSE event 不设置新的 durable SSE id，`Last-Event-ID` 继续指向最后 ViewCursor。允许合并相邻 chunk、丢弃非语义 progress pulse，但绝不丢 durable checkpoint/control。
- “Frontend transient”不等于证据丢失：Worker 仍把高保真 ACP/Agent frames 写入权威 Trace JSONL。Display 只暴露用户可见 reasoning summary，不把隐藏 chain-of-thought 作为前端协议。
- DisplayPart 固定为 Switchback-owned `frontier.display_part.v1` 物化联合类型：`text`、`reasoning_summary`、`tool`、`activity`、`approval`、`artifact`、`source`、`error`。每个 part 必须有稳定 `part_id`、单调 `part_revision`、稳定 `ordinal`、lifecycle、criticality、permission-filtered visibility、provenance 和 Gateway command action refs。
- ACP/Codex、未来 AG-UI 和 AI SDK 只能通过 DisplayProtocolAdapter 映射 source identity/lifecycle；source tool/message id 不能单独作为 canonical identity，provider-native payload/type 不能泄漏进领域契约。未知可选 progress 可降级为受限 activity；未知 Tool/Approval/权限/安全语义必须 fail closed。
- Display payload 禁止任意 HTML/JS/React component、未经治理的本地路径和凭证。Frontend RendererRegistry 按 schema/type 渲染；未知 non-critical part 使用无特权动作的安全 fallback，未知 critical part 返回 `client_upgrade_required`。`available_actions` 只是 Gateway command refs，不授予权限，也不允许前端直接改写 owner state。

### 前端状态和浏览器入口

- P0 Frontend 固定采用 React + TypeScript + Vite SPA。Node.js 只用于开发/构建，不是生产应用运行时；生产静态 bundle 与 Go Gateway/Frontier 通过同源 ingress/静态服务发布，不引入 Next.js/Node BFF。
- React Router 拥有 route/resource/filter identity；TanStack Query 只拥有 HTTP request/cache/refetch lifecycle；独立 `ViewProjectionStore` 拥有 active ClientViewReplica 的 epoch/cursor/version、typed reducers、transient overlay 和 PendingCommand convergence。组件不得各自消费 raw SSE 或同时维护第二份权威 View。
- Snapshot 成功后原子 replace 对应 ClientViewReplica；ProjectionDelta 通过 schema/epoch/base/result 校验后推进；TransientDisplayDelta 只更新有界 overlay。accepted command 只注册 PendingCommand，必须由 causal delta、command status 或 replacement Snapshot 收敛。
- assistant-ui 只能通过 ExternalStore adapter 用于 Worker Chat 的可选 components/runtime；Switchback 拥有 message/thread/session identity、持久化、SSE recovery、Tool/Approval authority 和页面外壳。未定义 Switchback command 的 edit/branch/regenerate 等能力不得由 UI 本地模拟。
- 同源浏览器鉴权使用 Secure/HttpOnly/SameSite session cookie；状态变更命令遵守 Gateway CSRF 策略和 idempotency。Vite client env 不得承载 secret；SPA fallback 不得吞掉 API/SSE/Artifact route。

## Delivery / 飞书入口约束

- 飞书消息必须能映射到内部用户、租户、权限和任务上下文。
- P0 飞书群 topic 使用一个 `scope_type=channel` 的共享 primary Assistant Conversation；不得按 sender 建立隐藏 per-user Conversation。每个 Turn/command 必须保留真实 actor，不能用 binding creator、controller 或 channel identity 代替。
- channel Conversation 使用 Interaction-owned `ConversationParticipant`，P0 role 为 `participant` 和 `controller`。provider-mapped participant 可提交普通 Turn；只有 active controller 可选择/清除默认 Workspace、触发 rollover、关闭 channel Conversation 或管理 controller。
- Binding creator 只有通过 provider mapping、Tenant 和 channel policy 后才成为首个 controller。Provider membership、WorkspaceMembership/Role 都不自动授予 controller；delegation/revoke 要 expected revision + audit，不能显式移除最后 controller。
- Controller 只是 Conversation 协调权限，不授予 Workspace/Task/WorkerSession/Approval/Artifact/外部 provider/群披露权限。每个 control/action command 仍按真实 actor、target authority、policy、intent evidence 和 revision 独立重验。
- 撤权导致最后 controller 失效时 Conversation 进入 `control_orphaned`，fencing context/lifecycle/controller mutation；普通 participant 不自动提升，恢复需 Identity & Access policy-authorized channel administrator 且当前 provider participant eligibility 有效。
- ConversationRollover 创建 successor 时，只按当前 policy 投影 source generation 中仍合格的 participant/controller，保留 source role revision/evidence，不得新增或提升 controller；若无合格 controller，successor 以 `control_orphaned` 开始。
- P0 一个 active `ChannelThreadBinding` 在任一 revision 固定绑定一个 current primary Assistant Conversation。无有效显式 target 的普通消息始终形成该 Conversation 的 Assistant Turn；创建 Task、WorkerRun 或卡片不得自动改变默认路由。只有接受的 ConversationRollover 可在新 binding revision 下把 primary Conversation 切换到 successor。
- TaskDraft、Task、WorkerSession、Approval 和 Artifact 操作必须携带经验证的 `InteractionTargetRef`，来源只允许当前 card action、结构化 command 或注册了不可变路由元数据的明确交互上下文。Delivery 不得根据 latest activity/latest card/provider parent_id/模型推断维护或恢复 `current_focus`。

### 消息路由与 Workspace 切换

- `ChannelThreadBinding.related_refs` 只用于投影和导航，不参与路由。话题不支持时可按 provider capability 降级为 chat/root-message binding，但保持 Assistant-default 语义；同一话题内每个 actor 都必须独立映射和重新授权。
- 普通消息按 provider message identity + content revision 幂等；binding revision、actor、显式 target evidence 和服务端接收时间写入 `InboundInteractionEnvelope`。Provider/system 导致的关闭/revoke binding 只 fencing 通道路由，不得静默关闭关联 Conversation、Task 或 WorkerSession；只有显式 controller `CloseChannelConversation` 可按 expected revisions 同时关闭 Conversation/binding，且仍不关闭 Task/WorkerSession/Artifact。
- ChannelThreadBinding 可在 `default_workspace_id` 为空时继续 Assistant 对话。任何 Workspace-scoped 读取或执行前，用户必须通过 Web selector、当前 card/结构化 command，或显式 CreateWorkspace 结果确认 Workspace；用户全局默认、唯一候选、URL、related ref、最近活动和模型推断只能用于推荐。
- SetWorkspaceContext 必须带 expected binding revision、actor/intent evidence 和稳定幂等键，成功后递增 binding/workspace-resolution revision。选择不是授权 grant，后续读取、Task/Worker command 和 lease issuance 都要重验 Membership/Policy。
- 更换/清除已有 resolved default Workspace 通过 successor Conversation 只影响未来 Assistant context 和未定目标 TaskDraft，不迁移或覆盖既有 Task、WorkerSession、Trace、Artifact。显式 resource target 永远使用资源自身 Workspace，也不回写 binding default；撤权后旧 resolution 变 stale、rollover 到 unresolved successor 且禁止 fallback。
- Workspace rebind/clear 不在原 Conversation 上原地替换 default：已有 resolved Workspace 历史时必须 rollover。Inbound message 与 rollover 通过 binding/source row lock 和 revision 串行化；提交在 rollover 之前的消息属于 predecessor，观察到新 revision 的消息属于 successor，stale envelope 不得静默改挂或重复。
- Workspace 选择本身不代表群内所有成员可查看 Workspace 内容。P0 群聊披露采用 Identity & Access 拥有的显式 `WorkspaceChannelShareGrant`：当前 Workspace owner 将一个 Workspace 绑定到已验证 provider group audience 和 `workspace_summary` profile 后，Delivery 才可发布 owner projection 明确标记为 `channel_shareable` 的字段。

### 群组披露与撤销

- `WorkspaceChannelShareGrant` 只授权披露，不授予 Tenant/WorkspaceMembership、执行、Web 访问或卡片动作权限。每次共享卡片发送/更新必须取得当前 `ChannelDisclosureDecision`，重验 grant/policy revision、provider audience snapshot 和 source classification；renderer 只能消费 decision 的字段 allowlist。
- 无有效 Grant、audience 扩张、群外部化/公开化、bot 失去群状态读取能力、provider snapshot stale/unknown、Grant 撤销/过期或 owner Membership 失效时，群卡片降级为不标识受保护资源的 `minimal_notice` 和 canonical Web link；Web 对每个打开者独立鉴权，链接不得携带个人 bearer authority。
- raw Trace、私有 prompt、hidden reasoning、Secret、Tool stdout、内部错误、完整 report、patch/diff 和 unrestricted Artifact content 即使有 Grant 也不得进入 P0 共享卡片。actor-private 交互优先使用 provider per-user ephemeral card，否则转 Web。
- Grant 撤销只保证 fencing 后续披露并 best-effort 更新/撤回 bot 消息；provider 时限、已读通知、引用、导出或截图无法事务性收回，必须记录 cleanup result 和 residual-exposure audit，不得宣称历史内容已彻底删除。
- Task readiness 与 Task creation intent 必须独立判断。共享群聊 `ordinary_message` 即使 readiness 已满足也始终先形成 Assistant Turn；只有结构化 `/task`/create-task form 或绑定 exact ready TaskDraft 的注册确认动作可生成 `ExplicitTaskCreationIntent`。P2P/private/API 可由版本化 TaskCreationTriggerPolicy 接受明确 create request。
- 创建意图必须绑定真实 actor、interaction scope/source evidence、exact TaskDraft revision、TaskSpec digest、readiness assessment、Workspace resolution、Conversation generation、policy revision、expiry 和 idempotency key。任一绑定事实变化时旧 intent stale，不能迁移到新 draft 或 rollover successor。

### 创建意图与草稿归属

- Ready TaskDraft 确认可复用 `waiting_user` card kind 和 `task_draft` target，不新增第五种 card；无 immutable target 的自由文本“确认/直接做”仍是普通 Assistant Turn。完整结构化命令可零问创建，不完整命令补全后需对最终 ready draft 重新确认。
- Shared TaskDraft 必须记录 immutable `initiator_user_id`；只有 initiator 可生成该 draft 的 ready confirmation intent，且 intent actor、draft initiator、TaskSpec `user_id` 必须一致。Contribution、controller 或 WorkspaceRole 不能改变 initiator。
- Non-initiator 必须显式 `AdoptTaskDraft` fork 新 draft，记录 `derived_from_task_draft_ref`，重新过滤 context refs、重验 actor/Workspace/readiness/policy 并自行确认。不得继承 source intent、Approval/Repository grant、Secret/private evidence 或 actor-specific assumption，也不得修改/消费 source draft。
- Adoption 按 actor + source revision 幂等；不同 actor 相同 digest 不自动合并。Rollover、Workspace mismatch、source consumed/cancelled/context unreadable fail closed；仅 readiness/source-actor authorization stale 时可在 payload/current generation 仍有效的条件下 fork 并完全重验。
- Task Orchestration 必须同时重验 intent、readiness、TaskSpec digest、Workspace/actor/policy 后原子创建 Task、初始 TaskTransition 和 Outbox；重复 callback/command/response loss 返回原 Task identity。创建 Task 不改变 primary Conversation、default Workspace 或 current focus，controller role 不扩大创建权限。
- 长任务需要持续回传进度和最终结果。
- 用户需要补充信息、授权或确认风险操作时，应进入明确的 waiting_user 状态。

### 进度、卡片和回调

- Delivery 只持有通道投递状态；Task/Assistant/Worker 持有业务和执行状态。
- P0 使用独立 `DeliveryCardProjection`，从 owner events、授权 public facts 和 durable DisplayCheckpoint summary 派生 `task_progress`、`waiting_user`、`approval`、`result` 卡片；禁止扫描 Web View JSON、React output 或 raw Trace 构建卡片。
- Delivery 只拥有 CardInstance/provider message mapping、render revision、send/update/reconciliation/expiry 状态。Projection 必须带 canonical subject/source refs、projection/render revision、permission-filtered summary/actions、Web deep link 和 DeliveryProviderCapability ref。
- P0 inline action 仅允许当前 owner projection 显式暴露的 `create_task`、`adopt_task_draft`、`submit_choice`、`submit_text`、`approve_once`、`approve_session`、`cancel`、`accept`、`rework`。`create_task` 只用于 initiator 的 `waiting_user` + exact `task_draft`；`adopt_task_draft` 只 fork 新 actor-owned draft；共享 Task action 只是候选，callback 必须按真实 actor 重验 initiator 或 owner emergency-cancel 规则。完整 Artifact review、继续 Worker chat、patch apply、branch/PR/production write、Skill install和任意 Tool 必须转 actor-private/Web；AgentTurn deadline 只读展示且不可操作。
- 卡片 callback 必须验证 provider signature、actor mapping、ChannelBinding、Tenant/Workspace access、opaque action token、render revision、expiry 和 duplicate identity，再以稳定 idempotency key 向 Gateway 提交 command。callback accepted/toast 不是业务成功；只能由 owner evidence 更新 projection 后收敛。
- Feishu 3 秒回调、14 天更新和 30 天交互等限制属于版本化 DeliveryProviderCapability/profile，不能硬编码进 Task/Worker/Approval 生命周期。过期、组件不支持或复杂交互降级为只读摘要和授权 Web deep link。
- P0 卡片只在语义/策略边界更新，不逐 token 镜像 Agent output。重复 callback/update 幂等，provider response 丢失先 reconciliation，禁止盲重放业务命令。
