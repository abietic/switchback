# 关闭本地 WorkerSession

通常在会话处于 `idle` 或 `interactive` 且没有活动工作时关闭。`lost` 会话还需确认[故障清理已完成](../guides/troubleshooting.md#执行中断)。仍绑定 Task、有执行中的 Run、排队 Task 或有效 dispatch permit 时会返回冲突。手动交付还在等待验收时，先核对[交付版本](../guides/delivery.md)，不要为释放配额而代替发起人验收。

**关闭后不能重新打开该 Session。** 原链接可继续查看冻结的对话、报告、补丁和已有评审记录。验收只结束 Task。[验收后追问](../../internal/workerruntime/adapter/postgres/follow_up.go)要求会话空闲、第一代 Runtime 仍为 `active`。恢复到第二代后，即使页面显示追问入口，提交也会被拒绝。

## 从工作台关闭

在工作台打开 Worker 详情，展开「运行诊断」，选择「关闭会话」并确认。页面按当前 Session 和 revision 查询所有者的关闭资格。单用户部署使用配置中的身份，订阅部署使用 HTTPS 认证用户。两种模式共用关闭服务。

| 「运行诊断」里的提示 | 下一步 |
| --- | --- |
| 正在关闭会话… | 等这次请求返回。收起再展开面板不会重新提交 |
| 关闭结果待确认、关闭请求待确认 | 网络中断或清理未完成时，点「重试关闭」沿用原请求。刷新后要在原标签页重试，浏览器需允许会话存储 |
| 会话已关闭 | 到「对话与过程」确认只读。未发送的草稿仍可复制，刷新前先保存。看到 `Awaiting refresh` 时等详情更新，[核对回收结果](#确认回收) |

页头有 Task 时保留交付状态。例如 `Accepted` 表示任务已验收。没有关联 Task 时，页头显示会话状态，关闭后为 `Closed`。

### 能查关闭资格，提交却返回 403

先读回同一会话的状态和 revision。若浏览器能关闭、经代理或自动化转发才失败，核对到达 Backend 的 `Origin`、`Host` 和 `Sec-Fetch-Site`。缺少 `Sec-Fetch-Site` 时，[关闭接口](../../internal/gateway/http/session_close.go)会用 `Origin` 校验来源。例如浏览器从 `http://127.0.0.1:4173` 打开工作台，[反向代理](../../images/web/nginx.conf)转发的 `Host` 也要保留 `:4173`。不要通过删除来源头或关闭校验来重试。

### 验收后为什么还有 Task 和 Run ID

[Worker 详情](../../internal/eventingprojection/adapter/postgres/materializer.go)会保留最近一次 Run，也可能从中回填 Task，供回看交付。即使 `bound_task_id` 和 `active_worker_run_id` 都有值，会话也可能已经空闲。

以[关闭资格查询](../../internal/gateway/http/session_close.go)为准。用当前身份读取 `GET /api/v1/worker-sessions/<session-id>/close`。确认 `worker_session_id`、`session_revision` 与详情一致，且 `can_close` 为 `true`，再由所有者决定。版本不符时刷新，返回 `false` 时先核对[实际绑定和排队状态](../../internal/workerruntime/adapter/postgres/session_close.go)。提交时服务端会再次检查。

## 从部署侧关闭

使用当前部署对应版本的 `switchback-backend` 管理命令。它使用 SingleUserLocalProfile 配置中的 tenant、actor、Workspace 和 `SWITCHBACK_DATABASE_URL`。Docker 客户端使用部署的 Engine 连接配置。Session 有关联 Runtime 时，选择最初运行它的引擎。首次报告部署从容量记录核实引擎 ID，较早部署通过现存容器的精确 ID、托管标签与 generation 核实归属。

从 Worker 详情的 `GET /api/v1/views/worker_detail/<session-id>` 读取当前 Session revision，以相同幂等键重试同一条命令。

`SESSION_ID` 取当前会话标识，`SESSION_REVISION` 取会话 revision，不能用 Task revision 替代。`CLOSE_REQUEST_ID` 是本次请求唯一的幂等键。重试同一次关闭时三个值都保持不变。

```sh
switchback-backend close-worker-session \
  --session "$SESSION_ID" \
  --expected-revision "$SESSION_REVISION" \
  --idempotency-key "$CLOSE_REQUEST_ID"
```

## 确认回收

收到关闭回执后，先留在原页。页头的 `Accepted` 是交付状态。点「对话与过程」，确认未发送的草稿只能复制，编辑和发送入口都已消失。空输入框本来就会禁用发送，仅凭按钮变灰无法确认只读。

在「运行诊断」观察同一代 Runtime。看到 `Awaiting refresh` 时，页面已有关闭回执，但详情还是旧版本。也可能暂时显示 `Draining`。[一次原页实测](../status/README.md#空-diff-和关闭会话)中，自动请求仍返回旧版本，随后 SSE 送达清理后的版本，页面更新为 `No active runtime`。这表示没有关联的活动 Runtime，Generation 仍保留。旧快照可能显示 `Status unavailable`。

另查同一 Session 的 `closed`、已用槽位和清理回执。若页面仍未更新，先记录原页状态和观察时长，复制需要保留的草稿，再刷新核对最新 revision。分开记录原页和刷新结果。

事务会记录关闭回执、释放一个连续性槽位、取消 Session 过期定时器并投影关闭状态。有 Runtime 时，同一事务还会封存控制通道并登记清理作业。命令随后在所属引擎清理并核查容器和密钥卷。清理完成后记录最终 Session revision。输出中的 `closed_revision` 指关闭事务提交的 revision。引擎中断后可用原参数重跑，继续已有清理作业。返回成功表示该命令已确认资源释放。使用这一版本的 Worker Backend 消费其清理作业。

[清理常驻容器](../../internal/workerruntime/adapter/docker/provisioner.go)时会强制移除它。看到容器退出码 `137`，先对齐同一代容器的关闭时间、Engine 事件和清理回执。若发生在 Run 完成和主动关闭之后，单独记录容器退出码。[测试命令的退出码](../guides/delivery.md#查某一版交付的测试结果)取自对应工具调用。
