# 启动默认本地工作台

默认栈使用测试仓库。要交付指定提交，完成下方密钥检查后走[快照启动](../runbooks/repository-coding.md#启动和停止快照栈)。[个人订阅、独立首报和多用户部署](README.md)各有自己的入口。

只在受信任的单用户本机运行。Backend 可以操作 Docker Engine，通过 `DAC_OVERRIDE` 读写私有挂载，用 `CHOWN` 把工作副本交给 Worker。快照和密钥只读。Worker 默认能访问宿主可达的网络，见 [ADR 0066](../adr/0066-trust-full-worker-network-in-single-user-local-profile.md)。

## 先检查配置

在仓库根目录准备 Make、OpenSSL 和带 Compose 插件的 Docker CLI。只检查配置无需启动 Engine。检查密钥挂载还需要 Python 3，以及支持 `config --format json --no-path-resolution` 的 Compose。下文用 curl 查健康状态。

Ubuntu 24.04 最小安装先核对 `git make openssl python3 curl`。用发行版的 Docker 时，运行 `apt-cache policy docker.io docker-compose-v2 docker-buildx`。若缺包或显示 `Candidate: (none)`，先按主机策略刷新软件包索引，再查 `universe`。全新镜像可能已启用该组件，但还没下载对应索引。已用其他方式装 Docker 时，沿用对应的插件和 Engine。

**直连需要 XFS 吗？** 选 `deepseek-codex-openai-v1` 或 `kimi-codex-anthropic-v1` 直连时，Worker 不检查 XFS，也不设置 10 GiB 可写层限额。经典 `overlay2` 和 XFS 项目配额用于[需要容量预留的执行器](../../internal/platform/config/runtime_profiles.go)，包括固定上游首报、YHC 和个人订阅。先核对执行器，再查[可写层检查](../../internal/workerruntime/adapter/docker/writable_layer.go)。

**Linux 首次检出**　PostgreSQL 和观测服务要以各自的容器用户读取宿主上的脚本、迁移和配置。如果终端使用 `umask 077`，可以把公开代码检出到只允许自己进入的父目录，仅在检出时切换权限掩码。

```sh
parent=$(mktemp -d "$HOME/.switchback-run.XXXXXX") &&
  (umask 022; git clone https://github.com/abietic/switchback.git "$parent/switchback") &&
  cd "$parent/switchback"
```

已有检出遇到[初始化权限错误](troubleshooting.md#postgresql-启动失败)时先核对数据卷。不要递归修改原目录或密钥的权限。

```sh
docker compose version && docker context show
```

提示 `unknown command` 或 `unknown flag: --env-file` 时，检查当前用户和 `DOCKER_CONFIG` 下的插件安装。仅能运行 `docker-compose` 或看到 `default` 上下文都不够。先让 `docker compose version` 成功。

**先保护已有凭据。** 旧版本在 `deploy/local/.env` 中找不到对应路径、也没有预置文件时，会清空备用文件。在旧 checkout 中恢复配置前，先核对[初始化修复](https://github.com/abietic/switchback/pull/44)。

```sh
make local-config
```

`make local-env` 可单独运行[初始化脚本](../../deploy/local/bootstrap-env.sh)，创建数据目录、基础 `deploy/local/.env` 和空密钥文件。`make local-config` 在初始化前检查 Compose 插件，随后执行 `config --quiet`。**两份文件都为空或路径不存在时，配置也能通过。** 默认栈的 Backend 要等待 Assistant 代理健康，Web 依赖 Backend。两份密钥都要在启动前准备好。

### 脚本能据此放行什么

退出 `0` 只代表初始化和 Compose 解析完成。`make local-config` 没有 JSON 回执。需要机器读取时，可用下面的包装替换上面的命令。`compose_config` 是本例定义的字段，错误信息仍走标准错误。

```sh
(
  if make local-config >/dev/null; then
    printf '%s\n' '{"compose_config":"passed"}'
  else
    rc=$?
    printf '%s\n' '{"compose_config":"failed"}'
    exit "$rc"
  fi
)
```

失败时保留配置，按提示修正后重试。通过后先[检查实际文件](#检查实际文件)。[服务可用](#启动默认栈)、真实模型响应与[发布检查](../ci.md)各自需要证据。

### 遇到备用密钥提示

脚本只读 `deploy/local/.env` 中的路径和当前部署的备用文件。它不会从实验目录自动选取凭据。Kimi 和 DeepSeek 分别按下表处理。

| 当前条件 | 初始化结果 |
| --- | --- |
| `deploy/local/.env` 已有对应赋值，包括 `export` 前缀、等号两侧空白或冒号分隔 | 保留设置。路径空缺或不可用时手动修正 |
| 备用路径不存在 | 以 `0600` 创建空占位文件，写入路径 |
| 已有空的普通文件 | 只登记路径，保留文件权限和时间 |
| 备用文件有内容，或路径是符号链接、目录等 | 在解析配置前提示核对路径。首次生成的基础配置可能已经存在 |

确认归属后在 `deploy/local/.env` 填入**文件的绝对路径**。Kimi Code 用 `SWITCHBACK_KIMI_KEY_FILE`，DeepSeek 用 `SWITCHBACK_DEEPSEEK_KEY_FILE`。默认文件在 `.switchback/local/provider/` 下，名为 `kimi.key` 和 `deepseek.key`。仅在 shell 导出变量不会补上脚本检查的配置行。

手填路径含 `#`、`$` 或空格且不含单引号时，用单引号包住路径，例如 `SWITCHBACK_KIMI_KEY_FILE='/opt/keys/team #1/$local/kimi.key'`。不要在路径中使用换行。

### Linux 上准备两份密钥

Assistant 用 `10001:10001` 读取两份文件。普通用户写入的 `0600` 文件可能只有自己能读。每份文件放一个不含空白或控制字符的密钥，可带一个结尾 LF，整个文件最多 4096 字节。不要用 `0640` 或 `0644`，Backend 会拒绝。

本机 Linux Engine **没有 UID 重映射**时，先把 `KIMI_SOURCE` 和 `DEEPSEEK_SOURCE` 设为已确认的原文件绝对路径。下面只在新建的私有目录生成副本，不改原文件。保留该目录供本次部署使用。

```sh
keys=$(mktemp -d "$HOME/.switchback-keys.XXXXXX") &&
  sudo install -o 10001 -g 10001 -m 0400 "${KIMI_SOURCE:?set KIMI_SOURCE}" "$keys/kimi.key" &&
  sudo install -o 10001 -g 10001 -m 0400 "${DEEPSEEK_SOURCE:?set DEEPSEEK_SOURCE}" "$keys/deepseek.key" &&
  export SWITCHBACK_KIMI_KEY_FILE="$keys/kimi.key" SWITCHBACK_DEEPSEEK_KEY_FILE="$keys/deepseek.key"
```

沿用这个终端，或把两条路径填回 `deploy/local/.env`。失败时检查新目录是否已留下副本。使用用户命名空间、远程 Engine 或桌面虚拟机时，按实际 UID 和路径映射供给文件，不能直接照搬宿主 UID。

### 检查实际文件

移动目录或复制配置后，先核对 `SWITCHBACK_HOST_DATA_ROOT` 和两个文件路径是否仍指向预期部署。初始化保留已登记的值，Compose 解析时同名 shell 变量优先。若要使用 `.env`，先在当前终端清除不需要的覆盖。不要打印密钥、提交配置或把完整 Compose 输出贴进日志。

```sh
make local-key-check
```

这条命令包含 `make local-config`。[文件检查](../../deploy/local/provider-files.py)只看宿主文件属性和挂载。对每个提供方，Backend 和 Assistant 必须用同一绝对路径只读挂载普通文件，大小为 1 至 4096 字节，仅所有者可读，组和其他用户无权限。拒绝符号链接。

构建时，Web、Assistant 和 Worker 各自用运行用户检查镜像内的公开配置。构建后，两个一次性容器检查实际挂载。

- [Assistant 入口](../../images/assistant-litellm/entrypoint.sh)检查密钥。遇到 `requires a readable` 时检查[文件归属](#linux-上准备两份密钥)和换行。
- `postgres` 用户检查初始化脚本和迁移，跳过数据库入口，不写入表或创建数据库。

任一步失败都会在启动服务前停止，已构建的镜像、网络或空卷可能保留。这些检查都不调用模型。

## Linux 会话能否访问引擎

`docker compose version` 和 `make local-config` 都可以在连不上 Engine 时通过。启动前，在将要运行 Make 的终端核对 `docker context show` 和 `docker info --format '{{.ID}}'`。确认引擎归属后再继续。

若访问本机 `/var/run/docker.sock` 报 `permission denied`，先运行 `id -Gn`，再运行 `id -Gn "$(id -un)"`。只有第二条列出 `docker` 时，账号已有该组，当前会话还没刷新。复用 SSH 连接可能保留旧会话。重新登录或按 [Docker 的 Linux 说明](https://docs.docker.com/engine/install/linux-postinstall/#manage-docker-as-a-non-root-user)运行 `newgrp docker`，在新 Shell 里重新核对引擎 ID。

两条都没有该组时，请维护者确认访问方式。常规 Docker 的 `docker` 组具有宿主 root 级权限。不要把 socket 改为所有用户可写。

## 启动默认栈

先运行 `docker buildx version` 和 `docker info --format '{{.ID}}'`，记录 Engine、数据根和项目名（默认 `switchback-m1`）。[无法访问引擎时先查会话](#linux-会话能否访问引擎)。只改项目名仍会共用 Worker 网络名、本地镜像标签和端口。已有部署时，另用独立 Engine 和新工作目录。

核对宿主端口是否空闲。默认 Web 用 `4173`，Backend 用 `8080`，Langfuse 用 `3000`，Grafana 用 `3001`。特别留意 [Compose 端口映射](../../deploy/local/compose.yaml)，宿主的 `9090` 给 Langfuse 对象存储，`9091` 才转到 Prometheus 容器的 `9090`。

确认当前 shell 没有 `SWITCHBACK_WORKER_IMAGE` 覆盖，启动命令会把新构建的 Worker 镜像 ID 写入配置。默认栈只用 [测试仓库](../../test/fixtures/m1/workspace-repository)，设置过 `SWITCHBACK_REPOSITORY_BUNDLE` 时改用[快照启动](../runbooks/repository-coding.md#启动和停止快照栈)。

```sh
make local-up &&
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml ps
```

启动命令成功后，分别检查 Web、Backend 和经 Web 代理读取的首页。端口有调整时使用实际映射。

```sh
(
  result=0
  for url in http://127.0.0.1:4173/healthz http://127.0.0.1:8080/healthz \
             http://127.0.0.1:4173/api/v1/views/home_dashboard/index; do
    code=$(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' "$url") || result=1
    printf '%s  %s\n' "$code" "$url"
    [ "$code" = 200 ] || result=1
  done
  exit "$result"
)
```

三次 `curl` 都成功且状态码均为 `200` 时整段退出 `0`，再打开[本地工作台](http://127.0.0.1:4173/)。检查不调用模型。准备下单时核对[当前工作区、执行器和费用](delivery.md#创建任务)。

任一项失败时仍列出其余结果，整段退出 `1`。收到 `200` 后传输中断也算失败。刚启动时 Web 可能已返回 `200`，Backend 连接却被重置，首页返回 `502`。等几秒，只重跑上面的三项检查。若仍失败，先核对 Backend 状态和数据库迁移是否成功。

`SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED` 默认为 `0`。若 `.env` 设为 `1`、shell 显式设为 `0`，Compose 为 Backend 解析出 `0`。已运行进程不会因配置解析自动更新。[隔离 relay 恢复](../architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)还有额外条件。

## 停止自己启动的默认栈

先核对 Engine、项目、挂载和借用中的服务，处理本次[可以关闭的空闲会话](../operations/worker-session-close.md)。**服务容器可写层里的数据会丢失。** 先保存需要保留的内容。

确认无人使用后，在原目录和启动环境中执行 `make local-down`。它直接读取 `deploy/local/.env` 和 `deploy/local/compose.yaml`，不会初始化，也不读取 `LOCAL_COMPOSE_FILE`。如果原配置丢失，先找回原文件。使用过覆盖文件的部署要沿用启动时的完整清单。

默认命令没有 `-v`，保留 PostgreSQL 等命名卷与宿主挂载目录。旧版 `switchback-migrate` 还可能挂有不带项目标签的匿名卷。停栈前从容器挂载记录核对归属，不要按「无标签」批量删除。

停栈后用原 Compose 命令的 `ps -a` 核对服务，再单独检查 Worker 容器、账号卷、镜像和宿主数据的归属。保留项注明维护者、用途和复查时间。

[启动目标](../../Makefile) · [默认 Compose](../../deploy/local/compose.yaml) · [按症状排查](troubleshooting.md)
