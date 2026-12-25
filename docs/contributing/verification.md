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
| Python 套件 | `make python-check` | [测试入口](../../scripts/test-python-suites)列出实际目录。零发现、跳过和失败均报错 |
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

需要 Node.js、npm 和匹配的 Chromium。`npm ci` 会重装当前目录的依赖。首次使用 Playwright 时在 `web/` 执行 `npx playwright install chromium`。

```sh
(
  cd web && npm ci && npm test && npm run build && npm run test:browser
)
```

把组件测试、构建、浏览器用例和[实际部署验收](../status/README.md)分开报告。需要真实模型、隔离 Engine 或故障注入时，按[部署与操作入口](../guides/README.md)先核对范围。
