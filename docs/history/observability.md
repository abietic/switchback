# 从冻结 Trace 到可补投的观测

## 为什么需要独立来源

最早的目标是在 Langfuse 看见输入和输出。第二版以结算时封存的 Trace 为依据。如果模型结果在封存之后到达，原始切点里就没有它。延长等待会阻塞执行，改写旧 manifest 会破坏重放依据。见[当时的实跑失败](../operations/durable-observability-projection.md#historical-physical-gate-failure-late-model-observations)。

## 9 月 13 日的实施顺序

1. 固定 `observation.fragment.v1` 契约，区分 Run、Turn 的基础来源和独立的模型观测。保留 v2 字节，零模型也允许成立。
2. 模型接收与 journal 游标在同一事务提交，基础来源随首次 checkpoint 冻结。只有持久证据充分时才清理临时凭据。
3. 后台发布不可变片段并投影到 `langfuse.projection.v3`。对照原始身份验证重复、晚到、重启和精确版本回读。对象存储与外部请求不进入业务事务。
4. 分开验证执行独立性、投影恢复和现场回读。回退时关闭导出并保留来源和作业，不能把 v2、v3 统计相加。

[总体设计](../architecture/observability/harness.md) · [补充来源设计](../architecture/observability/model-sources.md) · [变更记录](../../openspec/changes/durable-observability-projection/tasks.md) · [运行与回退](../operations/durable-observability-projection.md)

## G3 与 G4 证明什么

G3 检查实际抓取、看板、告警和跨系统关联。G4 还要求冷启动、健康与故障成对运行、原来源恢复、损失核算和真实保留期到期。计划为 20 对运行和 7 天保留窗口。受控查询的原始响应能用于离线重算，无法代替完整时间窗口。

[本地观测任务表](../../openspec/changes/local-observability-stack/tasks.md)中 3.1 已勾选，3.2 仍开放。具体命令见[本地观测手册](../runbooks/local-observability.md)。首报的 Langfuse 导出与后续合成数据复测分列在[首报记录](../status/first-report-acceptance-2026-11-23.md)。

## 固定版本原文

- [2026-07-24 · Langfuse 输入与输出](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-24-langfuse-full-input-output.md)
- [2026-09-06 · v2 持久投影](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-06-durable-observability-projection.md)
- [2026-09-13 · 9 月 13 日模型补充来源实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-13-immutable-model-observation-supplements.md)
- [2026-09-29 · G3 关联核验](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-29-g3-correlation-acceptance.md)
- [2026-09-29 · G3 抓取、看板与告警](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-29-g3-monitoring-acceptance.md)
- [2026-09-29 · G4 冷启动](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-29-g4-cold-start-acceptance.md)
- [2026-09-29 · 本地采集基础](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-29-local-observability-foundation.md)
- [2026-09-29 · Worker 诊断](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-29-worker-observability.md)
- [2026-09-30 · G4 全栈对照矩阵](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-09-30-g4-full-stack-matrix.md)
- [2026-10-03 · G4 保留期验证](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-03-g4-retention-expiry.md)
- [2026-10-11 · 查询原始证据与回放](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-11-observability-query-evidence.md)
