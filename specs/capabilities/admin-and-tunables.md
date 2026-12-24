# 管理端与热更参数 / 高频陷阱清单

> 用法：改管理后台接口、tunables、后台覆盖规则、钩型配置、踢人封禁、删除档案时对照本页。
> 饵料轮换与覆盖对判鱼的影响见 `bite-bait-and-spawn.md`；静态库只读模型见
> `docs/static_runtime_isolation.md`。

## 1. tunables 是唯一热更通道，但有 30 秒缓存

- ✅ 玩法可调参数一律落 `tunables` 表。除下述工坊秒修开关外，管理端写 `(*DB).TunableSet`，gameserver 侧用
  `tunableF(key, 默认值)` 读；缓存窗口 30 秒。
  - ❌ 期待"保存即生效" → 后台显示已改、实际鱼口还是旧值，运维会重复改。
  - ❌ 在判定分支里写死常量而不走 tunable → 下次调参必须重编译。
- ✅ 仅 `workshop_instant_repair`（缺省关闭）要求即时生效。后台用 `TunableSetTx` 写入，开启时在同一事务内结清全服已付款工单、记录审计并写入通知队列。失败时一起回滚。
  - `21/2` 报价直读当前已提交值，`21/4` 在扣费事务内重新读取。两处均不得使用 `tunableF` 缓存或依赖 `reload_tunables` 到达。报价和付款可能跨越开关切换，以付款事务为准。
  - [事实] 先按关闭状态报价，再开启秒修并立即付款，若沿用缓存旧值就会在清空后重新生成计时订单。见 `internal/gameserver/workshop_instant.go`、`workshop_jobs.go` 和 `TestWorkshopInstantPayment`。
- ✅ 其他有出厂默认值的开关，缺省值写在 `tunableF(key, 默认值)` 里，库里没有行就用它；
  后台列表只列已落库的 key，看不到的开关不代表没有默认行为（例：`sonar_echo` 缺省为 1，探鱼器回真网格）。
  - ❌ 以为"后台看不见这个开关 = 功能没开" → 玩家侧现象与后台列表不一致，误判成 bug。
- ✅ 生态编辑器 PR-2 新增两个 tunable：`fish_hotspot_boost_base`（缺省 15，普通鱼倍率基础值，见 `00111`）与 `fish_paint_activity_source`（缺省 `auto`，活动区口径 `auto`/`band`，见 `00113`）；两者均为 `INSERT OR IGNORE` 种子，不覆盖管理员已改值。

## 2. 后台覆盖优先于内置规则，恢复默认 = 删覆盖

- ✅ 判鱼取规则时先查后台覆盖（`resolveBaitRule`），没有覆盖才回落到编译期内置规则表；
  点"恢复默认"是删除覆盖记录，不是把内置值抄一份进库。
  - ❌ 把内置规则复制成覆盖行 → 上游更新内置表后，被这份陈旧副本盖住。
- ✅ 覆盖缓存有 TTL，且写入路径主动失效（`invalidateBaitOverrides`）；跨进程仍受 TTL 约束。
  - ❌ 只依赖 TTL → 保存后十几秒内行为仍是旧的。

## 3. 管理端与 gameserver 只通过数据库通信

- ✅ `admin` 只持 `*store.DB`：踢人、封禁、删除档案都写指令队列，gameserver 侧轮询 `execAdminCmd` 执行。
  - ❌ 假设踢人是同步的 → 界面已显示"已踢"，客户端还在线几秒。
  - ❌ 在 admin 里直接改会话/游戏内状态 → 越进程边界，且重启后丢失。
