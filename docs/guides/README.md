# 使用与运维

先选你要验证的结果。前三行分别需要本地 Git、可用的 Docker Engine 和专门配置的 Linux Engine，环境要求逐级增加。

| 目标 | 操作 | 判断结果 |
| --- | --- | --- |
| 看清要交给 Worker 的文件 | [离线导出与重放](first-run.md) | 校对提交、树摘要与重放后的内容 |
| 启动默认本地服务 | [配置与健康检查](local-stack.md) | Web、Backend 和首页读模型都可读 |
| 用固定响应走完首报 | [独立 Linux Engine 演练](../../test/acceptance/firstreport/README.md) | 检查请求次数、Trace、报告和 Accept 后的 Task |
| 用自己的仓库交付补丁 | [选择提交、复测与回滚](../runbooks/repository-coding.md) · [个人订阅](../runbooks/codex-subscription.md) | 固定基线，核对冻结补丁与独立测试 |
| 验收当前版本或返工 | [工作台操作](delivery.md) · [Argus 接入](../runbooks/delivery-review-feedback.md) | 看清版本、发起人和操作后的 Task 状态 |
| 释放 Session 占用 | [关闭会话](../operations/worker-session-close.md) | 核实关闭回执及清理结果，保留账号卷 |
| 恢复和排障 | [按症状检查](troubleshooting.md) · [恢复手册](../architecture/m1-worker-runtime-recovery-operations.md) | 确认故障时的 Turn、旧容器和 generation |
| 对齐指标、日志与 Trace | [本地观测](../runbooks/local-observability.md) · [持久投影](../operations/durable-observability-projection.md) | 对齐同一 Run 和 Turn，分别确认摄取、发布与回读 |

需要验证 YHC 作为执行器时，先看 [ACP 兼容性测试](../../test/acceptance/yhcacp/README.md)。测试使用的二进制、上游和工具权限决定了它能覆盖的范围。
