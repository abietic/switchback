# 启动默认本地工作台

只在受信任的单用户本机运行。Backend 可以操作 Docker Engine，Worker 默认能访问宿主可达的网络，见 [ADR 0066](../adr/0066-trust-full-worker-network-in-single-user-local-profile.md)。[个人订阅、独立首报和多用户部署](README.md)各有自己的启动入口。

## 先检查配置

在仓库根目录准备 Make、OpenSSL、Docker 和 Compose。记录使用的 Engine、项目名和数据根。默认项目名是 `switchback-m1`。已有同名部署或端口冲突时，先查清归属。

```sh
docker context show
docker compose version
```

**先保护已有凭据。** 旧版本在 `deploy/local/.env` 中找不到对应路径、也没有预置文件时，会清空备用文件。在旧 checkout 中恢复配置前，先核对[初始化修复](https://github.com/abietic/switchback/pull/44)。

```sh
make local-config
```

`local-env`、`local-config` 和 `local-up` 都会运行[初始化脚本](../../deploy/local/bootstrap-env.sh)，可能创建数据目录、基础 `deploy/local/.env` 和空密钥文件。`local-config` 接着跑 `docker compose config --quiet`。**两份密钥文件都为空时，配置也能通过。** [Assistant 的入口](../../images/assistant-litellm/entrypoint.sh)会在启动 LiteLLM 前拒绝空内容。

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

失败时保留配置，按提示修正后重试。通过后先核对两份文件的来源和内容是否已配置，再决定是否启动。[服务可用](#启动默认栈)、真实模型响应与[发布检查](../ci-public-snapshot.md)各自需要证据。

### 遇到备用密钥提示

脚本分别为 Kimi 和 DeepSeek 选文件。按下表从上往下，命中一项就停止选择。

| 当前条件 | 初始化结果 |
| --- | --- |
| `deploy/local/.env` 已有对应的 `变量名=` 行 | 保留设置。路径空缺或不可用时手动修正 |
| 旧实验目录里有对应预置文件 | 写入预置路径，备用文件保持原样 |
| 备用路径不存在 | 以 `0600` 创建空占位文件，写入路径 |
| 已有空的普通文件 | 只登记路径，保留文件权限和时间 |
| 备用文件有内容，或路径是符号链接、目录等 | 停在 Compose 之前，提示核对相应路径。首次生成的基础配置可能已经存在 |

在受保护的 `deploy/local/.env` 中，确认文件归属后填入**文件的绝对路径**。Kimi 用 `SWITCHBACK_KIMI_KEY_FILE`，DeepSeek 用 `SWITCHBACK_DEEPSEEK_KEY_FILE`。默认备用文件分别是 `.switchback/local/provider/kimi.key` 和 `.switchback/local/provider/deepseek.key`。仅在 shell 中导出变量不会补上脚本检查的配置行。确认后重跑 `make local-config`。不要打印密钥、提交配置或把完整 Compose 输出贴进日志。

## 启动默认栈

`make local-up` 会构建镜像、写入 Worker 镜像 ID 并启动数据库和服务。仅对本次管理的部署执行。

```sh
make local-up &&
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml ps
```

等待服务就绪，再分别检查 Web、Backend 和经 Web 代理读取的首页。端口有调整时使用实际映射。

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

三项请求都成功且均为 `200` 时整段退出 `0`，再打开[本地工作台](http://127.0.0.1:4173/)。单项失败时整段退出 `1`，仍列出其余结果。第三项失败时查 Backend 和数据库迁移。检查没有调用模型。准备下单时核对[当前工作区、执行器和费用](delivery.md#创建任务)。

`SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED` 默认为 `0`。若 `.env` 设为 `1`、shell 显式设为 `0`，Compose 为 Backend 解析出 `0`。已运行进程不会因配置解析自动更新。[隔离 relay 恢复](../architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)还有额外条件。

## 停止自己启动的默认栈

先核对 Engine、项目、挂载和借用中的服务，处理本次[可以关闭的空闲会话](../operations/worker-session-close.md)。**服务容器可写层里的数据会丢失。** 先保存需要保留的内容。

确认无人使用后，在原目录和启动环境中执行 `make local-down`。它直接读取 `deploy/local/.env` 和 `deploy/local/compose.yaml`，不会初始化，也不读取 `LOCAL_COMPOSE_FILE`。如果原配置丢失，先找回原文件。使用过覆盖文件的部署要沿用启动时的完整清单。

默认命令没有 `-v`，保留 PostgreSQL 等命名卷与宿主挂载目录。用原 Compose 命令的 `ps -a` 核对服务，再单独检查 Worker 容器、账号卷、镜像和宿主数据的归属。保留项注明维护者、用途和复查时间。

[启动目标](../../Makefile) · [默认 Compose](../../deploy/local/compose.yaml) · [按症状排查](troubleshooting.md)
