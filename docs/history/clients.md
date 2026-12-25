# Assistant 与生产 Web 如何确认一次操作

## 先明确谁能创建 Task

Kimi Code 接入把选路与模型输出校验分开。代理可达、返回可解析的结构、确认准确的草稿和 Task 创建成功是不同检查。核对[模型客户端](../../internal/interaction/adapter/litellm/client.go)、[确认处理](../../internal/interaction/application/confirm_task.go)和 [Kimi 变更的实跑要求](../../openspec/changes/kimi-code-assistant-profile/tasks.md)，不能只看模型返回的建议。

## 刷新后仍看到同一份结果

生产界面迁移保留服务端快照、命令权限和恢复语义。`web-demo/` 的交互示意不能证明服务端已接通。历史[生产 Web 验收](../status/status-2026-07-28-production-web-core-experience.md)把实际打开页面与真实 Assistant 链路分开记录。

后续拆分解决了三个问题。服务端用[连续性读取](../../internal/eventingprojection/application/view_continuity_reader.go)协调快照和续读，前端先按[对应视图解码](../../web/src/projections/decoders/)，再由[本地副本](../../web/src/state/clientViewReplica.ts)处理增量。测试中的示例数据和构造工具不能绕过生产解码入口。重连时还要验证游标缺口与陈旧响应。见[展示流持久性](../architecture/agent-display-stream-durability.md)与[生产 Web 变更](../../openspec/changes/production-web-core-experience/tasks.md)。

## 固定版本原文

- [2026-07-28 · 生产 Web 设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-07-28-production-web-core-experience-design.md)
- [2026-07-28 · 生产 Web 迁移](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-28-production-web-core-experience.md)
- [2026-07-29 · Assistant 通道设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-07-29-kimi-code-assistant-profile-design.md)
- [2026-07-29 · Kimi Code 接入](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-29-kimi-code-assistant-profile.md)
- [2026-07-29 · 结构化返回](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-29-kimi-code-assistant-structured-output.md)
- [2026-08-24 · 视图解码设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-08-24-production-view-projection-runtime-decoder-design.md)
- [2026-08-24 · 视图解码实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-08-24-production-view-projection-runtime-decoder.md)
- [2026-08-24 · 快照与续读设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-08-24-view-continuity-reader-design.md)
- [2026-08-24 · 快照与续读实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-08-24-view-continuity-reader.md)
- [2026-08-26 · 视图测试与契约设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-08-26-production-view-test-and-contract-primitives-deepening-design.md)
- [2026-08-26 · 视图测试与契约实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-08-26-production-view-test-and-contract-primitives-deepening.md)
