# 统计页「完成咖啡订购」接入真实计数

Status: done

## Problem Statement

玩家在咖啡厅交单成功后，玩家信息「统计」页顶部的「完成咖啡订购」仍然显示 0，
无论完成多少单都不会变化。该卡片此前被当作「数据源未定」的占位卡，实际已经
有权威数据（`cafe_order_completion`），只是没有下发到客户端读取的槽位。

## Solution

「完成咖啡订购」显示玩家累计完成的咖啡厅订单数；交单成功后由现有 2/1 档案推送
立即刷新（2026-12-06 实机：交单后卡片由 4 变 5），重新登录后也保持一致。
历史完成单同样计入。

## User Stories

1. 作为玩家，我交完一单咖啡厅订单后，统计页的「完成咖啡订购」会加 1，便于核对自己的进度。
2. 边界：同一单重复提交（回执重放）不会重复计数。
3. 边界：删除/重开客户端后重新登录，计数仍等于历史完成单数。

## Implementation Decisions

- 数据源：`store.(*DB).CafeOrdersCompleted`，`SELECT COUNT(*) FROM cafe_order_completion`。
  该表按 `(uid, order_id)` 唯一，交单事务内插入，重放不重复写，无需新增计数器或迁移。
- 下发点：`internal/gameserver/profilebuild.go` 的 `BuildProfile307W`，写入档案
  `307.f13`（wire 类 `kkmhfbeldpg` / 322）的 `f5`。`307` 在登录 3/1 与 2/1 推送都会下发，
  因此交单后的 `Push2_1` 刷新卡片，不需要重登。
- 协议依据：客户端 4.0.25034，2026-12-06 实机验证（见 Further Notes）。不新增命令、
  不改 args code、不改字段类型。
- 查询失败按 0 下发并记 WARN，不能让档案响应整体失败。
- 兼容：无表结构变更；回滚 = revert 本改动，卡片回到 0，旧档无影响。

## Testing Decisions

- 存储层：`TestCafeOrdersCompletedCountsPerPlayerAndErrors`（`internal/store/repos_cafe_test.go`）
  覆盖按 uid 计数、`uid<=0` 返回 0、缺表时向上返回错误。
- 档案层：`TestProfile307CafeOrdersCompleted`（`internal/gameserver/cafe_orders_test.go`）
  用真实 SQLite 插入两行本玩家完成单与一行他人完成单，断言
  `307.f13.f5 == 2`，即按 uid 计数且不受他人影响。
- 失败路径：`TestProfile307SurvivesCafeCountFailure` 删掉 `cafe_order_completion` 后
  档案仍成功返回，`f5` 为 0。
- 端到端：`TestCafeNativeFlowPaysAndPushesRemoval` 走真实网关交单，额外断言交单后的
  2/1 推送里 `307.f13.f5 == 1`，并断言回执重放后完成单数仍为 1。
- 期望值来自字面量（插入 2 行、交单 1 单），不是用同样代码再算一遍。
- 回滚后：`f5` 恒为 0，`TestProfile307CafeOrdersCompleted` 与端到端断言变红。

## Out of Scope

- 不接 `307.f13` 的 `f2`（损坏的钓竿）、`f3`（损坏的渔轮）、`f6`（已参加赛事）、
  `f7`（已赢赛事）：槽位语义已由本次探针确认，但数据源/口径不在本次需求内，保持 0。
- 不改 321（3/2）的任何字段语义；本次探针再次确认计数卡不由 321 承载。
- 不为咖啡完成数新增 `player_counters` 键或迁移。
- 不更新 `wire_spec.json` 中 `307.f13` 的旧注释、不重生成 `tables.go`：那是生成器输入，
  本次不触碰。

## Further Notes

- [事实] 客户端 4.0.25034，2026-12-06 实机：统计页「完成咖啡订购」显示 4，与库内
  `cafe_order_completion` 的 4 行一致；再完成一单后变为 5。复现步骤：交单 → 打开
  「玩家信息 → 统计」。
- [推断] 槽位归属（`307.f13.f5`）由本地临时哨兵补丁定位：321 的 `f11/f13/f22` 与
  322 的 `f1~f3/f5~f7` 同时打哨兵，只有 322 的 `f2/f3/f5/f6/f7` 点亮卡片。补丁未入库、
  无归档报文，但与上述实机增量一致；因此按 `[推断]` 记录，不作为唯一依据。
- [事实] 只断线重连（不重启客户端）时，客户端沿用登录时拿到的 307；但交单触发的
  2/1 推送会带新计数（4→5 即此路径）。探针值只存在于登录 3/1 下发的 307，所以验证
  槽位映射必须完整重启客户端。
- [事实] `307.f13` 的 `f0` 是世界时钟（客户端校时用），`f4` 是嵌套的抛投纪录块
  （`ifoifbocoom`），本次均未改动。
- [推断] `322.f1` 的官方典型取值是竿型枚举（2~14），不是计数卡；本次保持 0。
