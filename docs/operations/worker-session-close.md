# 关闭本地 WorkerSession

通常在会话处于 `idle` 或 `interactive` 且没有活动工作时关闭。`lost` 会话还需确认[故障清理已完成](../guides/troubleshooting.md#执行中断)。仍绑定 Task、有执行中的 Run、排队 Task 或有效 dispatch permit 时会返回冲突。手动交付还在等待验收时，先核对[交付版本](../guides/delivery.md)，不要为释放配额而代替发起人验收。

**关闭后不能重新打开该 Session。** 原链接可继续查看冻结的对话、报告、补丁和已有评审记录。验收只结束 Task。[验收后追问](../../internal/workerruntime/adapter/postgres/follow_up.go)要求会话空闲、第一代 Runtime 仍为 `active`。恢复到第二代后，即使页面显示追问入口，提交也会被拒绝。

## 从工作台关闭

在 Worker 详情展开「运行诊断」，点「关闭会话」，再点「确认关闭」。

手机上找不到「运行诊断」时，回到「交付产物」页头。若正在专注阅读，先点「退出阅读」。横屏时在面板内向上滑，核对 Session 后再点关闭。想回到首行看 Runtime，收起再展开即可。切到「对话与过程」或「任务与轮次」再回来会保留阅读位置。

页面按当前 Session 和 revision 查询所有者的关闭资格。单用户部署使用配置中的身份，订阅部署使用 HTTPS 认证用户。两种模式共用关闭服务。

| 「运行诊断」里的提示 | 下一步 |
| --- | --- |
| 正在关闭会话… | 等这次请求返回。收起再展开面板不会重新提交 |
| 关闭结果待确认、关闭请求待确认 | 网络中断或清理未完成时，点「重试关闭」沿用原请求。刷新后要在原标签页重试，浏览器需允许会话存储 |
| 会话已关闭 | 先别刷新，按[确认回收](#确认回收)核对原页 |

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

收到关闭回执后，先留在原页。页头的 `Accepted` 只说明交付已验收。

1. 保持「运行诊断」展开。若还停在关闭按钮处，滑回面板顶部，记录同一代 Runtime 的变化和观察时长。`Awaiting refresh` 表示已收到关闭回执，详情仍是旧版。可能短暂出现 `Draining`，也可能[直接更新](../status/README.md#空-diff-和关闭会话)为 `No active runtime`。后者表示没有关联的活动 Runtime，Generation 仍保留。旧快照可能显示 `Status unavailable`。
2. 切到「对话与过程」，确认出现「会话已关闭，仅可查看对话。」且发送入口消失。若留有未发送的草稿，应仍可复制、无法编辑。空草稿不显示只读输入框。
3. 另查同一 Session 的 `closed`、已用槽位和清理回执。若页面仍未更新，先复制需要保留的草稿，再刷新核对最新 revision。分开记录原页和刷新结果。

事务会记录关闭回执、释放一个连续性槽位、取消 Session 过期定时器并投影关闭状态。有 Runtime 时，同一事务还会封存控制通道并登记清理作业。命令随后在所属引擎清理并核查容器和密钥卷。清理完成后记录最终 Session revision。输出中的 `closed_revision` 指关闭事务提交的 revision。引擎中断后可用原参数重跑，继续已有清理作业。返回成功表示该命令已确认资源释放。使用这一版本的 Worker Backend 消费其清理作业。

[清理常驻容器](../../internal/workerruntime/adapter/docker/provisioner.go)时会强制移除它。看到容器退出码 `137`，先对齐同一代容器的关闭时间、Engine 事件和清理回执。若发生在 Run 完成和主动关闭之后，单独记录容器退出码。[测试命令的退出码](../guides/delivery.md#查某一版交付的测试结果)取自对应工具调用。

### 这次更新靠推送还是补取

进入 Worker 详情前，打开浏览器 Network 并保留请求日志。先确认能看到同一会话的首份 `worker_detail/<session-id>` 详情和 `/events` 订阅起点，再点「验收」。记录每次请求的起止时间、各条流的起点和实际收到的事件。

| 看到的顺序 | 能确认什么 |
| --- | --- |
| 详情仍旧，事件先带来新状态，原页随之更新 | 有推送证据。验收时用 `202` 回执的 `command_id` 配对事件，核对页头 `Accepted` 和原 Task 的 `completed` |
| `202` 正文截断，验收事件先把页头更新为 `Accepted` | 记录事件中的两个命令标识。页面会[核对一次回执](../../web/src/state/clientViewReplica.ts)。返回前，若只提交了验收，对话面板的 DOM 仍有 `1 pending` |
| 验收返回 `202`，原流没收到验收事件，心跳游标领先 | 先别关闭会话。核对补取详情前仍为 `Delivered`，收到快照后才显示 `Accepted`。另查原 Task 的 `completed` 和下方命令回执 |
| 关闭成功后，自动读取的详情已带新状态 | [工作台](../../web/src/features/worker/components/SessionCloseControl.tsx)会主动读详情并重连。快照已覆盖的事件是否送达，要另查原流 |
| 连续读详情，后一次少了命令键 | 读取期间有命令得到确认，且待确认的键只减未增，页面会[丢弃旧响应](../../web/src/state/frontierViewController.ts)，只带剩余的键再读。若首个 GET 已经确认命令，后一次可能只是静默检查 |
| 同一条流跳号或中断，又读详情后才更新 | 分开记录缺口和[补取恢复](../../web/src/state/frontierViewController.ts)。补取成功不代表原流完整 |
| 停在 `Draining`，随后 `projection_heartbeat` 的游标领先，补取详情后才更新 | 末帧没有应用。确认补取返回前仍只读，返回后从快照游标重连。心跳本身不更新 Runtime |
| 连接未断，验收或回收帧和带游标的心跳都没到 | 记录最后一次有效提示或新进度、原流关闭和详情 GET 的时间。等快照返回才核对页头或 Runtime。若关闭时已收到 `Draining`，等待期间草稿应保持只读 |

**另一页关了会话，手机何时收到验收回执？** 保留手机和关闭页的网络记录。手机只验收一次，先确认验收事件已到、页头为 `Accepted`，完整 `202` 还没到。按下表安排另一页关闭的时机。[手机回归测试](../../web/tests/worker-flow.spec.ts)只在单页模拟事件和快照。要确认实际关闭，还得查另一页的请求和回执。

| 手机上的操作 | 另一页关闭时 | 在哪个详情 GET 期间放行完整 `202` |
| --- | --- | --- |
| 留在原页 | 原连接漏掉关闭事件，收到跳号的回收事件 | 跳号触发的补取 |
| 先回到任务列表 | 原详情订阅已断开 | 重新打开同一 Worker 的首次读取 |
| 回到列表，稍后返回详情遇到读取失败 | 原详情订阅已断开 | 点一次 `Retry Worker detail` 触发的重读 |

后两组在同一标签页操作。分别试「导航菜单 → 任务交付」和「任务与轮次 → 任务交付」。确认没有新文档请求，`performance.timeOrigin` 不变。离开详情后旧连接已断开。按视图和连接分开查 `task_summary` 和 `worker_detail`，别把列表推送计为详情跳号。手动重读前先确认失败响应到达，单列故障注入。开发模式首次挂载可能读两次，先记进入详情时的请求数。

1. 暂扣上表指定的成功响应，确认请求带原验收键。在「对话与过程」输入草稿，确认重连提示、输入框、`1 pending` 和发送按钮同时在屏内。放行完整 `202` 后，输入框仍在，待确认数应清零。此时 Runtime 仍为 `Active`，草稿能编辑，发送禁用。
2. 放行带旧键的快照，暂扣下一份。确认新 GET 已去掉该键，页面仍显示 `Active`。放行新快照后应自动显示 `No active runtime`，草稿只读，发送入口消失，从新游标恢复订阅。若还要刷新或再点一次重读，单列为手动恢复。

**横屏时，分开验证自动更新和诊断面板。** 在「交付产物」分别测两次，先保留 `503` 提示，再测重读恢复后。用[触摸手势](../../web/tests/worker-flow.spec.ts)操作，直接设置 `scrollTop` 会漏掉外层滚动。

| 操作 | 核对 |
| --- | --- |
| 首次展开「运行诊断」 | 加载前后都能看全 Runtime 和收起开关。若有重读按钮，它也要可用 |
| 只滑面板，到底后松手，再上滑一次 | 末项能读全，外层位置不变，开关仍在屏内 |
| 保持展开，从中段或底部切到「对话与过程」「任务与轮次」再返回 | 对照滚动位置和可见文字。另测回收事件到达时是否跳动 |
| 收起再展开 | 回到顶部，Runtime 整行可见 |

**浏览器把补取标成了缓存？** 遇到虚拟机系统时间回拨，用单调时钟对齐请求、回执和页面变化。Chromium 149 [用请求与响应的时间先后判断缓存](https://chromium.googlesource.com/chromium/src/+/refs/tags/149.0.7827.0/third_party/blink/renderer/platform/exported/web_url_response.cc#147)，再[写入 `fromDiskCache`](https://chromium.googlesource.com/chromium/src/+/refs/tags/149.0.7827.0/third_party/blink/renderer/core/inspector/inspector_network_agent.cc#1175)。保留标志，另查本次上游 GET、每次请求新生成的响应标识、正文摘要和命令回执。对不上就把响应来源记为未知。

**验收命令确认了吗？** 先在提交页核对，关闭后输入区会切到只读，不能再凭提示消失判断。手机上「交付产物」可见页头，`1 pending` 在「对话与过程」的输入区。

- 取原请求的 `idempotency_key`。补取时，它应等于详情 GET 的 `reconcile_client_command_id` 和快照中同一笔 `command_receipts[].client_command_id`。
- 对照这条记录的 `command_id` 与完整 `202` 回执。正文截断时，改查带原幂等键的验收事件。若还有 `pending`，逐笔查剩下的键。队列消息也可能在等确认，别重复提交。
- 若出现 `Frontier snapshot context changed before commit.`，先保存原页记录，再点 [Retry Worker detail](../../web/src/app/routes.tsx) 重读详情。单列手动结果。

从每条流的起点逐条核对 `projection_delta`。同一 `view_epoch` 内，去重后 `view_cursor` 应逐一递增，`base_projection_version` 要接上上一版。用事件 ID 与[同一游标的回放](../../internal/frontier/sse/handler.go)对照。前两次[实单对照](../status/README.md#实单收到哪些推送)的关闭快照都是 `1:14`，新流都收到 `1:15`，只有一次在旧流上也收到了 `1:14`。[下一单](../status/README.md#实单丢掉验收和回收帧后会怎样)的回收帧是 `1:16`。不要用固定帧号推断状态。单凭页面没出现 `Draining` 无法判断是否漏发。

**还有心跳，为什么不更新？** 同一条流上，把 `projection_heartbeat` 数据中的 `view_cursor` 与同一 View、同一 epoch 已应用的游标比较。事件没有自己的 `id`，浏览器的 `lastEventId` 可能沿用上一帧。默认间隔为 15 秒。[双端升级](../status/README.md#只丢末帧还有心跳怎么办)后才能利用这条提示。浏览器的 EventSource 不把注释交给页面。

**没有后续事件，等多久？** 保持 Worker 详情在前台。从发起订阅、收到同一位置的有效心跳或应用新事件算起，连续 45 秒静默会触发[详情补取](../../web/src/state/frontierViewController.ts)。读到新位置后重新计时。若仍然静默，45 秒后会再核对一次。位置没变时下次等 90 秒，再往后每次等 180 秒。旧服务端只发注释时，空闲页也会这样读。后台计时和网络重试都可能延长等待。另查详情和回放前先保存原页记录，别重复提交验收或关闭。

**同一位置又读了一次？** [实单里](../status/README.md#连心跳也丢了能恢复吗)，终态后的空闲核对也会读详情。比对同一 View 的 epoch、游标、投影版本、Task 和 Runtime 状态。`generated_at` 随请求变化，整份响应摘要不同也可能是同一进度。
