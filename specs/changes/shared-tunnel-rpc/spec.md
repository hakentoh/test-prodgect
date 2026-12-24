# Shared tunnel RPC and event extension points

Status: done

## Purpose

让网关与主服扩展复用同一条已认证的 RF4 隧道传递 RPC 和服务器事件。扩展不再复制
TunnelManager 读循环、请求匹配、连接代际和停机处理。

## Behavior

- 新增可选的 RPC request/response 与 server-event 记录类型。未安装执行器时，
  主服返回 rpc_executor_unavailable。未安装事件接收器时，网关忽略事件。
- `TunnelManager.RequestRPC` 用连接、业务编号和发送编号匹配响应。旧版零编号响应只匹配同一连接内唯一的候选调用。每次成功写入计入隧道发送指标。
- 网关允许调用方在等写入和等响应时取消。每个管理器同时最多一个 RPC 在写，排队期间已取消的记录不发送。开始写入后会继续完成该记录，避免单人取消导致整条共享隧道断开。关闭管理器会中断并等待写任务。请求和响应各自的网络写入上限为 30 秒。
- 记录写入失败或短写时，先废弃损坏的连接，再释放写锁。发送前被长度上限拒绝不会破坏连接。超长 RPC 结果以 `rpc_result_too_large` 返回，保持业务编号和发送编号。
- `Server.PublishServerEvent` 按玩家筛选已准入的存活会话，按隧道去重。网关按玩家分发，
  同一隧道上的多个会话只需一条记录。保留其中一个会话编号作为帧头。无可用隧道返回
  `ErrEventTargetOffline`。写入失败后继续尝试其余网关，返回汇总错误，可能已经部分送达。
- `TunnelManager.SetServerEventSink` 只接收格式完整的服务器事件，sink panic 不得带走
  隧道读循环。
- gameserver 提供 `SetRPCExecutor`，在独立 goroutine 执行请求并返回 JSON 结果。执行器
  是可选的，核心不解释方法名和 payload。
- RPC 跟随所属隧道取消。停服或断线时先取消执行上下文、关闭连接，再等待调用退出，最后宿主才能清理扩展与数据库。执行器必须响应取消。网关本地放弃等待不会中断其他调用，也不保证撤销已执行的操作。
- 执行器异常和非法 JSON 仅让本次调用失败，仍回传原业务编号与发送编号。独立的记录缓冲区可直接交给执行器，免去一次整包复制。
- RPC 与事件复用现有 PSK 隧道，不新增监听端口、数据库表或客户端协议字段。

## Compatibility

OFCM 可以删除自己的 `ofcm_tunnel.go`、RPC 记录常量和 gameserver 隧道分发补丁，保留
内容策略和业务执行器。迁移先在干净 RF4SS checkout 上验证，再更新 overlay pin。

## Testing Decisions

主服通过管道握手和真实记录验证执行中保活、断线取消、停服等待、未装执行器、异常恢复和非法结果。事件测试检查同网关去重、跨网关投递、未准入和离线过滤、部分发送失败。OFCM 联调另覆盖同 ID 并发调用与撤销等待。
