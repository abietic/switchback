# 启动前先选部署

| 需求 | 前提与入口 |
| --- | --- |
| 只检查提交和 patch | [离线重放](first-run.md)，无需 Docker |
| 查看本地工作台与服务 | 本页的默认 Compose，只用于受信任的本机环境 |
| 固定响应走完首报 | [独立 Linux Engine](../../test/acceptance/firstreport/README.md)，经典 overlay2、XFS 项目配额和预置镜像 |
| 用个人订阅执行任务 | [专用订阅部署](../runbooks/codex-subscription.md#正式-task-部署)，独立快照、账号卷和 Compose 覆盖文件 |
| 让两名用户各自连接账号 | [认证与隔离配置](../runbooks/codex-subscription.md#同一个-backend-的两名订阅用户)，核对身份来源和 HTTPS 入口 |

## 先检查配置

从仓库根目录操作。需要 Make、OpenSSL、Docker 和 Compose。选用独立的本机 Engine 和数据根。默认项目名为 `switchback-m1`。如果同一 Engine 已有同名部署或端口被占用，先核对归属，避免覆盖他人服务。Backend 需要 Docker Socket，Worker 可以访问宿主可达的网络，详见 [ADR 0066](../adr/0066-trust-full-worker-network-in-single-user-local-profile.md)。

**先保护已有密钥。** 如果 `deploy/local/.env` 缺失或没有对应的密钥路径，且旧实验目录也没有预置密钥，初始化脚本会清空已有的 `.switchback/local/provider/kimi.key` 或 `deepseek.key`。如果这里已有凭据，先停下，使用新的独立 checkout，或在受保护的配置中明确指定两个密钥文件路径。`local-env`、`local-config` 和 `local-up` 都会运行该脚本。后续配置检查失败也不会撤销文件写入。

```sh
docker context show
docker compose version
make local-config
```

`local-config` 先运行 [bootstrap-env.sh](../../deploy/local/bootstrap-env.sh)，会新建或补充忽略的 `deploy/local/.env` 和本地数据目录，再执行 `config --quiet`。退出码为 0 表示 Compose 可以解析这份配置。找不到预置密钥时脚本可创建空占位文件。检查 `SWITCHBACK_KIMI_KEY_FILE` 和 `SWITCHBACK_DEEPSEEK_KEY_FILE` 指向的实际文件，避免输出凭据值。不要将生成的文件提交或贴进日志。

`SWITCHBACK_SINGLE_RUNTIME_RECOVERY_ENABLED` 在默认 Compose 中取 `0`。例如 `.env` 设置为 `1`、当前 shell 显式设为 `0` 时，Compose 解析出的 Backend 值为 `0`。配置解析不会更新已经运行的容器，专用恢复还要满足[额外条件](../architecture/m1-worker-runtime-recovery-operations.md#隔离-relay-的-codex-冷恢复)。

## 启动默认栈

以下命令会构建镜像、写入 Worker 镜像 ID、启动数据库和服务。仅在确定是本次管理的本机部署时执行。订阅和首报用上表的专用入口。

```sh
make local-up
docker compose --env-file deploy/local/.env -f deploy/local/compose.yaml ps
```

等待服务就绪。未覆盖端口时，分别检查 Web、Backend 和通过 Web 代理读取的首页。端口有调整时使用实际映射。

```sh
curl -fsS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:4173/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' http://127.0.0.1:4173/api/v1/views/home_dashboard/index
```

预期分别返回 `200`。打开[本地工作台](http://127.0.0.1:4173/)查看首页。第三项失败时先检查 Backend 和数据库迁移。三项检查均未提交模型请求。使用真实提供方会消耗相应额度。

## 停止自己启动的默认栈

核对原 Engine、项目、挂载和仍在使用的 Worker。先按[关闭会话](../operations/worker-session-close.md)处理本次可关闭的空闲 Session。确认没有借用中的服务，再在原目录以同一环境执行 `make local-down`。该目标执行 `compose down`，默认保留数据卷。单独核对 sibling Worker、账号卷、镜像和宿主数据的归属。对回滚保留项记下维护者、用途和复查时间。

[启动目标](../../Makefile) · [默认 Compose](../../deploy/local/compose.yaml) · [按症状排查](troubleshooting.md)
