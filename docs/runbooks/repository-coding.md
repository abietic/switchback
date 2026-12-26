# 固定仓库提交的编码任务

已拿到补丁，直接[按原提交重放](#重放交付的补丁)。需要把测试结果绑定到新提交，再做[候选晋级](#复测冻结补丁并晋级候选)。手头没有交付物时，用[离线示例](../guides/first-run.md)演练。

## 准备只读快照

在 Switchback 仓库根目录设置下面两个变量，按用途**只选一段**。两段都会新建 `$RUN_DIR/base`，已有目录不会被覆盖。执行后立即用 `echo "$?"` 查看整段退出码。

| 变量 | 如何取值 |
| --- | --- |
| `TARGET_REPO` | 目标 Git 仓库的本地路径。以当前仓库为例，运行 `TARGET_REPO="$PWD"`，先确认其 `HEAD` 是交付基线 |
| `RUN_DIR` | 运行 `RUN_DIR=$(mktemp -d "$HOME/.switchback-run.XXXXXX")`，用 `echo "$RUN_DIR"` 记下本轮目录。保留它供启动和重放使用 |

**只导出源码**　有 Git 和 Python 3.10+ 就能运行，无需配置密钥或 Docker。退出码为 `0` 后，核对输出里的 `commit` 和 `source_sha256` 与 `$RUN_DIR/base/manifest.json` 一致。

```sh
(
  : "${TARGET_REPO:?set the target repository}" "${RUN_DIR:?set the run directory}"
  base=$(git -C "$TARGET_REPO" rev-parse --verify 'HEAD^{commit}') &&
  python3 scripts/repository_workspace.py prepare --repo "$TARGET_REPO" --commit "$base" --output "$RUN_DIR/base"
)
```

**导出并检查部署配置**　另需按[本地配置说明](../guides/local-stack.md#先检查配置)准备 Compose 和 `deploy/local/.env`。此时可以先用空密钥文件。

```sh
(
  : "${TARGET_REPO:?set the target repository}" "${RUN_DIR:?set the run directory}"
  base=$(git -C "$TARGET_REPO" rev-parse --verify 'HEAD^{commit}') &&
  python3 scripts/repository_workspace.py prepare --repo "$TARGET_REPO" --commit "$base" --output "$RUN_DIR/base" &&
  SWITCHBACK_REPOSITORY_BUNDLE="${RUN_DIR:?set the run directory}/base" \
    docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml -f deploy/local/compose.repository.yaml config --quiet
)
```

`prepare` 从 Git 对象导出文件，忽略工作区未提交的改动。保留 Git 可执行位，遇到符号链接或子模块时拒绝导出。若 Engine 在另一台机器，连目录和文件模式一起传输 `base`，在 Engine 上指定实际挂载源。

Worker 收到的源码没有 `.git`。写 Goal 时指定文件、测试命令和预期结果。要求最终答复写明实际改动、验证结果和未完成项，补丁由平台冻结，无需在报告里手写 diff。不要要求 Worker 提交或用 `git status` 证明修改范围，也别假定镜像有 `apply_patch` 命令。

- 导出失败会跳过 Compose。遇到 `File exists` 时保留原件，换新的 `RUN_DIR`。
- 导出成功但 Compose 失败时，沿用原 `RUN_DIR`。核对 `$RUN_DIR/base/manifest.json` 的 `commit` 和 `source_sha256` 与本次回执一致，再修正配置，单独重试最后两行（路径赋值和 `docker compose`）。配置通过无法证明挂载的是本次提交。

## 启动和停止快照栈

下面用于 Kimi Code 和 DeepSeek 直连。订阅部署走[专用流程](codex-subscription.md#正式-task-部署)。已有任务的部署保留原快照。另用空闲 Engine、独立数据库和数据根，先完成[密钥检查](../guides/local-stack.md#检查实际文件)，核对[端口与镜像](../guides/local-stack.md#启动默认栈)。

在 Switchback 根目录沿用上面的 `RUN_DIR`。前面的临时变量只用于解析配置，这里重新指定同一个目录。启动和停止都加载 `compose.yaml` 与 `compose.repository.yaml`。普通 `make local-up` 只适用于测试仓库。

```sh
export SWITCHBACK_REPOSITORY_BUNDLE="${RUN_DIR:?set the run directory}/base"
make local-repository-up &&
  docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml \
    -f deploy/local/compose.repository.yaml ps -a
```

启动前检查只读挂载、`manifest.json` 和 `source/`。Backend 启动时还要[核对清单和源码摘要](../../internal/localproduct/repository_snapshot.go)。等[三个健康请求](../guides/local-stack.md#启动默认栈)都返回 `200`，再[创建任务](../guides/delivery.md#创建任务)。

**提交前核对版本。** 重新打开「创建任务」，「工作区版本」应为 `git-` 加 `base/manifest.json` 中完整的 `commit`。看到 `workspace-revision-local-v1` 或其他提交时先停下。查同一工作台的 `GET /api/v1/tasks/create-options` 返回的 [`workspace_revision_id`](../../internal/gateway/adapter/postgres/commands.go)，再核对启动目录和挂载。

收尾时先[核对归属并关闭空闲会话](../guides/local-stack.md#停止自己启动的默认栈)。恢复原目录、Engine、`COMPOSE_PROJECT_NAME` 和快照路径。**停止命令按项目找服务**，只恢复路径可能误停默认项目。先用上面的 `ps -a` 核对，再运行 `make local-repository-down` 并回查。命名卷、宿主目录和镜像仍会保留。

## 重放交付的补丁

从原 Task 进入 Worker 详情，在「Diff」选择交付版本。展开「产物溯源」核对 WorkerRun 和 Turn，把 `checksum` 填入 `ARTIFACT_SHA256`。「下载产物」链接中的 `/api/v1/artifacts/<id>/content` 给出 Artifact ID。摘要显示不全时，核对同一版本 `GET /api/v1/views/artifact_detail/<id>` 返回的 `data.checksum`。下载该版冻结补丁，路径填入 `DOWNLOADED_PATCH`。

在 Switchback 根目录运行。沿用[准备快照](#准备只读快照)时的 `TARGET_REPO`、`RUN_DIR` 和可信的 `base/manifest.json`。缺原清单时先找交付方补齐，不能用当前分支的 `HEAD` 重建基线。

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

用 `git diff --no-index -- "$RUN_DIR/base/source" "$RUN_DIR/replay/source"` 检查改动范围。退出码 `1` 表示有差异，`0` 表示相同，其他值要排查。文件的组写权限会受重放时的 `umask` 影响，Git 只比较可执行位。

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
