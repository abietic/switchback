# 从创建任务到验收

已拿到报告或补丁，直接[核对这一版](#核对这一版)。只有本地源码时先[选部署](README.md)。

## 创建任务

在工作台打开「任务交付」`/tasks`，选择「创建任务」。下例需要一个已挂载 Switchback 仓库快照的部署。选择真实模型会消耗额度，下单前确认目标仓库与权限。

| 表单 | 示例 |
| --- | --- |
| Title | 检查仓库快照的摘要校验 |
| Goal | 阅读 `scripts/repository_workspace.py`，报告补丁摘要与源码摘要允许的格式。各给一条会被拒绝的输入，标明校验函数。只读，不改文件。 |
| Agent | 按部署和授权选择执行器。直连 DeepSeek 时选 [`Codex · DeepSeek`](../../internal/gateway/adapter/postgres/commands.go)（`deepseek-codex-openai-v1`）。带 `(isolated)` 的选项用于[独立首报](../../test/acceptance/firstreport/README.md) |

Title 用一行。Goal 可以分段，命令各占一行。需要逐项核验测试时可复制[短日志 Goal](#用短日志核对每个用例)。表单会去掉首尾空白，[服务端](../../internal/contracts/v1/taskspec.go)保留内部换行和缩进。

提交前核对「完整版本」是否为 `git-` 加[快照清单](../runbooks/repository-coding.md#启动和停止快照栈)里的完整提交号，再看「当前执行器」。切换部署后重新打开表单。改 Goal 不会切换快照。

选择 **Create**。记下「本次任务」的 Task ID，查看「当前进度」。分配到 Worker 后点「打开工作台」。已关表单时，在「全部」里搜完整 ID，点对应行的 Worker 箭头。表单创建的任务需手动验收。

| 看到的提示 | 如何处理 |
| --- | --- |
| `Reload profiles` | 重读部署的执行器选项。列表仍为空时查配置，暂不提交 |
| `Retry creation` | 创建结果未知。用这个按钮重试原请求，保留同一幂等键 |
| 等待任务投影同步 | 请求已受理，列表还没显示。记下 ID 等待同步，别重新建单 |
| 已受理但提示缺少可信 Task ID | 保留原请求的响应，请维护者[核对回执](../agent-navigation.md#建单成功后为什么还没开始执行)。别按相同标题猜是哪一单 |
| `queued`，等待分配 Worker | 看「会话容量」。长时间未分配时用 Task ID [查队列](../agent-navigation.md#建单成功后为什么还没开始执行) |
| `waiting_user` | 按详情中的原因和可用动作处理。若在故障后出现，先查[恢复事件](troubleshooting.md#怎样判断恢复走到哪一步) |

## 核对这一版

1. 确认 Task ID 和交付 revision。`Report` 与 `Diff` [各自选版](../../web/src/features/worker/workbench/ArtifactWorkbench.tsx)，两边的「第 2 版」可能来自不同轮次。切换后分别展开「产物溯源」，核对 Run、Turn、生成时间和摘要。多个报告还要选对系列。历史版本只供查看。
2. 在 `Report` 中按 Goal 核对正文。先排除末尾的 `Verification Appendix` 和它前面可能由系统[追加的 `No files changed.`](../../internal/artifacttrace/domain/turn_evidence.go)，再检查答复首尾。上例中，`patch_digest` 可带 `sha256:` 前缀，`source_digest` 只接受裸摘要。两者都要求 64 位小写十六进制，还应各有一条拒绝示例。即使附录很长，正文只说“准备运行测试”仍算缺结论。
3. 在 `Diff` 看到 `No code changes.` 时，展开「产物溯源」核对 Run 和 Turn。所有零字节补丁的摘要都相同，不能靠它区分版本。只读任务可以交付空补丁。要求改代码时，先确认选对了版本，仍为空就停止应用。
4. 有代码改动时，选择「下载产物」，用[同版非空补丁和原提交复测](../runbooks/repository-coding.md#重放交付的补丁)。别复制报告里的 diff，新增代码相同也可能因块头行数错误而无法应用。Argus 意见要与这一版产物对应，缺少回执时评审结果仍未知。

### 查某一版交付的测试结果

在 `Report` 目录点 [Verification Appendix](../../internal/artifacttrace/domain/turn_evidence.go)。手机横屏展开「产物溯源」后，向上滑动报告露出目录。目录放不下时，横向滑到末尾。若跳转后溯源会挡住标题，[页面会自动收起溯源](../../web/src/features/worker/workbench/ArtifactWorkbench.tsx)。

核对首条记录的命令、退出码和行尾的调用标识。旧页面若[只露出标题](../status/README.md#空-diff-和关闭会话)，在报告内继续下滚。`completed` 表示工具执行完毕，进程仍可能返回非零退出码。只有工具结果带整数 `exit_code` 时，附录才列出退出码。

1. 在 Worker 详情的「会话轮次」选中目标轮次。找不到旧轮次时点 `Load older activity`。窄屏先点「任务与轮次」，选完会回到「交付产物」。在该版「产物溯源」里记下 Run 和 Turn。
2. 在「对话与过程」展开「执行详情」。轮次按 Run 分组，同一 Run 下可能有多个 Turn。只看两项都与产物一致的记录。
3. 连续多步时先展开「N 个执行步骤」。点开[工具标题](../../web/src/features/worker/WorkerTimeline.tsx)，对照「调用标识」和「退出码」，再读「输出片段」。多个工具都叫 `Run command` 时，用标识区分。

`ACP search`、`ACP read`、`ACP execute` 只给出操作类型。多行命令、含反引号或触发脱敏的命令会显示 `Command withheld`。此时仍可按调用标识核对退出码。要确认实际执行的脚本与 Goal 逐字相同，请有权限的维护者[查同一次调用的原始输入](../agent-navigation.md#这条测试命令通过了吗)。旧报告可能缺标识、退出码甚至整条记录。附录只列部分工具，不能靠行数统计调用次数。

看到「输出片段（已截断）」时，用「跳到开头」「跳到末尾」查首项和最终判定。默认预览最多 16 KiB，`[truncated]` 标出省略位置。旧记录可能只剩开头。即使页面没标截断，[工具回执和模型拿到的文本也可能各缺一段](../status/README.md#日志在哪一步变短)。

`Ran 7 tests` 只确认数量，还要查 `OK`、失败或跳过数。[只看到六个用例名](../status/README.md#七项测试为什么只有六个用例名)时，缺的那项记未知，带上 Task、Run、Turn 和调用标识请维护者[核对原始结果](../agent-navigation.md#这条测试命令通过了吗)。

### 用短日志核对每个用例

适用于挂载了 [Switchback 快照](../runbooks/repository-coding.md#准备只读快照)的任务。Title 填「逐项核验仓库快照回归测试」。确认允许使用模型后，将下面整段粘进 Goal，保留换行。去掉首尾空白后应为 856 个 UTF-8 字节，含 9 个换行（LF）。不要把预期的用例名单写进 Goal。复核[旧实单](../status/README.md#手机漏掉关闭事件能自动恢复吗)时用[当时的 814 字节示例](https://github.com/abietic/switchback/blob/2f967416a178b9b384369762021e1abd858c690b/docs/guides/delivery.md#用短日志核对每个用例)。

````markdown
只读核验当前公开快照。在快照根目录只调用一次 shell，原样执行下面六行，不拆分、不重跑，不联网，不读凭据，不修改源码。允许使用临时目录。
```sh
log=$(mktemp) || exit 1
trap 'rm -f -- "$log"' EXIT
rc=0
python3 -B -m unittest discover -s test/acceptance/repositorycoding -p test_repository_workspace.py -v >"$log" 2>&1 || rc=$?
cat "$log" || exit 1
exit "$rc"
```
只依据本次命令、输出和退出码写中文 Markdown 正文。省略进度，不加外层围栏，不评论补丁。按输出顺序逐行列出完整用例名（模块名.类名.方法名）和结果。再列实际 Python 命令、Ran 汇总行、最终测试状态和 shell 退出码。仅在上述必填值缺失时写“未知”。不加其他字段或验证附录。最后一行只写「核验结束」，到此停止。
````

**独立复测**　在有 Git、Python 3.10+、`sh`、`mktemp`、`cat` 和 `rm` 的 Linux 上，进入导出端的 `"$RUN_DIR/base/source"`。保留完整快照，[其中一项测试](../../test/acceptance/repositorycoding/test_repository_workspace.py)会读两份指南里的命令。单独启动 `sh`，只粘贴从 `log=` 到 `exit "$rc"` 的六行。最后一行会退出这个子 Shell，立即在原终端用 `echo "$?"` 读结果。脚本合并两路输出后一次读出，退出时删除临时文件，保留测试退出码。

**对照实单**　把[同一次调用](#查某一版交付的测试结果)的输出与正文逐行对照。括号内已有完整用例名时直接取用，只有模块和类名时再拼上行首的方法名。查有无遗漏、重复或错序，核对每项结果。从 `Ran` 后跟数字处取汇总，跳过「Ran 汇总」等标签。耗时要与这次调用一致，独立复测可能不同。正文的「Shell 退出码」可以把数字写在标题下一行。缺值就记缺失，别从附录或复测补。

**核对额外说明**　`-s` 指定从哪里找测试，输出写入临时文件 `$log`。若逐项都是 `ok`，且项数与 `Ran` 一致、最终为 `OK`，本次失败和跳过均为 0。未覆盖的范围要另查测试清单。

**核对原始答复**　在「对话与过程」找到对应轮次，只查「Agent 回复」。跳过「推理摘要」和「本轮输入」。输入包含 Goal 和平台追加的格式指令，因此[整轮搜索](../status/README.md#七项齐全末行合格吗)可能在输入里就找到结束标记或报告格式。旧版可按同名的无障碍标签定位回复。若回复显示「查看原始交付数据」，按[报告集规则](../agent-navigation.md#这条测试命令通过了吗)匹配本篇正文。单篇是否直接返回 Markdown 要单独记录。

**核对首尾**　选同版 `Report` 点「下载产物」，按[正文边界](#核对这一版)排除系统后缀，含后缀前的两个换行（LF）。普通 Markdown 在[生成报告](../../internal/artifacttrace/domain/turn_evidence.go)时会去掉首尾空白。要判定模型原答是否带尾空白，须另查未经裁剪的原答。只有下载件时，这一项记未核实。

分别记录以下三项，[有实单只通过了其中两项](../status/README.md#七项齐全末行合格吗)。

- 首行有没有进度句。即使和标题连在一起也要计入正文，可到「对话与过程」对照工具调用前后的两段文字。
- 正文末行是否恰好是「核验结束」。末字后有空格、换行或围栏都记格式失败。Markdown 可能把[单个换行显示成空格](../status/README.md#返回详情时才收到验收回执)。若还需要网页上独占一段，在 Goal 里要求结束标记前留一个空行。
- 正文有没有评论补丁。测试日志无法证明补丁是否留存，查同一轮的 `Diff`。

**测试很多时**　建单前先确定需要哪些证据。只关心失败时，要求保留原退出码，输出失败和跳过的用例名、汇总及最终状态。需要逐项验收时，按模块分组，要求每组单独返回短日志，最后核对全量名单。临时文件能把分散的输出合在一起，无法解除长度上限。

## 验收或返工

只有发起人能对当前可操作的交付做决定。验收结束任务。返工保留 Task，由新 WorkerRun 记录下一次执行。

```mermaid
flowchart TD
    accTitle: 手动交付的验收和返工
    accDescr: 历史版本只供回看。发起人核对当前版本后，满足要求就验收并回读状态，否则要求返工并检查新版本。
    V["核对报告、补丁和测试"] --> C{"当前待验收版本？"}
    C -->|否| H["回看历史或刷新交付"]
    C -->|是| D{"符合要求？"}
    D -->|是| A["验收后确认 completed"]
    D -->|否| R["返工后核对新 Run"]
```

- **验收**　若正在专注阅读，先滚回页头点「退出阅读」。手机上切到「交付产物」。在当前版本下方点「验收」。提交提示 `Acceptance submitted.` 可能一闪而过。看页头是否变为 `Accepted`，再到「已结束」或「全部」按原 ID 核对 `completed`。验收不会自动合入补丁或[关闭会话](../operations/worker-session-close.md)。
- **要求返工**　会话仍有效时填写要求，例如“请对照 `source_digest` 更正前缀说明，并给出拒绝示例”。可用「定向返工」选产物，或用「据此返工」引用一条评审意见。核对目标后提交。下一版重新检查。
- **返回后仍能看 Diff，按钮却变灰**　若页顶显示 `Retry Worker detail`，当前可见的是上次读到的交付。点它[重读详情](../../web/src/components/ui/ViewBoundary.tsx)，不会重新提交验收或返工。等连接恢复，核对版本和草稿后再决定。
- **提交结果不明**　`Retry Task decision` 只重试原决定。遇到 `stale_target` 时先「刷新交付」，对新版本重新判断。

[表单与列表](../../web/src/features/tasks/TasksPage.tsx) · [操作权限和重试](../../web/src/features/worker/WorkerDetailPage.tsx) · [状态判定](../../internal/taskorchestration/domain/acceptance.go)
