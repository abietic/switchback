# 固定仓库提交的编码交付

## Why

Switchback 已能冻结 WorkingCopy 的变化。固定 fixture 目录无法表达维护者选择的仓库提交，也无法在交付后独立证明补丁适用于该基线。

## What Changes

增加本地 Git 对象导出、按部署挂载的快照、启动与结算校验，以及冻结补丁离线重放。使用单用户部署已有的 WorkspaceRevision、WorkerRun、Artifact 和手动验收协议。
