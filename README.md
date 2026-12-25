# Switchback

Switchback 把一项需求交给隔离的 Worker 执行。你可以在工作台查看同一 Task 的报告或代码补丁，核对每一版的运行记录和 Argus 评审，再决定接受还是返工。

## 第一次使用

已有 Git 和 Python 3.10+ 时，在仓库根目录运行以下检查。它用临时仓库测试源码快照和补丁重放，无需 Docker、账号或模型。

```sh
python3 -B -m unittest discover -s test/acceptance/repositorycoding -p test_repository_workspace.py -v
```

末尾出现 `OK` 表示这些测试通过。想用自己的提交看一次真实输出，按[离线导出与重放](docs/guides/first-run.md)核对摘要和拒绝结果。准备启动服务时先确认[部署条件](docs/guides/local-stack.md)。

## 接下来做什么

| 目标 | 从这里开始 |
| --- | --- |
| 创建编码任务，独立复测冻结补丁 | [选择仓库提交](docs/runbooks/repository-coding.md) · [配置 Codex 订阅](docs/runbooks/codex-subscription.md) |
| 判断评审结果，接受或返工 | [读懂交付版本](docs/guides/delivery.md) · [关闭空闲会话](docs/operations/worker-session-close.md) |
| 查恢复条件或复核一次实跑 | [故障定位](docs/guides/troubleshooting.md) · [按场景查验收证据](docs/status/README.md) |
| 修改项目 | [源码导航](docs/agent-navigation.md) · [本地与 CI 验证](docs/contributing/verification.md) · [项目技能](docs/tooling/project-skills.md) |

[文档首页](docs/README.md)收录操作、实现、设计与历史。公开仓库不包含原开发 Git 历史、个人凭据或原始现场回执。
