# 从创建任务到验收

已拿到报告或补丁，直接[核对这一版](#核对这一版)。只有本地源码时先[选部署](README.md)。

## 创建任务

在工作台打开「任务交付」`/tasks`，选择「创建任务」。下例需要一个已挂载 Switchback 仓库快照的部署。选择真实模型会消耗额度，下单前确认目标仓库与权限。

| 表单 | 示例 |
| --- | --- |
| Title | 检查仓库快照的摘要校验 |
| Goal | 阅读 `scripts/repository_workspace.py`，报告补丁摘要与源码摘要允许的格式。各给一条会被拒绝的输入，标明校验函数。只读，不改文件。 |
| Agent | 从当前部署提供的选项中选择有权使用的执行器 |

表单使用手动验收。提交前核对「工作区版本」与[快照清单](../runbooks/repository-coding.md#启动和停止快照栈)的完整提交号。版本在打开表单时加载，切换部署后重新打开。在 Goal 中填另一个分支名不会切换快照。

选择 **Create**。`Task accepted` 表示创建请求已受理。复制旁边的 Task ID，到任务列表搜索。若仅看到提示，可从浏览器网络面板的 `POST /api/v1/tasks` 响应取 [`view_ref`](../agent-navigation.md#建单成功后为什么还没开始执行) 末尾的 ID。分配会话后，点这一行右侧的箭头进入 Worker 详情。

| 看到的提示 | 如何处理 |
| --- | --- |
| `Reload profiles` | 重读部署的执行器选项。列表仍为空时查配置，暂不提交 |
| `Retry creation` | 创建结果未知。用这个按钮重试原请求，保留同一幂等键 |
| `queued`，还没有箭头 | 先看「会话容量」。列表不显示具体等待原因，长时间未分配时把 Task ID 交给维护者[查队列](../agent-navigation.md#建单成功后为什么还没开始执行)，避免重复下单 |
| `waiting_user` | 按详情中的原因和可用动作处理。若在故障后出现，先查[恢复事件](troubleshooting.md#怎样判断恢复走到哪一步) |

## 核对这一版

1. 确认 Task ID 和交付 revision。`Report` 与 `Diff` [各自选版](../../web/src/features/worker/workbench/ArtifactWorkbench.tsx)，两边的「第 2 版」可能来自不同轮次。切换后分别展开「产物溯源」，核对目标 Run、Turn 和各自的摘要。多个报告还要选对系列。切换历史版本只用于查看。
2. 在 `Report` 中按 Goal 核对正文，读到 `Verification Appendix` 为止。上例中，`patch_digest` 可带 `sha256:` 前缀，`source_digest` 只接受裸摘要。两者都要求 64 位小写十六进制，还应各有一条拒绝示例。即使附录很长，正文只说“准备运行测试”仍算缺结论。
3. 只读任务可以有 `No files changed.` 和零字节补丁。要求改代码时，从 `Diff` 选择「下载产物」，用[同版非空补丁和原提交复测](../runbooks/repository-coding.md#重放交付的补丁)。别复制报告里的 diff，新增代码相同也可能因块头行数错误而无法应用。Argus 意见要与这一版产物对应，缺少回执时评审结果仍未知。

### 查某一版交付的测试结果

先从 [Verification Appendix](../../internal/artifacttrace/domain/turn_evidence.go) 找命令和工具状态。`ACP search` 和 `ACP read` 表示协议只提供了搜索或读取操作，未给出命令行。只有结果带整数 `exit_code` 时，这两项才显示退出码。`completed` 只表示工具完成。附录会筛选调用，不能用行数统计工具次数，也不能从旧报告的空附录推断没读过源码。

1. 在 Worker 详情的「会话轮次」选中目标轮次。窄屏先点「任务与轮次」，选完会回到「交付产物」。展开该版「产物溯源」，记下 Run 和 Turn。
2. 在「对话与过程」展开「执行详情」。核对 Run 和 Turn 都一致，避免把另一次返工的结果算到这一版。
3. 点开[工具标题](../../web/src/features/worker/WorkerTimeline.tsx)查看输出。连续多步时先展开「N 个执行步骤」。多个工具都叫 `Run command` 时，不能只凭标题认定是哪条命令。

分别记录改前和改后的命令、退出码和测试结果。只看见 `Ran 8 tests` 时，只能确认跑了 8 项，还要看 `OK`、失败或跳过数。页面可能没有退出码，输出也可能被截断。缺哪项就记哪项未知，把 Task、Run、Turn 和脱敏后的命令交给维护者[查同一次调用](../agent-navigation.md#这条测试命令通过了吗)。独立复测另列。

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

- **验收**　看到 `Acceptance submitted.` 后，在「已结束」或「全部」中按原 ID 核对 `completed`。验收不会自动合入补丁或[关闭会话](../operations/worker-session-close.md)。
- **要求返工**　会话仍有效时填写要求，例如“请对照 `source_digest` 更正前缀说明，并给出拒绝示例”。可用「定向返工」选产物，或用「据此返工」引用一条评审意见。核对目标后提交。下一版重新检查。
- **提交结果不明**　`Retry Task decision` 只重试原决定。遇到 `stale_target` 时先「刷新交付」，对新版本重新判断。

[表单与列表](../../web/src/features/tasks/TasksPage.tsx) · [操作权限和重试](../../web/src/features/worker/WorkerDetailPage.tsx) · [状态判定](../../internal/taskorchestration/domain/acceptance.go)
