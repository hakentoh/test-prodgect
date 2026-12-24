# 鱼市稀有鱼卡补紫色稀有位（25.f24）

Status: done

## Problem Statement

在鱼市卖鱼列表里，稀有鱼种（如食用蟹 `ed_crab`，静态表 rarity=1）的卡片只显示达标绿旗，不显示紫色稀有标。结算卡与图鉴的紫/粉标正常，鱼市卡片如何判断稀有度仍待核实。

## Solution

服务端沿用现有编码。稀有与超稀有鱼种都置 25.f24 的 bit0，普通鱼种清除该位。25.f4 保留普通、稀有、超稀有三档。`done` 记录服务端字段处理已完成，鱼市紫标的显示效果仍待验证。

## User Stories

1. 作为玩家，我希望在鱼市卖鱼列表和鱼护里一眼看出稀有鱼种，以便挑着卖、留标本。
2. 边界：普通鱼种的卡片不得出现稀有标；导入快照里的旧状态位不能把普通鱼标成稀有。
3. 边界：蓝冠未命名鱼的可命名位（1<<22）与稀有位同时存在时互不覆盖。
4. 边界：结算卡与图鉴的紫/粉分级不受影响（仍按 f4 0/1/2）。

## Implementation Decisions

- `internal/gameserver/keepnet_state.go`：新增 25.f24 状态位常量与 `keepnetStateBits`，稀有位与蓝冠可命名位合并输出。
- `internal/gameserver/handlers_game.go`：`buildKeepnet25` 改用 `keepnetStateBits`；所有走它的路径（结算、护网、快照、交易卡、标本板）自动带上稀有位。
- `internal/gameserver/native_inventory.go`：导入快照路径与 f4 同理，按静态表 `species_rarity` 覆盖 25.f24 的稀有位——稀有鱼补上、普通鱼清掉旧位。
- `keepnetItemTree` 用于 4/5 鱼护物品详情、14/5 重复入护或全量快照，以及批量入护和恢复渔获时的 4/22 物品推送。4/1 不返回鱼护物品树。
- 兼容：客户端基线 4.0.25034。沿用 `species_rarity`，重建响应时只更新快照 f24 的 bit0，不回写快照，不改表结构或增加迁移。

## Testing Decisions

- 单元（`internal/gameserver/keepnet_rarity_test.go`）：`buildKeepnet25` 稀有鱼 f24 bit0=1；普通鱼 bit0=0；蓝冠未命名同时有 bit22；f4 仍按 0/1/2 输出。
- 存储（真实 SQLite 快照路径）：显式构造过期的 f4 和 f24，验证稀有鱼补位、缺少物种记录时清位，并保留快照中的 0x4、0x8、0x10。
- 两条路径均在协议编解码后检查 f4、f24 的类型和完整数值。期望值按既有服务端编码写成字面量，独立于实现常量。

## Out of Scope

- 不改 25.f4 的语义与紫/粉分级；不改结算卡、图鉴、标本板各自的 f4 渲染。
- 不改鱼市价格、询价 302 响应形状。
- 不改客户端资源或图标。

## Further Notes

- `[事实]` `tools/proto.ps1 class ecknbkpeeji` 列出 f4 为 BYTE、f24 为 U32。服务端的位值可通过 `TestKeepnet25RarityField` 和 `TestKeepnetItemTreeRarityOverride` 复核。
- `[推断]` 据 2026-12-06 的反馈，同一尾稀有鱼在鱼护有紫标、鱼市没有。两类卡片可能使用不同的显示条件，尚无可复核的客户端读取点证明鱼市依赖 f24 或无法显示紫标。
- 验证方法：在同版本客户端对照同一尾鱼的响应字段和两处卡片显示，并核实鱼市卡片实际读取的字段。
- 现象来源：玩家截图（食用蟹 376g / 35.11 银币，右上只有绿色达标旗）。
