-- PR-4 旧涂色模型清零。
-- 用户已确认「直接删」：涂格有数据的库不做回填，删列后不再保留旧口径。
-- 深度带保持现有米值不动；本迁移不涉及 ×100，也没有 00115。
DROP TABLE IF EXISTS fish_active_zone;

ALTER TABLE fish_paint DROP COLUMN cells_json;
ALTER TABLE fish_paint DROP COLUMN zone_cells_json;
ALTER TABLE fish_paint DROP COLUMN zone_mode;
ALTER TABLE fish_paint DROP COLUMN zone_points_json;
ALTER TABLE fish_paint DROP COLUMN deep_min_m;

-- 旧 deep 模式随 DeepMinM 一起删除；Validate 现只接受 global/area，
-- 历史库若残留 mode='deep' 的行，归一到 global 以免永久无法保存。
-- 实测现网四份库 deep=0，此 UPDATE 是旧库升级防御，不改任何米制数值。
UPDATE fish_paint SET mode='global' WHERE mode='deep';

-- 旧活跃区/涂格口径 tunable 全族清零，保留 fish_active_zone_enabled 总开关。
DELETE FROM tunables WHERE key IN (
    'fish_active_zone_boost',
    'fish_active_zone_span',
    'fish_active_zone_salt',
    'fish_active_zone_activation',
    'fish_active_zone_inhibit',
    'fish_active_zone_suppress',
    'fish_active_zone_edit',
    'fish_active_zone_reset',
    'fish_active_zone_manual',
    'fish_active_zone_epoch',
    'fish_active_zone_loc',
    'fish_active_zone_weight',
    'fish_active_zone_weight_cap',
    'fish_paint_activity_source'
);
