# Switchback 文档

第一次接触仓库，先用[离线示例](guides/first-run.md)看清提交、源码树和补丁三者如何对应。已经拿到 Task，直接看[交付版本](guides/delivery.md)。想知道某个版本是否实跑过，查[验收记录](status/README.md)。

| 你要完成的任务 | 入口 |
| --- | --- |
| 选部署、交付补丁或定位故障 | [使用与运维](guides/README.md) · [本地栈](guides/local-stack.md) · [按症状排查](guides/troubleshooting.md) |
| 追一条请求，定位做决定的代码 | [源码导航](agent-navigation.md) · [架构与协议](architecture/README.md) |
| 修改实现、写手册或验证改动 | [贡献指南](contributing/README.md) · [项目技能](tooling/project-skills.md) · [公开 CI](ci-public-snapshot.md) |
| 判断交付范围，复核未测项 | [验收记录](status/README.md) · [OpenSpec 变更](../openspec/changes/) |
| 追溯某个约束的来历 | [架构决策](adr/README.md) · [设计与实施历史](history/README.md) · [技术调研](research/README.md) |

## 这次说的“恢复”是哪一种

- **Backend 重启，Worker 还活着。** 查原容器和 generation 是否保持，检查控制通道重连。见[运行手册](architecture/m1-worker-runtime-recovery-operations.md)。
- **Worker 已丢失。** 先区分活跃 Turn 与已结算的交付，再看[隔离 relay 入口](architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)能否替换这一代 Runtime。
- **补丁需要修改。** 这是发起人对交付版本提出[返工](guides/delivery.md)。仍跟踪原 Task，但用新的 WorkerRun 记录下一轮。
- **要切回上一版部署。** 看[候选回滚与历史回读](runbooks/repository-coding.md#部署回滚并回读历史)，同时核对数据库和两份补丁的字节。

[项目首页](../README.md) · [协作约定](../AGENTS.md)
