# 真实仓库编码演练 · 2026-12-03

两个完整 Git 提交分别通过 Web 同源 API 创建手动验收 Task。隔离的生产 Worker 在 WorkingCopy 内实际执行 Shell，新增一个 Go 回归测试并运行。Backend 冻结非空 patch。另一个无网络容器从干净基线应用下载的 patch 并独立执行测试，接受后重新读取 Task 为 `completed`。两次独立演练取得相同的补丁摘要。两轮都使用固定模型响应，真实模型调用总数为 0。

| 最终 Backend 验收 | Switchback | YHC |
| --- | --- | --- |
| Git commit | `6ae1ef7ff98175869954dea66fe38fcbfbeea688` | `5b67d7b69748a494023981895e4a3c0fc4346538` |
| Task | `task-50e96b82612f344610b4cf22b9ee64f3` | `task-04bf60abe946ff3a68b11184cf4c032f` |
| WorkerRun | `worker-run-b64e6a4978b1c42062783b37245a832b` | `worker-run-314a8b6e058b2f72c4ea357469f0fd78` |
| Artifact | `artifact-patch-52ca79e9c95134877fd58b8b9aae12f2` | `artifact-patch-3cab02a77317bd6135b799c24ce49176` |
| patch SHA-256 | `77f9e329597d5df54c9fd4630c38b0eab6af88cebb4cf2bfeb60bcf8015eaad7` | `f85b349222f53da227a126dcae11b597b9df14652d336d11602da5eebf9063a6` |
| Go 与测试包 | 1.26.4 · `./internal/taskorchestration/domain` | 1.27.0 · `./internal/identity` |
| Worker image ID | `sha256:c19de1bd882491e51da62e443251447083a7cc356cd5ab62be464fb0edd0d944` | `sha256:274fe99a6098e70adfc6206aa7833119fdaed0acb6681d5e8d188e61ba318e93` |

两侧都使用 `go test -count=1 -run '^TestSwitchbackRepositoryDelivery$'` 运行目标包里的新增测试。最终 Backend 镜像 ID 为 `sha256:a073b7beb4304b41bb8c739aa04d3733c2f946dc778089578cbb706bb611d8c4`。首轮的两个 Artifact 还在宿主从原提交做了独立重放。从 YHC 重放目录以 Go 1.27.0 构建出完整 `./cmd/yhc`，Linux ARM64 容器执行 `yhc version` 返回 `yhc v0.1.0 (unknown, linux/arm64, go1.27.0)`。二进制 SHA-256 为 `9bfd8158b6ba692e3dd12abe005c01095ea3cd2187f0110ef6b241998ab78d33`。源码快照没有 Git 元数据，构建时未注入版本提交，因此显示 `unknown`。

上述记录覆盖固定上游回归。真实订阅结果见下节。复跑方法见[运行手册](../runbooks/repository-coding.md)。

原生 Codex app-server 0.144.1 的独立双容器合同已验证命令、文件补丁、控制进程重建后的线程恢复和精确 Turn 取消。账号管理器支持连接、状态、限额和断开。七个编码验收镜像标签、测试容器、网络、卷及大型临时构建输入已回收。部署保留专用用户账号卷与管理命令，归本机部署维护者管理，断开或迁移订阅时复查。[账号运行手册](../runbooks/codex-subscription.md)

## 个人 Codex 订阅的两单正式验收

2026-12-03，在单用户专用 Engine 上，按 Switchback、YHC 的顺序分别从 Web API 创建 Task。首单回读 `completed` 后才创建第二单。两个新建 WorkerSession 复用了同一份个人登录。两次均为原生 `codex-native-subscription-v1`，app-server 返回模型 `gpt-5.6-luna`。控制进程通过宿主网络出口访问 OpenAI，工具在独立 Worker 中执行。

| 实单证据 | Switchback | YHC |
| --- | --- | --- |
| Git 基线 | `29ca2ea186ff34aabf76e0e27c8d163854654d4a` | `4b643f49a123fc1a345d7e0d10ec046e650cd7a2` |
| Task | `task-f5371ee76449a0e0e5cb64ebfa814efa` | `task-7d38cd7949f8a6da433b05d04bd4cc84` |
| WorkerRun | `worker-run-71bf00b37e9e2c2bf9a9421ee6b3862b` | `worker-run-f0297c08a43b4190e862eb2e5fff2d9a` |
| Patch Artifact | `artifact-patch-58803826586f73178d8fed58a8c16d77` | `artifact-patch-f3092aaca22a5f7e70f0b345f9ba697b` |
| SHA-256 | `e807c8a66c63cf6e19dc78475678bfd877dbc80eeae957dca2ea1f92bf956ce2` | `ae60d7b20b71b4b726e44a04dd8d9bc2b6923cf4c4febf1456298632075b3a66` |
| 原生已完成工具事件 | 12 | 8 |
| 验收回读 | `completed` | `completed` |

Switchback 的补丁让回放 CLI 支持 Artifact API 的规范摘要，保留裸摘要兼容性，拒绝错误前缀、大小写和内容不匹配。冻结补丁在无网络容器重放成功，另从原 Git 提交在宿主导出后运行两个 Python CLI 回归测试，全部通过。

YHC 的补丁让关键依赖显示 Go 替换后的版本，本地目录替换显示为 `(local replacement)`，保留原模块路径。宿主从 Git 提交重放后通过全部四个 buildinfo 测试。独立 Linux ARM64 容器在断网状态下执行 `go test -count=1 ./internal/buildinfo`、`go build -mod=readonly -o /tmp/yhc ./cmd/yhc` 及 `/tmp/yhc version`。输出为 `yhc v0.1.0 (unknown, linux/arm64, go1.27.0)`，二进制 SHA-256 为 `1850854dcbb58ffa0040deb4ff17f26b934b32b4cd943e1f6da7ceafec51566b`。两个补丁均由维护方核对文件范围、实际 diff 和独立测试结果后按摘要验收。

两单的运行口径是独立部署、固定提交、生产 Task API 和真实个人订阅。临时数据库的结果已导出，本机私有归档 `.switchback/acceptance/2026-12-03-codex-subscription/{switchback,yhc}/` 包含原补丁、验收 JSON 和宿主测试日志。合并补丁、晋级候选版本并由候选接下一单，以及 YHC 作为执行器的自举各有独立验收。
