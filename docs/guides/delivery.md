# 在工作台验收或返工

先确认选中的是哪次交付。`delivered` 表示已有结果等待处理，`completed` 表示 Task 已完成。手动验收的 Task 由发起人操作。查看历史版本或拥有评审回执都不会获得验收权限。

## 先对齐版本

1. 从 Task 打开 Worker 详情。核对 Task、交付 revision、WorkerRun 和 Artifact。多个报告按报告系列和版本分别看，比较补丁时分别核对两侧摘要。
2. 检查正文或 diff，按需查看对应版本的 Argus 意见。没有回执时不能记为评审通过。评审的判定与 Task 的状态分开记录。接入方式见[报告评审](../runbooks/delivery-review-feedback.md)和[补丁评审](../runbooks/delivery-review-feedback.md#run-automatic-static-patch-reviews)。
3. 如果是 patch，选择“下载产物”，从交付基线[重放并独立复测](../runbooks/repository-coding.md#复测冻结补丁并晋级候选)。版本、摘要或复测结果不一致时保留证据，先停止验收。

## 再决定是否接受

下图只画手动交付。验收完成原 Task。返工保留 Task，用新 Run 产生下一版。历史版本供回看。

```mermaid
flowchart TD
    V["核对版本、产物与复测结果"] --> C{"是当前待验收版本？"}
    C -->|否| H["回看历史或刷新当前交付"]
    C -->|是| D{"满足验收条件？"}
    D -->|是| A["发起人选择「验收」"]
    A --> T["刷新同一 Task，确认 completed"]
    D -->|否| R["会话仍有效时，填写要求并选择「要求返工」"]
    R --> N["同一 Task，新 WorkerRun"]
```

- **验收** 会结束该 Task。提交后刷新原 Task 并核对状态。仅收到 HTTP `202` 还缺少最终状态。验收不等于合入补丁，也不会自动关闭 Session。
- **要求返工** 时写清需要改什么、如何复测。可用“定向返工”选产物，或用“据此返工”引用一条意见。再次核对返工目标再提交。新结果要用自己的 revision、Artifact 和评审记录。
- **状态过期或响应丢失** 时，先查原命令结果和最新状态。遇到 `stale_target` 重新核对版本。不要把旧命令换个 revision 自动发送。
- 工作已结束且 Session 空闲时，可[单独关闭会话](../operations/worker-session-close.md)。关闭后仍能回看历史。

[状态判定](../../internal/taskorchestration/domain/acceptance.go) · [操作入口](../../web/src/features/worker/WorkerDetailPage.tsx) · [产物与版本比较](../../web/src/features/worker/workbench/ArtifactWorkbench.tsx)
