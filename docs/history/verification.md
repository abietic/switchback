# 工程工具、CI 与现场证据

## 为什么要拆开验证

10 月 9 日的组合候选 `3b1b8eb` 记录了 2,364 个通过的测试及子测试，另有 7 个跳过。严格检查因跳过失败。取消场景重复 10 次通过也没有解释原先的 `capture_cancelled`。这一版的本地组合、另一版的 PostgreSQL 回归和曾经的现场结果不能合成一次完整验收。

后来把可重复的 PostgreSQL 回归与需要真实容器、端口和镜像的验收分开。核验构建来源时，需要把指定提交、源码清单、实际构建日志和镜像 ID 关联起来。用模拟 Docker 验证脚本只能证明脚本行为。只读重算应检查原始响应，不能复制上一份结果中的通过标志。

[当前 CI](../ci-public-snapshot.md)使用可移植的受保护测试清单。历史私有提交、工作树和运行路径不属于公开构建的前提。检查依据见[工作流](../../.github/workflows/ci.yml)、[集成输出验证器](../../scripts/check-integration-json)和[现场检查](../../scripts/check-observability-native-json)。

## 名称与查找入口

项目改名时同步处理路径、模块名、配置和发布扫描。旧文中的机器路径只适用于当时环境。找当前实现时按[源码导航](../agent-navigation.md)查询，不依赖历史索引或私有工具目录。

## 固定版本原文

- [2026-07-26 · 源码导航设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-07-26-codegraph-agent-navigation-design.md)
- [2026-07-27 · 源码导航实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-27-codegraph-agent-navigation.md)
- [2026-07-27 · 改名与交付](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-07-27-switchback-hard-cut-delivery.md)
- [2026-07-27 · 项目改名设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-07-27-switchback-hard-cut-rename-design.md)
- [2026-10-05 · 私有 CI 设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-10-05-private-ci-and-acp-merge-design.md)
- [2026-10-05 · 私有 CI 与 ACP 集成](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-05-private-ci-and-acp-merge.md)
- [2026-10-09 · 组合候选与跳过记录](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-09-observability-integration-checkpoint.md)
- [2026-10-09 · 观测集成与取消诊断](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-09-observability-master-integration.md)
- [2026-10-10 · 镜像构建来源](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-10-observability-build-provenance.md)
- [2026-10-10 · 检查工具与现场限制](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-10-observability-gates-checkpoint.md)
- [2026-10-10 · 只读复核](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-10-observability-readonly-verifiers.md)
- [2026-10-10 · 回归与现场验收分层设计](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/specs/2026-10-10-observability-two-gates-design.md)
- [2026-10-10 · 分层实施](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/superpowers/plans/2026-10-10-observability-two-gates-implementation.md)
