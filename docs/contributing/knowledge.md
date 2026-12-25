# 知识与能力治理的开发约束

以下条目约束对应范围的设计和实现。先在[源码导航](../agent-navigation.md)核对入口、profile 和版本，部署覆盖见[验收记录](../status/README.md)。

## Evolution 与 Inspiration 约束

- Evolution 只能从可追踪来源生成 Truth，每条 Truth 需要 source_trace、scope、confidence、version。
- Evolution 拥有 Truth 生命周期和读取能力。
- Evolution + PostgreSQL 拥有 ContextCandidate、不可变 ContentRevision、审核、tombstone、审计和用户 Memory 看板；只有批准后的 active revision 才投影到 OpenViking，并记录 projection/snapshot 状态。
- Evolution 可用模型对 TruthCandidate 作出自动发布或人工审核建议，但模型没有发布权。MemoryPublicationPolicy 只允许 `explicit_preference`、`verified_descriptive_fact`、`entity_alias` 和带强制 TTL 的 `ephemeral_project_state` 进入自动发布候选；还必须满足低风险、非敏感、无冲突、scope 不扩张和证据门槛。
- 自动发布证据必须是用户明确原话、权威来源或确定性运行验证之一；模型推断、摘要、置信度或重复行为本身不能单独授权自动发布。`explicit_preference` 只能表达低风险选择倾向，不能授予权限或编码生产/外部副作用、强制流程和行为边界。
- 推断偏好、行为/流程/Instruction、Skill、权限安全、生产/外部操作、跨用户或 org scope、敏感信息、失败案例归纳、主观评价、冲突或低置信内容必须进入人工审核或拒绝。动态事实按 policy 设置 `refresh_after`，`ephemeral_project_state` 必须设置 `expires_at`；过期内容不得继续进入 ContextPack。
- Memory 治理 UI 分为 MemoryLibrary 和 ReviewInbox。Library 按 user/workspace/project scope 展示 active/disabled/expired Memory；Inbox 将 Memory、Procedure、Instruction、Skill 分 lane，展示 diff、证据、风险、冲突、scope/ACL 变化、策略判定和审核历史。
- user-scope Memory 由本人治理；workspace/project 内容需要对应 owner/reviewer 权限。批量 reject/disable 可在逐条鉴权与 expected revision 校验后执行；批量 approve 仅允许同 scope、同 policy revision、同低风险 Memory 类型且无敏感/冲突/scope 扩张的 ReviewTask。Procedure、Instruction、Skill、权限安全、跨 scope 和冲突内容禁止批量批准。
- 看板编辑生成新 ContentRevision；disable 移除 active projection，delete 写 tombstone，restore 生成新的 active revision。批量命令按 item 返回成功/失败，禁止静默部分成功。P0 不设置阻塞式审核 SLA，只显示 age/摘要提醒；待审内容永不进入 ContextPack。
- InstructionPolicy 和 SkillPackage 的生成或修改必须人工审核。Evolution 生成的 Skill 完成人工发布审核后，可在批准 scope 内免去第二次安装提示，但不能把“Evolution 生成”当作自动发布许可。
- 不要把一次失败、临时状态或未经验证推测沉淀为长期规则。
- Truth 应支持过期、覆盖、删除、人工审核或回滚；用户看板操作先修改 Switchback RDBMS，再通过 Outbox 同步 OpenViking，不能让 UI 直接修改 OpenViking。
- Inspiration 是 P2 experimental 且必须 capability-gated；Assistant/Worker/ContextPack 在其缺失、停用或无候选时正常工作。保留设计采用独立 Git repository、YAML InspirationEntry、Markdown context、确定性 `INSPIRATION_INDEX.md` 与可重建 ResourceRecord/OpenViking 投影；语义变更走 PR/CODEOWNER，完整文档由 lark-cli/Skill 读取。main merge 使用 webhook fast path，周期 reconciliation 按 head/last projected SHA 修复漏事件。没有真实 Workspace 使用证据前不得建设完整 connector/自动摘要链路。
- 对外部文档、飞书资料、妙记等来源要保留权限和来源信息。

## Skill 安装与管理约束

- 预装 Skill 不需要额外用户安装确认。Evolution 生成或修改的 Skill 必须先通过人工内容/安全审核；审核发布后，在批准 scope 内不再要求重复安装确认，但仍必须通过平台策略、权限和来源检查。
- 其他 Skill 默认需要用户手动批准；用户在与 Assistant 的明确交互中要求安装，视为可审计的 `CapabilityInstallGrant`。
- Assistant 和 Worker 只能通过 Skilling 内部 API 搜索、请求安装、启停、升级和回滚 Skill，不得绕过控制面直接修改用户能力配置。
