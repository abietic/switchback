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

阶段 1–3 已完成。使用同一个人的 Codex 订阅，两个独立部署依次交付了 Switchback 和 YHC 的真实补丁。两张 Task 均已回读为 `completed`。阶段 4 已验证一次登录跨 WorkerSession 复用、工具隔离和宿主出站。阶段 5 的候选接单与回滚仍待验收。[两单验收记录](../../status/repository-coding-2026-12-03.md) · [账号运行手册](../../runbooks/codex-subscription.md)

本轮复核时，两个仓库的本地 HEAD 都比首单验收基线发生了变化。从 Switchback `1360a13` 和 YHC `2fcdc7cd` 的 Git 对象分别导出干净副本，按原 Artifact 摘要重放，各自通过 2 个 CLI 测试和 4 个 buildinfo 测试。两份补丁可进入候选集成。YHC 完整 Linux CLI 的构建回执对应首单基线 `4b643f49`，候选构建需要在最终选定的提交上重做。

## 接下来的主线

| 顺序 | 工作 | 验收条件 |
| --- | --- | --- |
| 1. Switchback 候选接单与回滚 | 将已验收的 Switchback 补丁纳入候选提交，保留上一版及其部署配置。现有复跑脚本固定使用首单题目，下一单需选择新的、可独立测试的改动。首份补丁改的是宿主回放 CLI，候选部署与验收工具都要绑定到同一提交。 | 记录候选提交、实际运行镜像、回放工具版本。候选通过健康检查，交付一张新 Task。用候选 CLI 直接传入 Artifact 返回的完整 `sha256:` 摘要，干净重放并 Accept。切回上一版后重读 Task、下载补丁并核对摘要。 |
| 2. 同一部署连续交付 | 把上一项演练扩展到同一 PostgreSQL、账号卷和 Engine。完成任务、显式关闭首个 Session，等容量释放后，再由新的 Session 接单。 | 两张不同 Task 均完成，两份历史 Artifact 可读。回执证明账号复用、Session 身份独立、容量释放正常。 |
| 3. YHC 作为编码执行器 | 将已验收的 YHC 补丁纳入候选并重新构建 CLI。现有 YHC 报告 profile 使用 `--tools=`。为编码单独启用文件工具、受控 Shell 和多轮模型调用，明确其实际支持的认证通道。 | 旧 YHC 在真实 Task 中编辑、运行测试并产出补丁。由该交付构建出的新 YHC 作为执行器完成下一单，两代均记录二进制摘要、工具轨迹和复测收据。 |
| 4. 订阅异常与个人配置 | 演练登录失效、限额触发以及 Turn 中途进程故障，观察恢复后的 Task、Run 和 Artifact。普通环境变量按 profile 列允许项，其他 harness 出现具体凭据需求时再扩展用户连接。 | 能区分重新登录、等待限额恢复和 Runtime 恢复。一次故障只结算一次，隐藏凭据且保留可追踪的结果。人工构造的错误和真实服务事件分别记录。 |

主线 1 和 2 可共用一次隔离部署演练。主线 3 先复用现有 AgentAdapter，依据 YHC 实际工具、认证与会话能力选择 ACP 或原生接口。主线 4 的故障测试可以用一次性测试连接并行推进，真实个人连接的撤销和限额耗尽留到有明确条件时验证。

主线 1、2 已于 2026-12-03 在同一套隔离部署验收。候选 `b29e346` 连续交付两张真实订阅 Task，关闭第一单 Session 后复用释放出的容量。实际切回 `1360a13` 后，两张历史 Task 与补丁均通过原 Web API 的一致性核对。后续主线为 YHC 作为执行器的自举与订阅异常恢复。[两单与回滚证据](../../status/repository-coding-2026-12-03.md#switchback-候选连续接单与实际回滚)
