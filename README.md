# Switchback

把一项需求交给隔离的 Worker，在工作台核对报告、代码补丁和 Argus 评审。需要修改时，可以指出具体产物或代码行，让 Worker 在同一项任务里再交一版。

## 从哪里开始

| 你手头有什么 | 下一步 |
| --- | --- |
| 已经能打开工作台 | [创建第一项任务](docs/guides/delivery.md#创建任务)，或从「最近交付」[检查待验收版本](docs/guides/delivery.md#核对这一版) |
| 只有这个仓库 | [离线重放补丁](docs/guides/first-run.md)。用 Git 和 Python 3.10+，无需账号或 Docker。再换错摘要，看[为什么有输出仍会失败](docs/guides/first-run.md#怎样判断结果) |
| 要搭自己的环境 | [选择部署](docs/guides/README.md)。默认本地栈、仓库快照和个人订阅需要不同的配置 |
| 已下载补丁 | [用原提交复测](docs/runbooks/repository-coding.md#重放交付的补丁)，即使分支已经前进也能核对 |
| 只有 Task ID，Worker 断线了 | [从工作台查恢复与写入](docs/guides/troubleshooting.md#怎样判断恢复走到哪一步) · [核对这个版本实际跑过什么](docs/status/README.md) |

## 一次交付的终点

例如，你要求 Worker 修复一个解析错误并补测试。第一次交付漏了空输入，选择对应补丁「定向返工」，写明空输入的预期结果。下一版仍用原 Task ID，WorkerRun 和补丁已更新。复测通过后由发起人验收，刷新同一 Task 确认 `completed`。合入仓库和关闭会话另行操作。

[文档首页](docs/README.md) · [定位源码](docs/agent-navigation.md) · [参与开发](docs/contributing/README.md) · [项目技能](docs/tooling/project-skills.md)

公开仓库保留可复核的实现与[验收摘要](docs/status/README.md)。早期 Git 历史已单独私有归档。个人凭据和原始现场回执不随仓库分发。
