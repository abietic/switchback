# 验证一次改动

从仓库根目录开始。先用[风险场景](scenarios.md)确定需要覆盖的成功与拒绝分支。命令以 [Makefile](../../Makefile)、[前端脚本](../../web/package.json)和 [CI](../../.github/workflows/ci.yml) 为准。CI 使用 Go 1.26.4、Node.js 24.17.0 和 Python 3.12。

## 按问题选命令

| 改动 | 检查 | 限制 |
| --- | --- | --- |
| 文档、导航、项目技能 | `make docs-check`、`git diff --check` | 检查链接、技能、示例语法和常用 Make 目标。快照命令另跑 `make python-check`。复跑修改的安全示例，检查图的实际渲染 |
| CodeGraph 入口 | `make codegraph-status`，必要时 `make codegraph-init`，再 `make codegraph-smoke` | 确认查询结果对应当前工作树 |
| Task 状态 | `go test -count=1 ./internal/taskorchestration/domain` | 覆盖状态与权限判定，不写数据库 |
| 快照与 relay 权限 | 下方定向测试 | 不启动 Worker，也不验证故障后的真实重连 |
| 协议、迁移、镜像锁 | `make generated-protocol-check migration-check worker-image-check` | 迁移命名与段落检查不能替代升级旧库 |
| Go 代码 | `make fmt-check unit race vet` | `unit` 使用 `-short`。竞态测试需相应工具链 |
| 修改 `internal/architecture`、`internal/localproduct` 或 `test/acceptance/observability` 的 Go 测试 | 运行[测试分组检查](../ci.md#从本地复核) | `make verify` 不包含这项 CI 检查。新增测试也要[复核清单和分组](../ci.md#观测测试清单如何更新) |
| Python 套件 | `make python-check` | [测试入口](../../scripts/test-python-suites)遇到零发现、跳过或失败会停。首报 relay 用 `127.0.0.1` 临时端口，禁止监听时后续套件也没跑 |
| OpenSpec | `make openspec-check` | 使用锁定版本，首次运行可能需要 npm 下载 |
| 公开发布 | `make publication-check`，提交后按[分支起点](../ci.md#从本地复核)运行 `make publication-check-history` | 分别查工作区与暂存区、本次新增的提交。后者需要完整历史 |

```sh
go test -count=1 ./internal/localproduct -run '^(TestRepositorySnapshotToolAndBackend|TestCodexRelayRecoveryRequiresExactSettledSession|TestCodexRelayRecoveryNeverDispatchesQueuedWork)$'
```

## PostgreSQL 与完整 Go 回归

为 `SWITCHBACK_TEST_DATABASE_URL` 指定独立、允许测试改写的 PostgreSQL 数据库。不要指向常驻栈或业务库。`make integration` 运行带 integration 标签的测试。要按 CI 口径查跳过，先确认连接，再在 Bash 运行以下命令。日志仅保存在本机私有目录。

```bash
(
  set -euo pipefail
  : "${SWITCHBACK_TEST_DATABASE_URL:?set a dedicated test database}"
  psql "$SWITCHBACK_TEST_DATABASE_URL" -v ON_ERROR_STOP=1 -c 'select 1'
  output=$(mktemp -d)
  printf 'Evidence directory %s\n' "$output"
  go test -json -count=1 -tags=integration ./... | tee "$output/integration.jsonl"
  ./scripts/check-integration-json "$output/integration.jsonl"
)
```

`make verify` 汇总 [Makefile](../../Makefile) 中的仓库检查，包含 integration。它没有执行上面的 CI 日志判定，也没有启动生产 Web、浏览器或真实模型。

## 生产 Web 与浏览器

保留完整 Git 工作树。[跨模块测试](../../web/src/app/migrationCloseout.test.ts)要读编排、后端源码和手册，还会运行 `git grep`。仅复制 `web/` 会缺文件。先从仓库根目录安装锁定依赖并检查组件和构建。`npm ci` 会重装 `web/node_modules`。

```sh
(
  cd web && npm ci && npm test && npm run build
)
```

等 `npm ci` 成功再安装 Chromium。提前运行 `npx` 可能下载其他版本的 Playwright。首次下载需要联网。Linux 缺少系统库时，若允许安装系统包，把下方安装命令换成 [CI](../../.github/workflows/ci.yml) 使用的 `npx playwright install --with-deps chromium`。

```sh
(
  cd web &&
    unset PLAYWRIGHT_BASE_URL &&
    npx playwright install chromium &&
    npm run test:browser
)
```

[浏览器测试](../../web/playwright.config.ts)自己启动 Vite，要求 `127.0.0.1:4174` 空闲。设置 `PLAYWRIGHT_BASE_URL` 会跳过自建服务，所以上例在子 shell 中清除它。[日常开发](../../web/vite.config.ts)默认用 `4173`，`/api` 代理到 `8080`。分别报告组件、构建、浏览器与[实际部署](../status/README.md)结果。