- ✅ 网关登录、凭据签发与校验、主服 `openSession`（发 `0/1` 前）、管理页和排行榜统一按 `ActiveBanSQL` 判断封禁。仅当 `banned != 0` 且 `ban_until` 为 0（永久）或晚于当前 Unix 秒时生效。旧档封禁按永久处理，到期后即使 `banned` 仍为 1 也应放行。
- ✅ 踢人和封禁须在同一事务内吊销 `gw_token`、清理 `gw_handoff` 并写入管理队列。队列携带短时有效的 token 摘要，覆盖“kick 先消费、OPEN 后到”的竞态。
  - `ban_login_notice` 仅保存封禁时仍有效的登录凭据摘要、玩家 UID 和原到期时间。只有原凭据未过期且封禁仍生效时，才用它返回拒绝提示。摘要不得用于认证、续签或重连，解封不会恢复已吊销的凭据。
- ✅ 主服结束会话后经隧道发 `TypeClose`，网关清理 handoff。主服完成接入后，在线封禁才携带 `banned\x00<24/27 推送信封>`。网关写者还须确认已向客户端写出 `0/1` 或已恢复重连，才向该玩家发送提示，连接仍在时等待 7 秒再发 5 字节 Hermes `CLOSE` 帧。引导包仍在排队时直接关闭。普通踢人和不带提示的封禁沿用 `admin_kick` / `banned`，立即关闭。
  - ❌ 仅调 `Session.Close` 不发隧道 `TypeClose` → 客户端不断线或持 handoff 自动重连，封禁玩家重登卡在「载入个人资料」。
- ✅ 删除档案必须先关会话、再执行删除事务：`Session.Close` 会回写欢乐时光、酒兴、钓鱼游等玩家行，
  顺序反过来会把已删数据重新写回。
  - ❌ 先删表再关会话 → 重登后出现"幽灵"状态行。
- ✅ 删除事务同事务写 `kv` 墓碑 `player-deleted/<uid>`；只有登录入口 `EnsureLoginProfile` 清墓碑建号，
  普通 `EnsureProfile`、在途经济/位置/市场建号看到墓碑返回 `ErrPlayerDeleted`。
  - ❌ 省略墓碑 → 删除提交瞬间的在途请求会把档案 UPSERT 回来。
- ✅ admin 删除接口等待确认的是「受理时的原档案」消失（profile 不存在或 `created_ts` 变化，
  覆盖删除后立刻重登建号）；等待期存储故障报 500，`504` 只表示窗口内未确认。
  - ❌ 只判断 profile 不存在 → 玩家重登后误报超时，文案还诱导管理员再删一次新档。

## 4. 管理接口的鉴权与暴露面

- ✅ 管理接口走 JWT，由 launcher 内嵌的 Control Deck 调用；游戏协议侧不注册任何管理命令。
  - ❌ 把开关、调参、封禁挂到游戏协议里 → 客户端可见即可伪造，等于越权入口。
- ✅ 生态编辑器 PR-2 新增 5 条路由（4 写 + 1 读，JWT 保护，来自 `paint` mod）：4 写为 `POST /api/fish/paint/boost-base`、`POST /api/fish/paint/rarity`、`POST /api/fish/paint/group`、`POST /api/fish/paint/fixed-points`；1 读为 `GET /api/fish/paint/fixed-points`（只读，不写库也不推送）。旧路由全部保留，前端切换在后续阶段。写入后推 `{"op":"invalidate_fish_paint","loc":...}` 只失效鱼群设置/倍率缓存，不触发活跃区重掷。

## 5. 钩型配置与静态库边界

- ✅ 后台写入的是玩家库的配置表，gameserver 运行时读取生效；静态库（ATTACH）始终只读。
  - ❌ 直接把配置写进静态目录 → 下次发布被覆盖，或写保护失败导致连接报错。

## 提交前快速自检

- [ ] 新参数走了 tunables，并接受 30 秒传播延迟。工坊秒修开关按第 1 节即时读取
- [ ] 覆盖逻辑是"有则优先、恢复=删除"，没有复制内置值
- [ ] 跨进程动作走了 DB 队列，没有假同步
- [ ] 没有新增游戏协议侧的管理命令
