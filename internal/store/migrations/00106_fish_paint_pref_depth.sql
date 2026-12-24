-- 鱼在这张图上的「最爱水深」（米，两位小数）。0 = 未设置，回落到鱼种习性活跃水层。
-- 深度计上那根白色高亮横条就是它：上下两条横条定活动带广度，这条定最爱水层。
-- 本 PR 只建列、不灌数据；新列默认 0 不影响任何现有读写路径。
ALTER TABLE fish_paint ADD COLUMN zone_pref_depth REAL NOT NULL DEFAULT 0;
