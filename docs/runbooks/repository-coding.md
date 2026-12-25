# 固定仓库提交的编码任务

已拿到补丁，直接[按原提交重放](#重放交付的补丁)。需要把测试结果绑定到新提交，再做[候选晋级](#复测冻结补丁并晋级候选)。手头没有交付物时，用[离线示例](../guides/first-run.md)演练。

## 准备只读快照

在 Switchback 仓库根目录运行。需要 Git 和 Python 3.10+。先按[本地配置说明](../guides/local-stack.md#先检查配置)生成用于独立部署的 `deploy/local/.env`。下列命令只准备快照并检查 Compose 配置。

| 变量 | 如何取值 |
| --- | --- |
| `TARGET_REPO` | 目标 Git 仓库的本地路径。例子选它当前的 `HEAD`，请先确认这个提交就是交付基线 |
| `RUN_DIR` | 本轮专用的绝对路径。该目录已存在，`base` 和 `replay` 子目录尚不存在 |

```sh
(
  : "${TARGET_REPO:?set the target repository}" "${RUN_DIR:?set the run directory}"
  base=$(git -C "$TARGET_REPO" rev-parse --verify 'HEAD^{commit}') &&
  python3 scripts/repository_workspace.py prepare --repo "$TARGET_REPO" --commit "$base" --output "$RUN_DIR/base" &&
  SWITCHBACK_REPOSITORY_BUNDLE="$RUN_DIR/base" \
    docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml -f deploy/local/compose.repository.yaml config --quiet
)
```

`prepare` 从 Git 对象导出文件，忽略工作区未提交的改动。常规文件和可执行文件保留 Git 权限，遇到符号链接或子模块时拒绝导出。若 Engine 在另一台机器，连目录和文件模式一起传输 `base`，在 Engine 上指定实际挂载源。

**先看整段退出码。** 导出失败会跳过 Compose。遇到 `File exists` 时保留原件，换新的 `RUN_DIR`。即便旧目录能通过 Compose 检查，也不能用它代表刚选的提交。若只收到快照回执，仍要确认 Compose 解析是否成功。

上面设置的 `SWITCHBACK_REPOSITORY_BUNDLE` 只用于该次检查。部署时也要指定同一快照绝对路径和两份 Compose 文件，独立使用数据库、数据根和 Engine 资源。旧任务仍在用的部署保留原快照。

**提交前核对版本。** 在浏览器开发者工具中查看「创建任务」发出的 `GET /api/v1/tasks/create-options`。对照响应的 `workspace_revision_id` 和 `base/manifest.json`，期望值是 `git-` 加清单中的完整 `commit`。表单不会显示这个字段。若不一致，先查[快照装载](../../internal/localproduct/repository_snapshot.go)和[服务端选项](../../internal/gateway/adapter/postgres/commands.go)，不要提交。

## 重放交付的补丁

从 Worker 详情下载要验收的冻结补丁。`DOWNLOADED_PATCH` 填文件路径，`ARTIFACT_SHA256` 取同一 Task、WorkerRun 和 Artifact 的服务端摘要。保留上一步的 `TARGET_REPO`、`RUN_DIR` 和可信的 `base/manifest.json`。分支前进后仍然从原清单取基线。

```sh
(
  : "${TARGET_REPO:?set the target repository}" "${RUN_DIR:?set the run directory}"
  : "${DOWNLOADED_PATCH:?set the patch path}" "${ARTIFACT_SHA256:?use the server receipt}"
  manifest="$RUN_DIR/base/manifest.json"
  base=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["commit"])' "$manifest") &&
  source_digest=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["source_sha256"])' "$manifest") &&
  python3 scripts/repository_workspace.py replay --repo "$TARGET_REPO" --commit "$base" \
    --expect-source-sha256 "$source_digest" --patch "$DOWNLOADED_PATCH" \
    --sha256 "$ARTIFACT_SHA256" --output "$RUN_DIR/replay"
)
```

退出码非零时停止验收。原有的 `replay/manifest.json` 不能证明本次成功。退出码为 `0` 时核对[本次重放回执](../guides/first-run.md#怎样判断结果)和 `replay/manifest.json`。`commit` 和 `source_sha256` 应与原清单一致，`patch_sha256` 对应服务端回执。两种摘要[允许的前缀不同](../guides/first-run.md#三种值分别从哪里来)。

再把 `$RUN_DIR/replay/source` 作为项目根，在隔离的匹配工具链中运行约定的测试，保留命令、退出码、镜像摘要和输出。由发起人阅读 diff，按[交付版本](../guides/delivery.md#验收或返工)决定验收或返工。重试时使用新的输出目录。

## 用固定上游检查两种真实仓库

在空闲、启用了 XFS project quota 的独立 Linux Engine 上执行。以下入口经过 Web 同源 API 创建和接受 Task，调用正式 Codex ACP、冻结补丁，在新容器重放并复测。模型响应由测试程序提供。Worker 镜像应使用正式 Codex ACP 1.1.2 和对应 Go 工具链。部署可用 `images/worker/Dockerfile.toolchain` 在受信任 Worker 基础镜像上替换 Go。两个输入镜像使用同架构的固定镜像身份。

```sh
sudo python3 -B test/acceptance/repositorycoding/run.py \
  --target "$TARGET" --snapshot "$RUN_DIR/base" --output-parent "$RUN_DIR" \
  --engine-id "$ENGINE_ID" --backend-image "$BACKEND_IMAGE" --web-image "$WEB_IMAGE" \
  --worker-image "$WORKER_IMAGE" --postgres-image "$POSTGRES_IMAGE"
```

`TARGET` 取 `switchback` 或 `yhc`。运行目录中的 `summary.json` 和 `delivery.patch` 供核对。测试使用原有受管清理流程回收容器、临时卷和网络。实际模型交付须另存使用的账号通道、真实 Turn、工具结果和独立测试证据。

个人订阅部署、两单命令和按摘要验收的流程见[Codex 订阅运行手册](codex-subscription.md)。

## 复测冻结补丁并晋级候选

使用[候选脚本](../../scripts/repository_candidate.py)可以把复测结果绑定到校验过的源码树。下面的回执来自[订阅验收程序](../../test/acceptance/repositorycoding/subscription.py)或[候选部署程序](../../test/acceptance/repositorycoding/candidate_pair.py)。单有下载的 patch 和一张截图不足以晋级。

| 变量 | 文件或值 |
| --- | --- |
| `DELIVERY_JSON` | 本次 `review.json` 或同一单的验收回执。要能读取 `base`、`task`、`worker_run`、`artifact`、`patch_sha256` 或兼容的 `sha256` 摘要 |
| `FROZEN_PATCH` | 对应的 `delivery.patch`，保持下载字节不变 |
| `TEST_IMAGE_ID` | 执行测试的 Engine 已有的完整 `sha256:…` 镜像 ID。复测容器禁网，需提前准备工具与依赖 |
| `ACCEPTED_JSON` | 订阅单的 `summary.json` 或候选单的 `accepted.json`，同一交付且 `state=completed` |
| `CANDIDATE_COMMIT` | 只提交了该补丁的新提交完整 ID。唯一父提交必须是交付基线 |

在可信 checkout 运行。下例复测 YHC，`--` 后是验收方指定的测试命令。复测 Switchback 仓库导出功能可换成 `python3 -B -m unittest discover -s test/acceptance/repositorycoding -p test_repository_workspace.py -v`。

```sh
python3 -B scripts/repository_candidate.py retest \
  --repo "$TARGET_REPO" --receipt "$DELIVERY_JSON" --patch "$FROZEN_PATCH" \
  --image "$TEST_IMAGE_ID" --output "$RUN_DIR/retest" \
  -- /usr/local/go/bin/go test -count=1 ./internal/buildinfo
```

核对 `retest/test.log` 和冻结 diff，通过后再验收。注意两个同名字段指向不同文件树。

| `source_sha256` 在哪里 | 计算对象 | 与什么比较 |
| --- | --- | --- |
| `replay/manifest.json` | 应用补丁前的干净基线 | `base/manifest.json` |
| `retest/retest.json` | 应用补丁后、交给断网容器复测的文件树 | 候选提交导出的 `release/snapshot/manifest.json` |

保留接受后的回执，再将该补丁单独提交到交付基线上。候选随后需要 rebase 时保留原始提交，在新基线上重新验证。

```sh
python3 -B scripts/repository_candidate.py promote \
  --repo "$TARGET_REPO" --accepted "$ACCEPTED_JSON" \
  --retest "$RUN_DIR/retest/retest.json" --commit "$CANDIDATE_COMMIT" \
  --output "$RUN_DIR/release"
```

晋级检查 Task、WorkerRun、Artifact、补丁摘要、父提交和完整源码树（含可执行位）。输出的 `release/snapshot/` 可直接作为下单或构建的源码输入，`release/promotion.json` 记录提交、测试命令和测试镜像。用新目录重试失败的复测，原目录保留测试日志。两个命令均不触发模型请求。

## 部署、回滚并回读历史

仅适用于 Switchback 专用隔离部署。把 `release/snapshot/` 作为 `$PAIR_ROOT/candidate/`，保留同一次生成的 `release/promotion.json`。用[候选部署与回滚流程](codex-subscription.md#在同一部署验收候选并回滚)交叉校验快照、镜像与晋级记录。YHC 候选用于构建执行器，不切换 Switchback Backend。

回滚后要能按原 Task 与 revision 读到 `completed`，按原 Artifact 下载到相同字节，并核对 Session 和 Run 归属。两单尚未完成时走该流程里的 `restore-previous`，单独记录已完成的部分。
