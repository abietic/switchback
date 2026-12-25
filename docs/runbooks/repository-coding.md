# 固定仓库提交的编码任务

只想看快照与重放结果时先跑[离线示例](../guides/first-run.md)。下面的流程面向要创建真实 Task 的部署维护者。

## 准备只读快照

在 Switchback 仓库根目录执行。`TARGET_REPO` 指向目标仓库，`RUN_DIR` 指向本次专用的绝对路径，父目录和 `RUN_DIR` 本身已存在，`base` 和 `replay` 子目录必须尚未创建。使用默认 Compose 验证配置前先按[本地配置说明](../guides/local-stack.md#先检查配置)生成 `deploy/local/.env`。示例选择目标仓库的当前提交，确认它就是约定基线后再导出。

先选择一个独立本地部署，使用独立的 PostgreSQL、数据根和 Engine 资源。部署支持一个固定源快照。工具只需本地 Git 对象和 Python 3.10+，可以从有未提交改动的 checkout 准备已提交版本。在部署 Backend 的机器上运行下列命令，或把输出目录原样传到 Docker Engine 的 bind source 所在机器，保留文件模式。

```sh
base=$(git -C "$TARGET_REPO" rev-parse --verify 'HEAD^{commit}')
python3 scripts/repository_workspace.py prepare --repo "$TARGET_REPO" --commit "$base" --output "$RUN_DIR/base"
export SWITCHBACK_REPOSITORY_BUNDLE="$RUN_DIR/base"
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml -f deploy/local/compose.repository.yaml config --quiet
```

按该独立部署的启动流程同时加载两份 Compose 文件。Backend 从只读快照读取 commit 和树摘要，Web 创建选项中的 workspace revision 应为 `git-<完整 SHA>`。若历史任务仍在运行，保留其原部署和快照。普通文件与可执行文件按 Git blob 原样导出；M1 遇到符号链接和子模块会说明原因并停止。

## 重放交付的补丁

创建手动验收任务，明确改动范围、目标包、期望行为与测试命令。从 Worker 交付页下载冻结 patch，`DOWNLOADED_PATCH` 取本地文件路径，`ARTIFACT_SHA256` 取同一 Task、Run 和 Artifact 对应的服务端补丁摘要，可保留 `sha256:` 前缀。下面从最初保存的可信清单读取完整提交和干净树摘要，即使当前 HEAD 已发生变化也仍使用原基线。`--expect-source-sha256` 是可选的额外检查，只接受清单中不带前缀的 `source_sha256`。

```sh
manifest="$RUN_DIR/base/manifest.json"
base=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["commit"])' "$manifest")
source_digest=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["source_sha256"])' "$manifest")
python3 scripts/repository_workspace.py replay --repo "$TARGET_REPO" --commit "$base" \
  --expect-source-sha256 "$source_digest" --patch "$DOWNLOADED_PATCH" \
  --sha256 "$ARTIFACT_SHA256" --output "$RUN_DIR/replay"
```

核对 `replay/manifest.json` 的 `commit`、`source_sha256` 和 `patch_sha256`。若摘要不符，先核实原始回执和下载内容，停止本次验收。成功后在隔离的匹配工具链中将 `$RUN_DIR/replay/source` 作为项目根，执行该任务约定的测试。保存实际命令、退出码、镜像摘要及复测输出，发起人读过 diff 后在 Web [验收并刷新原 Task](../guides/delivery.md)，确认 `completed`。每次 prepare/replay 都要求新的输出目录，失败时回收本次目录。运行人员负责回收该部署的临时资源。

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

同一入口适用于 Switchback 和 YHC。在可信 checkout 中运行，使用从正式 Task 下载的回执与补丁。复测可使用交付或验收回执，晋级须使用同一 Task 的 `completed` 回执。保存 `TARGET_REPO` 对应的 Git 对象和含所需工具、依赖的本地镜像。若 Docker 连接远端 Engine，镜像须已存在于该 Engine。源码通过 stdin 传入断网容器，容器以非特权用户运行。

下例复测 YHC。Switchback 可将 `--` 后的命令换为任务约定的测试，例如 `python3 -B -m unittest discover -s test/acceptance/repositorycoding -p test_repository_workspace.py -v`。测试命令由验收方指定。

```sh
python3 -B scripts/repository_candidate.py retest \
  --repo "$TARGET_REPO" --receipt "$DELIVERY_JSON" --patch "$FROZEN_PATCH" \
  --image "$TEST_IMAGE_ID" --output "$RUN_DIR/retest" \
  -- /usr/local/go/bin/go test -count=1 ./internal/buildinfo
```

核对 `retest/test.log` 和冻结 diff，按补丁摘要在 Task 中验收。将这份补丁单独提交到交付基线之上，记录完整提交号。如果后续需要 rebase，保留原始候选提交供复核，并在新基线上重新执行仓库和 PR 门禁。

```sh
python3 -B scripts/repository_candidate.py promote \
  --repo "$TARGET_REPO" --accepted "$ACCEPTED_JSON" \
  --retest "$RUN_DIR/retest/retest.json" --commit "$CANDIDATE_COMMIT" \
  --output "$RUN_DIR/release"
```

晋级检查 Task、WorkerRun、Artifact、补丁摘要、父提交和完整源码树（含可执行位）。输出的 `release/snapshot/` 可直接作为下单或构建的源码输入，`release/promotion.json` 记录提交、测试命令和测试镜像。用新目录重试失败的复测，原目录保留测试日志。两个命令均不触发模型请求。

## 部署、回滚并回读历史

对于 Switchback 的专用隔离部署，按[候选部署运行手册](codex-subscription.md)准备旧版快照、只读对象库及按提交构建的镜像，将上述 `release/snapshot/` 复制为新部署的 `$PAIR_ROOT/candidate/`。在 Engine 上用 `start --promotion` 交叉核对源码摘要和镜像提交。维护期间保持该专用部署停止接收新单。

```sh
pair() { sudo python3 -B test/acceptance/repositorycoding/candidate_pair.py "$@" --root "$PAIR_ROOT"; }
pair start --promotion "$RUN_DIR/release/promotion.json"
# 如需执行两张真实订阅单，使用候选部署运行手册中的 first、close-first、second、close-second。
pair rollback > "$RUN_DIR/rollback.json"
pair history > "$RUN_DIR/history.json"
```

`rollback` 在两单验收并关闭后切回原容器，复核同一数据库、Task revision、补丁归属及原始字节。已演练过的部署可用 `pair promote` 再次启用原先保留的候选，然后重复 `rollback` 和 `history`，全程无需重新派单。传入 `--promotion` 可按晋级记录核对候选。

若在两单完成前就需要恢复，关闭仍占用容量的 Session 后执行 `pair restore-previous`。它恢复旧版，并回读已记录为完成的 Task。这个恢复命令与两单连续接单的验收记录分别保存。YHC 的候选快照用于构建新的 Worker 执行器，切换 Backend 的命令仅用于上述 Switchback 隔离部署。
