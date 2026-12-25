# 按症状定位故障

先记下部署、版本、profile、Task 和发生时间。取证时保留原始回执，公开摘要中去掉账号、凭据、正文和本机路径。

| 看到什么 | 先核对什么 | 下一步 |
| --- | --- | --- |
| `Review … before use` | `.env` 中是否指定对应密钥，文件是否仍由本次部署管理 | [确认路径](local-stack.md#遇到备用密钥提示)，不要清空文件或重建所有配置 |
| `Task accepted` 后没有新任务 | 同一工作区的列表是否已更新，是否只显示已结束任务 | 按响应 `view_ref` [追踪原任务](../agent-navigation.md#建单成功后为什么还没开始执行)。结果未知时[重试原请求](delivery.md#创建任务) |
| `source tree SHA-256 mismatch` | `--commit` 与清单的 `commit` 是否相同，预期的是干净树还是补丁 | 按[三种值](first-run.md#三种值分别从哪里来)核对来源。不要删掉预期摘要绕过校验 |
| `Artifact SHA-256 mismatch` | 当前下载的 patch 是否与同一版 Artifact 的摘要对应 | 回到[交付版本](delivery.md)核对原字节。确认前停止应用 |
| Web 能打开，首页无数据 | 分别读 Web、Backend 的健康接口和首页 API | [检查服务](local-stack.md#启动默认栈)和迁移，再查[指标时效](../runbooks/local-observability.md#staleness-and-log-loss) |
| 个人订阅无法继续 | 区分登录失效、用量窗口与执行进程故障 | 根据[账号状态与故障演练](../runbooks/codex-subscription.md#一条命令复验三种订阅故障)选处理方式。不要为试错断开现有连接 |
| Worker 断线，原 Task 没动 | 核对容器是否还在、Turn 是否已结算、generation 和最近的心跳 | 看下方[三种结果](#怎样判断恢复走到哪一步) |
| 已验收但仍占用 Session 配额 | 核对 Session 状态、绑定、排队项及关闭回执 | [关闭空闲 Session](../operations/worker-session-close.md)。清理中断时沿用原请求 |
| 本地 Trace 有记录，Langfuse 查不到 | 同一 Run、Turn 的来源、发布作业和导出状态 | 查[只读 SQL](../operations/durable-observability-projection.md#sql-diagnostics)。投影延迟本身不能证明模型没有执行 |

## 怎样判断恢复走到哪一步

1. **原容器仍在。** 对比容器 ID、generation 和心跳。Backend 重启后原 Worker 重新接入属于热重连。
2. **出现新容器。** 查原 Session、Run 与 AgentSession 的连续性，旧通道是否被拒绝，generation 是否只增加一次。另查原始工具写入及请求次数。
3. **进入 `waiting_user`。** 查恢复事件的原因、`attempt_count` 和 Turn 终态。`heartbeat_unhealthy` 表示检测到了故障。即使执行次数没增加，也可能一次替换都没发生。

[隔离 relay 的权限条件](../architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)与[同版本两次实跑](../status/codex-recovery-2026-12-25.md)解释了这个差别。外部效果未知时，先核对原系统记录，避免重放旧 prompt 或工具调用。
