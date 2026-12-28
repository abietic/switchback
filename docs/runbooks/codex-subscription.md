# Codex 订阅连接与故障验收

在已有多用户部署中，优先从[用户连接页](#用户自助连接-codex)操作本人的订阅。部署维护者可按[单用户 Task 配置](#正式-task-部署)或[多用户认证配置](#同一个-backend-的两名订阅用户)选择入口。演练故障使用[隔离的测试账号](#一条命令复验三种订阅故障)。

## 管理单用户账号卷

在部署选定的 Docker Engine 上管理自己的 Codex 登录。正式镜像内的 Codex 固定为 0.144.1。管理容器只挂本用户专用的 named volume，按 tenant、actor 和 harness 区分。关闭管理容器会保留该卷。控制面私有目录的权限为 0700，原生进程继承独立 HOME、CODEX_HOME 和固定 PATH。并发登录、登出和状态操作共用排他锁。设备码只在交互终端显示，Docker 日志驱动关闭。

`--image` 接受完整、已在 Engine 上受信任的镜像 ID。默认使用本地部署的 `tenant-local`、`user-local`。操作员可为另一个独立部署使用其服务端配置的 tenant 和 actor。账号命令有本机 Docker 管理权限，不能直接包装为接受客户端身份或镜像参数的 HTTP 接口。退出仅处理该连接。维护方保管账号卷，清理验收栈时保留它。

`ENGINE_ID` 取部署的 Engine ID，`TRUSTED_WORKER_IMAGE_ID` 取本次核准的 Worker 镜像 ID。先查状态，管理脚本会创建或复用账号卷。

```sh
python3 -B scripts/codex_account_container.py status --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
```

需要连接时运行以下命令。本人完成设备授权，随后再查状态或额度。不要分享设备码。

```sh
python3 -B scripts/codex_account_container.py connect --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
```

```sh
python3 -B scripts/codex_account_container.py limits --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
```

仅在决定退出这份连接后执行断开命令。它会影响后续任务。

```sh
python3 -B scripts/codex_account_container.py disconnect --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
```

### 已验的原生执行路径

控制容器通过 stdio 使用 `codex app-server`。另一个容器只运行 `codex exec-server`，监听共享网络命名空间的 loopback。两个容器有独立的 PID 和 mount 命名空间。控制容器调用 `environment/add` 后用唯一的远程环境启动 Thread，`turn/start` 期间由模型响应驱动的 `exec_command` 和 `apply_patch` 均只改动 Worker 文件。该合同测试使用无外网、无账号的固定 Responses 上游：

```sh
python3 -B test/acceptance/repositorycoding/native_environment.py --worker-image "$TRUSTED_WORKER_IMAGE_ID"
```

在固定版本上，直接调用 `thread/shellCommand` 对该远程线程返回 `shell is unavailable in this session`。产品适配器只应通过正常 Turn 派发模型工作。不能接受客户端提交的 exec-server URL、网络命名空间或自选原生 JSON-RPC 方法。

同一合同还会终止控制侧 app-server，启动新进程，重新注册环境，按原 thread ID 恢复并在原 Worker 再执行一次命令。恢复时显式重发服务端选定的 sandbox 和 approval 策略，每次 `turn/start` 都绑定原执行环境。测试对照 Worker 与控制容器的真实文件确认落点。下一 Turn 收到 `turn/started` 后按 exact thread ID 和 turn ID 中断，并等待 `interrupted` 终态。整套测试的上游只返回固定响应。

### 正式 Task 部署

在固定 tenant、actor 的独立 Linux Docker Engine 上启用 `codex-native-subscription-v1`。Backend 用服务端身份选择账号卷，Worker 内的非特权工具只接触 WorkingCopy。每个 runtime generation 都有独立的控制 socket。账号进程与 Worker 共用网络命名空间，OpenAI 请求经 Docker 网桥、Linux Engine 和宿主已有的网络出口发送。Docker Socket 仅挂给 Backend。两个真实任务均已通过这条出口读取账号状态并完成模型调用。

#### 启动前与建单前预检

维护者先明确选择目标和发布包，不让预检读取默认 Docker context。`TARGET.json` 固定 `target_id`、`engine_id`、`docker_context` 与 `engine_kind`（`linux` 或 `colima`）；Colima 目标还要固定 `colima_profile`。`RELEASE.json` 使用 `switchback.subscription-workbench-release.v1`，包含相同 `target_id`，并为 `backend`、`worker`、`web` 分别记录可信的完整 `sha256:` 镜像 ID 和 `revision`。CLI 从 `RELEASE_ROOT/migrations/` 的六位迁移文件名推导目标版本，不接受手填迁移通过标志。

观测器是维护方审核的宿主侧只读程序。CLI 每阶段先以 `--scope connection` 调用它，只允许读取显式 context、Colima VM 和 Engine 身份及专用 Engine 准入证据。精确身份通过后，CLI 才以 `--scope evidence` 再调用一次，读取完整资源身份、实时状态与发布证据；建单前第二次调用还读取迁移 ledger 和三项服务 readiness。两次调用都会追加 `--phase`、`--target`、`--release`，观测器向 stdout 写对应 scope 的 `switchback.subscription-workbench-observation.v1` JSON。连接 scope 不得预查容器、容量或业务库；观测器不得切换 context、预留容量、启停或清理容器、迁移数据库、建单或读取账号凭据。

`--observer` 必须放在主 CLI 参数末尾，其后的内容原样作为参数数组执行，不经过 shell。可以只给可执行文件，也可以像下面这样附带 `--read-only`。请在同一个 Bash 会话中运行两段命令，第二段会复用第一段定义的 `OBSERVER` 数组。

```bash
OBSERVER=(/opt/switchback-ops/bin/observe-subscription-workbench --read-only)
./scripts/subscription-workbench-preflight before-start \
  --target "$TARGET.json" --release-root "$RELEASE_ROOT" --release "$RELEASE.json" \
  --observer "${OBSERVER[@]}"
```

工作台正式启动并稳定后，用同一目标、发布信息和观测器重新采样。只有本阶段所有必要项都是 `PASS` 才返回 0；`BLOCKED` 和证据不足的 `UNKNOWN` 都返回 2。

```bash
./scripts/subscription-workbench-preflight before-create \
  --target "$TARGET.json" --release-root "$RELEASE_ROOT" --release "$RELEASE.json" \
  --observer "${OBSERVER[@]}"
```

第一屏的每一行都有 `actual`、`expected` 和 `next`。无效目标在调用观测器前拒绝。连接身份未证实时不会发起 evidence 调用，后续项显示 `SKIPPED`；不能因为 Colima VM 是 `Running`、socket 可用或默认 context 可连就放行。`occupancy.history` 只说明历史可读；`occupancy.live` 另按完整目标归属和明确允许的实时状态检查 Worker、账号 holder、账号卷和容量预留。专用 Engine 上其他目标仍运行的服务或 holder 同样阻塞。缺状态、未知状态、缺归属以及矛盾证据均为非零。已退出、PID 为零、`restart=no` 且无残留的旧记录可以保留。建单前本目标运行中的 Backend、Web 和 PostgreSQL 是正常服务，但三项必须都在 live 观测中出现；仅声称 readiness 正常而 live 为空不能放行。

例如启动命令超时但 Colima VM 已运行时会停止在连接身份，退出 2：

```text
PASS    connection.colima: actual=profile=dedicated, VM=Running; expected=selected profile running; next=none
UNKNOWN connection.engine: actual=Engine query timed out, VM Running; expected=responsive Engine with exact identity; next=wait for Engine initialization and rerun
SKIPPED occupancy.live: actual=connection identity is not established; expected=verified connection identity; next=fix the first blocking step and rerun
RESULT  BLOCKED
```

等待该专用 Engine 完成初始化后重新执行原命令；不要改用默认 context。若数据库已经是发布包版本，而输出为 `BLOCKED release.launcher`，过期的是启动器声明，应更新发布包的启动器信息后重新采样，不能回退数据库。若 `release.image.worker` 和 `database.version` 分别阻塞，则分别换成发布清单中的可信 Worker 镜像、按正式流程完成迁移，再执行 `before-create`。预检不会做这些恢复动作，也不替代 Engine 专用准入、迁移/快照检查和正式 Task 准入。

#### 在宿主启动器中启用有限恢复

有独立 Engine 和单任务数据库的维护者可以在受信的 Python 启动器里调用 [workbench_recovery](../../scripts/workbench_recovery/__init__.py)。只读 CLI 不调用这个模块。没有单独的部署和建单授权时，只做上面的诊断。模块不能替你取得 Engine 锁、验证发布来源、执行迁移、建单或关闭会话。

以下片段展示已有启动器的调用顺序。将已审核版本的 `scripts/` 加到宿主导入路径，代码、回调和清单都留在 Worker 之外。传给 `prepare` 的参数见[宿主适配器](../../scripts/workbench_recovery/operator.py)。各阶段在原有 Engine 锁内采样，在同一临界区消费结果。建单前重验原有存储、容量、账号、服务、快照和 Worker 镜像准入。

```python
import workbench_recovery as recovery

target = recovery.migration_set(release_root / "migrations")
initial = recovery.prepare(**host, target=target, own={})
effective = initial["selection"]["release"]
# Use exactly effective["images"] for this new deployment.
# Keep initial unchanged. Re-read the actual services and database before creation.
current = recovery.prepare(**host, target=target, own=service_ids, previous=initial)
recovery.verify_new_stack(
    target=target, staged=recovery.migration_set(staged_migrations),
    versions=applied_versions, ready=services_ready, owned=ownership_verified, tasks=task_count,
)
```

- `host` 固定 Engine ID、账号卷名及其元数据摘要、带时区的历史截止时间、目标提交、架构和受信的发布清单。Docker 回调只访问显式端点，非零退出必须抛错。发布清单每项记录 `revision`、`migrations` 和 `images`。后者以 `backend_image`、`web_image`、`worker_image`、`postgres_image` 保存完整镜像 ID。旧 `launcher` 的 `schema` 和 `images` 只用于报告差异。相同版本号仍会比对每个文件名和内容。Postgres 用独立镜像 ID，不要求上游带应用提交标签。已应用的 ledger 按版本升序逐项核对，不能证明已执行 SQL 的内容。
- 启动器须对所保留的独立部署有完整清单。`retained` 以容器名固定 ID 和镜像，`service_ids` 只含新部署的三个容器名及完整 ID。`exits` 把经过审核的旧 Worker 容器 ID 的 SHA-256 绑定到原始退出时间。两次观测均要求退出、PID 为零、无重启、无账号挂载，已停止的测试服务还要成组齐全。未识别的服务、任何 holder、账号挂载或变化都会阻止启动。
- `read_counts` 在每个已核对的数据库容器内只读返回 Engine 预留数和连续性计数的二元组。`pins={}` 时任何非零值都会阻止启动。仅当其他独立部署有已审计的历史遗留记录，才可按[历史核对规则](../../scripts/workbench_recovery/inventory.py)固定库容器 ID、镜像、记录类型和既有证据摘要。`read_record` 需从同一库重新关联原许可、Task、Session、Run、清理结果及定时命令。不可根据本次读数临时签发例外。原始计数单独报告，不能用来抵扣本库配额。共用数据库、无法证明隔离或仍有待调度工作时停止。

旧库中，启动前就丢失的会话（`lost_before_start`）可能在空闲截止后只剩绝对到期命令排队。若原摘要登记了两条待处理命令，`read_record` 可在读取记录的同一条只读 SQL 中加入 [EXPIRY_EVIDENCE_SQL](../../scripts/workbench_recovery/operator.py) 表达式。仅对此情形把结果作为 `expiry_evidence` 返回。启动器核对两条原命令、租约、截止时间和旧版本，要求空闲命令已执行一次、绝对到期命令仍待处理。其余字段必须匹配原摘要。两次读取的证据摘要记录在 `ledger.timer_receipts`，不一致就停止。缺少证据时保留阻塞，不能重签历史记录或释放旧库配额。

如果另用 Colima 做隔离验证，先在本轮独占的新目录创建权限为 `0700` 的空配置，启动专用 profile 一次。只对已知的初始化超时调用 [await_engine](../../scripts/workbench_recovery/context.py) 等待同一实例。探针须限制单次耗时，核对实例归属、挂载和 SSH 内的 Engine ID，只有仍在初始化时抛出 `Initializing`。身份冲突直接失败。

```python
engine_id = recovery.await_engine(verified_guest_probe, timeout=90)
recovery.private_context(
    profile=lab_profile, config=private_config, socket=lab_socket, expected=engine_id,
    guest=verified_guest_probe, forbidden={subscription_engine_id}, repair=True,
)
```

仅缺失时创建一次，随后从独立 socket 和指定 context 回读身份。后续操作指定同一 `--config` 和 `--context`，再检查时省略 `repair=True`。遇到冲突保留现场，禁止覆盖、切换默认 context 或再次启动 VM。

若建单请求断开，从同一个专用库读取全部建单回执及 Task 数量。用 `resolve_creation(key=original_key, workspace_revision=original_revision, receipts=rows, tasks=task_count)` 对账。只有唯一的手动验收任务和对应的 202 回执同时匹配时才恢复引用。核对原绑定后继续观察，无法确认时停止，禁止再次 POST。

可在仓库根目录运行以下离线用例，检查正常路径、错误身份、配置冲突和丢失响应。它们会创建临时 Unix socket，无需登录或启动虚拟机。

```sh
python3 -IB -m unittest discover -s test/acceptance/repositorycoding -p 'test_*workbench*.py'
```

#### 从准备好的发布包部署

先按[本地配置说明](../guides/local-stack.md#先检查配置)核对已有密钥路径。即使订阅覆盖文件移除了挂载，`make local-env` 仍会写入本地文件。按[仓库快照步骤](repository-coding.md#准备只读快照)准备 `RUN_DIR/base`，另备独立数据根和当前分支构建的 Backend 与 Worker 镜像。Engine 须支持经典 overlay2 和 XFS project quota。在 **Engine 所在机器** 执行，`SWITCHBACK_WORKER_IMAGE` 使用完整的可信镜像 ID。对 YHC 选择带仓库所需 Go 版本的镜像。以下 Compose 覆盖使用支持 `!override` 的 Compose 版本。

```sh
make local-env
export SWITCHBACK_FIRST_REPORT_ENGINE_ID="$(docker info --format '{{.ID}}')"
export SWITCHBACK_ENGINE_CAPACITY_DIR="$(docker info --format '{{.DockerRootDir}}')/.switchback-capacity"
sudo install -d -m 0555 -o root -g root "$SWITCHBACK_ENGINE_CAPACITY_DIR"
export SWITCHBACK_REPOSITORY_BUNDLE="$RUN_DIR/base"
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml \
  -f deploy/local/compose.repository.yaml -f deploy/local/compose.codex-subscription.yaml config --quiet
```

用同一组 Compose 文件执行 `up -d switchback-web` 启动独立部署。使用预构建 Backend 时设置 `SWITCHBACK_SUBSCRIPTION_BACKEND_IMAGE`。订阅覆盖配置停用模型代理助手并移除 Backend 的 API key 挂载。Web 的创建选项应显示 `Codex · Personal subscription`。一个账号同一时间执行一个原生 Turn。完成手动验收后，通过 Worker 页关闭已结束工作的 Session。Docker 确认回收其账号进程、执行容器和临时卷后，释放本部署的容量预留。账号卷可由下一 Session 继续使用。

### 复跑两张真实编码单

**先核对题目和快照。** [订阅程序](../../test/acceptance/repositorycoding/subscription.py) 要求 Switchback 修复 `--sha256` 前缀兼容，要求 YHC 修复 `debug.Module.Replace` 版本显示。当前 [Switchback 脚本](../../scripts/repository_workspace.py) 已支持该前缀。复现旧结果要选[当时的基线](../status/repository-coding-2026-12-03.md#个人-codex-订阅的两单正式验收)。目标已实现时不要为复现同一问题提交新单。

在完成账号连接的专用 Engine 上，分别准备 Switchback 和 YHC 的 Git 快照。每次运行都会实际使用个人订阅。YHC 的独立复测需要本地 Go module proxy 目录，包含构建 `./cmd/yhc` 的全部依赖。

```sh
sudo python3 -B test/acceptance/repositorycoding/subscription.py \
  --target switchback --snapshot "$SWITCHBACK_SNAPSHOT" --output-parent "$RUN_DIR" \
  --engine-id "$ENGINE_ID" --backend-image "$BACKEND_IMAGE" --web-image "$WEB_IMAGE" \
  --worker-image "$WORKER_IMAGE" --postgres-image "$POSTGRES_IMAGE"
```

YHC 使用 `--target yhc --snapshot "$YHC_SNAPSHOT" --worker-image "$YHC_WORKER_IMAGE" --module-proxy "$MODULE_PROXY"` 替换对应参数。每单从 Web 发出 Task，在无网络的新容器中从原提交重放冻结补丁并复测。看到 `Review ready` 后，在另一个终端检查该运行目录中的 `delivery.patch` 和 `review.json`。将审核过的 `sha256:<64位摘要>` 单行写入同一目录的 `reviewed.sha256` 后，程序以原 Task revision 提交 Accept，并把 `completed` 回读写入 `summary.json`。个人账号不进入复测容器。

[两单实测记录](../status/repository-coding-2026-12-03.md)

### 在同一部署验收候选并回滚

`test/acceptance/repositorycoding/candidate_pair.py` 在专用 Engine 上执行。准备私有 `PAIR_ROOT`，其中 `previous/` 和 `candidate/` 是两个版本用 prepare 导出的完整快照，`objects/` 是只包含候选提交及其源码对象的浅层裸 Git 仓库。独立复测容器以 UID 10002 只读挂载该仓库，须满足 Git 的仓库所有权校验。Worker 执行模型工具时只接收候选 WorkingCopy。

`release.json` 记录 `engine` 及六个本地完整镜像 ID，字段为 `old_backend`、`old_worker`、`backend`、`worker`、`web`、`postgres`。候选 Backend 和 Worker 镜像须由候选提交构建并带有 `org.opencontainers.image.revision` 标签。候选 Worker 镜像需包含该提交的 `/opt/switchback/repository_workspace.py`。保留原镜像身份和原容器供回滚。

[历史演练](../status/repository-coding-2026-12-03.md#switchback-候选连续接单与实际回滚)从 `1360a13` 切到 `b29e346`。[候选程序](../../test/acceptance/repositorycoding/candidate_pair.py) 的两道题分别是增加 `--expect-source-sha256` 和 `remainingPercent`。两项在当前[快照脚本](../../scripts/repository_workspace.py)和[账号管理器](../../scripts/codex_account.py)中都已实现。仅在核实目标基线仍适用时复现。

维护期间停止接收新任务。`first` 和 `second` 会各自提交真实订阅任务、消耗额度，并等待人工审核。逐阶段执行。

**切换到候选。** 在可信仓库根目录设置 `PAIR_ROOT`。使用[晋级记录](repository-coding.md#复测冻结补丁并晋级候选)时，`RUN_DIR` 指向该轮复测目录。下面的 `--promotion` 会校验记录中的提交、候选清单和实际源码树。独立演练没有晋级记录时可以只用 `candidate_pair start`，此时未核对晋级记录。

```sh
candidate_pair() {
  sudo python3 -B test/acceptance/repositorycoding/candidate_pair.py "$@" --root "${PAIR_ROOT:?set the deployment directory}"
}
candidate_pair start --promotion "${RUN_DIR:?set the retest directory}/release/promotion.json"
```

**验收两单。** 沿用上面的 shell，一步成功后再做下一步。

| 动作 | 继续的条件 |
| --- | --- |
| `candidate_pair first` | 等 `Review ready`，在 `first/` 核对补丁和断网复测，按[订阅验收步骤](#复跑两张真实编码单)写入 `reviewed.sha256`。核对 `accepted.json` |
| `candidate_pair close-first` | 检查 `first/close.json` 的 `after.capacity`、`after.continuity` 都为零 |
| `candidate_pair second` | 在 `second/` 独立审核。确认新 Task、Session、Run 与 Artifact |
| `candidate_pair close-second` | 确认第二次释放容量，保留两单的验收、关闭回执与补丁 |

**切回旧版。** 选择与当前进度一致的操作。

- 两单都已关闭时运行 `candidate_pair rollback`。它保留数据库、产物、Web 和原 Backend，核对切换前后的两份历史。随后可用 `candidate_pair history` 重读旧版上的 Task 和补丁。
- 中途需要恢复时先释放容量，再运行 `candidate_pair restore-previous`。它只核对已有 `accepted.json` 的任务。即使恢复成功，两单验收仍不完整。
- 已做完演练、保留了候选容器时，`candidate_pair promote --promotion "$RUN_DIR/release/promotion.json"` 可以重新启用同一候选。再次回滚与回读不需要派新单。

### 一条命令复验三种订阅故障

入口从 `.switchback/subscription-faults.json` 读取专用引擎和四个受信任的本地镜像 ID。第一次使用时，准备待验版本的 Backend、原生 Worker、生产 Web 和项目支持的 PostgreSQL 镜像，使用 `docker image inspect --format '{{.Id}}' IMAGE` 取完整 ID。引擎需要 Linux、经典 overlay2、XFS 项目配额、Git、Python 3 和现有 first-report 验收所用的 Docker/XFS 工具。启动命令的机器需要 Python 3.9+、Node，以及在 `web/` 下执行过 `npm ci` 和 `npx playwright install chromium` 的浏览器环境。

```json
{
  "ssh_host": "switchback-acceptance",
  "engine_id": "<docker info --format '{{.ID}}' 的值>",
  "backend_image": "sha256:<backend 的 64 位十六进制摘要>",
  "worker_image": "sha256:<worker 的 64 位十六进制摘要>",
  "web_image": "sha256:<web 的 64 位十六进制摘要>",
  "postgres_image": "sha256:<postgres 的 64 位十六进制摘要>"
}
```

确认测试环境归属和下列影响后，从 Switchback 仓库根目录运行。

```sh
./scripts/run-subscription-fault-acceptance
```

远程模式使用操作员的 SSH host 别名、非交互 `sudo -n` 和临时环回端口转发。可用 `ssh_config` 指定 SSH 配置文件。在 Linux 引擎本机执行时省略 `ssh_host`。可用 `state_root` 选择引擎上现有的私有回执父目录，默认 `/var/tmp`。每次运行都会创建新的数据库、租户、账号卷和无外网出口的网络。测试程序在临时 Worker 镜像中模拟账号状态和回环 Responses，实际运行 Codex app-server 与 exec-server。

| 正式 Task 场景 | 必须通过的断言 |
|---|---|
| 登录失效 / 限额耗尽 | 模型请求收到 401 / 用量上限 429。原生 Turn 返回对应错误；真实 Worker 页面分别提示重新登录、等待额度重置。 |
| Turn 中途进程退出 | app-server 在发出模型请求后收到 SIGKILL，退出码为 −9。已启动的 Turn 缺少原生完成响应；页面提示取消 Task、关闭 Session 后重新发单。 |
| 每张故障单 | 仅有一个 Run、Turn、已提交结算、暂停转换和对应事件；重复取消后只有一次取消转换。关闭前两项预留各为 1，关闭后各为 0，Worker 容器和运行专属卷已释放。 |
| 每次恢复 | 新 Task 交付的补丁须在无网络容器中重新应用，产出预期文件后才能验收。恢复前后再次读取历次已完成 Task 与补丁并比对版本、字节及 SHA-256。 |

成功时共关闭 7 个 Session，最后能读取种子单和 3 张恢复单的 4 份补丁。本机回执默认写入 `.switchback/acceptance/subscription-faults-*/`，包含三个浏览器截图、对应页面文本和 `summary.json`。引擎端保留各份补丁和运行回执，路径会打印在终端。用 `--config FILE` 或 `--output-parent DIR` 可覆盖本机默认位置。任何断言失败都会以非零状态退出；运行结束时回收本轮服务、一次性账号卷、网络和夹具标签。

### 同一个 Backend 的两名订阅用户

在独立的订阅部署中，给同一个工作区的两名编辑者分别签发至少 32 字节随机生成的平台口令，单独交给本人。在 Engine 的私有目录保存 `users.json`（0600）。文件中的 `token_sha256` 是原始口令字节的 SHA-256 十六进制摘要。用户可以创建 Task，对自己交付的补丁验收、返工或取消，并按 revision 关闭自己的 Session。

```json
{
  "tenant_id": "tenant-local",
  "workspace_id": "workspace-local",
  "users": [
    {"user_id": "alice", "token_sha256": "<Alice 平台口令的 64 位摘要>"},
    {"user_id": "bob", "token_sha256": "<Bob 平台口令的 64 位摘要>"}
  ]
}
```

设置 `SWITCHBACK_ENROLLMENT_DIR` 指向该目录，准备浏览器信任的 `web.crt/web.key`、签有 DNS 名 `switchback-backend` 的 `backend.crt/backend.key` 以及签发 Backend 证书的 `ca.crt`。Web 私钥仅供 Nginx 用户读取。将 `-f deploy/local/compose.subscription-users.yaml` 追加到上文订阅 Compose 命令，重建 Backend 和 Web。用户经 HTTPS Basic 输入用户名和平台口令，注册表由 Backend 启动时载入。轮换或撤销平台口令后重新创建 Backend 使新文件挂载生效。

运维在同一 Engine 上使用上述账号管理命令，为每个人指定其注册的 `--tenant` 和 `--actor`。账号卷由服务端按 harness、租户和用户定位。正式 Task 的创建人随队列、启动和恢复传递；Worker 只能访问本单 WorkingCopy。操作员应保留引擎、个人卷、数据库和产物目录。单槽部署中应先验收或取消当前单并关闭其 Session，再让下一单使用该槽。

以下命令在无外网出口的临时部署里生成两份平台口令、两套模拟订阅登录，运行原生 app-server，并由本地 Responses 端校验每一单实际提交的凭据。A、B 各交付一单，重启 Backend 后各再交付一单。夹具在断网容器中重放每份补丁，经 HTTPS 正式验收，并核对跨用户读写、挂卷、历史补丁及引擎释放。

```sh
./scripts/run-subscription-fault-acceptance --users
```

### 同一引擎并发两名订阅用户

先停止接单，完成或取消已有 Task，关闭其 Session，确认 `first_report_capacity_reservations` 为空，停止旧 Backend，再应用迁移 `000031`。迁移会锁定预留表并检查已排空。配置上述多用户覆盖，设置 `SWITCHBACK_SUBSCRIPTION_SLOTS=2` 后启动新 Backend。默认值为 1。每名用户同时最多占用一份预留；交付或暂停的 Session 继续占用该槽，直到确认运行容器和专属临时资源已清理。

两份 Worker 与两个账号进程共需要 5 核、9 GiB 内存和 20 GiB Worker 可写层。准入保留引擎各维度的 20%，所以实测需至少 7 个逻辑核、11.25 GiB 引擎内存和 25 GiB 可用 XFS 空间。请在专用引擎上运行。资源只够一份时第二张单保持排队，即使配置了两个槽也一样。

```sh
./scripts/run-subscription-fault-acceptance --dual
```

命令复用上述镜像配置和浏览器依赖。隔离模型端等两名用户的实际请求都到达，验收方核对两个活跃 Run、runtime 和槽位，再对 A 注入 401、对 B 注入 429，各跑一轮。每轮均在故障方仍占槽时让健康方验收首单、关闭并接下一单。两套独立浏览器上下文检查恢复提示和跨用户读取，所有成功补丁均断网重放、正式验收并回读。平台口令和订阅凭据在本轮生成。测试镜像仅把原生 OAuth 刷新地址指向内网的测试签发端；401 轮还会验证过期的刷新凭据被拒，给原账号卷重新登录后，新单使用新凭据。

临时退回单槽时先排空再设置槽数为 1。回退到迁移前的二进制时还需停 Backend，在同一事务内执行 `000031` 的 down 段恢复旧引擎唯一键，再启动旧版本。保留数据库、产物目录及两个账号卷。

### 带历史数据的双槽升级与回滚

在一次性专用引擎的验收配置中，将 `previous_backend_image` 设为支持多用户的 000030 版镜像 ID，将 `backend_image` 设为 000031 版镜像 ID。运行以下命令。

```sh
./scripts/run-subscription-fault-acceptance --rollout --config "$ROLLOUT_CONFIG"
```

旧版先为两人各交付一份补丁。排空后应用迁移，等待两人的模型请求同时到达，再依次放行并验收两单。降级在同一事务中恢复唯一键并删除 000031 的迁移记录。旧版再次为两人各接一单。回执记录三次 schema 检查、两个并发槽位、六份补丁摘要、属主和最终预留数。

### 用户自助连接 Codex

在专用 Linux Engine 上创建仅 root 可访问的持久控制目录，设置 `SWITCHBACK_ACCOUNT_CONTROL_ROOT` 指向它。为每个已登记的订阅用户运行一次下列命令。服务容器需要可达 Codex 的网络。使用已构建且包含 `account_service.py` 的受信任 Worker 镜像 ID。

```sh
sudo python3 scripts/serve_subscription_account.py \
  --engine-id "$ENGINE_ID" --image "$WORKER_IMAGE_ID" \
  --tenant "$TENANT" --actor "$ACTOR" --users-file "$SWITCHBACK_ENROLLMENT_DIR/users.json" \
  --control-root "$SWITCHBACK_ACCOUNT_CONTROL_ROOT"
```

在多用户 Compose 命令上追加 `-f deploy/local/compose.subscription-account-ui.yaml`，启动同版本 Backend 和 Web。每名用户用自己的平台身份打开私有 HTTPS 站点的 `/subscription`，或从新建 Codex Task 的表单进入。用户点击连接后，在 Codex 官方页面完成设备授权。401 恢复提示也能进入该页重新登录。设备码在等待授权期间只返回给发起者，请在浏览器内使用。

Backend 按认证身份选择专用 Unix 套接字。每个连接进程仅挂自己的账号卷和控制目录，使用与原生 Turn 相同的账号目录锁；当前 Turn 占用账号时页面会提示稍后重试。登录完成后可关闭页面，新 Session 仍使用原卷。平台账号撤销会在 Backend 重新载入登记文件后生效。

用一次性签发端验收时，运行 `./scripts/run-subscription-fault-acceptance --account-ui --config "$TEST_CONFIG"`。Codex 0.144.1 的发行构建固定了设备授权签发端。验收程序模拟设备授权 RPC，登录状态读取、Task 运行和凭据使用仍调用原生 Codex。测试用 Web 页面为 A 发起重新登录，在设备授权等待期间让 B 完成并接下一单，再确认 A 的新任务使用新凭据；账号资料与设备码不写入回执。真实试点需要两位用户分别同意使用本人订阅，各自完成设备授权。
