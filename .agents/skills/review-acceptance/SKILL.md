---
name: review-acceptance
description: 审核 Switchback 实跑、回归或交接证据，判断哪些验收项通过、失败、未测或仅版本一致。用于对比环境、修复前后及多轮交付。复核不触发新实跑。
---

# 这批回执能支持什么结论

先回答原来的验收问题。从[原记录](../../../docs/status/README.md)核对同一轮的版本、环境、操作与对象。把验收项排成行，环境和版本排成列。保留通过的对照，修复后复测另列。

| 看到的证据 | 还要核对什么 |
| --- | --- |
| 实跑提交在新克隆里找不到 | 先查浅克隆，再找[公开 PR 的候选提交](../../../docs/status/README.md#复核公开候选)。分别核对实跑版、PR 最后提交和合并版。源码相同、补丁字节相同、重新实跑要分开写 |
| 快照准备成功 | 跨机传输后，用导出端的提交和摘要[预检接收副本](../../../docs/runbooks/repository-coding.md#预检待挂载的快照)。配置检查通过后，分别核对实际挂载源、表单[「完整版本」](../../../docs/runbooks/repository-coding.md#启动和停止快照栈)、请求与 Task 记录 |
| 请求返回 `202`，列表没更新 | 用原请求的 `view_ref` 查同一 Task。由受理到执行还要看会话分配和 Run，结果未知时勿另建 |
| Task 停在 `running` | 没有就绪记录时查[Worker 启动](../../../docs/guides/troubleshooting.md#检查-worker-镜像)。有工具结果后停滞，按[同一代容器](../../../docs/guides/troubleshooting.md#执行中断)对齐退出时间与页面采样。重启前后分列。模型观测条数不能代替账单 |
| 报告很长或只有进度 | 报告与补丁[分别选版](../../../docs/guides/delivery.md#核对这一版)，核对各自摘要。按 Goal 检查正文，按[生成规则](../../../docs/agent-navigation.md#这条测试命令通过了吗)对照同一 Turn 的答复查遗漏或重复。只有文字片段、没有报告产物时记未交付 |
| 页面能看到结束标记 | 从[同版下载原文](../../../docs/guides/delivery.md#用短日志核对每个用例)排除系统后缀，逐字节查首尾和工具前的进度句。普通 Markdown 生成报告时会去掉首尾空白。原答的尾空白须另查未裁剪记录。网页可能合并单个换行，是否单独成行另记。只查同一轮的「Agent 回复」，排除「本轮输入」和「推理摘要」里的标记。[报告集](../../../docs/agent-navigation.md#这条测试命令通过了吗)按 `report_key` 比对解码正文，另记原始答复格式。[进度、严格末行、必填内容、额外断言](../../../docs/status/README.md#七项齐全末行合格吗)分开判定。用[本次命令和输出](../../../docs/guides/delivery.md#用短日志核对每个用例)核实额外说明。分清失败数为 0 和覆盖范围未知。补丁留存另查产物 |
| 工具显示 `completed` | 在同一 Run 和 Turn 用[调用标识](../../../docs/guides/delivery.md#查某一版交付的测试结果)配对，查[原始命令和整数退出码](../../../docs/agent-navigation.md#这条测试命令通过了吗)。正文、附录分别核对，正文的数字可在标题下一行，缺失时不能用附录或日志里的 `OK` 补 |
| 点击目录能看到附录标题 | 记录桌面和窄屏结果。横屏展开「产物溯源」，[滑到目录再点](../../../docs/guides/delivery.md#查某一版交付的测试结果)。点完先别滚动，检查[首条记录、退出码和调用标识能否同时看全](../../../docs/status/README.md#空-diff-和关闭会话)。多行命令通常显示 `Command withheld` |
| 需要[逐项结果](../../../docs/guides/delivery.md#用短日志核对每个用例) | 按调用核对完整用例名、顺序、结果、总数和跳过项。[模型输入、ACP 回执、页面片段](../../../docs/status/README.md#日志在哪一步变短)分开看。缺项记未知，别从正文或独立复测倒填 |
| 横屏脚本能点进 Worker | 自动点击可能先帮你横滑。点前查箭头是否完整露出。用模拟交付打开 Diff，填好返工要求，再对照[详情读取失败和重读成功](../../../docs/guides/delivery.md#验收或返工)时的按钮外观、禁用状态与实际提交次数 |
| 验收脚本报错或仍有 `pending` | 只取[页头徽标](../../../web/tests/worker-flow.spec.ts)，另查 Task 的 `completed`。诊断区也有 `Accepted`。按命令配对事件和[回执](../../../docs/operations/worker-session-close.md#这次更新靠推送还是补取)，区分 `202` 截断和迟到。原输入框仍在时查待确认数量，分开记手机隐藏面板与屏幕所见 |
| 验收后仍有 Task 和 Run ID | 按 Session revision 查[关闭资格](../../../docs/operations/worker-session-close.md#验收后为什么还有-task-和-run-id)。对照关闭回执和[清理后的版本](../../../docs/operations/worker-session-close.md#确认回收)，查会话、槽位和 Runtime。用[完整容器 ID](../../../docs/guides/troubleshooting.md#执行中断)区分命令和容器退出码 |
| 已收到关闭回执 | 在原页记录 Runtime 更新、[草稿只读和发送入口消失](../../../docs/operations/worker-session-close.md#确认回收)的时机。只查过重载页，原页记未测。[横屏另查](../../../docs/operations/worker-session-close.md#这次更新靠推送还是补取)首开和重开时的首行、面板末项、到底后多滑一次的开关位置。区分持续展开时的自动更新与事后展开读到的状态 |
| 原页自动更新 | 进入前开始抓取，[按连接和游标区分三种读取](../../../docs/operations/worker-session-close.md#这次更新靠推送还是补取)。留在原页要证明跳号。离开详情后，查旧流何时断开、有无整页重载。返回和手动重读分开记。暂扣详情响应再放行完整回执，在输入框仍在时查待确认数。区分屏内可见和只在 DOM 中读到的值。对照两次 GET 的命令键、Runtime、草稿和重连游标。用单调时钟对齐。正常推送、丢末帧、连心跳一起丢和终态空闲检查分开记。仅凭终态，SSE 完整性记未测 |
| 文件、快照或补丁存在 | 按 Task 和交付 revision [分别核对报告与补丁](../../../docs/guides/delivery.md#核对这一版)的 Run、Turn、Artifact 和摘要。空补丁摘要相同，不能证明同版。区分报告里的 diff、旧文件、[正式下载与重放](../../../docs/runbooks/repository-coding.md#重放交付的补丁)、独立测试。验收后读回原 Task 的 `completed` |
| Worker 回到 `waiting_user` | 先查原因。`runtime_lost` 按[默认部署](../../../docs/architecture/m1-worker-runtime-recovery-operations.md#默认部署如何处理退出)分别核对当前 Run 的失败、容器清理、原单处置和会话关闭。其他恢复提示对齐 Session、时间和代次。[替换 0 次和 1 次都可能等待用户](../../../docs/status/README.md#为什么两次都是-waiting_user)。分开查 Runtime 是否恢复、原 Turn 是否有结果、工具写入了几次 |
| Trace 有记录 | 按 Run、Turn 与观测 ID 分开核对本地写入、投影、远端读回及页面。可见文本等长也要[比对顺序](../../../docs/status/README.md#报告与模型观测一致吗)。合成事件、假上游与真实模型调用分别报告 |

写出最后一个确定动作、首个失败点和仍可用部分。未执行写未测，做过但无回执写结果未知，镜像相同只证明版本一致。引用旧报告时区分[当时的记录](../../../docs/status/early-acceptance.md)和本轮实际读到的回执。只补查会改变判断的证据。

复核不授权重放、断开 Worker、调用模型或验收 Task。外部写入不明先对账。对外只给去除凭据、私有地址和个人路径的摘要。
