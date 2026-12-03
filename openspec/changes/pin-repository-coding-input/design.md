## Decisions

详细设计和分阶段成功标准在[仓库编码与账号计划](../../../docs/superpowers/plans/2026-12-03-repository-coding-and-codex-login.md)。操作者拥有仓库和完整提交选择权。Backend 从只读快照计算现有文件树摘要，派发时将 Git SHA 作为 WorkspaceRevision。扩展镜像按仓库选择 Go 工具链。独立复测只接收指定 SHA 与经过 SHA-256 校验的冻结补丁。

## Rollback

专用部署移除 repository Compose override 即可回到 fixture 配置。先处理该部署的活动 Session，保存已交付 Artifact 与数据库。该改动沿用既有表结构。
