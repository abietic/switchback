# 按改动选择回归场景

先选会被这次改动影响的一行。跑通正常路径，再让右侧条件成立，核对状态、权限和外部结果。涉及多个模块时对照两侧的版本与幂等记录。[验证流程](verification.md)给出命令。链接中的协议描述约束，具体部署能否运行要看[源码入口](../agent-navigation.md)与[实跑版本](../status/README.md)。

## 助手、工作区与任务

| 改动 | 必须保持 | 用什么反例验证 |
| --- | --- | --- |
| [澄清与建单](../domains/interaction-assistant.md#8-taskspec-生成规则) | 一次只问最高优先级阻塞项。连续三问后给检查点。结构、权限、readiness、确切草稿版本与创建意图都有效才可派发 | 草稿已改或意图过期时，旧确认无效。存在 `blocking_unknown` 时拒绝接受假设。模型提议不能直接建单 |
| [切换工作区](../architecture/conversation-rollover-on-workspace-rebind.md) | 未解析时只允许有限范围澄清。首次解析可留在原对话。切换、清空或撤权时原对话只读，绑定、交接、冻结和 Outbox 原子推进 | 切回原 Workspace 仍建新 generation。模拟撤权与重复回调，确认旧消息、工具输出、Truth 和产物不会随摘要跨域 |
| [成员与外部授权](../architecture/tenant-workspace-authorization-explainer.md) | Tenant 是硬边界。Worker 代表发起人，Workspace 权限与外部仓库授权分别判定 | 交叉测试 editor、reviewer、最后一名 owner、排队中撤权和跨租户引用。可见性不授予控制权 |
| [Task 状态](../contracts/core-protocols.md#lightweight-task-v1) | TaskSpec 不可变。expected revision、幂等键、状态、Transition、Outbox 在同一事务校验与提交。报告可按策略自动完成，patch 默认手动验收 | 重复提交、过期 revision、租约过期、晚到结果均不能重复推进。`delivered` 可验收或返工，终态后的独立 Turn 不改写旧 Task |
| [交付操作](../guides/delivery.md) | 发起人控制验收、返工、取消与改派。Workspace owner 的紧急取消另行鉴权。返工保留 Task 并创建新 Run | 旧版本只读。切换产物、重复评审、权限变化和响应丢失时，核对版本、回执与真实落点 |

## Worker 与恢复

| 改动 | 必须保持 | 用什么反例验证 |
| --- | --- | --- |
| [分配与复用](../contracts/core-protocols.md#workersession-assignment-and-start-snapshot-v1) | 默认新建 Session。复用须指定确切目标并继承当前工作副本。首次提示、工具调用或写入前记录启动快照 | 即使只有一个空闲 Session 也不推断复用。busy 不抢占，要求干净基线时不重置已有改动 |
| [容量与排队](../contracts/core-protocols.md#workersession-continuity-quota-and-allocation-queue-v1) | 默认每 Tenant/User 10 个连续性槽位，lost 仍计数。分配前按用户 FIFO，分配后按 Session FIFO。一个 Session 只有一个顶层 Run，派发须有单次许可 | 并发抢最后一槽、队头取消、响应或释放事件丢失时看配额、序号和对账。独立提示不得插队。资源不足时不启动 Turn 或 deadline |
| [到期与续作](../contracts/core-protocols.md#workersession-absolute-expiry-and-task-continuation-v1) | 等待用户时暂停 48 小时空闲计时。单次 Turn 的 24 小时硬截止和 Session 的 14 天绝对期限继续计时。终态只读，显式续作使用已证明的检查点、新身份和新授权 | 到期前后竞争派发。旧写权限未隔离时禁止可写续作。待验收交付保留，返工需新 Session 和 Run。核对原 Task、lineage 与配额 |
| [ACP 与控制流](../domains/task-worker-runtime.md#4-worker-控制面与运行时模型) | Shim 与 Agent 的 stdio、Shim 与 Backend 的网络流分开。原帧有界保留，记录协议和能力。传输共用序号、ACK、generation 与 epoch | 未知可选进度可记录告警。鉴权、版本或权限不明时停止，不通过切换传输绕过。重复帧及旧通道不能重发 prompt |
| [单次恢复](../architecture/m1-worker-runtime-recovery-operations.md) | 先证明旧实例失去写权限，连续故障最多替换一次。保留原 Session、Run、上下文、工作副本和 deadline，换发控制身份 | 区分安静、断流与硬故障。测首次心跳、重复触发、旧事件、稳定期再失败及到期抢占。记录尝试数，不能从 `waiting_user` 推断已经重建 |
| [工具取消](../contracts/core-protocols.md#toolinvocationcontrol-v1) | 审核工具来源、权限、风险、取消和幂等语义。steer 不重置截止时间。普通子进程随 Turn 收尾 | 子进程残留需隔离实例。远端执行效果未知时，先对账或等待用户。重建容器、切换模型或事后收到终态都不授权重放 |
| [进程与预览](../contracts/core-protocols.md#sessionprocesspreviewaccess-v1) | 只有显式受管进程可以跨 Turn 存活。始终沿用同一 Runtime 限额。预览只经 Backend 访问已声明端口 | 对照 start 与终态提交顺序。晚到 start 拒绝，已接受进程跨中断保留。撤权、替换或会话结束时关闭隧道，刷新流量不续期 |
| [资源和网络](../adr/README.md) | 单用户本地 profile 的受信任网络、常驻与资源限制按 ADR 0058–0066 核对。Docker Socket 只给 Backend，挂载由服务端派生 | 拒绝 privileged、host network、任意宿主路径与公开端口。区分 CPU 限流、硬资源耗尽和实例丢失。订阅账号进程与 Worker 只共享规定的网络，不能共享账号卷 |

## 代码、凭据与证据

| 改动 | 必须保持 | 用什么反例验证 |
| --- | --- | --- |
| [快照与 Apply](../architecture/workspace-storage-and-apply-explainer.md) | 服务端固定提交，每 Session 独占可写副本。准备变更在租约外完成，短事务校验 fencing、基线与 active revision | 分支前进、符号链接、导出中断、冲突和重复 Apply。覆盖单仓、多仓、多组件局部失败及提交前后崩溃，核对活跃指针和 Outbox |
| [外部仓库操作](../architecture/codeplatform-managed-b2-explainer.md) | 本地导入凭据留在宿主。受管 B2 是另一条设计路径，独立核对授权、凭据租约、目标和审计 | 撤权、租约过期或远端结果未知时阻止盲重试。凭据不能流入镜像、日志、产物或投影 |
| [初始化](../guides/local-stack.md#遇到备用密钥提示) | 已有配置和凭据保持原样。只有缺失的备用路径可以新建占位文件 | 删除一个路径设置，保留非空文件或符号链接。检查退出状态、文件内容、实际 Docker 调用及再次执行结果 |
| [Trace 与产物](../architecture/trace-artifact-retention-and-analytics-explainer.md) | 保存来源、版本、Actor 和摘要。原始轨迹、用户展示、审计和聚合指标各有保留边界。下载按 Artifact 鉴权 | 重复分段、乱序、迟到、过期、删除中断和重复删除。核对 manifest、引用、投影及不可见内容 |
| [模型与观测](../operations/durable-observability-projection.md) | Assistant 和 Worker 的模型请求都要关联调用身份、路由、成本和追踪。控制访问范围与敏感内容 | 同一 Task 的不同 Turn 分开核对。模拟后台重启、发送结果未知、迟到补充与重复消费，核查已持久化来源和远端回读 |

## 事件、界面和渠道

| 改动 | 必须保持 | 用什么反例验证 |
| --- | --- | --- |
| [事件排序](../architecture/event-ordering-explainer.md) | 同流单调序号，跨流按因果关系。消息带 schema 版本、事件与追踪身份。迟到事件追加记录 | 重复 ID、同序号不同内容、缺口、乱序、重试及死信不能重复产生业务效果 |
| [前端同步](../architecture/frontier-projection-sync-protocol.md) | 快照、增量、控制事件共享视图身份和游标。更新原子替换。Gateway 响应和读模型收敛分别核对 | 游标过旧、重连、切换身份和撤权时清理旧订阅，重新同步，防止旧视图触发新命令 |
| [展示](../architecture/agent-display-stream-durability.md) | 持久检查点与临时增量分离。[DisplayPart](../architecture/display-part-schema-and-adapters.md) 由平台适配，浏览器不解析原始 ACP | 未知类型、断流、超限、背压与无法回填时明确缺口。刷新后对照持久历史、只读状态与安全渲染 |
| [飞书与回调](../architecture/delivery-interaction-design.md) | 按真实用户、topic、目标和 controller 路由。群披露单独授权。卡片只展示允许动作，不持有执行权 | 群成员变化、重复回调、过期卡片、错误 target 和草稿接管时，逐项重验读取、披露和执行权限 |

## 知识与能力

- [长期记忆](../domains/evolution-inspiration.md#4-truth-生命周期)由 Evolution 在 PostgreSQL 核对来源、范围、版本和过期策略。OpenViking 是投影。自动发布仅限有合格证据且符合确定性策略的条目。推断偏好、冲突、敏感信息和行为指令进入审核。测试编辑、撤销、过期、重投和批量处理时的版本竞争。
- [Skill 与 MCP](../contracts/core-protocols.md#capabilityinstallgrant-v1)通过 Skilling 管理。预装与已审核发布的范围内安装仍需执行策略检查。其他安装需要可审计授权。Evolution 生成的技能须先人工审核。用撤权、来源变更和跨范围安装验证拒绝路径。
- [Inspiration](../domains/evolution-inspiration.md#8-inspiration-resource-catalog) 为可关闭的实验能力。外部资料保留来源与权限。关闭、无候选或索引落后时，主流程仍应可用。没有真实使用证据时不扩展自动采集链路。

[按问题查 ADR](../adr/README.md) · [早期完整约束](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/AGENTS.md) · [版本化协议](../contracts/core-protocols.md)
