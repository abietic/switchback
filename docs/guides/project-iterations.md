# 按项目版本发起迭代

生产 Web 默认只展示项目登记元数据。只有运维显式设置
`SWITCHBACK_REVIEW_PROJECTS_CATALOG`，并在目录中保留由
`scripts/review-projects` 生成、未被修改的 `base/manifest.json` 与
`base/source/`，版本才会显示为“可迭代”。未配置快照的版本仍可浏览，页面会显示“仅登记”及原因。

## 最小离线配置

目录由 Backend 读取，不能是符号链接；项目键使用小写字母、数字、`_` 或 `-`。每个登记版本的目录形状为：

```text
registry/<project>/profile.json
registry/<project>/base/manifest.json
registry/<project>/base/source/...
```

`profile.json` 中的 `project`、完整 `commit`、源码摘要和 `deployment` 必须与快照 manifest 一致。多个版本可放在项目目录的版本子目录中，每个版本拥有自己的 `profile.json` 和 `base/`。Backend 会重新计算源码摘要，拒绝越界、符号链接、非普通文件、提交或摘要漂移；这些路径和内容不会返回浏览器，也不会挂载给其他项目的 Worker。

```sh
python3 -IB scripts/review-projects --catalog "$REGISTRY" register alpha \
  --repo "$ALPHA_REPO" --commit "$ALPHA_COMMIT" --verifier "$VERIFIER" \
  --required unit --max-checks 12
SWITCHBACK_REVIEW_PROJECTS_CATALOG="$REGISTRY" \
  SWITCHBACK_REPOSITORY_SNAPSHOT="$LEGACY_SNAPSHOT" \
  ./switchback-backend
```

离线回归可将第二个版本登记到 `alpha/versions/<commit>/`，再为 `beta` 登记同一完整提交和相同源码摘要；不要把 `registry`、`base` 或 `source` 作为请求参数。浏览器与 Worker 只接触服务端为 Task 解析出的 `source/`，不会读取登记目录的上层路径。

旧的 `SWITCHBACK_REPOSITORY_SNAPSHOT` 路径仍是默认单快照兼容路径。没有目录配置时，项目页不可用，但原任务建单与手动 Accept 不改变。

## 验证清单

在独立临时目录中准备两个合成项目、每个项目两个版本，确认：

- 项目页可切换项目和完整提交；无本地快照的登记版本明确不可用。
- 发起迭代页锁定项目、Workspace、完整提交和 `sha256:` 摘要，刷新或重连不会改写目标。
- 服务端拒绝权限撤销、摘要漂移、manifest 不一致、符号链接、越界路径和同幂等键改目标。
- 交错提交后的 Worker 工作副本分别包含所选项目版本，补丁只能相对于该版本基线生成。
- 丢失响应重试同一幂等键只回读原 Task；项目页历史只按租户、身份、项目、Workspace 和完整提交回看。

本变更只要求离线回归，停在人工验收，不启动真实模型、不部署、不发布。

可复跑命令（依赖已在本机缓存时才执行，不下载依赖）：

```sh
/usr/local/go/bin/go test -count=1 ./internal/localproduct ./internal/gateway/adapter/postgres ./internal/gateway/http ./internal/gateway/http/subscription ./internal/taskorchestration/application ./internal/taskorchestration/domain
cd web && npm ci --offline && npm test && npm run build
cd web && npx --no-install playwright test tests/projects-flow.spec.ts
```

真实 PostgreSQL 回归另外使用 `SWITCHBACK_TEST_DATABASE_URL` 并加 `-tags=integration`；本说明不代替人工验收，也不启动数据库、浏览器下载、模型或部署。

启用项目快照时，自动 Argus 补丁审阅组合会在 Backend 启动时明确拒绝，避免把固定单快照当成其他 Task 的基线；交付仍保留原手动 Accept。
