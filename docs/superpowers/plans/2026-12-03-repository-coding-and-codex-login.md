# Switchback 仓库编码、自举与个人 Codex 登录

## 交付定义

日常自举的验收对象是一份真实代码改动。用户从 Web 在确定的仓库提交上创建手动验收任务。Worker 读取源码、编辑、运行针对改动的测试。Backend 冻结补丁和报告。在同一 Git 提交的干净副本上应用下载的补丁并独立复测，通过后由 initiator 接受。完整版本自举还需要上一版本构建候选，新版本通过健康检查并完成下一单，且可以回滚。

基线为 Switchback `6ae1ef7`，YHC 首轮目标基线为 `5b67d7b6`。既有 WorkingCopy、Task、StartSnapshot、Trace、补丁冻结、下载和人工接受继续使用。既有正式报告、假上游返工和离线补丁测试分别提供不同的证据。每次实单记录实际 Repo/SHA、Worker 镜像、模型来源、Task/Run、Artifact SHA-256、测试、复测和资源回收结果。

## 实现顺序与验收

| 阶段 | 实现位置和交付 | 完成条件 |
| --- | --- | --- |
| 1. 固定仓库输入 | 操作员在宿主从显式选定的本地 Git 仓库和完整 commit ID 准备干净源码与摘要。Compose 将源码只读挂给 Backend，Web 创建选项、Task 和 Worker 启动沿用服务端的 workspace revision。校验挂载内容与提交绑定。 | 两个真实仓库均可准备；未提交文件、Git 管理文件和宿主凭据不进入 WorkingCopy；错误 revision 或被改写的源码在执行前被拒绝。旧 fixture 部署仍可用。 |
| 2. Codex 交付第一份 Switchback 补丁 | 使用现有 Codex Worker 和匹配的 Go 工具链。在独立栈上选择一个可由小范围测试证实的 Go 改动；从正式 Artifact 下载结果，在固定基线重放。 | 真实模型完成编辑和测试；干净副本应用成功、包测试通过，随后 Web Accept。生成凭据脱敏的收据。 |
| 3. 同一路径迭代 YHC | 换成 YHC 源码和 Go 1.27 工具链，使用独立工作目录、构建缓存与同一套补丁回放。 | 同阶段 2 的真实验收，增加 Linux YHC 二进制构建和版本检查。 |
| 4. 个人 Codex 订阅 | 在现有 AgentAdapter 后增加原生 Codex App Server profile，按 Worker 锁定版本验证登录、事件、审批、取消和恢复。增加单用户连接、查看状态、断开入口。 | 本人设备码授权一次，重建 Worker 后仍能使用本人的订阅；撤销后等待重新登录，限额耗尽可见；工具进程无法读取登录态，Trace、Artifact 和持久化日志不含凭据。 |
| 5. YHC 自举与 Switchback 版本晋级 | 独立的 YHC coding profile 启用文件工具、受控 Shell 和多轮调用。保持报告 profile 原有工具策略。验收旧 YHC 生成候选并由新 YHC 接下一单。Switchback 的候选在独立栈启动、下一单、回滚。 | 两条链分别留存来源提交、候选摘要、下一单收据、回滚和资源回读。由维护方选择晋级目标。 |

## 工程决策

- 先使用按部署固定的单仓库快照。运行中切换目标使用独立部署和数据根。仓库导入只读 Git 对象；用户已有 checkout 可以保持 dirty。每个仓库单独选择工具链。代码审查先用仓库测试、Git diff 和人工验收。已有 Argus 报告 profile 只证明其已声明的报告检查。
- 第一份编码收据先走已接通的 Codex ACP。Codex 订阅走原生 app-server；YHC 当前继续走 ACP，若后续需要桌面特有能力，再按具体方法对接其 loopback HTTP/SSE。每个适配器用合同测试覆盖请求关联、取消、重放和审批。协议版本来自实际固定版本导出的 schema。
- 用户普通环境变量按受信任 profile 的允许清单提供。凭据按 tenant、actor 和 harness 独立保管，Task 引用连接，服务端重新鉴权。Codex 管理 OAuth 刷新；同一连接串行使用或由唯一受信任进程持有。会话历史按 WorkerSession 分开。当前 Agent 与 Shell 共用 UID，订阅 profile 启用前必须使工具执行域无法读取或操纵凭据持有者，并以实际容器测试证明。订阅用量/限额单独记录，失效后由本人重连。设备码仅向当前用户短时显示。
- 原生账号接口参考 [Codex App Server](https://learn.chatgpt.com/docs/app-server) 和[官方凭据持久化说明](https://learn.chatgpt.com/docs/auth/ci-cd-auth)。账户连接操作由用户在 OpenAI 页面完成。
- 发布每个独立可验证的切片；只有真实 Task 产生的模型、工具、测试、冻结补丁与接受收据满足阶段 2/3。离线演练、容器演练及人与程序构造的补丁单独记录。

## 2026-12-03 实施进度

阶段 1 已通过两仓库、两轮容器端到端验证。[编码演练记录](../../status/repository-coding-2026-12-03.md)保留固定提交、Task、WorkerRun 和补丁摘要。阶段 2、3 的真实模型通道已由维护者选定为个人 Codex 订阅，因此先推进阶段 4 的运行依赖。按用户持久化的账号管理命令和远程工具隔离合同测试已实现。正式 Task 接入、真实编码回执和版本晋级仍按对应阶段的验收标准推进。[账号运行与接入细节](../../runbooks/codex-subscription.md)

阶段 2 和 3 已按真实订阅完成。阶段 4 的单用户账号复用、正式 Task 派发和网络出口已由两单证明；真实撤销、限额耗尽和进行中故障恢复的演练仍待验证。阶段 5 尚待候选版本接单与回滚回执。参见[原始标识与补丁复测结果](../../status/repository-coding-2026-12-03.md)。
