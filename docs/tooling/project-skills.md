# 为文档任务选择项目技能

| 你要做的事 | 技能 | 可以这样提问 |
| --- | --- | --- |
| 找事实归属、查命令与维护链接 | [`write-docs`](../../.agents/skills/write-docs/SKILL.md) | “把补丁复测补进运行手册，核对两个摘要的参数差别。” |
| 把现有内容改成可照做的步骤 | [`human-agent-docs`](../../.agents/skills/human-agent-docs/SKILL.md) | “从只有下载补丁的读者出发，检查哪里缺前提，改成能判断成败的指南。” |
| 对照回执，判断能否写成通过 | [`review-acceptance`](../../.agents/skills/review-acceptance/SKILL.md) | “按同一版本分开写已交付和活跃 Turn 的中断结果。” |

按交付物选一项就够。改错字直接改。查运行状态或启动服务时用[运行手册](../guides/README.md)。如果读者问“这次到底过没过”，先核对原记录，需要改文档时再把结论放回[负责的页面](../contributing/documentation.md)。

可用 `$write-docs` 等名称点名。仓库里有文件、客户端已加载、一次提问实际选中技能是三件事。客户端没加载时，直接读上表对应的 `SKILL.md` 并按步骤操作。这三个入口都随 Git 检出，试用它们无需安装第三方技能、CodeGraph 或 MCP。

## 核对仓库实际提供的内容

在仓库根目录运行。第一条只列 Git 跟踪的项目技能入口，第二条检查当前文档和技能。新环境先看[所需命令和历史检查](../ci.md#从本地复核)。

```sh
git ls-files '.agents/skills/*/SKILL.md'
make docs-check
```

[skills-lock.json](../../skills-lock.json) 记录第三方来源、路径和摘要。它不能证明本机已安装 Superpowers、Matt Pocock 或 Mermaid 技能。2026 年 7 月的[工具版本与安装记录](https://github.com/abietic/switchback/blob/2cfa9fef848bb7e402e3788b49d6b22b33dc1540/docs/tooling/project-skills.md)只供追溯。项目技能由[忽略规则](../../.gitignore)逐项放行，不提交机器私有配置。

开发技能不会给运行中的 Assistant 或 Worker 授予安装权限，相关边界见[能力治理](../contributing/scenarios.md#知识与能力)。
