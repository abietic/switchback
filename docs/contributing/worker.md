# Worker 与模型通道的开发约束

先区分 [ACP 与原生订阅](../agent-navigation.md#执行器与模型通道)。下文的 Codex ACP、LiteLLM 同容器约束适用于对应的 API 模型配置。默认单用户与[多用户订阅配置](../runbooks/codex-subscription.md#同一个-backend-的两名订阅用户)分别核对。

## Worker 开发约束

- Worker 负责执行重任务，必须考虑隔离、权限、资源、超时、取消、重试和清理。
- M1 tracer bullet 使用 SingleUserLocalProfile：服务端配置固定 tenant/actor、客户端不得覆盖、Frontend 无登录页且默认仅监听 loopback；SSO/OIDC、多用户 session、动态 Membership/RBAC 延后。M1 仅由宿主 Repository resolver/Importer 使用 env/mounted read-only GitHub credential，Worker 容器不接收 provider token、不执行远端 Git/`gh`；完整 RepositoryAccessGrant/CredentialBroker/受管 B2 保留为后续能力。见 ADR 0058。
- P0 Worker 必须在本地 Docker-compatible 容器中运行 Codex 作为第一个真实 Coding Agent，并通过网络请求与后端通信，不能影响宿主机；P0 固定 `github.com/coder/acp-go-sdk@v0.13.5`、`@agentclientprotocol/codex-acp@1.1.2` 和 lockfile 中的 `@openai/codex@0.144.1`。
- Worker 按 AgentProfile/AgentAdapter 装载编码器。单用户订阅部署显式启用 `codex-native-subscription-v1`，只向正式 Task 提供这个模型通道。账号进程持有按 tenant 和 actor 派生的专用卷，与 Worker 共用网络命名空间。工具经 Worker 中的 loopback exec-server 执行。见[订阅运行手册](../runbooks/codex-subscription.md)。

### 容器、网络与资源

- 容器运行时按传统 CI/CD runner 模式设计。M1 RuntimeSupervisor 是 Docker Compose 管理的 `switchback-backend` 容器内 Go 模块，通过只挂载给 Backend 的 Docker Socket/Engine API 编排 sibling WorkerSession 容器，挂载该 Session 的隔离 WorkingCopy/cache/agent state，注入 env/secret/capability，采集日志/产物/退出码并负责回收；它不是独立宿主进程。Worker 容器不得挂载 Docker Socket、不得 privileged，也不得接受客户端提供的任意宿主路径；所有 mount source 必须由 Backend 从服务端配置的 Switchback data root 派生。见 ADR 0059。
- M1 Worker 网络固定使用服务端拥有的 `trusted_full_network_v1`：允许公网、私网、VPN、LAN、其他可路由容器和 Linux 宿主开发服务的任意出站协议/端口，宿主入口通过 `host.docker.internal=host-gateway` 注入；不做 destination/CIDR 过滤、redirect 重验、payload inspection 或 per-target ApprovalGrant。它只适用于 loopback-only SingleUserLocalProfile，不是 DLP。Worker 仍不得挂载 Docker Socket、使用 privileged/host network、接受任意宿主路径、发布 host/public 入站端口或继承 ambient infrastructure credential；PreviewProxy 仍是唯一受管入站。TaskSpec、RuntimeInstance、WorkerRunStartSnapshot、Trace 和 WorkerDetail 必须携带 exact profile id/revision/digest/status；旧 profile 只读为 `legacy_unenforced`。见 ADR 0065/0066。
- M1 RuntimeResidencyPolicy 固定为 `m1_resident_until_session_terminal_v1`：首次分配后，`interactive/running/waiting_user/idle` WorkerSession 始终保持同一 RuntimeInstance、Shim、Codex ACP 和 LiteLLM 运行；阶段结果、Turn terminal、waiting_user 和普通 idle 不 stop/pause/hibernate，也不递增 generation。没有 active Turn/dispatch permit 时 Agent 不得自行执行。只有 explicit close、idle/absolute expiry、安全终止或故障 fencing 才停止或替换；M1 不增加 suspended/resuming 状态。见 ADR 0061。
- M1 RuntimeResourceProfile 固定为服务端 `local_standard_v1`：2 vCPU、4 GiB memory、512 PIDs、10 GiB container writable layer；Task/Agent 不能提供任意数值。RuntimeCapacityAdmission 默认使用 Docker Engine 可用 CPU/memory/storage 的 80% aggregate budget，容量不足时不签发 SessionDispatchPermit、不启动 AgentTurn/deadline，保持 resident Session 并按原 FIFO 等待 `runtime_capacity`。CPU throttle 非故障；明确 OOM/PID/storage limit 进入 `waiting_user:resource_exhausted`，不作为普通 runtime loss 自动重建。见 ADR 0062。

### 跨 Turn 进程与预览

- 普通 shell/Tool 子进程属于当前 AgentTurn 的 process group/cgroup，Turn terminal 时必须停止；`&`、`nohup` 或 daemonize 不会改变归属。只有通过 Worker managed-process API 启动并登记的 preview server、dev server 或 watcher 才成为可跨 Turn 的 SessionProcess。Managed start acceptance 先于 Turn terminal 提交后，`completed/cancelled/timed_out/failed` 均不得自动停止它，interrupt 以 `cancelled:user_interrupt` 表达；Turn terminal 先提交则拒绝 start。它继承同一 Runtime 资源、网络、WorkingCopy 和权限，不得启动 ACP prompt 或自主 Agent 工作；WorkerDetail 展示状态/端口/日志和 stop/restart。Process output/health/status 不刷新 Session idle clock。Session terminal、安全终止、Runtime taint/replacement 或 resource hard limit 仍停止进程，replacement 后标记 stopped/lost 且不自动重启。见 ADR 0063/0064。
- SessionProcess live preview 只能通过 Gateway `OpenSessionProcessPreview` 与 Backend PreviewProxy。命令校验 actual actor、exact Session/process revision、runtime generation 和 declared port，RuntimeSupervisor 解析内部 endpoint；客户端不得指定任意 proxy target，Worker 不发布 host port。P0 只代理 HTTP/WebSocket，剥离 Switchback 凭证/内部 headers，bytes 不进入 EventCenter/SSE/Trace/ObjectStore。Process/Session terminal、Runtime replacement、撤权或 access expiry 必须关闭 tunnel；只有显式 OpenPreview 可刷新一次 idle，后续页面/HMR 流量不续期。M1 route/origin 是 loopback-only 实现细节，不建立 PreviewOriginPolicy；非本机或多用户 profile 前再评审。见 ADR 0065。

### ACP 与控制通道

- P0 WorkerSession 镜像通过 Docker 构建，认证通过环境变量或挂载配置注入；同一容器内运行 Worker runtime shim、`codex-acp`、Codex 和 LiteLLM，Codex 模型请求指向本地 LiteLLM。
- 容器内 Go Worker runtime shim 使用 `github.com/coder/acp-go-sdk` 作为 ACP client，通过 stdio 控制 `agentclientprotocol/codex-acp`；shim 通过网络与 Switchback 后端通信。不要把 ACP 本地控制通道与后端网络通道混为一谈。
- `internal/workerruntime/adapter/acpclient` 集中 ACP 协议/会话、原始 Trace、受限文件回调与进程组机制；`codexacp` 只保留固定启动、gateway 认证与 Codex 专属 update 判定门面。Shim 仍调用 `codexacp.New(trace)`；构造策略仅由受信任 Go 代码提供，Factory/profile/YHC 接入仍须独立评审，不接受 Task 提供的 command/env/path。
- Shim 与后端的 WorkerControlChannel 必须保持传输无关：P0 优先使用由 Shim 主动发起的 gRPC 双向流，网络/代理或 HTTP/2 不兼容时回退 HTTPS long-poll command + batched event POST；Trace/Artifact 大文件始终走可恢复 HTTP 上传。
- gRPC 与 fallback 共用 command/event id、stream sequence、ACK、runtime generation、channel epoch 和幂等语义。同一 RuntimeInstance generation 同时只能有一个 active transport；旧 epoch 必须被 fencing。鉴权失败、协议版本不兼容和策略拒绝不能触发 transport fallback。
- Worker 通过 ACP 控制 Codex，不裸启动 Codex 并解析终端输出；Worker 控制逻辑负责 session state、JSONL、Trace/Artifact 上传和 EventCenter 回传。
- ACP 初始化必须记录协议版本和 capability snapshot，未声明的可选能力视为不支持。入站/出站 ACP JSONL 必须在 typed SDK 解码前 tee 到有界原始帧记录器；未知可选 update 保留为 Trace 并告警，不得因单个未知进度事件杀死健康 runtime。协议版本、权限或安全语义无法确定时必须 fail closed。

### 生命周期与故障恢复

- WorkerSession 是用户级交互执行会话，idle timeout 固定为 48 小时，P0 绝对最大存活时间为 14 天，Tenant/User 级连续性配额默认上限为 10；超时前默认恢复旧 session。每个 WorkerSession 同一时刻最多有一个 active RuntimeInstance/container；崩溃重建复用 `worker_session_id`，递增 runtime generation 并产生新 container id；与 Codex/Agent session id 可一对多。
- 只有仍在有效生命周期内的 WorkerSession 可按 exact target 恢复或进行 Runtime generation 恢复。`closed/expired` 永不复活；从其 durable checkpoint 继续会创建新 identity、新 AgentSession、新生命周期和新授权链路。
- 每个 WorkerSession 同一时刻最多执行一个顶层 WorkerRun。AgentTurn 的 queue/interrupt/steer 只作用于该 Run；Agent 内部 subagent/child span 可以并发但共享父 AgentTurn deadline、权限、WorkingCopy 和 Artifact lineage，不得伪装成第二个顶层 Run。
- P0 Supervisor 对每个连续 RuntimeRecoveryIncident 最多自动重建一次 RuntimeInstance。恢复必须复用 WorkerSession、Workspace、WorkingCopy、已持久化 Agent state 和 Trace cursor，递增 runtime generation 并 fencing 旧 generation/epoch；新 runtime 通过完整健康检查且满足稳定窗口或完成持久进度 checkpoint 后才关闭 incident。自动恢复再次失败或 ACP session 无法安全 resume 时进入 `waiting_user`，不得 crash loop 或静默创建全新 AgentSession。
- 自动恢复只适用于进程退出、容器丢失、心跳超时或 Agent 无响应等 runtime failure。用户取消、48 小时 idle、14 天 absolute timeout、鉴权/授权、策略、schema/protocol 错误不得触发自动重建。有效的 WorkerSession ApprovalGrant 可继续匹配，但 SecretLease 必须为新 generation 重新签发。
- 14 天 absolute timeout 不是 runtime recovery：完成 fencing 后旧 WorkerRun 必须 timed_out、Session 必须 expired。Task 是否继续由 ADR 0053 的 initiator action 决定，不得静默重建 Runtime/AgentSession 或迁移旧 Run。
- P0 RuntimeHeartbeat 默认每 15 秒发送；后端连续 45 秒未收到有效心跳时标记 `suspect`、暂停向该 runtime 派发新命令并主动探测 transport/container/process，90 秒仍未恢复时标记 `unhealthy` 并进入恢复流程。明确 process exit/container missing 可立即判定 unhealthy，不必等待 90 秒。timeout 以服务端接收时间和 heartbeat sequence 为准，不能信任容器 wall clock。
- RuntimeHeartbeat 必须由 Shim 独立发送，长时间模型推理、tool call 或无 token 输出不能阻塞心跳。固定 ACP/Codex 栈没有安全 ping/no-op；Agent unresponsive 只能由 process exit、stdio EOF、ACP connection close 等硬证据，或 cancel 后超出 grace 仍无法得到 prompt 终态触发，不能仅凭“没有模型输出”。
- `active_quiet` 只产生非终止告警，不因无输出提前取消；当前 AgentTurn 仍受固定 24 小时 wall-clock hard deadline 约束。

### 截止时间与取消

- 每个顶层 AgentTurn 在后端 Worker Runtime owner 事务接受 `StartAgentTurn` dispatch 时记录服务端 `started_at/deadline_at`，固定 `deadline_at=started_at+86400s`。Shim/ACP 实际调用时间只作为 Trace 观测；审批等待、`active_quiet`、断线和 `recovering_runtime` 均不暂停，也不存在延期、Grant 或用户选择时长。
- AgentTurn deadline 使用双重 enforcement：后端 ScheduledCommand 是状态、审计和 fencing 的唯一权威；Shim 为同一 Turn revision/runtime generation 启动不可重置的本地 monotonic watchdog，在控制通道断开时仍能触发同一幂等取消。重连后以后端终态证据收敛，Shim 不得延长或独立改写 deadline；ACP prompt 在两侧 enforcement 均 armed 前不得开始。
- AgentTurn 启动采用后端预提交后单向 dispatch，不增加 Ready/Permit 往返：后端在一个事务中写入 `started_at/deadline_at/ScheduledCommand` 与 `StartAgentTurn` Outbox；命令携带 exact Turn revision、Runtime generation、ChannelEpoch、deadline 和 cancellation identity。Shim 校验 freshness 后，按后端 deadline 与控制通道 server-time uncertainty 计算保守剩余时长，先 arm monotonic watchdog 再调用 ACP；stale/expired/时间无法证明时 fail closed，重投不得重置 watchdog 或重复 prompt。运输延迟和 uncertainty margin 只缩短可用窗口。
- `steer` 只修改当前 Turn 且不重置 deadline；`interrupt` 终结当前 Turn；显式 queued user message 只能在当前 Turn 终态后启动新的独立 24 小时 Turn。Agent 输出、自动重试和 Runtime recovery 不得自行创建顶层 Turn 绕过限制。
- deadline 到期必须请求 ACP cancel 并取消当前 Tool/process，AgentTurn 不可逆进入 `timed_out`。取消确认后 Task-bound WorkerRun/Task 可进入 `waiting_user:agent_turn_timed_out` 并等待用户发起新 Turn；取消无法确认时沿用 tainted runtime、fencing 和外部副作用 reconciliation 路径。
- WorkerRun、Task 和 continuation 不维护时间预算、累计时长或时间授权。TaskSpec 不携带时长字段，Tool 默认继承当前 AgentTurn 剩余 deadline；网络、模型请求和进程退出可有基础设施超时，但不是领域预算或用户 Grant。
- 时间限制不能替代模型成本治理。LLMProxy 可独立执行 tenant/user/model 级 rate、token 和 cost 限制，但不得把它表达为 AgentTurn 延期。
- AgentTurn deadline 或用户取消触发 Tool 停止时必须按副作用和取消证据分级。本地 process-group/cgroup 无法证明停止时标记 TaintedRuntime，停止新命令并以 `tool_cancel_unconfirmed_local` 打开一次 RuntimeRecoveryIncident。远端 read-only 或有稳定幂等/核查证据的 idempotent Tool 可 fencing invocation 后继续；non-idempotent 或 `unknown` 外部副作用不确定时禁止自动重试并进入 `waiting_user`，提供核查、确认已成功、补偿或重试动作。

### 工具终态与权限

- Tool invocation 终态必须按 `tool_invocation_id` fencing；终态后的 success/error/progress 统一作为 `late_tool_result` Trace，不得改写 Tool、AgentTurn 或 WorkerRun 状态。
- SessionProcess 必须有稳定 identity、source Turn/Tool、runtime generation、process handle、kind、command summary、cwd、declared ports、status、bounded log ref 和 revision；禁止在 Turn terminal 后把未知 orphan process 追认为 SessionProcess。其资源占用必须持续进入 aggregate capacity accounting，不能因 Turn admission release 而消失。
- Tool/Skill/MCP manifest 只提供版本化 ToolCapabilityDeclaration；Adapter 负责验证和标准化技术证据，只能提高风险，不能自行降低声明风险。Capability/Skilling 的版本化 ToolGovernancePolicy 生成最终 ResolvedToolPolicy，TaskSpec/Approval 只能继续收紧，Worker 负责校验快照并执行，Agent/模型文本不得改变裁决。
- Tool 元数据缺失、声明冲突、Adapter 无法验证或 policy revision 不可用时必须 fail closed：effect class 解析为 `unknown`，不可验证 cancellation 解析为 `unsupported`，禁止自动重试；任何可信运行时证据仍可把单次 invocation 升级到更高风险。
- 自动创建 replacement runtime 前，Control Plane 必须终止或隔离旧容器、撤销旧 generation 的 control/secret lease，并取得新的独占 WorkingCopy mount lease；无法证明旧 runtime 已失去写权限时进入 `waiting_user`，禁止两个 generation 并发写同一 WorkingCopy。

### 工作副本与 Apply

- 每个 WorkerSession 绑定一个持久逻辑 Workspace，一个 Workspace 可承载多个 WorkerSession 和零到多个 RepositoryCheckout；Workspace 可以服务无仓调研/设计或多仓修改，并与可回收的 RuntimeInstance identity 分离。
- M1 repository-backed Workspace bootstrap 使用 `provisioning -> ready | setup_failed`。RepositoryImport 网络操作不进入 CreateWorkspace/Task 事务；失败保留 Workspace、脱敏错误和 append-only attempts，active revision 为空且不得创建 Task/WorkerSession，可在同一 bootstrap identity 下显式重试或归档。成功时原子创建首个 RepositoryCheckout/WorkspaceRevision、active pointer、`ready` 状态和 Outbox；见 ADR 0056。
- M1 branch/tag 选择必须由宿主 Repository adapter 在事务外解析为短期 RepositorySelectionSnapshot，绑定 actor/tenant/repository/requested ref/exact commit SHA/digest。CreateWorkspace 只接受有效 Snapshot 并固化 SHA；Importer、retry、Task submit/dispatch 不得重新解析远端 ref。Snapshot 不授予仓库权限；M1 重验本地 allowlist/read policy，后续 profile 重验 RepositoryAccessGrant。见 ADR 0057。
- 多 WorkerSession 共享 Workspace 时采用隔离 WorkingCopy：每个 WorkerSession 基于一个 WorkspaceRevision 工作，RuntimeInstance 只挂载该 WorkingCopy；Worker 产出带 base revision 的 ChangeSet，Workspace 在短时独占写租约下串行应用并生成新 WorkspaceRevision。禁止多个 WorkerSession 直接并发写同一权威目录。
- P0 WorkingCopy 与持久 Agent state 位于宿主管理的 WorkspaceStorage，不在 disposable container layer；容器只 bind mount 当前 WorkerSession 的副本。Git 使用 per-session worktree 和不可变 commit ref，非仓内容使用 materialized tree、manifest 与 checksum；reflink/copy-on-write 只能是优化，不能成为正确性前提。
- WorkspaceApply 的昂贵校验和多组件物化必须在 WorkspaceWriteLease 外完成，产出完整不可变、非权威的 StagingRevision。Finalize 才获取 PostgreSQL lease row 的单调 fencing token，并在同一事务中重验 expected revision/token/digest、创建 WorkspaceRevision、切换 active pointer、记录 Apply result 和写 Outbox。事务内不得复制大目录、运行测试或调用外部服务。
- 多组件 Apply 的原子性是“一个数据库 active pointer 整体选择一份完整 manifest”，不是多个目录同时 rename。提交前崩溃只留下可清理 staging；提交成功但响应丢失按 idempotency key 返回原 revision；过期 token 和 stale base 均不得推进 active revision。

### 成员资格与访问

- P0 Tenant 是硬安全边界：每个 Workspace 只属于一个 Tenant；访问必须同时具备 active TenantMembership 和显式 WorkspaceMembership。Project/Team 关联不隐式授予 Workspace 权限，跨 Tenant 共享同一 Workspace identity 必须拒绝。
- WorkspaceRole 是可组合的 viewer/editor/reviewer/owner。reviewer 不自动拥有 editor；owner 可管理成员但不能绕过 Tenant、外部 provider 和平台硬策略；任何成员变更必须 expected revision + audit，且不能移除最后一个 active owner。
- Worker 始终代表发起用户，通过短期 ExecutionAuthorizationLease 执行；lease 必须绑定 actor、tenant、workspace、WorkerSession、allowed actions、membership/policy revisions 和 expiry。Worker/runtime 不能替换 actor 或自行扩权。
- WorkspaceRole 只授权 Switchback 内动作。GitHub/GitLab、飞书、生产系统等外部动作还必须独立通过 Capability/ResolvedToolPolicy、对应的 RepositoryAccessGrant 或 ApprovalGrant、SecretLease 和 provider 权限；任何一层失败都 fail closed。
- Membership/Policy 撤销后必须 fencing 新 command、Apply、Artifact action、受保护读取、lease renewal 和 secret issuance；撤销 execution/secret lease，保留 WorkerSession/Trace/Artifact 并进入 `waiting_user:access_revoked`。已运行本地动作无法证明停止时按 TaintedRuntime 处理。

### 直接交互与交付

- Worker 详情页允许用户绕过 Assistant 直接提交 AgentTurn，支持 prompt、queue、interrupt 和 steer；WorkerRun 阶段完成会生成 report/patch，但不会关闭仍在有效期内的 WorkerSession。
- Worker 详情页必须区分“继续直接交互”和“创建后续 Task”。Agent 只能创建/更新 Proposal 或响应用户明确创建指令，不能依据意图推断自行调用 Task 创建接口。
- P0 用户交付产物只承诺 `report` 和 `patch`；Frontend 按类型渲染，patch 支持 diff 审查、预览、下载、应用到 Workspace，以及在有效 RepositoryAccessGrant 下显式发布分支。PR 和 CI 触发不属于默认 P0 闭环，即使受管 B2 允许 Agent 按任务需要使用 branch/PR/CI-read 能力。
- Worker 在沙箱内执行普通文件、命令、测试、patch 和 report 操作时不额外询问；需要新增外部平台鉴权、跨沙箱或生产写权限、或安装未授权能力时才进入审批。审批支持一次性或限定 WorkerSession 的 capability/target/constraint scope；`waiting_user` 暂停 idle timeout，但不暂停 14 天绝对上限。

### 代码平台授权设计

- P0 CodePlatform 采用受管 B2：固定镜像预装版本锁定的 Git、GitHub CLI 和批准的 GitHub Skills；Agent 在 repository-scoped `once` 或 `worker_session` RepositoryAccessGrant 生效后，可直接执行短期 Token 允许的非管理类 `git`/`gh` 操作，不再逐命令审批。WorkspaceRole、TaskSpec 或 prompt 本身都不能替代该 Grant。
- 受管 B2 是显式受托模型：RepositoryCredentialLease 中的短期 access token 对 Agent 可用，不声称对容器内任意命令保密；GitHub App 私钥、OAuth refresh token、长期 PAT/根凭证只能保存在控制面 CredentialBroker。Token 生命周期独立于最长 14 天的 WorkerSession，只有 Membership、Grant、Session 和 policy 均有效时才可续签。
- Git 使用开启 `credential.useHttpPath=true` 的 `git-credential-switchback`，GitHub CLI 使用按 invocation 获取当前 lease 后 `exec` 原生 `gh` 的受管 wrapper；禁止持久化 `gh auth login`、明文 credential store、带 Token remote URL 或镜像内置凭证。
- P0 Repository capability 分离为 `repository.read`、`repository.write`、`pull_request.write` 和 `ci.read`。禁止 administration、secrets、variables、workflow/Actions write、ruleset management、repository delete 和组织管理；default/protected branch、force push 和 delete 由 Provider ruleset/branch protection 强制。
- 每次外部写入产生 CodePlatformOperation，记录 actor/session/repository、能力快照、命令类别、目标 ref、provider id 和结果，但不记录 secret。push/PR 响应丢失或认证/网络失败时必须先核对 remote ref/head 或 provider 对象后再决定重试，禁止盲重放外部写入。
- 平台已知 Token 必须在 Trace、Langfuse、Artifact、shell/CLI 输出持久化前做确定性剔除；这是 P0 高保真 Trace 暂不要求通用 DLP 的明确例外。
- 方案 A（所有远端操作由控制面执行）和方案 C（远端只读直连、写入由控制面执行）保留为 fallback profile。安全政策禁止 Token 进入 Agent 时切 A；Provider 写权限过粗或 ruleset 无法收敛写入、但仍需原生只读 Git 灵活性时切 C。三种 profile 复用 RepositoryAccessGrant、CodePlatformOperation 和 provider result 契约。

### Trace、保留期与删除

- 所有关键执行步骤都应产生结构化事件和 JSONL 轨迹；Trace 需要导出到 Langfuse 作为观测投影，但对象存储 JSONL 仍是权威事实源。
- TraceStream 必须通过 PostgreSQL TraceManifest 管理 immutable segments、sequence range、checksum、schema、storage tier、availability、Langfuse export 和 analytics cursor；排障/Evolution 按 manifest 读取，不能扫描 bucket 猜测内容。
- P0 DataLifecyclePolicy 默认 hot 30 天、warm 至 180 天、cold 长期且不自动物理删除。LocalFileObjectStore 可逻辑模拟 tier；具体 S3 storage class 不得进入领域契约。
- Dashboard 必须消费 IntegrationEvent/Trace ingest 的 normalized facts 增量构建 TraceAnalyticsProjection，不得在请求路径扫描原始 JSONL，也不得把 Langfuse 当唯一统计源。
- P0 生命周期审计保持轻量，只记录 actor/action/target/reason/before-after/time/result/correlation id；archive/restore/quarantine/delete 不要求默认工单或四眼审批。raw payload 读取仍需明确能力并记录 access action。
- 显式删除通过正常授权和一次确认进入幂等 job，删除 payload 与可识别 Langfuse projection 后保留最小 tombstone和非敏感聚合；Evolution evidence 必须标记 `source_deleted`。quarantine 内容不得继续普通下载、用户投影或新 Evolution 消费。
- 产物必须通过 Artifact 引用管理，不要只散落在日志里。
- 对 Agent 原始输出、用户可见进度、内部调试日志进行分层。

## LLMProxy 约束

- 模型请求必须可审计、可限流、可统计成本。
- Assistant 模型调用和 Worker Agent 模型调用都应关联 trace_id / task_id / session_id。
- P0 直接使用 LiteLLM；只保留 Switchback 的 ModelPolicy/ModelInvocation 契约边界，不额外实现第二套通用网关，也不向领域契约泄漏 LiteLLM 专有字段。
- 对敏感字段、密钥、用户数据和内部文档内容要考虑脱敏与日志降噪。
