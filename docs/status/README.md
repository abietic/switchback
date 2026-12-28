# 按场景查验收证据

每条结论只对应记录中的版本、部署、上游和操作。判断一次变更能否用于自己的部署，先看复测条件，再看结果。旧报告中的“当前”和“下一步”都指记录当时。

| 场景 | 已观察到的结果 | 范围与证据 |
| --- | --- | --- |
| 短日志与用例名 | 旧实单 ACP 缺首个用例名，附录缺测试退出码。新实单七项完整，Worker 和附录都显示退出码 0 | Ubuntu ARM64，DeepSeek [旧记录和离线对照](#七项测试为什么只有六个用例名)、[多行 Goal 实单](#多行-goal-和短日志实单) |
| 报告末行与附录 | 814 字节 Goal 的五份正文末行都合格。一份带进度，另一份的原始答复用了 JSON 包装 | [八次 DeepSeek 实单与断网对照](#七项齐全末行合格吗) |
| 空 Diff 与关闭会话 | 空补丁可核对来源。横屏展开溯源后 18 次跳转均能读到附录首条。手机关闭后，原页诊断更新且草稿只读 | [实单、关闭回执与原页观测](#空-diff-和关闭会话) |
| 关闭后原页自动更新 | 两单都自动读了一次详情。只有一单收到全部三帧。末帧静默丢失时，新版可从后续心跳发现缺口 | [原页观测与 SSE 故障对照](#只看原页终态能判断-sse-完整吗) |
| 长日志缺行 | 分段写可能缺开头，模型输入和工作台预览各有上限 | [断网对照与回放](#日志在哪一步变短) |
| 报告与补丁能否复用 | 真实 Kimi Code 完整交付。正式补丁可重放，报告里手写的 diff 无法应用 | [12 月 26 日交付核对](#报告与模型观测一致吗)，隔离 Ubuntu ARM64 |
| 工具执行完，报告未送达 | 真实 DeepSeek 在旧版中断。修复后另下一单，模型可见文本、ACP 和报告正文一致 | [12 月 26 日流式报告对照](#工具完成后为什么没有报告)，隔离 Ubuntu ARM64 |
| Worker 退出，任务仍在运行 | 关闭自动替换时，五种已确认的退出都转为等待用户，无重发 | [12 月 26 日主线复测](#worker-退出后还会卡住吗)，隔离 Ubuntu ARM64、模拟上游 |
| Codex relay 冷恢复 | 已交付任务可恢复。活跃 Turn 中断后，修复版能恢复原 Session，仍需核对工具是否已写入 | [12 月 25 日修复前后](#为什么两次都是-waiting_user)，隔离 Lima、假上游 |
| 固定仓库交付 | Switchback 与 YHC 均产出非空补丁，独立重放并验收 | [12 月 3 日固定响应](repository-coding-2026-12-03.md)，真实模型 0 次 |
| 个人 Codex 订阅 | 先后两单均回读 `completed` | [真实订阅两单](repository-coding-2026-12-03.md#个人-codex-订阅的两单正式验收)，仓库提交与补丁分列 |
| 候选与回滚 | 关闭首个 Session 后再次接单，切回旧版后两张 Task 和补丁可读 | [候选 `b29e346` 与上一版 `1360a13`](repository-coding-2026-12-03.md#switchback-候选连续接单与实际回滚) |
| YHC 作为执行器 | 首次中断无正式补丁，修复后两代执行器分别交付 | [中断、重派与二进制核对](repository-coding-2026-12-03.md#yhc-作为编码执行器)，DeepSeek 经 ACP 链路 |
| 正式首报 | 报告、Trace、模型观测及浏览器刷新后 `completed` 通过 | [11 月 23 日首报](first-report-acceptance-2026-11-23.md)。原窗口 Langfuse 导出待定，后续合成 Task 单独验证 |

## 报告与模型观测一致吗

从 GitHub 全新克隆 [`b37d93f`](https://github.com/abietic/switchback/commit/b37d93fbb65d422c88c321290c87d6b2f3b46e8b)，在独立 Ubuntu 24.04 ARM64 上构建并启动本地仓库栈。以下任务使用同一份公开源码。

| 核对项 | 真实 Kimi Code | 模拟 DeepSeek 和 Kimi |
| --- | --- | --- |
| 最终答复 | 工具后的 2,371 字节在正文中完整出现一次。另有 296 字节进度，含标题和验证附录共 6,842 字节 | 两单各 2,919 字节，分别与固定回答一致且只出现一次 |
| 模型观测 | 按调用顺序拼接 6 段非空可见文本，与正文逐字节一致 | DeepSeek 一致。Kimi 的一条观测与固定回答等长，973 个字符中有 44 个位置不同。原始 ACP 文本与报告均正确 |
| 交付 | 同版[下载补丁](../guides/delivery.md#核对这一版)只新增一个零字节补丁拒绝测试。原执行和独立重放均从 7 项通过变为 8 项通过，退出码均为 0 | 两单均为只读，关闭会话后在桌面和窄屏回读报告 |

真实任务验收后回读 `completed`。第 8 项来自交付补丁，未并入主线。基线和交付副本均从源码根运行 `python3 -B -m unittest discover -s test/acceptance/repositorycoding -p test_repository_workspace.py -v`。

正式补丁共 1,398 字节，SHA-256 为 `1ad2ee2fcfa2e0f2f5e660beecaa69ef6ff04a66920859f6cc8931849e34ccc5`。模型在报告里额外写了一段 diff，13 行新增内容与交付一致，但块头行数错误。`git apply --check` 检查这段文字退出 128，检查正式下载退出 0。报告传输完整与示例可应用要分别判断。

模拟 Kimi 执行期间客机时钟回拨。断网对照只改变分片时间戳，LiteLLM 1.93.0 在两条直连通道上都把 `done-`、`123` 记成了 `123done-`。修复后[回调](../../images/worker/litellm/switchback_callback.py)让每条流按接收顺序汇总，正序和倒序对照均记录 `done-123`。该对照没有调用真实模型。

升级 LiteLLM 时需用构建后的镜像[断网复测](../guides/troubleshooting.md#检查-worker-镜像)。标准库单测没有加载代理的内部迭代器。

## 工具完成后为什么没有报告

在 Ubuntu 24.04 ARM64 上从 [`b3ab3f5`](https://github.com/abietic/switchback/commit/b3ab3f58716ed612b8cefc4e99ee614a62b7d864) 导出公开源码。模型成功响应、工具完成、报告正式交付是三项独立证据。

| 核对项 | 原版，真实 DeepSeek | 原版，模拟 DeepSeek | 修复版，模拟 DeepSeek 和 Kimi |
| --- | --- | --- | --- |
| 读取源码后 | 1 条成功的模型观测，读工具完成 | 模拟服务收到两个函数的工具输出 | 两种协议都收到工具输出及结束事件 |
| Worker | 已记录 311 个文本块，控制队列满，退出 1 | 已记录 343 个文本块，同一错误 | 每单保留 974 个原始文本块，整轮分别发出 29 和 33 条 `agent.update` |
| 交付 | 无报告。退出 7 分钟后页面仍为 `running` | 无报告 | 工具后的 973 个片段组成 2,919 字节最终答复，与固定回答一致且只出现一次。含无改动标记和附录的报告为 3,018 字节 |
| 回读 | 取证后用合成配置重启隔离服务，原 Run 以 `runtime_lost` 失败，Task 转为 `waiting_user` | 重启隔离 Backend 后同样收敛 | 两单均验收至 `completed`。会话关闭后在桌面和窄屏重读，报告摘要未变 |

修复版在原版上应用补丁，逐字节核对与 [PR #53](https://github.com/abietic/switchback/pull/53) 中 [`813a89b`](https://github.com/abietic/switchback/commit/813a89beaf0d16a5d14624e7a7889e9fb77563b8) 相对原版的 `git diff --binary` 一致。两版都用真实 Codex ACP，在测试镜像中仅把 LiteLLM 的上游地址指向隔离网络中的模拟服务。

Codex 复用[按消息合并纯文本](../../internal/workerruntime/adapter/acpclient/text_batch.go)的逻辑。[回归测试](../../internal/workerruntime/adapter/codexacp/adapter_test.go)同时检查工具顺序、正文和原始帧。遇到类似情况先[保留执行现场](../guides/troubleshooting.md#执行中断)。

### 真实 DeepSeek 复测

在全新 Ubuntu 24.04 ARM64 上克隆 [`7ba488d`](https://github.com/abietic/switchback/commit/7ba488d215aebb372b8cfbe6359af05eef646bc4)，用同版只读快照另建一单，核对[两个摘要参数](../guides/delivery.md#创建任务)。原失败任务没有补发。

- 唯一 Run 和 Turn 在约 51 秒后完成。三次模型响应的可见文本依次为 101、0、1,882 字节。合并后与 597 个 ACP 文本块、1,983 字节正文分别逐字节一致。最终答复出现一次，两个拒绝示例均正确。报告标注的是校验条件行，实际报错在各自下一行。
- 下载报告 2,082 字节，补丁 0 字节。验收后 Task 为 `completed`。关闭会话后在 390 和 1,440 像素宽度回读，报告与两条工具输出的摘要均未变。另一台 Linux 上重放 `nl -ba scripts/repository_workspace.py` 的 8,000 字节与读取输出完全一致。
- 原报告附录未列出两次工具调用。ACP 给出了搜索和读取类型、状态及退出码，没有命令行。用[修复后的生成逻辑](../../internal/artifacttrace/domain/turn_evidence.go)离线重放同一份轨迹，正文不变，附录列出两次操作及退出码 0。重放没有调用模型或修改原交付。

### 七项测试为什么只有六个用例名

12 月 26 日，在全新 Ubuntu 24.04 ARM64 上部署 [`ea9ab52`](https://github.com/abietic/switchback/commit/ea9ab5203d9c7528de3356c2a39f4ae6b39cba2d)，挂载同版公开快照。任务核对 `patch_digest`、`source_digest` 和[七项仓库测试](../../test/acceptance/repositorycoding/test_repository_workspace.py)。原多行 Goal 返回 `400`，数据库中没有 Task、Run、Turn 或模型观测。改为单行后直连 DeepSeek 一单。

| 验收项 | 真实交付 | 修复后离线复核 |
| --- | --- | --- |
| 建单与验收 | 一个 Run、一个 Turn。验收后 `completed`，会话关闭后 390 和 1,440 像素下回读一致 | 独立空库、固定响应。原多行 Goal 返回 `202`，原文入库，交付、验收和关闭均通过 |
| 正文 | 四次响应的可见文本依次为 0、0、0、915 字节。最终答复、ACP 文本和报告正文逐字节一致。下载 1,258 字节，补丁 0 字节 | 用同一份实单轨迹回放。旧格式逐字节恢复原件，新格式 1,233 字节，正文未变 |
| 验证附录 | 搜索和读取均显示退出码 0。测试命令因标题重复显示，只有 `completed`。同一调用的原始退出码是 0 | 实单回放三条记录各带退出码 0。固定响应部署的两种屏宽都能按标识对应到三个工具。另一次断网模拟的失败命令显示退出码 3 |

原测试输出末尾有 `Ran 7 tests in 0.697s` 和 `OK`。同一工具 ID 的 `function_call_output` 有七个具名结果，ACP 的 `formatted_output` 从第一项的 `ok` 开始。另一台 Linux 独立复测七项通过。

在同版 Worker 内用断网模拟复现，Codex 0.144.1 的 app-server 输出比模型工具结果少开头 203 字节。增量拼接、app-server 汇总和 ACP 均为 1,187 字节。[页面没有再丢字](../guides/delivery.md#查某一版交付的测试结果)。在封闭网络中测试候选部署时，临时 Worker 镜像把 LiteLLM 的上游地址改为固定响应服务。固定响应和回放都没有调用真实模型。

同版 Worker 断网运行[短日志示例](../guides/delivery.md#用短日志核对每个用例)，一次读到 1,390 字节、七个用例名。将测试换成退出码为 3 的命令，整段也返回 3。

### 多行 Goal 和短日志实单

12 月 26 日从 GitHub 全新克隆 [`0d9e90e`](https://github.com/abietic/switchback/commit/0d9e90e0eec99baa1e70af4d4adcb2de19762c48)，在空的 Ubuntu 24.04 ARM64 上启动快照栈，挂载同版公开源码。另一台 Ubuntu 在建单前独立导出快照并记录测试名单。以下是直连 DeepSeek 的新任务，采用[短日志示例](../guides/delivery.md#用短日志核对每个用例)中的六行命令，Goal 另指定了表格和首尾标记。

| 核对项 | 同一单的结果 |
| --- | --- |
| 建单与执行 | 多行 Goal 为 1,186 字节，含 9 个换行。表单请求和入库值相同。一个 Run、一个 Turn、一次工具调用。原始命令与示例逐字节相同 |
| 测试输出 | `Ran 7 tests in 0.877s`，`OK`。模型收到的工具结果包含完整的 1,390 字节输出，ACP 增量、`formatted_output` 和页面输出一致。七个完整用例名、顺序和每项 `ok` 均与正文及独立名单相符 |
| 报告 | 两次模型响应的可见文本依次为 0 和 1,201 字节。最终答复、ACP 文本和报告正文逐字节一致。下载 1,313 字节，包含无改动标记和一条验证附录。补丁 0 字节，工作副本源码摘要未变 |
| 退出码 | 多行命令在附录中显示 `Command withheld`。同一调用的原始工具结果、Worker 详情和附录均为 0。手动验收后[关闭常驻容器](../operations/worker-session-close.md#确认回收)时才出现 `SIGKILL` 和容器退出码 137 |
| 回读 | 交付时、验收后和关闭后均在 390 和 1,440 像素下复核，报告和输出不变。Task 保持 `completed`，Session 最终 `closed`，占用归零 |

同版 Worker 镜像断网运行失败对照，测试命令返回 3，六行脚本也返回 3。这次实单只验证了短输出，不能据此推断长日志一定完整。

### 七项齐全，末行合格吗

`f57ce88` 首次用新指令实测，正文直接从「核验结果」开始，第 18 行严格以「核验结束」收尾。

| Goal 与版本 | 正文 / 下载字节 | 测试用时 | 「核验结束」是否为正文末行 | 附录与验收 |
| --- | --- | --- | --- | --- |
| [742 字节 · `dd75059`](https://github.com/abietic/switchback/blob/dd7505942bf41cab2e0661b12fa9c184601ec5d7/docs/guides/delivery.md#用短日志核对每个用例) | 1,281 / 1,393 | 0.707s | 失败，第 20 行后还有三个反引号 | 附录误排进代码块，按内容接受 |
| [802 字节 · `9b848c9`](https://github.com/abietic/switchback/blob/9b848c90659ab0800d834b4313213ce8514342c6/docs/guides/delivery.md#用短日志核对每个用例) | 1,114 / 1,226 | 1.126s | 通过，第 22 行 | 目录能定位，窄屏无横向溢出。退出码标题在第 19 行，数字在下一行，验收通过 |
| [802 字节 · `afa4024`](https://github.com/abietic/switchback/blob/afa40240c6c8db28794b19adfc3293e4e6953a94/docs/guides/delivery.md#用短日志核对每个用例) | 1,152 / 1,264 | 0.703s | 通过，第 21 行 | 附录在代码块外。第 19 行多了补丁判断，按内容接受 |
| [814 字节 · `fdc2981`](https://github.com/abietic/switchback/blob/fdc298134b72fe1f481b2b757084300c971b5bb6/docs/guides/delivery.md#用短日志核对每个用例) | 1,172 / 1,284 | 0.812s | 通过，第 21 行 | 附录在代码块外，需再滚动才能读到退出码。第 1 行多了进度，按内容接受 |
| [814 字节 · `bd6ebff`](https://github.com/abietic/switchback/blob/bd6ebff877083440aa31a04730872d82190c0f0a/docs/guides/delivery.md#用短日志核对每个用例) | 1,135 / 1,247 | 0.675s | 通过，第 21 行 | 点击即见首条。无进度、外层围栏或补丁评论，验收通过 |
| [814 字节 · `f57ce88`](https://github.com/abietic/switchback/blob/f57ce8877200b50df96b12eab03f186e7d4702d5/docs/guides/delivery.md#用短日志核对每个用例) | 1,130 / 1,242 | 0.789s | 通过，第 18 行 | 无进度、外层围栏或补丁评论。横屏展开溯源后[点目录即见首条](#空-diff-和关闭会话) |
| [814 字节 · `90ced97`](https://github.com/abietic/switchback/blob/90ced97ae33cfa5077875445f13e9724834cbdec/docs/guides/delivery.md#用短日志核对每个用例) | 1,190 / 1,302 | 0.970s | 通过，第 20 行 | 无进度、外层围栏或补丁评论。目录跳转可见附录首条，验收通过 |
| [814 字节 · `014ac66`](https://github.com/abietic/switchback/blob/014ac6632e65dcc5e39a87da7eecef1e4e34fe4f/docs/guides/delivery.md#用短日志核对每个用例) | 1,110 / 1,222 | 2.055s | 通过，第 27 行 | 仅一篇，原始答复用了报告集。展开溯源后点目录即见附录首条，按正文验收通过 |

12 月 26 日一单，27 日五单，28 日两单。每轮从 GitHub 新克隆到两台独立的 Ubuntu 24.04 ARM64，一台从源码提取名单并复测，另一台部署快照并向 DeepSeek 派一单。Goal 都有 9 个换行，表单与入库值一致。六行命令相同，每单只执行一次。

八单的七项测试均为 `ok`，最终 `OK`。用时取自 `Ran 7 tests` 行。模型收到的 1,390 字节日志与 ACP、工作台一致。正文里的七个完整用例名、顺序和结果均与输出及独立名单相符。工具、Worker 详情、正文和附录的退出码都是 0。后七单附录各有一条 `Command withheld`，调用标识相符。

按[报告生成规则](../agent-navigation.md#这条测试命令通过了吗)排除已知模型元数据警告，前七单的 ACP 可见文本与下载正文一致。第 3 至 7 单的 ACP 原始文本依次为 1,291、1,311、1,274、1,269 和 1,329 字节，各含 139 字节警告。两次 802 字节示例的答复都没有进度和外层围栏。系统另加无改动标记和验证附录。补丁均为 0 字节，源码摘要未变。

八单验收后均为 `completed`，[关闭常驻容器](../operations/worker-session-close.md#确认回收)时才出现退出码 137。前六单在交付时、验收后和关闭后，1,440 和 390 像素下读到的报告与工具输出均未变。后两单在三个阶段按同一 Run 和 Turn 核对原件，报告和空补丁的标识、摘要及下载字节均未变。

**旧报告回放。** `dd75059` 的 99 字节进度紧接 1,182 字节答复，开围栏接在进度句末尾。旧页面把末尾围栏当成新代码块的开头。断网 Chromium 回放[修复后的页面](../../web/src/components/SafeMarkdown.tsx)，两种宽度下目录都能定位附录，窄屏溢出从 131 像素降至 0。原件字节和格式结论不变。

**补丁判断。** `afa4024` 写了「未产生补丁，无需保留。」测试输出无法证明补丁是否留存，平台实际保存了空补丁。[工作台](../../web/src/api/taskCommands.ts)默认要求保留补丁，[Worker 提示](../../internal/localproduct/runtime_runner.go)把验收条件追加到 Goal 后面。五次 [814 字节示例](../guides/delivery.md#用短日志核对每个用例)都要求不评论补丁，五份正文都未评论补丁。

**进度句从哪里来。** 五次 814 字节示例的 Worker 任务提示均为 1,362 字节，逐字节相同。`fdc2981` 第一次模型响应在请求工具时写了 54 字节进度，第二次给出 1,118 字节答复。单篇报告拼接整轮可见文本，下载原文里的「正在快照根目录只读运行给定验收命令。」紧接「验收命令」小标题。答复完整且只出现一次，但「省略进度」失败。`bd6ebff` 第一次响应的可见文本为 0 字节，第二次的 1,135 字节与正文完全相同。

Codex 默认指令要求调用工具前先说明动作，与 Goal 的「省略进度」相冲突。[修订的 Codex ACP 配置](../../internal/workerruntime/adapter/codexacp/policy.go)增加了例外。用户只要求最终报告或明确要求省略进度时，等工具执行完毕再一次性输出报告。

- **断网对照**　用实单镜像、LiteLLM 1.93.0 和模拟上游，交叉测试新旧配置与带进度、不带进度的响应。四组均保留了上游返回的全部文本。新配置在两次请求中都把例外放在默认指令之后。
- **`f57ce88` 实单**　默认指令摘要与 `bd6ebff` 和断网对照相同。两次模型请求都在任务提示前带有这条 266 字节的例外。第一次响应只请求工具，可见文本为 0 字节。第二次的 1,130 字节与正文完全相同。
- **`90ced97` 实单**　两次请求都带有同一条例外。工具前可见文本为 0 字节，工具后答复与正文逐字节相同。第 5 至 11 行逐项列出了七个完整名称和结果。旧配置下也有一次没写进度，样本不足以判断遵循率。

**只有一篇也可能用了报告集。** `014ac66` 的首次模型响应只请求工具。第二次可见文本与工具后 ACP 答复均为 1,216 字节，包含 `:::switchback-reports-v1` 和单元素 JSON 数组。原始答复没有遵守单篇直接输出 Markdown 的指令。按 [`report_key` 解码](../agent-navigation.md#这条测试命令通过了吗)后，1,110 字节正文与下载正文完全相同，第 3 至 9 行是七项结果。已将[单篇格式放在多篇条件之前](../../internal/localproduct/runtime_runner.go)，保留[两种交付格式的兼容测试](../../internal/artifacttrace/domain/report_bodies_test.go)。改写后的提示尚未用实单复测。

### 空 Diff 和关闭会话

| 检查 | `9b848c9` 实单 | [#64](https://github.com/abietic/switchback/pull/64) [候选 `2e764b8`](https://github.com/abietic/switchback/commit/2e764b8f307d121f83a5a7a60bf107524cfec76a) 对照 | `afa4024` 实单 |
| --- | --- | --- | --- |
| 0 字节 Diff | 能下载，缺「产物溯源」 | 用与候选逐字节相同的 Web 构建回看旧会话。两种宽度都能核对 Run、Turn 和摘要，两份下载不变 | 两种宽度、三个阶段分别查 Report 和 Diff 的 Run、Turn、生成时间和摘要。全部可见，下载与各自原件一致 |
| 关闭 | 原生浏览器成功，自动化转发曾返回 403 | 两版 Web 镜像连接独立 Go 校验端点。[代理保留端口](../operations/worker-session-close.md#能查关闭资格提交却返回-403)后同源请求从 403 变为 200，其他端口和站点仍返回 403。未新建任务 | 自动化转发一次，返回 200。未直接采集抵达 Backend 的请求头 |

`afa4024` 交付时不可关闭。验收后 Task revision 从 4 到 5，Session 从 5 到 6，允许关闭。关闭回执为 7，清理后读回 `closed` 和 8。已用槽位从 1/10 降至 0/10，两个定时器都已取消。按完整容器 ID 对齐，关闭事务之后依次看到 `kill`、`die` 和 `destroy`。

**关闭后的显示。** `afa4024` 原页面显示 `Not started · Generation 1`，仍提示可追问。输入框可编辑，发送按钮禁用。修订页面离线回放原快照时显示 `Status unavailable`。单独用 PostgreSQL 验证清空活动引用后的新投影，再只替换快照中这一项回放，显示 `No active runtime`。两组在两种宽度下都只读，原件与溯源未变。

**`fdc2981` 实单。** 三个阶段分别在两种宽度下首开、重载，共 12 组。Report 和空 Diff 各自的 Run、Turn、生成时间、摘要和下载字节均能对上。建单、验收和关闭各提交一次。

| 检查 | 交付 | 验收后 | 关闭回执到达时 | 重新打开和刷新后 |
| --- | --- | --- | --- | --- |
| Task / Session revision | 4 / 5 | 5 / 6 | 5 / 7 | 5 / 8 |
| Runtime 第 1 代 | `Active` | `Active` | `Draining` | `No active runtime` |
| 对话 | 可追问 | 交付已归档，仍可追问 | 只读，无输入和发送入口 | 仍只读，页头保留 `Accepted` |
| 可关闭 / 已用槽位 | 否，1/10 | 是，1/10 | 已收到 200 | 否，0/10 |

关闭后两个定时器均取消，清理已确认。详情里的 Task 和 Run ID 指向历史交付，数据库中的活动绑定已清空。没有测原页面不刷新多久会更新。

**`fdc2981` 目录跳转。** 关闭后点 `Verification Appendix`，四组实测都只能看到标题，往下滚一次才看到首条验证记录。用三个阶段的实单快照离线回放，修复前后各 12 组，点击后能直接读到完整退出码和调用标识的次数从 0 变为 12。回放未改原件或调用模型。仓库里的[浏览器回归](../../web/tests/worker-studio.spec.ts)用模拟数据，分别检查桌面和手机宽度下的标题和首条记录是否完整可见。

**附录跳转与下载。** 交付、验收、关闭三个阶段都在 Chromium 首开和重载。每次点击前首条记录都未完整显示。下表的通过条件是点 `Verification Appendix` 后不再滚动，就能读全标题、首条、退出码和调用标识。

| 操作 | `bd6ebff` 实单 | `f57ce88` 实单 |
| --- | --- | --- |
| 桌面与手机竖屏，宽 1,440 和 390 像素 | 12/12 通过 | 12/12 通过 |
| 横屏展开「产物溯源」再点目录，568×320、740×360、844×390 | 未用实单测，见下方回放 | 18/18 通过，均自动收起溯源 |
| 两种常规宽度下核对 Report 与空 Diff | 12 组的 Run、Turn、生成时间、摘要与下载均相符 | 同样 12 组通过。横屏只查报告与跳转 |

`f57ce88` 交付时另用模拟触控上划，按屏幕坐标点按，避免浏览器自动把目标滚进视口。两种较小尺寸先上划一次才能完整看到溯源入口。三种尺寸展开后都还要上划一次才看到目录，点完均无须补滚。未测真机。

**原页关闭。** 两单各建单、验收、关闭一次。保持「运行诊断」展开，以浏览器收到关闭响应头为零点。下表为单次观测，时间不代表服务承诺。

| 同一标签页，不刷新 | `bd6ebff` 桌面，宽 1,440 像素 | `f57ce88` 手机触控模拟，390×844 |
| --- | --- | --- |
| 最先看到的变化 | 约 +4 毫秒收到关闭回执，显示 `Awaiting refresh` | 响应前约 40 毫秒，SSE `1:14` 先送达 revision 7，显示 `Draining`，草稿已只读。约 +9 毫秒显示「会话已关闭」 |
| 自动请求详情 | 约 +8 毫秒，仍为 revision 6、`Active`，对话保持只读 | 约 +34 毫秒，revision 7、`Draining`。未观察到 `Awaiting refresh` |
| 更新为 `No active runtime · Generation 1` | 重连后约 +269、+274 毫秒收到 `1:14` 和 `1:15`，均为 revision 8。约 +274 毫秒更新，未观察到 `Draining` | 约 +0.30 秒，重连的 `1:15` 与页面均为 revision 8 对应的状态 |
| 保持原页 | 90.6 秒，页头 `Accepted`，草稿只读，发送和关闭入口消失 | 95.6 秒，未切换、滚动或刷新。随后切到「对话与过程」，原草稿内容不变、只读且未禁用，无发送入口。切回「交付产物」，诊断仍展开 |

两单关闭回执均为 revision 7，清理后为 8。槽位由 1/10 降至 0/10，两个定时器均取消。桌面和竖屏的四组新页面都只读，不再请求关闭资格。另查 `can_close=false`。

**验收脚本曾误报。** `f57ce88` 验收请求返回 202，原页收到 SSE 并显示 `Accepted`。查找这段文字时同时命中了页头和收起的诊断面板，Playwright 报错。保留原失败，用[页头徽标](../../web/tests/worker-flow.spec.ts)复核，再按原 Task 查到 `completed`，没有重复提交。

**目录右侧的残字。** 目录停在顶部时，「产物溯源」随正文滚走，空出的位置露出半行用例名。用 `bd6ebff` 关闭后的只读回执离线回放，320、390、768 和 1,440 像素下均能复现。让两者[保持在同一行](../../web/src/features/worker/workbench/ArtifactWorkbench.tsx)后，四种宽度的入口都可见，附录首条仍完整。

**横屏遮挡。** 两者一起固定后，在 844×390 和 740×360 展开溯源再跳转，面板盖住了标题和首条记录。短屏改为让页头、操作区随报告一起滚动。跳转时若溯源仍会挡住标题，就收起它。用 `bd6ebff` 的关闭回执离线复测 14 组尺寸，收起和展开后各点一次，28 次均能读全标题和首条。展开后跳转有 8 次自动收起，其余 6 次保持展开。

**回归能否识别遮挡。** 在一次性副本中仅停用自动收起逻辑，运行[横屏回归](../../web/tests/worker-studio.spec.ts)。740×360 和 844×390 仍能通过，568×320 下目录底部压过标题上缘约 38 像素。恢复自动收起后三组都通过。这组对照使用模拟数据。

### 只看原页终态能判断 SSE 完整吗

不能。关闭成功后会自动读一次详情。核对[每条流的起点和实际收到的帧](../operations/worker-session-close.md#这次更新靠推送还是补取)，才能分清正常刷新和缺口恢复。

#### 实单收到哪些推送

两次实单都用 Chromium 模拟 390×844 触控屏。验收和关闭各提交一次。时间相对于各自 POST 的响应头，负值表示事件先到。

| 原页记录 | `90ced97` | `014ac66` |
| --- | --- | --- |
| 验收 202，原流从 `1:12` 开始 | +287 ms 收到 `1:13`，+293 ms 显示 `Accepted` | +134 ms 收到 `1:13`，+146 ms 显示 `Accepted` |
| 关闭 200，草稿只读 | 先收到回执。原流未见 `1:14`，约 +19 ms 由快照显示 `Draining` | −146 ms 收到 `1:14`，−135 ms 显示 `Draining` |
| 自动读取详情 | 快照 `1:14` 覆盖两条流之间的状态 | 快照 `1:14` 与原流已收到的状态相同 |
| 新流从 `1:14` 开始 | +276 ms 收到 `1:15`，+282 ms 显示终态 | +47 ms 收到 `1:15`，+53 ms 显示终态 |

两单的验收事件均与回执 `command_id` 配对，Task 从 `delivered` 第 4 版到 `completed` 第 5 版。独立订阅、从 `1:12` 回放和数据库均有三帧。`Last-Event-ID: 1:13` 回放得到后两帧。验收后无详情 GET，关闭后均只读一次，未见额外补取。

关闭后原页保持诊断展开 95 秒，无刷新或切页。页头仍为 `Accepted`，终态为 `No active runtime · Generation 1`。切回对话后，原草稿只读，按键未改动内容，发送入口消失。另开页面仍只读，无本地草稿。清理后两个定时器均取消，已用槽位从 1/10 降至 0/10。

#### 写入失败时会看到什么

在隔离 Ubuntu 上用 Chromium 触控模拟、工作台生产构建和 [Go SSE 处理器](../../internal/frontier/sse/handler.go) 做对照。数据和写入故障均为模拟。独立订阅和回放均能读到验收、清理中、清理完成三条事件。`90ced97` 与基线的处理器和工作台源码相同。下表只统计关闭请求发出后的详情 GET。

| 条件 | `5e18d32` | [`a80fb27`](../../internal/frontier/sse/handler_test.go) |
| --- | --- | --- |
| 回执和清理事件先后顺序互换 | 两种顺序均读 1 次，原页收到两个清理事件 | 同左 |
| 自动读取已带终态 | 读 1 次，未见两帧也能显示终态 | 同左 |
| 写入中间帧失败 | 收到跳号的末帧，读第 2 次后显示终态 | 当场断流，读第 2 次后显示终态 |
| 写入末帧或刷新缓冲区失败 | 两组均只读 1 次，后续仍有心跳，停在 `Draining` | 两组均断流，读第 2 次后显示终态 |

另用独立模拟服务省去末帧并维持连接。6 次心跳、90 秒后仍为 `Draining`。断流后才发起补取，扣住响应时仍然如此。`a80fb27` 只覆盖服务端可见的写入和刷新错误。

#### 只丢末帧，还有心跳怎么办

在隔离 Linux 回放 `014ac66` 的 Worker 详情投影。重用实单内容，替换客户端命令标识并重新编码，用模拟接口控制回执时序。浏览器使用原生 EventSource，服务端使用上表的 Go 处理器，心跳保留默认 15 秒。故障组只在发往浏览器时丢弃 `1:15`，写入和刷新仍返回成功。独立订阅能收到末帧。以下统计关闭后的约 20 秒，均包含一次常规 GET。

| 处理器 | 工作台 | 末帧与心跳 | 详情 GET | 原页 Runtime |
| --- | --- | --- | --- | --- |
| 新版 | 新版 | 对照组收到 `1:15`，随后心跳游标相同 | 1 | 已回收 |
| `014ac66` | `014ac66` | 服务端只发注释心跳 | 1 | `Draining` |
| `014ac66` | 新版 | 服务端只发注释心跳 | 1 | `Draining` |
| 新版 | `014ac66` | 心跳带有 `1:15`，旧客户端未处理 | 1 | `Draining` |
| 新版 | 新版 | 从 `1:14` 重连后未见末帧，心跳数据指向 `1:15` | 2 | 补取后已回收 |

新版故障组在关闭响应约 15 秒后收到提示，约 10 毫秒后请求第二份快照。刻意延迟响应，期间仍显示 `Draining`，收到快照后才显示 `No active runtime · Generation 1`，从 `1:15` 继续订阅。五组原页均保持 `Accepted` 和只读草稿。心跳间隔不保证恢复时限。若提示也丢失且没有后续事件，请[另查详情和回放](../operations/worker-session-close.md#这次更新靠推送还是补取)。

**如果丢的是验收事件。** 另两组在验收 `202` 后丢弃 `1:13`，不触发关闭来刷新详情。原版约 20 秒后仍为 `Delivered`。双端升级后，工作台收到提示，带本次验收的客户端命令标识补取一次详情。延迟返回的快照包含匹配的命令回执和 `completed` 第 5 版，原页随之显示 `Accepted`，从 `1:13` 重连。两组均只提交一次验收。

### 日志在哪一步变短

同一条命令有两份输出可查。模型拿到 `function_call_output`。工作台展示 ACP 的 `rawOutput.formatted_output`，还会[脱敏和限长](../../internal/eventingprojection/application/acp_display.go)。这两份都可能缺字。

在隔离的 Ubuntu 24.04 ARM64 上，按 [Worker 锁文件](../../images/worker/package-lock.json)运行 Codex 0.144.1 和 codex-acp 1.1.2。仅开放回环网络，用固定响应调用 `exec_command`。下表比较原文，忽略模型侧的耗时等包装。没有调用真实模型。

| 写入标准输出 | 下一次模型请求 | ACP 工具回执 |
| --- | --- | --- |
| 1,330 字节一次写完 | 全文 | 全文 |
| 同样内容分 7 次写，每次 190 字节，间隔 130 ms | 两轮都完整 | 两轮都从第 3 段开始，剩 950 字节 |
| 10,000 字节一次写完 | 全文 | 全文 |
| 10,001 字节一次写完 | 中间省略，有截断提示 | 全文 |
| 16,385 字节一次写完，退出码 3 | 中间省略 | 全文，退出码 3 |
| 1 MiB 再加 1 字节 | 中间省略 | 保留首尾共 1 MiB，没有省略标记 |

22 组对照中，ACP 的输出摘要和退出码均与 app-server 完成事件一致。Codex [先缓存子进程输出](https://github.com/openai/codex/blob/44918ea10c0f99151c6710411b4322c2f5c96bea/codex-rs/core/src/unified_exec/process.rs#L334-L361)，[再订阅增量](https://github.com/openai/codex/blob/44918ea10c0f99151c6710411b4322c2f5c96bea/codex-rs/core/src/unified_exec/process_manager.rs#L435-L450)。已有增量时，[完成事件采用增量记录](https://github.com/openai/codex/blob/44918ea10c0f99151c6710411b4322c2f5c96bea/codex-rs/core/src/unified_exec/async_watcher.rs#L320-L330)，可能漏掉订阅前的开头。单独的[首尾缓冲区](https://github.com/openai/codex/blob/44918ea10c0f99151c6710411b4322c2f5c96bea/codex-rs/core/src/unified_exec/head_tail_buffer.rs#L20-L30)也有 [1 MiB 上限](https://github.com/openai/codex/blob/44918ea10c0f99151c6710411b4322c2f5c96bea/codex-rs/core/src/unified_exec/mod.rs#L71)。10,000 字节是本次配置下这组英文日志的实测分界。

用同一个分段写入程序，按[短日志示例](../guides/delivery.md#用短日志核对每个用例)先把两路输出写到临时文件，最后再读。1,330 字节的成功和失败对照都恢复了全文，退出码分别为 0 和 3。24,576 字节的失败对照中，ACP 从 16,384 字节恢复到全文，模型输入仍省略中间部分，退出码仍为 3。

再用 [`dd75059`](https://github.com/abietic/switchback/commit/dd7505942bf41cab2e0661b12fa9c184601ec5d7) 构建的原版 Worker 镜像断网复测。直跑同一套七项测试，模型请求中的日志有 1,390 字节，ACP 从首项的 `ok` 开始，只剩 1,187 字节和六个名字。换用示例六行命令后，两边都有七个名字、1,390 字节。两次退出码都是 0。两次构建分别复测 1,330 字节的分段写入。第一份镜像的成功和失败对照分别剩 1,140 和 950 字节，实单镜像两次都剩 950 字节。先写临时文件后四次都完整。24,576 字节的对照再次复现了 ACP 全文、模型缺中段的差别。

用 Go SDK 回放 20 份合成回执。`dd75059` 对 6 份超限输出都只显示开头，含标记共 16,396 字节。修复后这 6 份都能读到首尾，含标记最多 16,384 字节。其余 14 份逐字节不变，20 个退出码不变。两版都无法从缺开头的回执恢复前两段。

### Worker 退出后还会卡住吗

从 GitHub 重新克隆 [`060c055`](https://github.com/abietic/switchback/commit/060c055634fbf38ed46cfc613e752748b9e78dcf)，重建 Backend、Web 和 Worker。两版都给任务提供 `7ba488d` 的只读快照，使用真实 Docker 和 Codex ACP，关闭自动替换。Worker 只连隔离网络，LiteLLM 的上游地址指向模拟服务。每种故障用独立 Task，等模拟上游收到请求再注入。

| 核对项 | `7ba488d` | `060c055` |
| --- | --- | --- |
| 强制终止 Worker 容器 | 退出码 137，约 57 秒后 Task 和查询结果仍为 `running` | 退出码 137，0.91 秒后确认等待和清理。桌面端回读 `waiting_user` |
| 移除容器、终止 ACP、仅终止 Codex 子进程 | 未测 | 分别为 0.93、0.48、2.08 秒。两次进程退出均记录 `acp_eof` |
| 容器改名后再终止 | 未测 | 改名 8 秒后原容器仍在运行。终止后 1.76 秒确认等待和清理 |
| 健康对照 | 未测 | 6.44 秒交付。固定回答由“对照开始。”、480 次“读完”和“校验结束。”组成，970 个字符在正文中完整出现一次 |
| 用户操作与重启 | 未测 | 390 像素宽度下确认取消第一单，再关闭会话，配额回到 0。整组结束后重启 Backend，Task、Run、Turn 和模拟请求仍各 6 条，健康单报告摘要未变 |

`060c055` 的故障处理用时从发起操作算到 Task 与查询结果均为 `waiting_user` 且同代清理已确认。每种故障只测一次。五单各记一次 `runtime_lost`，原 Run 和 Turn 失败，没有替换或重发。Engine 归属无法确认时，[保留现场](../architecture/m1-worker-runtime-recovery-operations.md#默认部署如何处理退出)，不能套用表中时间。

## 为什么两次都是 `waiting_user`

在工具完成写入、假上游暂缓最终答复时中断 Codex Worker。两次活跃中断都停在 `waiting_user`，但只有第二次恢复了原 Session。**操作前先查原 Turn 的结果。**

| 验收项 | [`2cfa9fe` 原始对照](codex-recovery-2026-12-25.md) | `82efeb2` 候选 Backend，沿用原 Worker 镜像 |
| --- | --- | --- |
| 活跃中断 | `runtime_fencing_failed`，替换 0 次，仍为第 1 代 | 替换 1 次，稳定到第 105 秒。切回普通 Backend 接回第 2 代，原 AgentSession 保留 |
| 原 Turn | `runtime_recovery_failed` | Runtime 已 `recovered`，原 Turn 以 `recovery_continuity_unproven` 终止 |
| 是否重复执行 | 工具写入 1 次，未进入替换 | 原 Task 和 Run 不变。prompt 和工具写入各 1 次，假上游请求仍为 2 次，配额仍为 `1/10` |
| 已结算交付 | 冷恢复及两次热重连通过 | 未重测该场景 |

两轮均在隔离 Linux ARM64 Lima 中运行，真实模型请求为零。未验证用户确认后的新 Turn、模型续答或常驻部署。复测见[活跃 Turn 中断步骤](../architecture/m1-worker-runtime-recovery-manual-acceptance.md#隔离-relay-的活跃-turn-中断)。

## 复核公开候选

即使[补齐了主线历史](../ci.md#从本地复核)，squash 合并前的提交也可能只在 PR 中。以 [#46](https://github.com/abietic/switchback/pull/46) 为例，实跑用的是 [`82efeb2`](https://github.com/abietic/switchback/commit/82efeb2fbcf83347dfafb2b5182d9f582cd09dca)。它与合并版的 `cmd/`、`internal/`、`images/` 相同，整棵文件树有差异。与合并版 [`51b94d8`](https://github.com/abietic/switchback/commit/51b94d81ed763022d0802551b6fdd011f16ae39d) 文件树相同的是 PR 最后提交 [`430036f`](https://github.com/abietic/switchback/commit/430036fb1b261f5a19ebae7aedd16bcdec441784)。

在 `origin` 指向本公共仓库的完整克隆中运行。`fetch` 联网取得对象并更新 `FETCH_HEAD`，不会切换分支。前两项比较都应无差异，最后一项列出实跑版到合并版的全部改动。

```sh
git fetch --no-tags origin refs/pull/46/head &&
  git diff --exit-code 430036f 51b94d8 &&
  git diff --exit-code 82efeb2 51b94d8 -- cmd internal images &&
  git diff --shortstat 82efeb2 51b94d8
```

[主线 CI](https://github.com/abietic/switchback/actions/runs/51746623279) 六项通过。源码比较和 CI 都没有重跑中断场景。需要核对交付字节时，见[从公开提交重放补丁](repository-coding-2026-12-03.md#从公开提交重放补丁)。

## 查找历史问题

- [7 月的工作台和模型调用](early-acceptance.md#7-月的工作台和模型调用)记录了真实模型返回 400、修复后通过和后续未重测的场景。
- [11 月的运行时容量与首启](early-acceptance.md#11-月的运行时容量与首启)区分了 G0 至 G7 各阶段的结果。按 RUN-001 至 RUN-053 查[问题表](runtime-issues.tsv)。
- 按主题查[设计与实施历史](../history/README.md)。当前验证方法见[贡献指南](../contributing/verification.md)。

复核旧结果不会授予部署、模型调用、故障注入或改动旧 Task 的权限。
