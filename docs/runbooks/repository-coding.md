# 固定仓库提交的编码任务

先选择一个独立本地部署，使用独立的 PostgreSQL、数据根和 Engine 资源。部署支持一个固定源快照。工具只需本地 Git 对象和 Python 3.10+，可以从有未提交改动的 checkout 准备已提交版本。在部署 Backend 的机器上运行下列命令，或把输出目录原样传到 Docker Engine 的 bind source 所在机器，保留文件模式。

```sh
base=$(git -C "$TARGET_REPO" rev-parse --verify 'HEAD^{commit}')
python3 scripts/repository_workspace.py prepare --repo "$TARGET_REPO" --commit "$base" --output "$RUN_DIR/base"
export SWITCHBACK_REPOSITORY_BUNDLE="$RUN_DIR/base"
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml -f deploy/local/compose.repository.yaml config --quiet
```

按该独立部署的启动流程同时加载两份 Compose 文件。Backend 从只读快照读取 commit 和树摘要，Web 创建选项中的 workspace revision 应为 `git-<完整 SHA>`。若历史任务仍在运行，保留其原部署和快照。普通文件与可执行文件按 Git blob 原样导出；M1 遇到符号链接和子模块会说明原因并停止。

创建手动验收任务，明确改动范围、目标包、期望行为与测试命令。从 Worker 交付页下载冻结 patch，记录同一 Task、Run、Artifact 的 ID 与服务端 SHA-256。用同一固定提交重放：

```sh
python3 scripts/repository_workspace.py replay --repo "$TARGET_REPO" --commit "$base" \
  --patch "$DOWNLOADED_PATCH" --sha256 "${ARTIFACT_SHA256#sha256:}" --output "$RUN_DIR/replay"
```

在隔离的匹配工具链中将 `$RUN_DIR/replay/source` 作为项目根，执行该任务约定的测试。保存实际命令、退出码、镜像摘要及复测输出，验收人读过 diff 后在 Web Accept。每次 prepare/replay 都要求新的输出目录，失败时回收本次目录。运行人员负责回收该部署的临时资源。

### 用固定上游检查两种真实仓库

在空闲、启用了 XFS project quota 的独立 Linux Engine 上执行。以下入口经过 Web 同源 API 创建和接受 Task，调用正式 Codex ACP、冻结补丁，在新容器重放并复测。模型响应由测试程序提供。Worker 镜像应使用正式 Codex ACP 1.1.2 和对应 Go 工具链。部署可用 `images/worker/Dockerfile.toolchain` 在受信任 Worker 基础镜像上替换 Go。两个输入镜像使用同架构的固定镜像身份。

```sh
sudo python3 -B test/acceptance/repositorycoding/run.py \
  --target "$TARGET" --snapshot "$RUN_DIR/base" --output-parent "$RUN_DIR" \
  --engine-id "$ENGINE_ID" --backend-image "$BACKEND_IMAGE" --web-image "$WEB_IMAGE" \
  --worker-image "$WORKER_IMAGE" --postgres-image "$POSTGRES_IMAGE"
```

`TARGET` 取 `switchback` 或 `yhc`。运行目录中的 `summary.json` 和 `delivery.patch` 供核对。测试使用原有受管清理流程回收容器、临时卷和网络。实际模型交付须另存使用的账号通道、真实 Turn、工具结果和独立测试证据。

个人订阅部署、两单命令和按摘要验收的流程见[Codex 订阅运行手册](codex-subscription.md)。
