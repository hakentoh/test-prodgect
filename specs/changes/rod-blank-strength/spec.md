# 无轮手竿受力与工坊竿坯限制

Status: done

## Problem Statement

14/8 在找不到渔轮时提前返回，导致无轮手竿既不累计受力时间，也不参与已开启的超载补判。工坊可通过零件订单或整件维修恢复竿坯或已断的鱼竿。

## Solution

无轮手竿记录鱼竿和前导的受力时间，沿用现有断件门槛。工坊保留手柄和导环维修，排除竿坯维修和更换。

## User Stories

玩家用手竿搏鱼时能看到竿坯磨损。玩家可单独维修导环或手柄，竿坯和整竿耐久保持原值。含竿坯的订单不会扣款。

## Implementation Decisions

- [事实] 竿树是装配真源。渔轮投影缺失时核对竿树，确认无轮后只累计竿和前导受力，不产生渔轮打滑。超载补判仍受原开关和满红不爆保护控制。
- [事实] 按 [装备载荷与断损第 8 节](../../capabilities/gear-and-line-load.md) 保留 #746 的判定。断竿读取手柄耐久，炸轮读取轴承耐久。竿坯受力磨损不改变断竿门槛。
- [开发者问答第 24 问](https://steamcommunity.com/app/766570/discussions/14/4629233756626037756/)说明竿坯不可维修或更换。21/1 和 21/2 不列竿坯，21/3 和 21/4 在修改部件或扣款前拒绝含竿坯的整单。旧整件维修入口也拒绝鱼竿和竿坯。

## Testing Decisions

- TestFightReelWearWithoutReelIsSafe 验证手竿竿坯磨损、强度不变及结算不重复扣损。TestBackfillHandRodBreaksWithoutReel 验证手竿超载补判。
- TestRodBreakPowerUsesHandleDurability 和 TestResolveGearBreakUsesHandleAndBearing 验证原有承力规则。
- TestWorkshopRodBlankNotServiceable 和 TestWorkshopRodMixedBlankOrder 覆盖列表、报价、预览、支付、混合订单拒绝及可修件单独计价。

## Out of Scope

不改变承力公式、断件事务、零件磨损速率、协议结构或数据库结构。
