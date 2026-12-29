# 按症状定位故障

先记下部署、版本、profile、Task 和发生时间。取证时保留原始回执，公开摘要中去掉账号、凭据、正文和本机路径。

| 看到什么 | 先核对什么 | 下一步 |
| --- | --- | --- |
| `make: command not found`、`Before initializing` | 当前用户能否运行 `make --version` 和 `docker compose version` | 补齐[命令与插件](local-stack.md#先检查配置)，在同一终端重试 |
| Compose 可用，`docker info` 访问 `/var/run/docker.sock` 报 `permission denied` | 先核对目标 Engine，再比较当前会话与账号的组 | [检查 Linux 登录会话](local-stack.md#linux-会话能否访问引擎)，不要放开 socket 权限 |
| `Review … before use` | `.env` 中是否指定对应密钥，文件是否仍由本次部署管理 | [确认路径](local-stack.md#遇到备用密钥提示)，不要清空文件或重建所有配置 |
| `Check PostgreSQL bind mounts` 或 `database "switchback" does not exist` | 核对检出权限和原数据卷 | 按[数据库启动记录](#postgresql-启动失败)区分初始化前拦截与初始化中断 |
| `same read-only mount`、`requires a readable` | 先查[宿主文件与覆盖](local-stack.md#检查实际文件)，再查容器 UID 和文件内容格式 | 在 [Linux 上准备私有副本](local-stack.md#linux-上准备两份密钥)，保留原件 |
| `nginx.conf` 或 `assistant-litellm/config.yaml` 报 `Permission denied` | 旧镜像可能继承了检出时的 `umask 077` | 用当前 Dockerfile [重新构建](local-stack.md#启动默认栈)。镜像内这两份公开配置固定为 `0444`，不要放宽密钥权限 |
| `prepare a repository snapshot first` 或工作区版本不符 | 检查 `SWITCHBACK_REPOSITORY_BUNDLE` 是否指向含清单和源码的目录 | 沿用[两份 Compose 文件](../runbooks/repository-coding.md#启动和停止快照栈)并核对版本，匹配后再提交 |
| 一直显示「等待任务投影同步」 | 选「全部」，按[「本次任务」的完整 ID](delivery.md#创建任务)搜索 | 列表仍无记录时[追踪原任务](../agent-navigation.md#建单成功后为什么还没开始执行)。只有创建结果未知时才重试原请求 |
| Task 还在 `running`，Worker 报 `LiteLLM exited before readiness` | 按下文[检查 Worker 镜像](#检查-worker-镜像)。首页检查不覆盖 Worker | 保留原单和运行记录。确认有无模型调用、工具操作和费用后再决定如何处理原单，避免重复提交 |
| 已有工具结果，页面仍显示 `Active`，消息停止更新 | 记下[运行诊断](#怎样判断恢复走到哪一步)里的 Session、Run、Generation 和最后消息时间 | 按[执行中断](#执行中断)对照同一代容器和正式交付，先别重发 |
| `source tree SHA-256 mismatch` | `--commit` 与清单的 `commit` 是否相同，预期的是干净树还是补丁 | 按[三种值](first-run.md#三种值分别从哪里来)核对来源。不要删掉预期摘要绕过校验 |
| `empty patch or Artifact SHA-256 mismatch` | 先查补丁字节数。零字节即使摘要正确也无法重放 | [只读任务核对报告](delivery.md#核对这一版)。要求改代码时，核对同一版补丁和服务端摘要，确认前停止应用 |
| `requires a bare lowercase`、`patch does not apply` | 前者查[摘要格式](first-run.md#三种值分别从哪里来)，后者查原清单和交付版本 | 用[原基线和新输出目录](../runbooks/repository-coding.md#重放交付的补丁)复测 |
| Web 能打开，首页无数据 | 分别读 Web、Backend 的健康接口和首页 API | [检查服务](local-stack.md#启动默认栈)和迁移，再查[指标时效](../runbooks/local-observability.md#staleness-and-log-loss) |
| 个人订阅无法继续 | 区分登录失效、用量窗口与执行进程故障 | 根据[账号状态与故障演练](../runbooks/codex-subscription.md#一条命令复验三种订阅故障)选处理方式。不要为试错断开现有连接 |
| Worker 断线或显示 `waiting_user` | 先按 Task ID 找到对应 Session，核对时间和尝试次数 | [只有工作台时怎样查](#怎样判断恢复走到哪一步) |
| 已验收但仍占用 Session 配额 | 按同一 revision 查[关闭资格](../operations/worker-session-close.md#验收后为什么还有-task-和-run-id)，详情可能还显示上次任务 | [关闭空闲 Session](../operations/worker-session-close.md)。清理中断时沿用原请求 |
| 本地 Trace 有记录，Langfuse 查不到 | 同一 Run、Turn 的来源、发布作业和导出状态 | 查[只读 SQL](../operations/durable-observability-projection.md#sql-diagnostics)。投影延迟本身不能证明模型没有执行 |

## PostgreSQL 启动失败

检查 `deploy/local/init-postgres.sh`、`deploy/local/migrate-postgres.sh` 和 `migrations/`。容器内的 `postgres` 用户要能读取脚本和 SQL、进入迁移目录、执行迁移脚本。`umask 077` 还可能导致 Prometheus、Loki、Alloy 和 Grafana 读不到挂载配置。新部署可用[私有父目录重新检出](local-stack.md#先检查配置)。

旧部署若先报 `Permission denied`，重启后又报 `Skipping initialization`，卷里可能已有 PostgreSQL 集群却没有应用库。端口可连也会出现这种情况。保留原卷和日志，请维护者检查 `switchback` 和 `langfuse` 两个库。不要删除卷或直接重放初始化脚本。

## 检查 Worker 镜像

在原 Engine 上，把 `WORKER_IMAGE` 设为该次运行记录的镜像 ID（`sha256:…`）。容器还在时可用 `docker inspect --type container --format '{{.Image}}' "$WORKER_CONTAINER"` 读取。下面用 LiteLLM 的身份检查公开配置，不挂载工作区或密钥，不联网。

```sh
docker run --rm --pull=never --network none --read-only --cap-drop ALL \
  --security-opt no-new-privileges --user 10001:10001 --entrypoint /bin/sh \
  "${WORKER_IMAGE:?set the original Worker image ID}" \
  -c 'cd /opt/switchback/litellm && test -r config.yaml && test -r switchback_callback.py'
```

退出 `0` 表示两个文件可读。旧镜像若把目录也设成 `0644`，会因无法进入目录报错。[当前镜像](../../images/worker/Dockerfile)在构建时以该身份检查。重新构建只影响新容器，原 Task 仍需单独核对。

模型观测与报告[等长却顺序不同](../status/README.md#报告与模型观测一致吗)，或刚升级 LiteLLM 时，在仓库根目录运行[分片顺序检查](../../images/worker/litellm/check_stream_order.py)。它使用镜像内的迭代器和日志组装函数。每条通道先用递增时间，再模拟时钟回拨。四组 `visible` 和 `logged` 均为 `done-123` 时输出 `LiteLLM direct stream order OK`。

```sh
docker run --rm --pull=never --network none --read-only --cap-drop ALL -i \
  --security-opt no-new-privileges --user 10001:10001 --workdir /opt/switchback/litellm \
  --entrypoint python "${WORKER_IMAGE:?set the original Worker image ID}" -B - \
  < images/worker/litellm/check_stream_order.py
```

[Shim](../../internal/workerruntime/adapter/shimruntime/runtime.go) 等 LiteLLM 就绪最多 60 秒。[Backend](../../internal/localproduct/runtime_runner.go) 等首次 `runtime.ready` 最多 3 分钟，清理和页面更新还需要时间。刷新原单，若 Task 为 `waiting_user`、Run 为 `failed`，请维护者按 Run ID 查 `worker_runs.terminal_reason`。`runtime_lost` 只说明运行环境丢失，不能据此断定模型从未执行。

## 执行中断

看到「Worker 运行中断」时，先选当前轮次，核对工具输出、已写入的文件和外部操作。返工中断后，默认打开的可能是上一轮报告。对照 Run 和 Turn，别把旧报告当成本轮交付。

- 任务显示 `waiting_user` 且原因为 `runtime_lost` 时，默认部署不会重发请求。需要保留现场就先不操作。确认放弃后，任务发起人可点「取消任务」并再次确认。取消不会撤销已发生的写入。
- Task 变为 `cancelled` 且运行环境已清理后，会话所有者可从「运行诊断」选择「关闭会话」释放槽位。关闭后只读。按钮未出现时先刷新，仍不可用就保留任务和会话 ID，请维护者核对[清理回执](../architecture/m1-worker-runtime-recovery-operations.md#默认部署如何处理退出)。
- 若仍是 `running`，按下文核对容器。控制连接短暂断开、模型长时间没输出都不能证明 Worker 已退出。升级后找不到原容器时，先查 [Backend 是否暂缓接管](../architecture/m1-worker-runtime-recovery-operations.md#默认部署如何处理退出)。

`Active` 来自[最近一次状态投影](../../internal/eventingprojection/adapter/postgres/materializer.go)。Worker 已经输出文字时，首次就绪的 3 分钟超时不再适用。维护者在原 Engine 上，把「运行诊断」中的 Session ID 和代次数字分别填入 `SESSION_ID` 和 `GENERATION`，按[容器标签](../../internal/workerruntime/adapter/docker/provisioner.go)查找。

```sh
docker ps -a --no-trunc --format '{{.ID}} {{.Status}}' \
  --filter 'label=com.switchback.managed=worker-runtime' \
  --filter "label=com.switchback.worker-session-id=${SESSION_ID:?set the Session ID}" \
  --filter "label=com.switchback.runtime-generation=${GENERATION:?set the generation number}"
```

三个过滤条件都要保留。临时容器也可能带相同的 Session 和代次，先退出的未必是 Worker。只有唯一匹配时，才把第一列填入 `WORKER_CONTAINER`。没有结果或匹配多项时，保留时间与时区，请维护者核对原 Engine 和该代 `runtime_instances.container_id`。启动时 Docker 可能先列出容器，库里该字段暂时为空。等同一代写入完整 ID 再配对，别把空值当成退出证据。

```sh
docker inspect --type container --format '{{.State.Status}} {{.State.FinishedAt}} exit={{.State.ExitCode}} oom={{.State.OOMKilled}}' \
  "${WORKER_CONTAINER:?set the original Worker container ID}"
```

对齐同一代 Worker 的最后心跳、控制事件和错误日志。`spool AgentTurn update: WorkerControl queue is full` 表示 [Shim](../../internal/workerruntime/adapter/shimruntime/runtime.go) 无法把更新放入控制队列。模型可能已响应，工具也可能已写入。先保存证据，查[这一轮的交付](delivery.md#核对这一版)。重启 Backend 可能清理容器并改变任务状态。

## 怎样判断恢复走到哪一步

**工具可能已经写入时，先别再发一次。** `waiting_user` 只表示需要用户处理。即使看到 `Reply` 或 `Cancel`，也要先查上一次操作的结果。

1. 在「任务交付」选择「全部」，搜索完整的 Task ID。核对行内 ID，点 Worker 列箭头。找不到对应行或没有箭头时，保留 ID 和时间，先查[创建与分配](delivery.md#创建任务)。
2. 选择当前轮次，展开「运行诊断」。上方的 `Run` 是状态。记下下方 `Session`、`Run` 的 ID，以及 `Profile` 和 `Generation`。`Run` 显示 `None` 时照实记录。
3. 先看当前任务有无「Worker 运行中断」。其他等待原因查看「对话与过程」中的 `Needs your input`。窄屏切回「交付产物」查看恢复提示和「运行诊断」。
4. 有恢复提示时，用 `Evidence` 时间对齐故障，记录阶段、`Attempt` 和原因。页面只反映这个 Session 的最新一次恢复，切到历史轮次也不会切换事件。

| 工作台显示 | 能确定什么 | 下一步 |
| --- | --- | --- |
| `Exhausted`、`Attempt 0/1`、`Failed Runtime fencing could not be proven` | 无法证明旧实例已经隔离，没有发起替换 | 请部署维护者先核对旧实例的写权限。旧版提示即使写着尝试过一次，也按 `Attempt` 读数判断 |
| `Attempt 1/1` | 已尝试一次。出现新代次也不能证明原工具或 Turn 已完成 | 对照原 Run、工具记录和目标系统回执。结果不明时保留现场 |
| `Runtime Recovered`、`Turn result unknown` | 新 Runtime 已恢复，原 Turn 的最终结果不明 | 先确认已有写入，再决定是否回复。不要再次提交原请求 |
| `Continuity Unproven` | `continuity_status` 未确认原 Turn 的连续性 | 不要从这个词推断旧实例是否已隔离。请维护者另查 `fence_status` |
| 没有恢复提示或时间不符 | 仅凭这一点无法判断。旧版即使原 Turn 结果未知也会隐藏已恢复的提示 | 记下「运行诊断」里的 `Recovery` 读数（如有），请维护者查对应时间段的事件 |

**没有数据库权限时**，把部署版本、发生时间与时区、Task ID、上述字段和最后一个已确认的写入交给维护者。无需提供密钥、原始提示或模型输出。维护者按[运行检查](../architecture/m1-worker-runtime-recovery-operations.md#运行检查)区分原容器重连和新容器替换，再请目标系统维护者确认对象、写入次数和内容。已完成的部分不重做。

[修复前后都出现了 `waiting_user`](../status/README.md#为什么两次都是-waiting_user)，一次尚未替换，另一次已恢复原 Session。先核对部署与[隔离 relay 的条件](../architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)，再判断案例是否适用。
