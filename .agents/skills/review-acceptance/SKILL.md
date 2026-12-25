---
name: review-acceptance
description: 复核 Switchback 的实跑、交接或验收结论。跨版本、跨环境核对 Task、Worker 恢复、补丁和观测证据，判断哪些已通过、失败或未测。
---

# 复核一次交付

先找原验收条件和[对应记录](../../../docs/status/README.md)。按部署、提交或镜像、profile、上游类型与操作分组。相同版本只能确定比较基线。新的实跑和原失败分行记录。

- **报告或补丁**　核对 Task、revision、Run、Artifact 和实际内容摘要。重放要确认原仓库提交、干净树摘要、冻结补丁与独立测试结果。区分提交 Accept、刷新为 `completed`、关 Session、合入和回滚后的回读。参见[复测流程](../../../docs/runbooks/repository-coding.md)。
- **重连或替换**　先定位故障时 Turn 是否已结算，再查 Session、Task、Run、容器、generation、旧通道拒绝和配额前后值。防重复执行需要工具落点、调用次数或幂等回执。计数不变不能单独证明恢复成功。查看[隔离 relay 限制](../../../docs/architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)。
- **观测**　同一 Task 不足以定位具体 Turn，按 Run、Turn 和观测 ID 对齐。区分本地 Trace、后台投影、远端回读和浏览器呈现。合成 Task 的验证单列。

给出能直接回答原问题的结论。保留已通过对照。失败写最后确定动作和影响，没跑到的环节标明未测，效果未知不推断没有发生。只有已核实的公开摘要进入文档。私有地址、路径、账号和原始日志留在证据侧。

复核记录本身不授权启动栈、断开 Worker、重放命令、付费调用或接受 Task。对未知外部效果先查原回执和只读状态。
