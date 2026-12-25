# 仓库编码、自举与个人订阅

[固定输入变更](../../openspec/changes/pin-repository-coding-input/design.md)把部署、Task 和复测绑定到完整 Git 提交。起初的五个阶段有不同的成功条件。下表按后续记录区分演练和实单。

| 阶段 | 要证明什么 | 记录与限制 |
| --- | --- | --- |
| 1 固定仓库 | 只导出选定提交，执行前拒绝不一致的树 | [快照与重放](../guides/first-run.md)验证干净树和补丁两个摘要 |
| 2 Switchback 补丁 | 真实 Worker 编辑、测试，独立环境重放，再由发起人验收 | [固定响应](../status/repository-coding-2026-12-03.md)与[真实订阅](../status/repository-coding-2026-12-03.md#个人-codex-订阅的两单正式验收)分开核对 |
| 3 YHC 作为目标仓库 | 切换基线和 Go 工具链，再构建 Linux 二进制 | 目标仓库改为 YHC 时，执行器仍可为 Codex |
| 4 个人连接 | 账号状态隔离，控制进程与工具分开，跨 Session 复用登录 | [账号运行手册](../runbooks/codex-subscription.md)区分真实登录和受控故障。人工注入不代表真实账号被撤销或用尽限额 |
| 5 候选接单与回退 | 用旧版交付构建新版，由新版再接单，旧版仍能读回结果 | [Switchback 候选回滚](../status/repository-coding-2026-12-03.md#switchback-候选连续接单与实际回滚)和 [YHC 执行器自举](../status/repository-coding-2026-12-03.md#yhc-作为编码执行器)各有独立证据 |

原计划中“阶段 5 待验收”是当时的中间状态。后续记录保留 YHC 首次中断、补丁重派及候选实际执行的二进制摘要。再次部署时按[复测、晋级与回读](../runbooks/repository-coding.md#复测冻结补丁并晋级候选)固定来源，保留上一版镜像、快照与数据库身份。

## 固定版本原文

- [2026-12-03 · 仓库输入、登录和自举的分阶段验收](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-12-03-repository-coding-and-codex-login.md)
