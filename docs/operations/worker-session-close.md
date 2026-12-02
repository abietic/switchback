# 关闭本地 WorkerSession

使用当前部署对应版本的 `switchback-backend` 管理命令。它使用 SingleUserLocalProfile 配置中的 tenant、actor、Workspace 和 `SWITCHBACK_DATABASE_URL`。Docker 客户端使用部署的 Engine 连接配置。Session 有关联 Runtime 时，选择最初运行它的引擎。首次报告部署从容量记录核实引擎 ID，较早部署通过现存容器的精确 ID、托管标签与 generation 核实归属。

从 Worker 详情的 `GET /api/v1/views/worker_detail/<session-id>` 读取当前 Session revision，以相同幂等键重试同一条命令。

```sh
switchback-backend close-worker-session \
  --session "$SESSION_ID" \
  --expected-revision "$SESSION_REVISION" \
  --idempotency-key "$CLOSE_REQUEST_ID"
```

关闭接受状态为 `idle` 或 `interactive` 的空闲会话。仍绑定 Task、仍有执行中的 Run、等待派发的 Task 或有效 dispatch permit 时，命令返回冲突。Session 关闭后只能回看；原 Task 链接保留报告和评审记录。

事务会记录关闭回执、释放一个连续性槽位、取消 Session 过期定时器并投影关闭状态。有 Runtime 时，同一事务还会封存控制通道并登记清理作业。命令随后在所属引擎清理并核查容器和密钥卷；清理完成后记录最终 Session revision。输出中的 `closed_revision` 指关闭事务提交的 revision。引擎中断后可用原参数重跑，继续已有清理作业。返回成功表示该命令已确认资源释放。使用这一版本的 Worker Backend 消费其清理作业。
