# 导入地理生态优化鱼权重并接通双端同步

Status: done

## Problem Statement

服务器原有鱼种权重来自 rf4info 周档统计，和当前地理生态实测分布不一致；生态编辑器新建配置时使用的是早期人工生成的 `brush_weight_preset`，既不读服务器鱼种权重表，也不随鱼种页人工覆盖变化。于是同一个水域的「鱼种页人工覆盖权重」「生态编辑器基础权重」「判鱼侧派生配置」口径分叉，改一边不会同步另一边，后台展示与判鱼链使用的真源不一致。

用户提供的 `fish_config_all_地理生态优化_全覆盖启用.csv` 给出 18 个水域 602 对鱼种的优化后相对权重。该表按图内相对值给出，各图最大值约 38–60，判鱼时按同一分母等比参与；不需要把库内最大值硬写成 100，但生态编辑器整数上限必须与服务器静态原值 100 一致（已由前置 PR 的 `PaintWeightCap=100` 收敛）。

## Solution

1. 602 行权重放在 `internal/store/assets/geo_fish_weight_seed.csv`；迁移 `00131_geo_fish_weight_override.sql` 只建初始化标记表。`seed.Ensure` 在静态名册导入后一次性写入 `fish_weight_override`，名册为空时跳过且不落标记，后续可重试；已带同标签覆盖行的库只补标记、不重写手改值。
2. 初始化把已有 `fish_paint.weight` 与 `brush_weight_preset.weight` 收敛到覆盖表的同一整数值，按 `[1,100]` 夹取，小于 1 的正权重归到 1。静态渔获数 `loc_fish.catches` 与统计基线 `fish_weight_base` 均不改动，只保留缺行兜底语义。
3. `FishPaintPresets` / `FishPaintPresetWeight` 真源改为 `fish_weight_override` → `fish_weight_base` → `loc_fish.catches`，不再读早期预设表。
4. 双向同步只在基础权重真正变化时写回：单条保存与整图导入都不会因为颜色、固定点等非权重字段改动而改写人工覆盖表里的原始值。
5. 鱼种页保存与「恢复默认」在同一事务内按新权重刷新判鱼侧派生配置；只动系统自动行，手动配置的派生值由既有启动重算口径保留。
6. 新增回归：v130 旧库带手设配置升级、迁移失败整体回滚、空名册重试。

## Verification

- `TestEnsureImportsGeoWeightsAfterStaticSeed`：新库静态名册后写入 602 行并落标记。
- `TestEnsureGeoWeightsRetriesUntilRosterReady`：空名册不落标记，就绪后补导。
- `TestEnsureV130UpgradePreservesManualSettings`：旧库升级补齐权重，手设派生值不变。
- `TestGeoWeightMigrationFailureRollsBack`：迁移失败回滚，不留版本登记或标记表。
- `TestSaveFishPaintColorOnlyKeepsOverride` / `TestReplaceFishPaintLocColorOnlyKeepsOverride`：非权重改动不回写覆盖表。
- `TestFishPresetWeightValueClampsSmallPositive`：小于 1 的正权重归 1，150 截到 100。
- `TestAdminFishWeightSaveRefreshesDerivedConfig`：鱼种页保存与重置后落盘值与新权重一致。
- `TestFishWeightOverrideAndPaintSyncBothWays`：鱼种页与生态编辑器互相同步；覆盖权重 150 保留原值、生态权重夹到 100；`loc_fish.catches` 前后不变。
- VS 运行库导入后核验：覆盖表 603 行（CSV 602 + 兜底 1），名册缺权重 0，覆盖表与 `fish_paint`、`brush_weight_preset` 不匹配 0，`loc_fish.catches` 与导入前备份 430 行逐行一致。
- `go build ./...`、`go vet ./...`、`go run ./tools/doccheck`、`go test ./...` 全通过。
