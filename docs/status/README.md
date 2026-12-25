# 按场景查验收证据

每条结论只对应记录中的版本、部署、上游和操作。判断一次变更能否用于自己的部署，先看复测条件，再看结果。旧报告中的“当前”和“下一步”都指记录当时。

| 场景 | 已观察到的结果 | 范围与证据 |
| --- | --- | --- |
| Codex relay 冷恢复 | 已交付任务可恢复。活跃 Turn 中断后，修复版能恢复原 Session，仍需核对工具是否已写入 | [12 月 25 日修复前后](#为什么两次都是-waiting_user)，隔离 Lima、假上游 |
| 固定仓库交付 | Switchback 与 YHC 均产出非空补丁，独立重放并验收 | [12 月 3 日固定响应](repository-coding-2026-12-03.md)，真实模型 0 次 |
| 个人 Codex 订阅 | 先后两单均回读 `completed` | [真实订阅两单](repository-coding-2026-12-03.md#个人-codex-订阅的两单正式验收)，仓库提交与补丁分列 |
| 候选与回滚 | 关闭首个 Session 后再次接单，切回旧版后两张 Task 和补丁可读 | [候选 `b29e346` 与上一版 `1360a13`](repository-coding-2026-12-03.md#switchback-候选连续接单与实际回滚) |
| YHC 作为执行器 | 首次中断无正式补丁，修复后两代执行器分别交付 | [中断、重派与二进制核对](repository-coding-2026-12-03.md#yhc-作为编码执行器)，DeepSeek 经 ACP 链路 |
| 正式首报 | 报告、Trace、模型观测及浏览器刷新后 `completed` 通过 | [11 月 23 日首报](first-report-acceptance-2026-11-23.md)。原窗口 Langfuse 导出待定，后续合成 Task 单独验证 |

## 为什么两次都是 `waiting_user`

在工具完成写入、假上游暂缓最终答复时中断 Codex Worker。两次活跃中断都停在 `waiting_user`，但只有第二次恢复了原 Session。**操作前先查原 Turn 的结果。**

| 验收项 | [`2cfa9fe` 原始对照](codex-recovery-2026-12-25.md) | `82efeb2` 候选 Backend，沿用原 Worker 镜像 |
| --- | --- | --- |
| 活跃中断 | `runtime_fencing_failed`，替换 0 次，仍为第 1 代 | 替换 1 次，稳定到第 105 秒。切回普通 Backend 接回第 2 代，原 AgentSession 保留 |
| 原 Turn | `runtime_recovery_failed` | Runtime 已 `recovered`，原 Turn 以 `recovery_continuity_unproven` 终止 |
| 是否重复执行 | 工具写入 1 次，未进入替换 | 原 Task 和 Run 不变。prompt 和工具写入各 1 次，假上游请求仍为 2 次，配额仍为 `1/10` |
| 已结算交付 | 冷恢复及两次热重连通过 | 未重测该场景 |

两轮均在隔离 Linux ARM64 Lima 中运行，真实模型请求为零。未验证用户确认后的新 Turn 或模型续答。[#46](https://github.com/abietic/switchback/pull/46) 合并版 [`51b94d8`](https://github.com/abietic/switchback/commit/51b94d81ed763022d0802551b6fdd011f16ae39d) 与 PR 的文件树一致，[主线 CI](https://github.com/abietic/switchback/actions/runs/51746623279) 六项通过。上述实跑未覆盖常驻部署。复测见[活跃 Turn 中断步骤](../architecture/m1-worker-runtime-recovery-manual-acceptance.md#隔离-relay-的活跃-turn-中断)。

## 查找历史问题

- [11 月运行复盘](2026-11-02-runtime-progress.md)、[交付与 CI 记录](repository-delivery-2026-11-05.md)、[当时的发布清单](runtime-checklist.md)与[问题表](runtime-issues.tsv)保留 G0–G7 和 RUN-001 至 RUN-053 的上下文。编号数量不代表实跑次数。
- [7 月阶段验收](status-2026-07-27-switchback-phase-acceptance.md)与[生产 Web 核验](status-2026-07-28-production-web-core-experience.md)记录早期环境和当时的缺口。
- 按主题查[设计与实施历史](../history/README.md)。当前验证方法见[贡献指南](../contributing/verification.md)。

原始运行回执、账号与现场审计保留在私有侧。引用这些记录不会授予部署、模型调用、故障注入或改动旧 Task 的权限。
