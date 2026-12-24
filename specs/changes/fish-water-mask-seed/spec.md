# 内置水域标记种子

Status: done

## Problem Statement

生态编辑器改用固定点热点后，新库有 `00117` 的鱼群设置与热点，但没有 `fish_water_mask`。
活动区面积依赖水域格，热点折算在默认安装上无法生效；管理员必须手工导入水域 JSON 才能使用。

## Solution

新增迁移 `00121_fish_water_mask_seed.sql`，为 17 张可编辑水域写入 108,732 格默认水域标记。
按水域整图补齐：只有该水域完全为空时才写入，已有手涂或导入标记的水域保持原样。
不含暂不参与编辑的挪威海。

## User Stories

1. 全新安装或未导入水域的旧库升级后，17 张可编辑水域开箱即有活动区数据。
2. 已经自定义水域标记的水域升级时保持原样，不混入内置数据。
3. 备份内置水域后原样导回不会裁剪 `00117` 中的水外固定点。

## Implementation Decisions

- 新增 `internal/store/migrations/00121_fish_water_mask_seed.sql`，以 `json_each` 展开每图紧凑数组。
- 写入条件为 `NOT EXISTS (SELECT 1 FROM fish_water_mask WHERE loc=...)`，只补整图为空的 loc。
- 内置 17 张水域共 108,732 格：pond 71,874、river 36,792、dead 66，无 sea 格；深度范围 1–52 米。
- 挪威海暂不内置：前端隐藏且不参与编辑，来源掩码采样步长与编辑器 8 米格不一致，后续单独处理。
- `SaveWater` 对内容与当前整图一致的导入按无变化处理，跳过替换、预算重算与水外固定点裁剪；实际改动仍沿用原裁剪规则。
- 不修改已发布的 `00117_fish_paint_seed.sql`，不调整玩家自定义水域。

## Testing Decisions

- `TestBuiltInWaterMaskSeed` 锁定 108,732 行、17 张水域、分类/深度分布与逐行 SHA-256 摘要。
- `TestBuiltInWaterMaskSeedSkipsExistingMap` 验证已有自定义格的水域跳过、空水域补齐。
- `TestBuiltInWaterMaskSeedRollsBackOnFailure` 用 `schema_migrations` 失败触发器验证整批回滚与重试幂等。
- `TestBuiltInWaterMaskRoundTripKeepsFixedPoints` 从真实迁移库逐图原样导入，断言固定点数量和 `trim_cells=0`。

## Out of Scope

- 不内置挪威海水域，不改变海图深度区域出鱼逻辑。
- 不修改水外固定点裁剪规则、热点几何、预算公式或客户端协议。
- 不追改已发布迁移或已有水域标记。

## Further Notes

- `[事实]` 00117 含 26 个落在 00121 水域范围外的固定点（拉多加湖群岛 17、廓里湖 4、惟有诺克河 4、克马羚诺也湖 1）；原样导出再导入曾触发裁剪。
- `[事实]` 新装库删除 `fish_active_zone_enabled` 总开关后仍依赖水域格计算活动区面积，本迁移补齐默认数据。
