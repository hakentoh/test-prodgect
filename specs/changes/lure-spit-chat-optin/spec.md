# 路亚叼住吐出可选播报（lure_spit_chat）

Status: done

<!-- 状态取值：draft | ready | in-progress | done | cancelled
     完成时原地改这里，不要归档、不要搬家、不要另开第二份。 -->

## Problem Statement

路亚鱼叼住拟饵又吐出（14/12 f0=1，咬饵未咬钩）时官方完全静默：客户端不出「上鱼」通知，
官方模板表（4/5/6/7/10/30）也没有吐饵载体。服务端自 v0.1.10 起对齐这个语义后，玩家只看到
饵被动过、鱼没上钩，分不清是「刚才有鱼碰过」「客户端卡了」还是「自己操作失误」；
既有的 `fish_escape_taunt` 开关对这类事件完全无效，因为 f0=1 根本不进播报函数。

服主需要的是「可选地让玩家看见这个事件」，而不是把它算成跑鱼。

## Solution

后台新增独立开关 `lure_spit_chat`（默认 0）。打开后每次 f0=1 补一条吐饵提示，说清
「鱼叼了一口饵又吐了」并带鱼种与克重；文案与真脱钩刻意区分，不冒充跑鱼。escapes、
大鱼脱钩补偿、扣饵时机、渔轮磨损、重排路径全部不变。默认关闭时行为与改动前逐字节一致。

## User Stories

1. 作为服主，我希望开关打开后玩家能看见「刚才有鱼碰过饵」，以便区分「有过鱼」和「完全没鱼」。
2. 边界：开关关闭（默认）时零推送、零计数，与官方静默一致。
3. 边界：开启后即便 `fish_escape_taunt=0`，也不得回退成官方「鱼脱钩了」模板——官方模板表无吐饵载体。
4. 边界：开关开启不改变 escapes、大鱼脱钩补偿、扣饵时机、渔轮磨损与同竿重排。

## Implementation Decisions

- `internal/gameserver/handlers_game.go`：`hFishingLeft` 的 f0=1 已中鱼分支里，仅当
  `tunableF("lure_spit_chat", 0) > 0` 时调 `notifyLureSpit`；其余口径原样。
- `internal/gameserver/fishing.go`：新增 `notifyLureSpit`——27/3 蓝色 KV 自由文案 + 键 2 重量，
  文案 ID `chat.fish.lure_spit`（zh/en/ru），奖杯前缀复用既有词条。**刻意不复用
  `notifyFishEscape`、不进 `escapeReasons`**，避免拿到官方脱钩模板或跑鱼原因串。
- `internal/admin/api.go`：`boolTunableKeys` 加一行，把值域锁在 "0"/"1"。
- 后台两套 UI（`app/pages/tuning.js` 聊天通知组、`legacy.html` 的 `TUNABLE_DEFS` + 渲染分支 +
  分组行）与五语言词条同步，`tools/gen_admin_i18n.py` 重新生成 `locales.data.js`。
- 不改协议形状、不改表结构、无迁移。回滚 = 关闭开关或 revert 单提交。

## 约束放宽裁决

`specs/capabilities/settlement-and-idempotency.md` §3 原先是「咬饵未咬钩**一律静默**」，
并明确 ❌「把 f0=1 吐饵当跑鱼播报 → 官方无此类播报载体，客户端出现误导性提示」。
本改动在默认关闭前提下提供一条**吐饵**提示，字面与「一律静默」冲突，因此按
`docs/agents/workflow.md` 走约束路径，并在维护者裁决后放宽该条。

### 落盘条文

`specs/capabilities/settlement-and-idempotency.md` §3 的前两条现为：

```text
- ✅ 跑鱼播报对齐官方语义（咬饵≠咬钩，2026-11-16 两阶段模型收敛）：咬饵未咬钩
  默认静默——14/12 f0=1 叼住吐出（即使 14/11 记了中鱼）与 14/4 收竿未刺中；
  仅真脱钩（14/12 f0=2/8 已中鱼）播报并计 escapes、触发大鱼脱钩补偿。
  例外：`lure_spit_chat=1` 时 f0=1 可补一条**独立吐饵提示**——文案不得复用脱钩
  原因与官方脱钩模板（4/5/6/7/10/30），不计 escapes、不触发大鱼脱钩补偿。
  - ❌ 把 f0=1 吐饵当**跑鱼播报**（复用脱钩文案或官方模板、或计 escapes、或触发
    补偿）→ 官方无跑鱼播报载体，客户端出现误导性提示，脱钩统计被从未挂牢的鱼
    污染。
```

原文的 ❌ 只写「当跑鱼播报」，没有区分「独立的吐饵提示」；不补这句适用范围，
下一个读契约的人会以为本改动违规（复审 2026-12-10 也点了这一条）。

### 裁决记录

- 复审（Quunn815，2026-12-10T08:19）技术意见：新实现逐条未踩 ❌ 的三条立法理由
  （不借官方模板、文案明确「没咬牢」、不计 escapes/不触发补偿），应改契约文字
  而非实现；同时明确不代维护者裁决。
- 维护者（glance522，2026-12-10）裁决采用方案 A：保留独立吐饵提示，并放宽
  能力契约文字。相关领域贡献者 Quunn815 的技术确认与本裁决共同满足
  `CLAUDE.md` 的约束路径要求。
- 能力契约已按上述条文落盘，本 spec 完成。

## Testing Decisions

- 行为层（真实 tunnel 握手 + 真实 SQLite）：`TestLureSpitChatBroadcastsWithoutCountingEscape`
  断言 24/27、蓝色模板 3、文案含「又吐了」且不含真脱钩文案、嘲讽关闭也不回退模板 7、
  escapes=0、鱼猎补偿字段不变。
- 默认关闭回归：既有 `TestFishHookedEscapeSplitsByF0` 仍断言 f0=1 零推送；把开关判断改成
  恒真即变红（评审已实测）。
- 期望值来源：蓝色模板 3 / 官方模板 7 的既有实测映射（`docs/客户端结算脱钩逻辑分析.md`），
  不是用同一段代码再算一遍。
- 回滚后变红：`TestLureSpitChatBroadcastsWithoutCountingEscape`。

## Out of Scope

- 14/4 收竿未刺中（另一条咬饵未咬钩路径）不纳入本开关。
- 不改 f0=1 的计数、补偿、磨损、重排。
- 不重做吐饵专用语气词池（既然不复用跑鱼语气词，本改动不引入随机文案）。

## Further Notes

- `[事实]` 官方模板表只有 4/5/6/7/10/30，无吐饵载体（`specs/changes/lure-f0-1-silent-spit-out/spec.md`、
  `docs/路亚脱钩率分析-2026-11-16.md`）。
- `[事实]` 本改动与既有跑鱼提示同走 27/3，键 2 缺省会显示「0 克」；本改动在 f0=1 分支内
  `pending` 恒非空，不触发缺参路径。
- `[未验证]` 实机聊天窗渲染未测。
