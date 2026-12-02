# Switchback 运行进度入口

仓库编码与自举按[实施计划](../superpowers/plans/2026-12-03-repository-coding-and-codex-login.md)推进。Switchback 与 YHC 两个固定提交已完成[容器交付与独立复测](repository-coding-2026-12-03.md)。固定提交导入和补丁复测见[运行手册](../runbooks/repository-coding.md)。

**正式首报（2026-11-23）**：同一 Task 的正式报告、Trace、模型观测以及生产页面 Accept 后刷新为 `completed` 均已验证。验收范围和后续项见[首报验收记录](first-report-acceptance-2026-11-23.md)。以下 G0–G7 保留为历史记录。

本次采用分层交付：主分支保存已完成的已提交功能与进度；新增容量切片保存在独立功能 PR，完整 PG 验证仍有未集成执行入口及旧夹具失败。这里的运行进度描述该切片，不表示它已全部进入主分支或通过验收。

最新实际 CI 发现另两项问题：RUN-052 为 Go/Python Engine 文件合同不一致（代码修复已通过定向测试，旧候选需更新）；RUN-053 为驻留后续 Turn、返工、续作、恢复等生产 owner 尚未接通。保留原有拒绝，不删除或改弱测试来制造全绿。

_截至 2026-11-05；运行状态与仓库发布状态分开跟踪。_

---

当前产品完整验收仍未完成。历史已有真实 Engine ready、有限 namespace 诊断和原生 PostgreSQL 局部成功；历史候选的 sealed main 尚未启动；包含 RUN-052 修复的新kit/bundle已完整构建，维护载体/seal/reader仍在重绑，G2–G7 均待验。最近两次停止发生在宿主控制器，不能记作新的 Engine 产品故障。

## 📋 当前状态

| 项目 | 结论 | 关联 |
| --- | --- | --- |
| 最后成功步骤 | 历史候选完整验封 EXIT0；154.816 秒，未进入 sealed main；新候选未验封 | G1 / RUN-049、051 |
| 最新控制器 | 旧绑定 v2 reader 离线 9 项通过、独立 C0/I0/M0；新候选组装后须重绑 | G0 / RUN-051 |
| 当前阻塞 | 新20二进制和kit/bundle已构建；继续完成维护载体、seal和RUN-051控制器重绑，尚无新真实收据 | G2–G5 |
| 当前产品验收 | Worker exact-CID Start、ACP、Task→正式报告→页面接受→同 Task 观测仍待真实证明 | G6–G7 / RUN-050 |
| 下一次具体实跑 | 新候选及重绑控制器就绪后，在新的明确单次授权内 fresh 验封并单次调用 sealed actual 入口；优先验证支持的 initial 闭环 | [执行清单](runtime-checklist.md#下一次单次执行) |
| 停止条件 | 任意失败或效果 unknown 立即结束；不续跑、不重试、不做失败后 guest 读回或 Stop | [执行清单](runtime-checklist.md) |
| 仓库同步与 CI | 公开主线完整六项CI通过，public/严格Required/PR/管理员约束及密钥保护已读回 | [发布清单](runtime-checklist.md#仓库同步与-ci) |

[2026-11-05仓库交付与CI记录](repository-delivery-2026-11-05.md)提供实际提交、CI和新候选身份。

## 🔗 跟踪方式

- [运行问题表](runtime-issues.tsv)：RUN-001–RUN-053 稳定 ID，保留症状、根因、修复、离线状态、真实状态与下一门禁。53 是问题/门禁条目数，不是实跑次数。
- [2026-11-02 运行复盘](2026-11-02-runtime-progress.md)：阶段成果、根因、最后成功步骤与当前证据边界。
- [运行及发布清单](runtime-checklist.md)：G0–G7 与仓库同步/CI 的可更新单入口。

后续优先执行已明确的真实路径；有新失败时更新对应 RUN-ID、最后成功动作、未知 effects 与下一动作，不再以新增报告或重复封存代替产品进度。缺少当前证据的门禁保持 pending，不以旧候选或模型运行升级。

## 📚 证据说明

本目录是既有报告与收据的公开摘要，未在整理时重跑历史脚本、测试或真实环境。离线测试数字和历史真实成功均来自既有记录。原始本地收据、授权记录和审计保留在私有侧：**private evidence retained, not publicly reproducible**。本目录不提供虚构的公开证据链接，也不授权启动 VM、改分区或调用模型/provider。
