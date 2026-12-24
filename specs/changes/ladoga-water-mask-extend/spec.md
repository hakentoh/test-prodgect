# 拉多加群岛水域标记补齐

Status: done

## Problem Statement

`00121_fish_water_mask_seed.sql` 中「拉多加湖群岛」的水域标记来自客户端水面体 `Water5_Interface` 的 BoxCollider，覆盖范围仅 x,z ∈ [0,2000]（gx/gz 0..249）。
地形实际范围为 [-500,2500]²，群岛 266 个声呐网格覆盖 x ∈ [-420,2420]、z ∈ [-250,2660]。
落在原方块外的固定点（如 gz=290/291，z≈2330）在默认水域下被 `TrimGlobalHotspotsToWater` 当作水外裁剪删除。

## Solution

新增迁移 `00132_ladoga_water_mask_extend.sql`，按纸地图 `level_011_ladoga_02` 的水体色阶，为地形范围内原掩码之外的格补齐 `fish_water_mask` 的 depth。
只追加缺失格，不改动原方块内由客户端采样的真实水深。

## User Stories

1. 整张地形范围启用水域标记后，落在原方块外的固定点不再被活动区裁剪删除。
2. 原方块内已有的客户端采样水深保持迁移前的值，不被纸图色阶估算值替换。
3. 重复迁移、以及已有部分水域数据的库升级保持幂等，不产生重复格、不改动已有格。

## Implementation Decisions

- 新增 `internal/store/migrations/00132_ladoga_water_mask_extend.sql`，用 `json_each` 展开紧凑数组，按主键 `(loc,gx,gz)` 幂等写入。
- 写入条件为 `NOT EXISTS (SELECT 1 FROM fish_water_mask WHERE loc=... AND gx=... AND gz=...)`，只追加缺失格，不覆盖已有格。
- 补齐范围 gx/gz ∈ [-62,311]，共 70,581 格；其中 70,580 格在原方块外，1 格 (81,128) 补齐 00121 方块内的空洞。
- 色阶 6 档对应纸图图例（40+/30-40/20-30/10-20/3-10/0-3m），取各档中值 48/39/29/20/15/7m；追加格 depth 范围 7–48m。
- 原掩码格（客户端采样真实水深 1–52m）保持原样。纸图亮度与水深在原掩码区域相关系数 -0.91，分档映射平均绝对误差约 3.8m。
- 迁移号为 00132：主线 00124 已被 `verify_catch_points` 占用，00130、00131 已用于生态权重上限与地理权重覆盖。
- 迁移不依赖 00121 是否执行；空库或已有导入数据的库均可正常升级。

## Testing Decisions

- `TestLadogaWaterMaskExtendCoversTerrainAndFixedPoints` 断言补齐后 gx/gz 范围为 [-62,311]、追加格 depth 落在 7–48m、7 个原方块外固定点所在格 depth>0、重复迁移不改格数。
- `TestLadogaWaterMaskExtendKeepsExistingCells` 预置方块外格 (104,291) 的 depth=42.5 与 updated_ts=999，断言迁移后两值不变。
- `TestBuiltInWaterMaskSeed` 改用 `openCatchHistoryDBAtVersion(t,121)`，锁定 00121 种子自身规模与逐行摘要，不混入 00132 追加格。
- `TestBuiltInWaterMaskSeedSkipsExistingMap` 与 `TestBuiltInWaterMaskSeedRollsBackOnFailure` 的全量格数期望值加上 00132 增量 70,581（`ladogaExtendAddedCells`）。

## Out of Scope

- 不改动原方块内已有水域格的水深，不逐格追求真实水深。
- 不修改 00121 及其余已发布迁移。
- 不改变 `TrimGlobalHotspotsToWater` 裁剪规则、热点几何、活动区面积公式或客户端协议。
- 不改动声呐网格资产，该部分属 `sonar-ladoga-archipelago`。

## Further Notes

- `[事实]` 原掩码 61,833 格、gx/gz 0..249；补齐后 132,414 格、gx/gz -62..311。
- `[事实]` 追加格中 70,580 格在原方块外，1 格 (81,128) 补齐 00121 方块内空洞。
- `[事实]` 色阶映射相关系数 -0.91、平均绝对误差约 3.8m 为纸图灰度采样与 00121 原方块内 depth 的统计值。
- `[事实]` 门禁 gofmt / go build / go vet / go test ./... 全部通过。
