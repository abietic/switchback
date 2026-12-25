# CI 与发布检查

[CI 工作流](../.github/workflows/ci.yml)在 PR 和向 `master` 推送时运行。`Required` 汇总五项工作，缺失、跳过或未成功都会被拒绝。检查的是该次工作流对应的提交。要核实现场部署，另查[验收记录](status/README.md)。

| 工作 | 判断依据 |
| --- | --- |
| Static & Contracts | 格式、协议、迁移、镜像锁、vet、公开内容、OpenSpec、文档和技能、观测测试清单及 Python 套件 |
| Go Unit & Race | 运行 `make unit` 与 `make race`，`GOFLAGS=-count=1` |
| PostgreSQL Integration | 固定的 PG 17.10 amd64 镜像，先验证连接，再用[日志检查器](../scripts/check-integration-json)核对完整结果和零跳过 |
| Production Web | 从 `web/` 安装锁定依赖、运行测试并构建 |
| Browser | Playwright 和 Chromium 执行生产 Web 的浏览器用例 |

## 从本地复核

从仓库根目录开始。只检查当前文档和技能，准备 Git、Make、Python 3、`sh` 和 Bash，运行 `make docs-check`。`pinned sources (not resolved)` 表示还没核对固定版本的文件。

**浅克隆先补历史。** 运行 `git rev-parse --is-shallow-repository`。只在结果为 `true` 且 `origin` 是 Switchback 公共仓库时运行下面这段。它会联网，保留当前分支和工作区改动。看到 `false` 再做历史检查。使用 fork 时把 `origin` 换成指向公共仓库的远端。

```sh
git fetch --unshallow origin master &&
  git rev-parse --is-shallow-repository
```

下面一组还用到 Bash、OpenSSL、ripgrep（`rg`）和 Go。首次编译可能要联网下载模块，Python 的 relay 测试会监听临时回环端口。整段在首个失败处停下，后面的项目仍待运行。其他分组见[验证流程](contributing/verification.md)。

```sh
make docs-check-history &&
  make publication-check &&
  make python-check &&
  GOMAXPROCS=2 ./scripts/check-observability-test-groups --manifest test/acceptance/observabilitygroups/baseline-v1.json &&
  go test -count=1 ./test/acceptance/observabilitygroups
```

改了本地编排或密钥路径时，用 Docker CLI 和 Compose 插件运行 `bash scripts/test-local-compose`。它在临时副本用真实 Compose 核对路径、权限、快照和镜像 ID，拦截 Engine 操作。实际挂载能否读写还要在[独立部署](guides/local-stack.md)验证。

改了 YHC 录屏入口时，安装 `jq` 后运行 `bash scripts/test-yhc-report-review-browser`。它用替身检查无效参数、证据目录和清理通知。macOS 上请用系统的 `/bin/bash` 复测，无需 Lima 或浏览器。

[发布检查](../scripts/check-publication-ready)分两步。第一步 `make publication-check` 同时核对工作区里的受跟踪文件和暂存区。先把准备提交的新文件纳入 Git。暂存后又编辑过的文件会检查两个版本。[凭据扫描](../scripts/check-secrets)还检查隐藏和忽略的文件，排除 Git 元数据。

首次提交前确认 Git 使用可公开的署名和邮箱，可用 `git config --local` 只为这个仓库设置 `user.name` 和 `user.email`。第二步在已有提交的功能分支上执行。下面从公共仓库取回 `master`，即使单分支克隆里没有 `origin/master` 也能用。

```sh
git fetch --no-tags origin master &&
  base=$(git merge-base FETCH_HEAD HEAD) &&
  PUBLICATION_BASE="$base" make publication-check-history
```

CI 使用 PR 目标提交或推送前的 `master`，检查从起点之后到 `HEAD` 的提交说明、作者与提交者、变更路径和文件内容。中间提交写入的内容，后续再删除也会触发检查。浅克隆、起点缺失、非祖先或范围为空都会失败。已在 `master` 上时，只复核最新一次合入可用 `PUBLICATION_BASE="$(git rev-parse HEAD^)" make publication-check-history`。

检查会拒绝已知的旧标识与提交引用、本机邮箱和个人路径、环境与密钥文件，以及超过 1 MiB 的文件。`.env.example` 仍须通过内容检查。身份和提交的比对使用摘要，失败提示省略命中原文。规则覆盖已知样本，发布前仍须人工审阅新增信息和运行材料。

提示 `in commit` 时核对该提交的作者与说明。提示 `in blob` 时，在本机用 `git ls-files --stage` 查暂存文件，或用 `git rev-list --objects "$base..HEAD"` 查分支上的对象，按提示中的 ID 前缀定位文件。避免把原始内容贴到 CI 日志。

`make python-check` 运行的目录与顺序以[套件入口](../scripts/test-python-suites)为准。CI 使用 Python 3.12 标准库，[执行器](../scripts/run-python-suite.py)遇到空发现、跳过、导入错误或测试失败都会报错。

排查具体失败时，可以直接查[初始化与密钥保护](../test/acceptance/localbootstrap/test_bootstrap_env.py)、[仓库快照和文档示例](../test/acceptance/repositorycoding/test_repository_workspace.py)或[候选晋级](../test/acceptance/repositorycoding/test_candidate_release.py)的回归测试。

## 观测测试清单如何更新

[当前清单](../test/acceptance/observabilitygroups/baseline-v1.json)记录包、受保护函数的规范化 AST 摘要与测试分组。验证器检查重复键、未知字段、缺项、断言或构建条件变化，并编译相应分组。清单模式在浅克隆中也能运行。需要调整时逐项复核旧函数、对应改动和分组差异。CI 不会自动重写期望值。

仅当保留了已评审的 Git 基线且明确要核对或导出时，使用下面的命令。`BASE_COMMIT` 指向该基线，`OUTPUT_JSON` 使用新的输出文件。不得用待检查的 HEAD 代替基线。

```sh
./scripts/check-observability-test-groups "$BASE_COMMIT"
./scripts/check-observability-test-groups --export-manifest "$BASE_COMMIT" "$OUTPUT_JSON"
```

[构建来源工具](../test/acceptance/observabilitybuild/)要求候选包含 [Switchback 根提交](https://github.com/abietic/switchback/commit/cf6571aaf2999b632831870b6b0e10e265a2fb6a)。`make publication-check-history` 还会用当前检出和无关的 Git 仓库核对这条边界，不启动 Docker。真实构建、原生容器验收和模型调用各自需要相应的运行证据。详见[历史取舍](history/verification.md)。
