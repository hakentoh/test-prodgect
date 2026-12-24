# 生态编辑器（PR-4 定稿口径）

管理后台的生态编辑器负责维护每张水域的鱼群设置、热点几何和水域标记。判鱼链与后台诊断共用同一套口径，避免「后台显示在场、实际不出鱼」。

## 数据模型

`fish_paint` 一鱼一行，PR-4 起只保留下列列：

| 列 | 含义 |
|---|---|
| `mode` | `global` 全域 / `area` 深度带区域 |
| `weight` / `color` / `enabled` | 基础权重（1–100）、展示色、启用态 |
| `group_name` / `zone_enabled` | 同科组名、该鱼热点总开关 |
| `zone_depth_bands_json` | 活动区：`[[min,max],...]`，米制浮点、厘米精度 |
| `zone_fixed_points_json` / `zone_shared_points_json` | 自身热点几何与同科临时热点 |
| `zone_pref_depth` | 最爱水深（米，0=未设） |
| `updated_ts` / `updated_by` | 审计 |

旧涂色模型（`cells_json`、`zone_cells_json`、`zone_mode`、`zone_points_json`、`deep_min_m`）
与派生表 `fish_active_zone` 已删除；活动区只由深度带表达，热区只由固定点几何表达。

## 单位与深度来源

- 深度带、偏爱水深、哈希 `DepthM`、水域格 `WaterCell.Depth` 都是**米制 `float64`，精度到厘米**。
- 客户端钓深 `c.depthCM` / `LureDepthCM` 是 `int64` 厘米，只在边界 `÷100` 转米。
- 水层判据只认 `c.depthCM/100` 与图一毫米真源 `localCastWaterDepthM`；`spotEnv.DepthM`
  是坐标哈希的模拟值，**不作判据**。真源 miss 时不得把它清零。
- `fish_water_mask.depth` 由 `INTEGER` 重建为 `REAL`（迁移 00114），旧值不乘除。
  深度带也是原有米值，不做数值迁移。没有 00115，也没有 ×100 方案。

## 判鱼入口

`paint.WeightAt(p, depthKnown, depthM)` 是唯一入口，判鱼链与三只读诊断接口共用：

- `enabled=false` 返回 `-1`，调用方保持原权重；
- `global` 直接返回基础权重；
- `area` 空深度带返回 `0`，带内返回权重，带外返回 `0`；水深未知时放行，避免遮罩缺失把整图鱼干空。

热区一律由 `EffectiveHotspots()` + `HotspotHit()` 判定（路亚方块、其余圆形），
面积由 `FishActivityArea` / `ActiveHotspotArea` 计算，与后台诊断同分母。
热点零和折算使用 `ClusterRedistributeWithFloor`，并保证非热点格折算权重不低于 1。

## 倍率

生效倍率真源是 `fish_active_boost.boost`；缺省按档位基础值（6 / 8 / 15）
除以昼夜四项之和，两位小数。逐鱼 `boost_base`、稀有度覆盖与 tunable
`fish_hotspot_boost_base` 参与写入口径。旧 `fish_active_zone_boost` 兜底已删除。

## 写入口护栏

`SavePaint`、`SetFixedPoints`、`SetZoneEnabled`、`SaveWater`、`SetGroup` 等改变热点几何、
活动区或 waters 的入口共用预算与封顶护栏：

- 预算：`ActiveHotspotArea × boost > FishActivityArea` 时自动休眠热点；
- 封顶：`hotspotFloorMaxBoost` 按「活动区格 − 固定点几何覆盖格」重算，保证冷格不低于 1；
- 热点来自实测数据、水深是模拟值：落水检查只告警，不硬拦写入。

水域视图只读展示（蓝色渐变表示刻度，非真实水深），只保留导出/导入 JSON；
导入仍走 `SaveWater`；内容与当前整图一致时作为无变化导入跳过替换与裁剪，只有实际改动才重算预算并裁剪水外固定点。

## 审核项对照（PR #751）

- **P1「保存清空旧热点格 + 固定点未接判鱼链」**：已在 PR-4 消化。旧涂格列
  （`cells_json` / `zone_cells_json` 等）与派生表 `fish_active_zone` 已删除，
  保存侧按 `areaSig(EffectiveHotspots())` 比较固定点几何，不再有
  `NormalizeZoneCells` / `sameZoneCells` 那类清空路径；判鱼链在
  `internal/gameserver/ecology_hotspot.go` 的 `hotspotHitXY` / `applyFishHotspot`
  直接读 `EffectiveHotspots()` 固定点几何。两条均属 PR-4 拆分边界，不回灌 PR-3。
- **P2「路亚空形状按圆计算」**：按审核更严谨方案根治在读入口 `readHotspot`：加载配置时
  按钓法（`spotMethod` 优先、`lureMain` 兜底）一次性把空 `shape` 补成 `lure`，
  调用点传 `fish_key`；`loadHotspots()` 提前到 `reload()` 之前保证钓法真源就绪。
  面积预览（方块 4r² vs 圆 πr²，差 21.5%）、绘制、预算、保存全程共用同一份带 shape 的点，
  后端 `HotspotHit` 据此按方块判定。不再只在 `cfgBody` 保存路径补（那会让保存前预览口径错）。
- **P2「热点面积采样无上限」**：按设计保留，半径和数量都不受限制、热点可增长；
  只给「算面积」加保护：前端 `HOTSPOT_UNION_MAX_CELLS=4_000_000`、后端
  `maxUnionSampleCells=4_000_000`，包围盒超限退化为逐热点面积求和（高估重叠、O(n)），
  是等价算法退化而非限制跨度。

## 热点护栏（审核收紧口径）

- **数量上限**：`MaxHotspots=999`（原 2000），handler / service / `ValidateFixedPoints` 三处同判自动生效。
- **半径上限按地图注入**：paint 包不 import fishmaps；`Deps.MapHalfWidthM(loc)` 由 admin bridge
  实现，写入链的 `loc` 是中文水域名（`loc_alias.loc`），先用 `ResolveLevelKeyByName` 换成 level key，
  再查 `fishmaps.Scenes[level].Size/2`（level_001_lake 300 m、level_011_ladoga_02 1500 m），
  海图 `level_012_north_sea` 特判 2695 m，解析失败或未知地图回落 200 m。Service 在 SavePaint / SetFixedPoints
  / 导入三个写入链写库前调用 `clampRadiusToMap`；store 读侧只做非负与精度归一，不再硬夹 200，
  否则大图合法热点会被误夹。只约束半径，不影响数量或采样上限。

## 迁移

- `00114_water_depth_real.sql`：`fish_water_mask.depth` 改 `REAL`。
- `00116_drop_old_paint_model.sql`：删旧列、删 `fish_active_zone` 表、清旧 tunable 行。
- `00117_fish_paint_seed.sql`：内置 `fish_paint` 611 行鱼群设置与热点（`INSERT OR IGNORE`）。
- `00120_drop_fish_active_zone_enabled.sql`：删除 `fish_active_zone_enabled`（热点总开关）行。
  该开关默认 0 且 UI 入口已移除，导致未手工改过的库热点折算静默失效；删除后
  判鱼链与三个诊断接口改为无条件走固定点热点折算（保留 `forcedSpecies` 与鱼级 `zone_enabled` 守卫）。
- `00121_fish_water_mask_seed.sql`：内置 `fish_water_mask` 17 张水域 108,732 格（按水域整图补齐，
  已有水域标记的水域不动）；挪威海暂不内置（海图前端隐藏，鱼按深度区域出鱼、无热点数据）。
