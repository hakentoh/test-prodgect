# 咖啡使用额外恢复少量饱食度

Status: in-progress

<!-- 状态取值：draft | ready | in-progress | done | cancelled
     完成时原地改这里，不要归档、不要搬家、不要另开第二份。 -->

## Problem Statement

玩家按快捷键喝咖啡，饱食度条不动。精力条已在上限时更糟：这次使用被判为"推不动"，落回通用 4/8 handler，咖啡不扣、状态也不动，玩家看到的就是"按了没反应"。

## Solution

咖啡在恢复精力的同时恢复少量饱食度；只有精力与饱食度两条都在上限时才不扣物。恢复量可由运维通过 tunables 调整。

## User Stories

1. 作为玩家，我希望喝咖啡时饱食度条也涨一点，以便咖啡不再"白喝"。
2. 作为玩家，我希望精力已满但饱食度未满时喝咖啡仍然生效并扣 1 份，而不是静默无反应。
3. 边界：精力与饱食度都顶满时喝咖啡，物品保留、不扣数量。
4. 边界：饱食度已满而精力未满时喝咖啡，精力照常恢复，饱食度不越界。

## Implementation Decisions

- 模块：`internal/gameserver`——消耗品恢复映射（`player_condition.go`）与无效果回落判据的注释口径（`drink_use.go`）。
- 数据：新增 tunable `condition_coffee_hunger_restore`（缺省 0.15），走既有 tunables 表与 30 秒缓存；不改表结构、不加迁移、不动回执键与协议形状。
- 判定与写入共用 `consumableRestoreTarget`：`consumableRestoreChanges` 与 `applyConsumableRestoreTx` 不各算一份，避免两处规则漂移。
- 「已吃饱」（结果码 55）仍只对食品与可可生效；咖啡份量非主食口径，不参与该拒绝，两条都顶满时落回通用 4/8 handler、物品保留。
- 回滚方式：把 `condition_coffee_hunger_restore` 置 0 即退回"咖啡只回精力"的行为。
- 能力契约 `specs/capabilities/player-condition.md` 的映射行随本次改动同步；`specs/changes/player-condition-core/spec.md` 的原 `[决策]` 标注为已被本 spec 取代（维护者授权）。

## Testing Decisions

**必填。** 行为层，真实 SQLite + 既有 `useAlcoholDrink` 接缝；期望值全部手算，不复用被测代码回算：

- 精力 1.0、饱食 0.30 喝 `big_coffee`：生效并扣物，饱食 0.30+0.15=0.45、精力钳在 1.0。
- 精力 0.50、饱食 0.30：精力 0.65、饱食 0.45。
- 精力 0.50、饱食 1.0：精力 0.65、饱食钳在 1.0 不越界。
- 精力 1.0、饱食 1.0：落回通用 handler，物品保留。

回滚后变红：上述行为用例全部变红；茶/可可/药品/食品的既有分类用例保持绿。

## Out of Scope

- 咖啡的精力恢复量（`condition_coffee_energy_restore`=0.15）不改。
- 咖啡性价比标定、与其他消耗品的数值配比。
- 后台调参页新增 `condition_*` 字段（当前只能通过 `POST /api/tunables` 调整）。
- `docs/agents/domain.md` 对账表补 `specs/capabilities/player-condition.md` 一行：属仓库规则问题，另案处理。

## Further Notes

- `[推断]` 官服喝咖啡会恢复饱食度：维护者官服实机观察，观察时精力已满、仅饱食度上升；无抓包字节，未取到官方数值。
- `[决策]` 恢复量 0.15 为有意标定：低于食品 0.25 与可可 0.35，取"回一点但不顶饱"，不是官服常量。
- `[未验证]` 官服咖啡是否恢复精力：观察时精力已满，该条无独立依据；本 spec 保留既有 +0.15 不变。
- `[事实]` 本地实机验证：重新编译重启后喝咖啡，饱食度条回升并扣 1 份。
