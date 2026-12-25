# 选择 Switchback 的使用方式

已有工作台时，直接[创建或验收任务](delivery.md)。准备环境时先选下面一行，按那一行的流程启动。部署变更前确认现有任务、Engine 和数据根归属。

| 要验证什么 | 最少需要什么 | 成功时能看到什么 |
| --- | --- | --- |
| [提交与补丁](first-run.md) | Git、Python 3.10+、本地提交 | 在独立副本中读到新文件，原 checkout 不变 |
| [默认本地服务](local-stack.md) | Make、OpenSSL、Docker CLI 与 Compose 插件。启动还需 Python 3、Buildx、可信本机 Engine、可用端口及 Kimi Code 和 DeepSeek 密钥 | Web、Backend 和首页接口均可访问。默认使用测试仓库，只查配置可以留空密钥 |
| [让 Worker 修改指定仓库](../runbooks/repository-coding.md) | Git、Python 3.10+、固定提交的只读快照。直连用上行的环境和 `make local-repository-up` | 创建任务时显示完整提交，交付的补丁可独立复测 |
| [固定响应的首次报告](../../test/acceptance/firstreport/README.md) | 独立 Linux Engine、经典 overlay2、XFS 项目配额、预置镜像 | 实际 Worker 产出报告，固定上游请求计数和验收状态可回读 |
| [个人 Codex 订阅](../runbooks/codex-subscription.md#正式-task-部署) | 满足存储要求的独立 Linux Engine、专用账号卷、快照与覆盖文件 | 创建选项中出现订阅执行器。提交任务会消耗额度 |
| [两名用户分别连接账号](../runbooks/codex-subscription.md#同一个-backend-的两名订阅用户) | 受信任的认证入口、HTTPS、按用户隔离的账号卷 | 各自只能操作自己的连接和任务 |

想接入 YHC 执行器，先核对[ACP 兼容性测试](../../test/acceptance/yhcacp/README.md)与[真实编码记录](../status/repository-coding-2026-12-03.md#yhc-作为编码执行器)使用的版本和上游。

[按症状排查](troubleshooting.md) · [接入 Argus 评审](../runbooks/delivery-review-feedback.md) · [查看本地观测](../runbooks/local-observability.md) · [关闭会话](../operations/worker-session-close.md)
