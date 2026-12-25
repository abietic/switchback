# 关闭本地 WorkerSession

关闭仅适用于没有活动工作的 `idle` 或 `interactive` 会话。仍绑定 Task、有执行中的 Run、排队 Task 或有效 dispatch permit 时会返回冲突。手动交付还在等待验收时，先核对[交付版本](../guides/delivery.md)，不要为释放配额而代替发起人验收。

**关闭后不能重新打开该 Session。** 原链接可继续查看冻结的报告、产物和评审记录。

## 从工作台关闭

在工作台打开 Worker 详情，展开「运行诊断」，选择「关闭会话」并确认。页面按当前 Session 和 revision 查询所有者的关闭资格。单用户部署使用配置中的身份，订阅部署使用 HTTPS 认证用户。两种模式共用关闭服务。网络中断或清理暂未完成时，「重试关闭」沿用原请求。同一浏览器标签页刷新后也可重试。成功后可从原链接继续阅读冻结报告和各自的 Argus 回执。

## 从部署侧关闭

使用当前部署对应版本的 `switchback-backend` 管理命令。它使用 SingleUserLocalProfile 配置中的 tenant、actor、Workspace 和 `SWITCHBACK_DATABASE_URL`。Docker 客户端使用部署的 Engine 连接配置。Session 有关联 Runtime 时，选择最初运行它的引擎。首次报告部署从容量记录核实引擎 ID，较早部署通过现存容器的精确 ID、托管标签与 generation 核实归属。

从 Worker 详情的 `GET /api/v1/views/worker_detail/<session-id>` 读取当前 Session revision，以相同幂等键重试同一条命令。

`SESSION_ID` 取当前会话标识，`SESSION_REVISION` 取会话 revision，不能用 Task revision 替代。`CLOSE_REQUEST_ID` 是本次请求唯一的幂等键。重试同一次关闭时三个值都保持不变。

```sh
switchback-backend close-worker-session \
  --session "$SESSION_ID" \
  --expected-revision "$SESSION_REVISION" \
  --idempotency-key "$CLOSE_REQUEST_ID"
```

## 确认回收

事务会记录关闭回执、释放一个连续性槽位、取消 Session 过期定时器并投影关闭状态。有 Runtime 时，同一事务还会封存控制通道并登记清理作业。命令随后在所属引擎清理并核查容器和密钥卷。清理完成后记录最终 Session revision。输出中的 `closed_revision` 指关闭事务提交的 revision。引擎中断后可用原参数重跑，继续已有清理作业。返回成功表示该命令已确认资源释放。使用这一版本的 Worker Backend 消费其清理作业。
