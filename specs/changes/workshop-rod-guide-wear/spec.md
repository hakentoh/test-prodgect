# 工坊修复导环后更新整竿损耗（#825）

Status: done

## Problem Statement

搏鱼时导环会拉低整竿耐久。工坊修好导环后，信息页和重新加载的装备仍保留导环造成的旧损耗。

## Solution

修复导环后，整竿耐久可以回升，最高为竿坯耐久（无竿坯出厂件时按满耐久）和扣除历次钓获结构磨损后的耐久中较低的一项。只修手柄、竿坯限制整竿耐久、断竿或无法解释的旧档损耗均保留原值。

## User Stories

1. 只有导环磨损时，修好后整竿损耗归零。竿坯和按尾磨损仍有效。
2. 预览、秒修和计时完工展示同一修后状态。预览不扣费、不改存档。

## Implementation Decisions

- 在 gameserver 的工坊快照中比较导环修前和修后耐久。按物品查询已有 item_damage_log 的 wear 差额，限制整竿可恢复的上限；少数鱼竿只带导环、没有竿坯出厂件时，以满耐久作为竿坯上限。旧档整竿比导环额外损耗的部分若无法由记录解释，保留整竿原值。
- 仅替代 rod-blank-strength 中修导环时整竿耐久一律不变的约定。竿坯仍不可维修或更换。
- 客户端 4.0.25034 沿用原物品树和耐久字段。按 tools/proto.ps1 class cnolibojkao 核对，21/3 与 21/4 的用途见 docs/official-protocol-workshop.md。保持工单、付款和回执流程不变。

## Testing Decisions

真实 SQLite 和协议编解码覆盖受力磨损、导环单独磨损、按尾扣损、断竿、预览、完工与重新读取。回滚实现后导环修复用例仍读出修前整竿值。保留原有混合订单和独立磨损测试。

## Out of Scope

不改表结构、磨损速率、断竿判定、报价或交易。不批量重写已有存档，不重算更新前已生成的工单。

## Validation

- TestWorkshopGuideRepairRestoresRodDurability 在原实现下三个修复场景失败，修复后四个场景全部通过。临时库模拟受力 600 秒后修导环，整竿损耗从 0.68572% 降至竿坯的 0.03790%，重载结果一致。
- go test ./... -parallel 4、go vet ./...、go build ./... 和 go run ./tools/doccheck 通过。未使用真实玩家存档或客户端实机验证。
