# 按风险选择回归场景

按改动风险选用。这里列的是测试目标，实际命令和环境见[验证流程](verification.md)。

- 领域逻辑：单元测试覆盖状态机、权限、任务规格校验、Truth 生成规则。
- Workspace：覆盖宿主持久 WorkingCopy、session 专属 bind mount、单仓/多仓/非仓 manifest、租约外 staging、stale base、过期 fencing token、重复 Apply、提交前后崩溃、多组件失败、rebase/conflict、runtime 恢复和 active revision/Outbox 原子推进。
- 授权：覆盖 Tenant mismatch、无 TenantMembership、无 WorkspaceMembership、角色组合、reviewer/editor 分离、last-owner 保护、expected revision、跨 Tenant 引用、Worker actor 绑定、外部权限独立校验、撤权竞态和运行中 lease/secret fencing。
- CodePlatform：覆盖无 Grant fail closed、once/session Grant、repository/path credential 隔离、短 Token 续签与撤销、管理类 permission 拒绝、protected branch/ruleset、已知 Token 剔除、push/PR remote reconciliation、旧 runtime lease fencing，以及 A/C fallback profile 契约一致性。
- Lightweight Task：覆盖固定状态集、manual delivered/accept/rework、auto completion、终态不可改写、返工新建 WorkerRun、runtime recovery 保持原 Run、standalone Run 不改写旧 Task，以及 Task/revision/Transition/Outbox 原子推进、重复 command、commit 后响应丢失、ScheduledCommand 多 poller 竞争/fencing、waiting_user 时钟和外部 unknown-effect 禁止盲重试。
- Runtime 恢复：覆盖首次自动重建成功、旧 generation/epoch fencing、重复故障进入 waiting_user、不可恢复错误 fail closed、Agent session resume 失败和 SecretLease 重新签发。
- WorkerSession 终态续作：覆盖 closed/expired 不可复活与只读投影、exact source/checkpoint、derived identity/WorkingCopy/AgentSession/clocks、lineage、旧 Session-scoped authority 不继承、latest-proven coverage warning、Task/Continuation allocation FIFO、公平性、满额、响应丢失、撤权和 materialization 失败无 orphan。
- Tool 取消：覆盖 confirmed local kill、子进程残留导致 runtime taint、remote-safe fencing、non-idempotent/unknown waiting_user、重复 retry 拒绝和 late result 无法改写终态。
- SessionProcess：覆盖普通后台子进程无法逃逸 Turn cleanup、显式 managed start、start-vs-terminal revision 竞态、所有 AgentTurn terminal reason 下存活、WorkerDetail stop/restart、同一 Runtime 权限/资源继承、日志轮转、Session terminal/安全/资源清理，以及 Runtime replacement 后 no-auto-restart。
- PreviewProxy：覆盖 exact actor/process revision/generation/declared-port 校验、无 host-port mapping、任意 target/CONNECT 拒绝、HTTP/WebSocket 转发、控制凭证剥离、bytes 不进入 EventCenter/Trace、每次 request/upgrade 状态重验、终态/撤权/expiry tunnel 关闭，以及 preview traffic 不续期 idle。
- Memory 发布：覆盖四类 allowlist、用户明确/权威/确定性验证证据、模型推断拒绝、scope/ACL 扩张、敏感/冲突/行为型重分类、动态 TTL 到期、policy revision 重放和自动发布后的用户撤销。
- Memory 治理：覆盖 user/workspace/project reviewer 权限、Library/Inbox projection、批量 approve 同质性门禁、禁止高风险批量批准、expected revision 冲突、逐项部分失败、edit/disable/tombstone/restore、Outbox projection 和 pending 不进入 ContextPack。
- Runtime 健康：覆盖 15 秒 heartbeat、45 秒 suspect、90 秒 unhealthy、恢复前 transport/process probe、明确进程退出快速失败、服务端 receive-time 判定、长模型/tool 操作不误判，以及 replacement 的 WorkingCopy 独占挂载。
- Frontier display：覆盖 start/周期/语义/terminal checkpoint、transient duplicate/gap/base mismatch、断线与 Frontier 重启、terminal 完整渲染、Tool/Approval/Artifact durable、背压 coalesce/drop、transient 不推进 ViewCursor、Trace 保真和隐藏 reasoning 不投影。
- DisplayPart/adapter：覆盖 8 种 part、稳定 id/revision/ordinal、ACP/Codex identity/lifecycle mapping、未知可选 progress fallback、未知安全语义 fail closed、critical/non-critical renderer 兼容、Markdown/code sanitization、action ref 非授权性和 v1 additive/v2 breaking 规则。
- Frontend runtime：覆盖纯 reducer、Snapshot seed/replace、TanStack Query 与 ViewProjectionStore 单 owner 边界、route identity、transient overlay、PendingCommand causal convergence、assistant-ui canonical-id mapping、SPA/API fallback、cache header、cookie/CSRF、protocol upgrade 和浏览器 reconnect E2E。
- Delivery card：覆盖四类 projection、source/render revision、permission filtering、deterministic render、provider signature/actor/binding/action fencing、inline allowlist、Web-only actions、3 秒 callback、重复/响应丢失幂等、provider expiry/限流降级和 callback 无法直接改 owner state。
- Channel disclosure：覆盖 Grant 缺失/错误 scope/stale/revoke/expire、source class 与 profile 双重 allowlist、audience expansion/外部化/unknown snapshot 自动暂停、actor callback 独立鉴权、ephemeral fallback、Web link 无 bearer authority、受限字段永久禁止和历史消息 cleanup residual audit。
- Conversation rollover：覆盖 unresolved 首次 resolution 不 rollover、W1->W2/clear/revoke、W1->W2->W1 generation chain、原子 binding/source fencing、重复/响应丢失/并发 rebind、并发 message 精确归属、workspace-neutral handoff、显式 cross-Workspace carry-over、旧资源不迁移和 Evolution scope 不扩张。
- 应用编排：测试命令处理、事务边界、幂等和错误分支。
- 适配层：测试 HTTP/RPC/MQ/飞书/ACP adapter 的 schema 兼容。
- 异步链路：覆盖重复事件、乱序事件、失败重试、死信和取消。
- 存储层：覆盖对象存储 JSONL、关系库状态、OpenViking 写入与检索。
- Trace 生命周期：覆盖重复 segment ingest、checksum mismatch quarantine、hot/warm/cold 迁移、cold restore、Langfuse/analytics 投影重试、显式/部分删除、tombstone、source_deleted 和原 payload 删除后聚合保留。
