# 为文档任务选择项目技能

| 你要做的事 | 技能 | 可以这样提问 |
| --- | --- | --- |
| 找事实归属、查命令与维护链接 | [`write-docs`](../../.agents/skills/write-docs/SKILL.md) | “把补丁复测补进运行手册，核对两个摘要的参数差别。” |
| 把现有内容改成可照做的步骤 | [`human-agent-docs`](../../.agents/skills/human-agent-docs/SKILL.md) | “从只有下载补丁的读者出发，检查哪里缺前提，改成能判断成败的指南。” |
| 对照回执，判断能否写成通过 | [`review-acceptance`](../../.agents/skills/review-acceptance/SKILL.md) | “按同一版本分开写已交付和活跃 Turn 的中断结果。” |

三项技能随仓库交付，可用 `$write-docs` 等名称点名。它们没有禁用自动选择。客户端是否加载、是否命中某次提问，需要在目标工作区另行观察。未加载时可直接阅读上表中的文件。

## 核对仓库实际提供的内容

在仓库根目录运行。第一条只列 Git 跟踪的项目技能入口，第二条检查当前文档和技能。

```sh
git ls-files '.agents/skills/*/SKILL.md'
make docs-check
```

[skills-lock.json](../../skills-lock.json) 记录第三方来源、路径和摘要。它不能证明本机已安装 Superpowers、Matt Pocock 或 Mermaid 技能。2026 年 7 月的[工具版本与安装记录](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/tooling/project-skills.md)只供追溯。项目技能由[忽略规则](../../.gitignore)逐项放行，不提交机器私有配置。

## 维护规格

非平凡能力变更从 [OpenSpec 变更目录](../../openspec/changes/)选择对应主题。按 proposal、design、specs、tasks 记录目标和验收，再按实际完成情况实施与归档。验证使用 `make openspec-check`，版本以 [Makefile](../../Makefile) 为准。代码仓库中的开发技能不会给运行中的 Assistant 或 Worker 授予安装权限，相关边界见[能力治理](../contributing/knowledge.md)。
