# 公开仓库的 CI 与发布检查

[CI 工作流](../.github/workflows/ci.yml)在 PR 和向 `master` 推送时运行。`Required` 汇总五项工作，缺失、跳过或未成功都会被拒绝。检查的是该次工作流对应的提交。要核实现场部署，另查[验收记录](status/README.md)。

| 工作 | 判断依据 |
| --- | --- |
| Static & Contracts | 格式、协议、迁移、镜像锁、vet、公开内容、OpenSpec、文档和技能、观测测试清单及 Python 套件 |
| Go Unit & Race | 运行 `make unit` 与 `make race`，`GOFLAGS=-count=1` |
| PostgreSQL Integration | 固定的 PG 17.10 amd64 镜像，先验证连接，再用[日志检查器](../scripts/check-integration-json)核对完整结果和零跳过 |
| Production Web | 从 `web/` 安装锁定依赖、运行测试并构建 |
| Browser | Playwright 和 Chromium 执行生产 Web 的浏览器用例 |

## 从本地复核

在含完整公开历史的工作树根目录执行。需要 Git、Go、Python、Make、sh、Bash 和 ripgrep。浅克隆使用 `make docs-check` 可检查当前文档，省去对历史 Git 对象的读取。其余分组见[验证流程](contributing/verification.md)。

```sh
make docs-check-history
make publication-check
make python-check
GOMAXPROCS=2 ./scripts/check-observability-test-groups --manifest test/acceptance/observabilitygroups/baseline-v1.json
go test -count=1 ./test/acceptance/observabilitygroups
```

[公开内容检查](../scripts/check-publication-ready)针对受跟踪文件查旧产品名、特定私有邮箱与路径、环境文件、密钥文件和超过 1 MiB 的文件。[凭据扫描](../scripts/check-secrets)还检查隐藏及忽略路径，排除 Git 元数据。命中时只显示文件名与固定提示，遍历或扫描失败也会阻断。发布前仍需人工审阅私有信息和运行材料。

`make python-check` 运行的目录与顺序以[套件入口](../scripts/test-python-suites)为准。CI 使用 Python 3.12 标准库，[执行器](../scripts/run-python-suite.py)遇到空发现、跳过、导入错误或测试失败都会报错。

排查具体失败时，可以直接查[初始化与密钥保护](../test/acceptance/localbootstrap/test_bootstrap_env.py)、[仓库快照和文档示例](../test/acceptance/repositorycoding/test_repository_workspace.py)或[候选晋级](../test/acceptance/repositorycoding/test_candidate_release.py)的回归测试。

## 观测测试清单如何更新

[当前清单](../test/acceptance/observabilitygroups/baseline-v1.json)记录包、受保护函数的规范化 AST 摘要与测试分组。验证器检查重复键、未知字段、缺项、断言或构建条件变化，并编译相应分组。清单模式不依赖私有祖先提交。需要调整时逐项复核旧函数、对应改动和分组差异。CI 不会自动重写期望值。

仅当保留了已评审的 Git 基线且明确要核对或导出时，使用下面的命令。`BASE_COMMIT` 指向该基线，`OUTPUT_JSON` 使用新的输出文件。不得用待检查的 HEAD 代替基线。

```sh
./scripts/check-observability-test-groups "$BASE_COMMIT"
./scripts/check-observability-test-groups --export-manifest "$BASE_COMMIT" "$OUTPUT_JSON"
```

[构建来源工具](../test/acceptance/observabilitybuild/)仍有自己的祖先检查。测试用合成提交和模拟 Docker 验证构建机制与拒绝路径。真实构建、原生容器验收和模型调用各自需要对应运行证据。详见[历史取舍](history/verification.md)。
