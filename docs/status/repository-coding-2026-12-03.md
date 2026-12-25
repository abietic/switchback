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

两单的运行口径是独立部署、固定提交、生产 Task API 和真实个人订阅。合并补丁、晋级候选版本并由候选接下一单，以及 YHC 作为执行器的自举各有独立验收。

## 从公开提交重放补丁

Switchback 订阅单的基线和后续候选保留在 [#23](https://github.com/abietic/switchback/pull/23) 中。完整克隆默认也可能找不到它们。下面从公共 `origin` 联网取回 PR 对象，按上表的基线和摘要，在临时目录重放该单。它不切换分支、不访问账号，退出时删除临时副本。

```sh
(
  set -eu
  git fetch --no-tags origin refs/pull/23/head
  work=$(mktemp -d)
  trap 'rm -rf -- "$work"' EXIT
  candidate=b29e34675745352bbd22124af29ed05c99851535
  GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 \
    git diff --binary --no-ext-diff --no-textconv --no-color -U3 \
      --src-prefix=a/ --dst-prefix=b/ "$candidate^" "$candidate" > "$work/change.patch"
  python3 -B scripts/repository_workspace.py replay --repo . \
    --commit 29ca2ea186ff34aabf76e0e27c8d163854654d4a --output "$work/replay" \
    --patch "$work/change.patch" \
    --sha256 e807c8a66c63cf6e19dc78475678bfd877dbc80eeae957dca2ea1f92bf956ce2
)
```

退出 `0` 且收到 `switchback.repository-replay.v1`，说明这份 5,263 字节的差异与订阅单补丁一致并能应用。`b29e346` 的直接父提交是 `4682251`，与交付基线 `29ca2ea` 不同。它不满足[现行晋级脚本](../../scripts/repository_candidate.py)要求的直接父子关系。

下节的候选两单要分别核对。[#25](https://github.com/abietic/switchback/commit/a25bc6f87866bc3b2332976a04f0d4ca9da812a0) 的差异与第二单的 3,175 字节和摘要相符。[#26](https://github.com/abietic/switchback/commit/3116b8d11c587254d96d9dec1d933ddbccd950fc) 的差异有 5,253 字节，第一单原补丁只有 5,064 字节，摘要也不同。要独立复测第一单仍需原 Artifact。

## Switchback 候选连续接单与实际回滚

将首轮已验收的回放 CLI 补丁提交为 `b29e346`。从该提交构建 Linux ARM64 Backend 和 Worker，将同一提交的回放 CLI 安装到候选 Worker 镜像中供独立复测。上一版 `1360a13` 在隔离栈中先通过就绪检查，随后停掉原 Backend，由候选接管同一 Web、PostgreSQL 和产物目录。验收期间 schema 均为 `000030`。

| 候选 Task | 冻结补丁 | 独立断网复测 | 回滚后回读 |
| --- | --- | --- | --- |
| `task-edf184dd32b809107cd59bf26871b920`，给 prepare/replay 增加可选的源码树预期摘要 | `a62fe7d6835e471ecf847db18c7c291729179ffce39562cee27832559cea8ec7`，5,064 字节 | 候选 CLI 接收 API 完整摘要，5 个测试通过 | `completed`，revision 5，补丁字节一致 |
| `task-7c43f8d25c0b0ac1fe93f74d52b0871f`，在账号限额窗口展示剩余百分比 | `24f510f8455e7ee800ad5a9a56e0202f7f27de678bc7a60ccabe9dcfab8d1aca`，3,175 字节 | 候选 CLI 接收 API 完整摘要，4 个测试通过，覆盖使用率 0% 与 100% | `completed`，revision 5，补丁字节一致 |

首单经摘要审阅、Accept 后，正式关闭命令回收首个 Worker、账号进程和 runtime 临时卷。引擎容量预留和用户连续性槽位均从 1 降到 0。数据库记录的首次清理时间为北京时间 12:43:06.483745，第二单创建于 12:43:07.629665。第二单取得不同的 Session、Run、原生 Turn 和 Artifact ID，两单的账号进程使用同一个用户卷。第二单验收并关闭后，两项占用再次归零。

北京时间 12:45:47 完成回滚并回读。候选 Backend 已停止，原先保留的上一版 Backend 容器按原镜像、配置和源码快照启动。旧版 Web API 返回两张原 Task 并能下载原 Artifact。比对回滚前后 Task revision、Artifact 归属、长度、SHA-256 和完整字节均一致。PostgreSQL 容器、数据库系统标识与数据目录保持一致。隔离栈保留旧版 Backend、Web 和数据库供继续回看。两张新单的业务改动以已验收补丁归档。

## YHC 作为编码执行器

从 [YHC #346 合并版](https://github.com/abietic/yhc/commit/c243234abc7340fb2b13f29ac526f864d0995135) 可以核对 `internal/buildinfo`。以 `4b643f49` 为起点，在临时副本中将 `buildinfo.go` 和 `buildinfo_test.go` 的改动按依赖替换、CGO JSON 字段、CGO 文本输出依次应用。每一步先用 `git diff --binary` 取差异，再暂存这两个文件。三份差异的摘要分别与订阅单、下表首单和第二单相符。

下表的 `18f76a95`、`6c2f0d22`、`92e13aae` 是当时的中间版本，默认克隆和该 PR 中都没有找到。匹配两份文件的改动无法验证当时的完整源码树。下文的二进制、测试数量和 Task 结果来自当时的验收记录。

旧版 YHC 在 Switchback 的正式 Task 中修改了自己的候选源码。从验收后的提交构建的新版 YHC 接下第二单，完成了第二个补丁。两单使用 `deepseek-yhc-coding-v1` 和 `deepseek-v4-pro`。Switchback 通过 ACP 驱动 YHC，模型代理经宿主网络访问 DeepSeek。两单共用专用 Linux Engine，各自使用独立的服务栈、数据库和 Session。

| 正式 Task | 执行器 → 待编辑提交 | 已验收改动 | 纳入候选的提交 |
| --- | --- | --- | --- |
| `task-7d133dcc531d47a441de6fbd0aa05d80` | `fe4e77ed` → `18f76a95` | `yhc version --output-format json` 按 Go 编译设置报告 `cgo_enabled`，未知时省略。候选起点已包含前一轮验收的依赖版本补丁 `ae60d7b20b71` | `6c2f0d22` |
| `task-0bb852fd681a3e1c0e6e31758bbd2179` | `6c2f0d22` → `6c2f0d22` | 交互命令 `/version` 在平台行下方展示已知 CGO 状态，常规 CLI 短输出保持兼容 | `92e13aae` |

**执行器交接。** 首单容器内运行的 YHC 进程的 SHA-256 为 `8a39a0d60483ceda22dd1f813adcdeba617de1e1ff8a27c2939a8053ff8bcbe3`。从干净提交 `6c2f0d22` 构建的 Linux ARM64 二进制输出该提交号和 `cgo_enabled=false`。第二单在 Worker 运行期间读取 `/proc/22/exe`，其 SHA-256 与新构建产物一致，均为 `2c232ebb26265edcc6891d532ad4b1e68b454af7a5be64ec7a113597d387b302`。

**补丁与 Task 验收。** 两个冻结补丁分别从对应基线在断网、非特权的容器内重放，通过包测试和独立行为测试，再按摘要正式验收。两张 Task 均为 `completed`，revision 5。关闭 Session 后，通过 Web API 回读两张 Task 并重新下载补丁。回读内容和候选提交的 Git 差异均与验收补丁逐字节一致。

| 补丁 | 大小 | SHA-256 |
| --- | ---: | --- |
| 首单 | 4,006 字节 | `d01d4d2754f85638c56a6d233e9dd239f80319e93e5b2d24f97346dd80567972` |
| 第二单 | 3,230 字节 | `67d6bcfb1b450cdf32943e7313a2f9daa76ba4833a78761be9a4557ff43c0122` |

**中断与回收。** 首次尝试 `task-8edb549d0929b1a28cafb6c51a583b76` 在完成 6 次编辑后遇到 WorkerControl 队列已满，最终归档为 `cancelled`，revision 4，正式补丁数为 0。Switchback 提交 `f69be6f` 合并同一消息内兼容的文本片段，并保留逐帧 ACP 轨迹。经授权重派后，两张成功单各用了 5 次模型请求，连同中断尝试的 11 次，共 21 次。提交 `5644238` 修复了 YHC 编码 Session 关闭后仍占用容量的问题。首单重放原 Close 命令后、第二单正常关闭后，容量预留均为零。临时模型凭据和两单的付费代理已回收。

**仓库验证。** `6c2f0d22` 和 `92e13aae` 的本地提交级验证均达到 `evidence_ready`，包含构建、格式、lint、边界检查和测试。首单提交的测试报告记录 11,440 项，第二单提交记录 11,448 项，分别跳过 27 和 27 项，两份报告均为零失败、零错误。
