# 删除 fish_active_zone_enabled 遗留总开关

Status: in-progress

## Problem Statement

新装库（以及未手工改过 tunables 的库）"配好热点仍不出鱼"：`fish_active_zone_enabled`（热点总开关）
由迁移 `00089` 默认写 `0`，唯一 UI 入口随 PR-3 移除，判鱼链两处硬判（`applyFishHotspot` 的 `!=1`
提前返回、`fishing.go` 的 `==1` 才调用）使固定点热点折算静默失效；后台三个诊断接口也因同一
`zoneOn` 门控给出与实际判鱼不一致的结果。已手工开过开关的库不受影响。

## Solution

删除该总开关：迁移 `00120` 删除 tunables 里的 `fish_active_zone_enabled`，判鱼链与三个诊断接口
无条件走固定点热点折算（保留 `forcedSpecies` 与鱼级 `zone_enabled` 守卫）。新装库与旧库升级后
不再受该开关影响，诊断与判鱼同口径；热点折算实际生效仍以前置条件为准——目标库须有该图的
`fish_water_mask` 水域数据，否则活动区面积为 0、折算跳过。水域数据由 PR #792（`00121`）提供，
本 PR 依赖其先合入（合入后需 rebase 复查）。

## User Stories

1. 作为运营，我希望新装库无需手工改 tunables 就按固定点热点折算发鱼，以便后台配好的热点生效。
2. 作为运营，我希望后台诊断看到的热/冷权重与实际判鱼一致，包括逐鱼手改过倍率基础值的鱼。
3. 边界：鱼级 `zone_enabled=0` 或画笔 `enabled=0` 的鱼不参与热点折算；`forcedSpecies` 路径不折算。
4. 边界：新装库缺少水域数据时（`fish_water_mask` 无该图行）活动区面积为 0，热点折算不生效；
   水域数据由 PR #792 的 `00121` 内置种子补齐（17 张可编辑水域；挪威海暂无热点数据不内置）。

## Implementation Decisions

- 判鱼链：`internal/gameserver/ecology_hotspot.go` 去掉 `fish_active_zone_enabled` 硬判；
  `internal/gameserver/fishing.go` 调用点改为无条件（保留 `forcedSpecies` 守卫）。
- 性能：水域格按水域缓存（与 `fishPaint` 缓存同 TTL 同失效），活动区面积按（水域,鱼种）
  复用，避免逐鱼、逐候选点重复扫描整图；读水域失败时整轮跳过折算并记日志。
- 倍率真源：诊断与判鱼统一使用已物化的 `fish_active_boost.boost`（含逐鱼 `boost_base_manual`
  与手动档位）；缺行时两侧共用同一回退公式（档位基础值 ÷ 该鱼昼夜四项和，普通档基础值取
  tunable `fish_hotspot_boost_base`，默认 15）。
- 诊断口径：`internal/admin/fish_point_context.go` 的热点折算同时要求 `p.Enabled && p.ZoneEnabled`。
- 接口兼容：`bait-drop-weights` 与 `fish-bait-ranks` 响应删除 `zone_on` 字段（前端已无读取）；
  `hotspot-catch-expect` 原本无该字段；`zone_on` 仅为后台只读字段，不影响客户端协议。
- 迁移：`00120_drop_fish_active_zone_enabled.sql` 删除该 tunable 行；`00116` 等已发布迁移保持不变。
  迁移编号协调：本 PR 占 `00120`，#792 占 `00121`（水域种子），#775 已合并并把封禁迁移顺延到
  `00122`/`00123`，三方不撞号；无冲突分支测试占位号取 `00900`，远离主线号段。
- 数据依赖：新装库热点验收所需水域数据由 PR #792（`00121`）提供，本 PR 不重复内置。

## Testing Decisions

- 存储（真实 SQLite）：`internal/store/fish_active_zone_toggle_migration_test.go` 覆盖空库跑到最新、
  v119 原值 0/1 升级、无关 tunable 保留、`schema_migrations` 登记失败整体回滚、去触发器后重试幂等。
- 管理端（真实 SQLite + 诊断上下文）：`internal/admin/zone_removal_diagnostics_test.go` 断言
  `enabled=0` 画笔不参与热点折算、缺行回退按 tunable 8÷2=4、手改基础值后读已物化 boost=6，
  热权重由 80 变 120；并通过 `hotspot-catch-expect` 响应直接断言 `enabled=0` 与 `zone_enabled=0`
  的目标鱼 `effective_boost=0`（与 `cell_factor=1`/`zone_cells=0` 一致），正常热点鱼仍上报正值。
- 判鱼（真实 SQLite）：`internal/gameserver/ecology_hotspot_cache_test.go` 断言缺行回退用
  tunable 基础值（8÷2=4）；94,800 格大水域 × 28 条热点候选鱼在缓存后整轮折算全部生效（不超时漏算）；
  `reload_tunables` 后缺行回退立即改用新基础值（8→12，倍率 4→6），不再滞后约 30 秒。
- 既有 `TestFishPointEndpoints` golden 与 `go test ./internal/...` 回归。
- 回滚方式：恢复两处门控与 `00116` 保留的总开关行即可；`00120` 只删一行 tunable，不涉及表结构。

## Out of Scope

- 不新增/修改客户端协议字段。
- 不修改已发布迁移（含 `00116`）。
- 不内置挪威海水域数据（海图前端隐藏、鱼按深度区域出鱼、无热点数据），后续单独处理。

## Further Notes

- `[事实]` 新装库 `fish_active_zone_enabled` 默认 0 且 UI 入口已移除（`00089`、PR-3）。
- `[事实]` `00117` 未包含 `fish_water_mask`；`00121`（PR #792）内置 17 张可编辑水域 108,732 格。
- `[事实]` 诊断与判鱼倍率不一致由 PR #791 评审复现（缺行 8/2 vs 15/2；手改基础值被 source 前缀覆盖）。
