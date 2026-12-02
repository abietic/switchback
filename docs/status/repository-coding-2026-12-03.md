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

后续两份真实工程交付使用维护者本人的 Codex 订阅。正式任务的真实模型回执、YHC 作为编码执行器，以及两个系统的候选版本接下一单仍待验收。复跑方法见[运行手册](../runbooks/repository-coding.md)。

原生 Codex app-server 0.144.1 的独立双容器合同已验证命令、文件补丁、控制进程重建后的线程恢复和精确 Turn 取消。账号管理器支持连接、状态、限额和断开。七个编码验收镜像标签、测试容器、网络、卷及大型临时构建输入已回收。部署保留专用用户账号卷与管理命令，归本机部署维护者管理，断开或迁移订阅时复查。[账号运行手册](../runbooks/codex-subscription.md)
