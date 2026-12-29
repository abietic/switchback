# 固定仓库提交的编码任务

已拿到补丁，直接[按原提交重放](#重放交付的补丁)。需要把测试结果绑定到新提交，再做[候选晋级](#复测冻结补丁并晋级候选)。手头没有交付物时，用[离线示例](../guides/first-run.md)演练。

## 准备只读快照

在 Switchback 根目录设置下面两个变量。导出和预检只需 Git 和 Python 3.10+，无需密钥或 Docker。每段执行后立即用 `echo "$?"` 查看退出码，非零时先停下。

| 变量 | 如何取值 |
| --- | --- |
| `TARGET_REPO` | 目标 Git 仓库的本地路径。以当前仓库为例，运行 `TARGET_REPO="$PWD"`，先确认其 `HEAD` 是交付基线 |
| `RUN_DIR` | 运行 `RUN_DIR=$(mktemp -d "$HOME/.switchback-run.XXXXXX")`，用 `echo "$RUN_DIR"` 记下本轮目录。保留它供启动和重放使用 |

**导出并预检。** `prepare` 从 Git 对象导出文件，忽略未提交的改动。保留 Git 可执行位，遇到符号链接或子模块时拒绝导出。把本次导出回执保存在快照目录外，预检用回执里的摘要核对实际待挂载的源码。

```sh
(
  : "${TARGET_REPO:?set the target repository}" "${RUN_DIR:?set the run directory}"
  set -C
  base=$(git -C "$TARGET_REPO" rev-parse --verify 'HEAD^{commit}') &&
  receipt=$(
    python3 scripts/repository_workspace.py prepare --repo "$TARGET_REPO" --commit "$base" --output "$RUN_DIR/base"
  ) &&
  printf '%s\n' "$receipt" > "$RUN_DIR/prepare.json" &&
  digest=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["source_sha256"])' < "$RUN_DIR/prepare.json") &&
  checked=$(
    python3 -IB scripts/review-projects preflight --snapshot "$RUN_DIR/base" \
      --commit "$base" --source-sha256 "$digest" --copy-label backend-mount
  ) &&
  printf '%s\n' "$receipt" "$checked"
)
```

退出码为 0 时，核对两份 JSON 的 `commit` 和 `source_sha256` 一致。失败时即使留下了 `base` 或 `prepare.json` 也要停下，保留原件，用新的 `RUN_DIR` 重做。若 Engine 在另一台机器，传输 `base` 时保留目录和文件权限。另从可信通道取得导出端的 `prepare.json`，在接收端[预检待挂载的快照](#预检待挂载的快照)。

本地栈由 Backend 把工作副本交给 Worker。另用容器只读挂载 `base/source` 做离线测试时，还要检查容器用户能否进入目录。Linux 下用 `umask 077` 导出的目录权限是 `0700`，预检通过也可能对其他 UID 不可读。可用导出者的非 root UID 运行测试，保留快照原权限。

**检查部署配置。** 需要启动时，再按[本地配置说明](../guides/local-stack.md#先检查配置)准备 Compose 和 `deploy/local/.env`。此时可以先用空密钥文件。沿用上一步的 `RUN_DIR`，无需再次导出。

```sh
SWITCHBACK_REPOSITORY_BUNDLE="${RUN_DIR:?set the run directory}/base" \
  docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml -f deploy/local/compose.repository.yaml config --quiet
```

若只有 Compose 检查失败，修正配置后单独重试这一步。启动前确认 `$RUN_DIR/base/manifest.json` 的提交和摘要仍与导出回执一致。配置通过不能证明实际挂载的是本次提交。

**写 Goal。** 核验 Switchback 自身时可直接用[多行 Goal 和短日志示例](../guides/delivery.md#用短日志核对每个用例)。编码任务要指定文件、测试命令和预期结果，要求答复写明实际改动、验证结果和未完成项。补丁由平台冻结，无需在报告里手写 diff。Worker 收到的源码没有 `.git`，不要要求提交或用 `git status` 证明修改范围，也别假定镜像有 `apply_patch`。

## 启动和停止快照栈

首次部署可以在准备密钥前先构建和拉取镜像。仅在空闲的独立 Engine 上执行，沿用上一步的 `RUN_DIR` 和 `deploy/local/.env`。这一步会更新本地镜像标签，不启动工作台。

```sh
(
  export SWITCHBACK_REPOSITORY_BUNDLE="${RUN_DIR:?set the run directory}/base"
  set -- --env-file deploy/local/.env -f deploy/local/compose.yaml -f deploy/local/compose.repository.yaml
  docker compose "$@" --profile image-build build switchback-web switchback-backend assistant-litellm worker-image &&
    docker compose "$@" pull --ignore-buildable --policy missing
)
```

`--policy missing` 只管 `pull`，它会跳过本机已有的[固定摘要镜像](../../deploy/local/compose.yaml)。若 `docker compose pull --help` 没有 `--policy`，可去掉 `--policy missing`，已有镜像也可能再次请求仓库。

**已有镜像为什么还要联网？** `build` 在 `load metadata` 阶段仍可能向仓库查询基础镜像。若这里报 `TLS handshake timeout`，先检查镜像仓库。若已进入 `RUN`，按日志里的域名检查对应包源。保留快照和缓存，网络恢复后在同一 Engine 重跑整段，确认退出码为 `0`。

启动时 [Makefile](../../Makefile) 会重新构建。复测用启动日志中 [`Pinned local Worker image`](../../deploy/local/pin-worker-image.sh) 后的完整 ID。即使平台清单与配置摘要相同，构建证明变化也可能让这个 ID 与预构建时不同。

下面用于 Kimi Code 和 DeepSeek 直连。订阅部署走[专用流程](codex-subscription.md#正式-task-部署)。已有任务的部署保留原快照。另用空闲 Engine、独立数据库和数据根，先完成[密钥检查](../guides/local-stack.md#检查实际文件)，核对[端口与镜像](../guides/local-stack.md#启动默认栈)。

在 Switchback 根目录沿用上面的 `RUN_DIR`。前面的临时变量只用于解析配置，这里重新指定同一个目录。启动和停止都加载 `compose.yaml` 与 `compose.repository.yaml`。普通 `make local-up` 只适用于测试仓库。

```sh
export SWITCHBACK_REPOSITORY_BUNDLE="${RUN_DIR:?set the run directory}/base"
make local-repository-up &&
  docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml \
    -f deploy/local/compose.repository.yaml ps -a
```

启动前检查只读挂载、`manifest.json` 和 `source/`。Backend 启动时还要[核对清单和源码摘要](../../internal/localproduct/repository_snapshot.go)。等[三个健康请求](../guides/local-stack.md#启动默认栈)都返回 `200`，再[创建任务](../guides/delivery.md#创建任务)。

**提交前核对版本。** 重新打开「创建任务」，「完整版本」应为 `git-` 加 `base/manifest.json` 中完整的 `commit`。看到 `workspace-revision-local-v1` 或其他提交时先停下。查同一工作台的 `GET /api/v1/tasks/create-options` 返回的 [`workspace_revision_id`](../../internal/gateway/adapter/postgres/commands.go)，再核对启动目录和挂载。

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

## 让 Worker 自查并按冻结补丁评审

在独立的单任务订阅验收栈上可选用 [评审入口](../../scripts/run-worker-review-gate)。它不修改常驻服务，也不更改既有任务的验收方式。适用于有固定快照、可信评测程序和可丢弃测试数据的项目。先按[订阅连接与故障验收](codex-subscription.md)核对身份、Engine 和工作区。只为获准实跑的任务启用，并明确本轮时间、调用次数及是否允许多一个 Run。

1. 维护者在隔离的工具镜像中把 [Worker 命令](../../test/acceptance/repositorycoding/review_gate/worker_check.py) 作为可执行文件安装到 `/usr/local/bin/sb-check`。它只在工具容器的临时目录写请求并读取同一请求的结果。容器不挂 Docker Socket、账号卷、原仓库或评测文件。检查工具链的所有离线依赖，再建单。
2. 用服务端预先配置的传输程序和独立评测程序。传输程序从标准输入读单个 JSON 对象，把请求交给已核准的 [Run.review_exchange](../../test/acceptance/repositorycoding/subscription.py)，标准输出只写返回的 JSON。它使用已绑定的 Task 和 view，校验当前 Engine、服务身份并在返工时持有部署锁。传输程序的路径、评测程序和检查清单由操作员给定，不接受候选仓库中的可执行脚本。不同机器时通过已认证的管理连接转发。只在管理端运行 [bridge.py](../../test/acceptance/repositorycoding/review_gate/bridge.py)。
3. 评测程序用 Python 隔离模式执行。它接受 `--source` 和 `--mode build|test|accept`，先校验输入范围，再复制到临时目录。固定工具链，禁用外部依赖下载，候选程序只在没有外网、宿主挂载和真实凭据的沙箱中执行。每次联调重建数据。测试应核对服务间真实传输和持久状态。例如取消关系的检查要先证实关系存在，再看两端列表、计数和关系行。与检查无关的动作不能只凭返回码判成功。
4. 评测只输出单行 JSON。字段 `source` 为与快照相同算法计算的实际源码树摘要，`mode` 与请求一致，`status` 取 `pass` 或 `fail`，`checks` 按验收项给布尔值。失败时 `feedback` 提供最多 1600 字的单行脱敏观察结果。退出码 0 为通过，1 为候选失败，2 为环境错误。不要回传敏感字段、参考实现、原始服务日志或隐藏用例正文。独立评测故障应停止，由维护者排查，不能据此要求改代码。

### 登记多个项目

用 [review-projects](../../scripts/review-projects) 在可信操作端管理多个项目。每项绑定独立仓库提交、快照、评测入口摘要、必检项和自查预算。部署仍然一次挂一个快照。目录、工作树和评测环境互相独立，登记不会建单、调用模型或切换已启动的栈。

在下列命令中，`CATALOG` 是私有目录，`PROJECT` 是本次版本的唯一小写标识，`TARGET_REPO` 是已经检查过的输入仓库，`TRUSTED_VERIFIER` 是候选仓库外的 Python 程序。把示例的必检项换成评测程序实际返回的键。先检查要导出的提交，快照工具不会自动剔除历史提交中仍被跟踪的凭据或私有数据。

```sh
(
  set -eu
  umask 077
  base=$(git -C "$TARGET_REPO" rev-parse --verify 'HEAD^{commit}')
  scripts/review-projects --catalog "$CATALOG" register "$PROJECT" \
    --repo "$TARGET_REPO" --commit "$base" --verifier "$TRUSTED_VERIFIER" \
    --required build,unit,rpc,integration --max-checks 10
  scripts/review-projects --catalog "$CATALOG" list
  scripts/review-projects --catalog "$CATALOG" verify "$PROJECT"
  scripts/review-projects --catalog "$CATALOG" check "$PROJECT" --mode build
  scripts/review-projects --catalog "$CATALOG" check "$PROJECT" --mode test
)
```

`verify` 校验本地登记与快照，`check` 在临时副本上调用评测端。基线用例有意失败时，核对退出码为 1 及具体失败项。配置或环境错误为 2。用新标识登记新提交或新检查策略，不能覆盖旧回执。不要让候选修改评测程序或传输程序。入口摘要只覆盖指定文件，其依赖、工具链、私有目录和数据也要由维护者控制。

### 预检待挂载的快照

`verify "$PROJECT"` 检查登记端的 `profile.json`、登记快照和评测入口，成功时输出该登记项的 JSON 摘要。传输后还要检查接收端的副本。

启动 Backend 前，在接收端把 `RECEIVED_BUNDLE` 设为实际待挂载的目录。通过可信通道从导出端或登记端取得完整 `commit` 和 `source_sha256`，分别赋给 `TRUSTED_COMMIT` 和 `TRUSTED_SOURCE_SHA256`。

```sh
scripts/review-projects preflight --snapshot "$RECEIVED_BUNDLE" \
  --commit "$TRUSTED_COMMIT" --source-sha256 "$TRUSTED_SOURCE_SHA256" \
  --copy-label backend-mount
```

命令只读 `manifest.json` 和 `source/`，不需要原仓库、登记目录或评测程序，也不启动服务或评测。副本自己的清单必须与两个可信参数逐字段一致，不能自行授权副本。成功返回 `switchback.repository-preflight.v1` JSON，`scope` 为 `supplied snapshot copy`；失败返回非零。权限传输损坏会给出 JSON 转义的相对路径、实际权限和保留权限重新传输的建议，例如：

```text
Project check stopped: backend-mount: file "scripts/run.sh" has mode 700; retransmit while preserving original permissions
```

内容、路径或多项变化无法由树摘要唯一归因时只报告 `source digest mismatch`。预检不会打印源码或宿主绝对路径，不会改权限、清单或摘要。修复传输方式并重新复制后原命令应通过；不要在接收端用 `chmod` 或重写清单制造通过。

### 绑定部署并发起评审

按登记结果的 `bundle` 给独立栈配置只读输入，核对创建选项里的完整版本。向 Worker 说明 `sb-check build`、`sb-check test`、`sb-check status`。自查默认限 12 次，按登记上限分配，需返工时预留次数。自查限制为 2,048 个普通文件、合计 16,000,000 字节。选择源代码子集时须事先核对完整性和测试范围。

使用专用订阅验收栈时，在部署维护程序里由创建栈的 [Run](../../test/acceptance/repositorycoding/subscription.py) 实例调用 [bind_stack](../../test/acceptance/repositorycoding/review_gate/stack.py)。在 `test/acceptance/repositorycoding` 已加入 Python 导入路径、已获得本单 `task_id` 后执行。

```python
from review_gate.stack import bind_stack

bind_stack(run, task_id, private_binding_path)
```

部署端将 `SWITCHBACK_REVIEW_BINDING` 指向这个只有属主可读写的文件，以同一操作员身份执行 [review-subscription-stack](../../scripts/review-subscription-stack)。它每次从标准输入接收一条请求，复核 Engine、服务 ID、快照和 Task。部署与评测分机时，`TRUSTED_TRANSPORT` 指向通过已认证管理连接转发标准输入输出的本地程序。同机时可直接指向上述入口。

```sh
scripts/review-projects --catalog "$CATALOG" run "$PROJECT" \
  --task "$TASK_ID" --transport "$TRUSTED_TRANSPORT"
```

默认不返工。明确允许增加一个 Run 时加 `--one-rework`。检查结果保存在 `$CATALOG/$PROJECT/runs/$TASK_ID`。运行期间不要更换项目、清空记录或同时启动第二个评审。若提示已有返工或确认丢失，先从平台核对原 Run、补丁、返工目标和新 Run，不能清空证据重发。手动验收仍由发起人决定。

若已有自己的快照及独立记录目录，也可以直接调用底层控制器。

在当前 Task 的 Worker 启动后，从管理端启动以下入口。变量指向本次专用资源，输出目录应在仓库之外。示例中的检查项名称应替换为评测程序实际约定的完整集合。

```sh
scripts/run-worker-review-gate --task "$TASK_ID" --repo "$SNAPSHOT_REPO" \
  --commit "$SNAPSHOT_COMMIT" --digest "$SOURCE_SHA256" \
  --transport "$TRUSTED_TRANSPORT" --verifier "$TRUSTED_VERIFIER" \
  --required build,unit,rpc,integration --output "$PRIVATE_RUN_DIR"
```

在需求里告知 Worker 可用 `sb-check build` 和 `sb-check test`，长命令可用 `sb-check status` 查结果。自查返回失败时可在当前 Turn 继续修改。正式交付时入口按当前 Run 从服务端读取补丁和摘要，在干净快照上独立重放，再以 `accept` 模式运行全部检查。预检成功、Worker 的正文、旧版测试和不完整的结果均不能代替本次验收。

默认只记录不通过。明确授权一次返工时追加 `--one-rework`。失败时先写持久记录，再按 Task、revision、原 Run 和 Artifact 绑定提交一次返工。响应丢失时按原记录对账。第二次失败记录 `not_accepted`。通过后记录 `ready_for_acceptance`，仍需按同一补丁完成最终确认。它不会伪造 Argus 回执、自动合并或发布。收尾时保存评审与版本映射，移除本轮创建的资源。

### 让自查和返工执行相同的文件与故障检查

需要限制文件或验证故障处理时，换一个项目标识登记，同时传入 `--rules "$REVIEW_RULES"` 和 `--fault-verifier "$FAULT_VERIFIER"`。规则和两个 Python 入口都放在候选仓库及项目记录目录之外。规则文件或故障程序不可读时，命令返回 2，提示会指出文件用途，省略宿主路径。登记会保存规则内容和两个入口的摘要。保留原项目标识可重放旧策略。未加这两个参数的项目沿用原流程。

下面的规则允许调整 `lib` 下的 Python 文件，保护已有测试，并要求改动附带至少一个新测试文件。故障检查模拟上游暂时不可用。

```json
{
  "schema": "switchback.review-rules.v1",
  "editable": ["lib/*.py"],
  "protected": ["lib/test_*.py"],
  "require_new": ["lib/test_*.py"],
  "diagnostics": {
    "build": {"syntax": "语法错误，请检查报告中的行号"},
    "offline": {"masked": "上游不可用时仍报告成功，请检查错误处理"}
  },
  "faults": ["offline"]
}
```

- 路径从快照根目录算起，`*` 只匹配同一层。新增、删除、重命名和内容变更均受 `editable` 限制。已有文件命中 `protected` 时必须原样保留。禁止变更可执行位或新增可执行文件。越界时 `file_scope` 失败，两个评测程序都不会运行。
- 可选的 `require_new` 检查有改动的 `test` 和每份正式交付。新增文件至少匹配一条规则。没改动的基线可直接校准故障，`build` 允许先编译再补测试。是否执行了新增用例由普通评测程序核对。
- 普通评测程序沿用现有结果结构。已登记诊断的失败项要给出 `diagnostics`，例如 `{"build":"syntax"}`。可用 `locations` 给出候选中存在的相对路径和正整数行号，例如 `{"build":{"path":"lib/main.py","line":8}}`。仅回传基线中的简单路径，新文件只显示行号。不要把凭据、日志或内部地址写进模板。
- 完整的普通检查通过后，控制器才在 `test` 或 `accept` 模式用同一份源码运行故障程序。程序收到 `--source` 和 `--mode`，和普通程序一样返回 `source`、`mode`、`status` 与 `checks`。故障项单独列在规则的 `faults`，不要重复放入 `--required`。下例是故障已注入、被测程序错误地报成功、依赖恢复后业务正常的结果片段。

```json
{
  "checks": {"offline": false},
  "diagnostics": {"offline": "masked"},
  "faults": {
    "offline": {
      "healthy": true,
      "injected": true,
      "during": false,
      "restored": true,
      "recovered": true
    }
  }
}
```

故障程序负责隔离测试数据，注入后核对故障确实生效，在清理路径中恢复依赖并回读，再验证业务。五项布尔值须齐全且与检查结论一致。无法确认注入或恢复、摘要变化、结果缺项、未知诊断码或超时时，控制器退出 2，不消耗返工次数。业务失败返回 1，反馈只含检查名、失败阶段、核准说明和受限定位。Worker 看不到评测程序的自由文本。首次正式失败且已启用 `--one-rework` 时，同一份反馈随原补丁标识发送一次。预检和自查结果不能代替交付回放。

使用 [登记与回放测试](../../test/acceptance/repositorycoding/review_gate/test_guards.py) 核对文件变更、诊断、故障恢复和返工，或运行 `make python-check`。这些测试使用临时仓库和模拟依赖。每个真实项目仍要独立校准故障条件。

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
