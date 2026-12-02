# 单用户 Codex 订阅连接

M1 操作员在部署选定的 Docker Engine 上管理自己的 Codex 登录。正式镜像内的 Codex 固定为 0.144.1。管理容器只挂本用户专用的 named volume，按 tenant、actor 和 harness 区分。关闭管理容器会保留该卷。控制面私有目录的权限为 0700，原生进程继承独立 HOME、CODEX_HOME 和固定 PATH。并发登录、登出和状态操作共用排他锁。设备码只在交互终端显示，Docker 日志驱动关闭。

```sh
python3 -B scripts/codex_account_container.py status --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
python3 -B scripts/codex_account_container.py connect --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
python3 -B scripts/codex_account_container.py limits --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
python3 -B scripts/codex_account_container.py disconnect --engine-id "$ENGINE_ID" --image "$TRUSTED_WORKER_IMAGE_ID"
```

`--image` 接受完整、已在 Engine 上受信任的镜像 ID。默认使用本地部署的 `tenant-local`、`user-local`。操作员可为另一个独立部署使用其服务端配置的 tenant 和 actor。账号命令有本机 Docker 管理权限，不能直接包装为接受客户端身份或镜像参数的 HTTP 接口。退出仅处理该连接。维护方保管账号卷，清理验收栈时保留它。

### 已验的原生执行路径

控制容器通过 stdio 使用 `codex app-server`。另一个容器只运行 `codex exec-server`，监听共享网络命名空间的 loopback。两个容器有独立的 PID 和 mount 命名空间。控制容器调用 `environment/add` 后用唯一的远程环境启动 Thread，`turn/start` 期间由模型响应驱动的 `exec_command` 和 `apply_patch` 均只改动 Worker 文件。该合同测试使用无外网、无账号的固定 Responses 上游：

```sh
python3 -B test/acceptance/repositorycoding/native_environment.py --worker-image "$TRUSTED_WORKER_IMAGE_ID"
```

在固定版本上，直接调用 `thread/shellCommand` 对该远程线程返回 `shell is unavailable in this session`。产品适配器只应通过正常 Turn 派发模型工作。不能接受客户端提交的 exec-server URL、网络命名空间或自选原生 JSON-RPC 方法。

同一合同还会终止控制侧 app-server，启动新进程，重新注册环境，按原 thread ID 恢复并在原 Worker 再执行一次命令。恢复时显式重发服务端选定的 sandbox 和 approval 策略，每次 `turn/start` 都绑定原执行环境。测试对照 Worker 与控制容器的真实文件确认落点。下一 Turn 收到 `turn/started` 后按 exact thread ID 和 turn ID 中断，并等待 `interrupted` 终态。整套测试的上游只返回固定响应。

### 接入正式任务的验收顺序

1. Backend 根据当前 Task 的 tenant、initiator、WorkerSession 和 runtime generation 派生连接与远程执行环境。账号进程的控制通道只允许受信任侧访问。认证目录与代码工作区独立，共享账号刷新与不同 Session 的线程记录分开管理。
2. Native adapter 将 Thread/Turn ID 绑定到 WorkerRun 和 AgentTurn。使用 `turn/start`、`turn/interrupt` 和 `thread/resume` 接入现有派发、取消和恢复。跟踪白名单事件与工具结果，原始账号协议消息留在管理进程内。认证失效和订阅限额分别进入可读的等待原因。
3. 正式 Web 创建选项只向具备当前连接、镜像和隔离环境的部署开放该 profile。使用真实订阅按顺序完成 Switchback、YHC 两单，记录工具行为、测试、补丁摘要、独立重放和 Task Accept。再验证 Worker 重建、撤销后的重新登录以及跨账号拒绝。

官方协议参考[账号和原生会话 API](https://learn.chatgpt.com/docs/app-server)。
