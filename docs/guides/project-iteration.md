# 项目迭代入口（本地模拟）

Backend 可选读取 `SWITCHBACK_REVIEW_PROJECTS_CATALOG` 指向的 operator-owned `review-projects` 目录。每个 `profile.json` 可配置 `project`、`display_name`、`commit`、`digest`、`required`、`max_checks`、`authorization_scope`、`deployment` 和 `allowed_users`；版本子目录可登记多版。Backend 只返回项目、提交、源码摘要、必检项、自查上限、授权范围和部署映射；本机路径、评测器、秘密、隐藏用例和快照内容永不进入响应或日志。任务标题从 `tasks.task_spec_snapshot #>> '{title}'` 读取，不能从不存在的 `tasks.title` 列读取。

未配置目录时，`GET /api/v1/projects` 返回 `503 project_catalog_unavailable`，任务页原有普通建单能力保留。配置目录后，所有指向该 Workspace/提交的建单都必须由服务端重新核对当前用户、项目、Workspace、部署映射、登记版本和实际源码摘要；客户端省略摘要也会被拒绝，不能从普通建单入口绕过。非当前版本只读显示原因。历史查询失败返回 `503 project_history_unavailable`，确无历史返回 `tasks: []`。

本地验证（不接真实账号/上游、不启动常驻部署）：

```sh
go test -count=1 ./internal/gateway/http ./internal/localproduct
cd web && npm ci && npm test && npm run build
cd web && npx playwright install chromium && npm run test:browser
```

浏览器回归使用合成项目目录（含 30 个项目、同名/共用 Workspace、两个身份、目标变化、双击和丢响应场景）；结束后停在人工验收，不执行发布、部署或 Accept。
