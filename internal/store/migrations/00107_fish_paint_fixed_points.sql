-- 固定点结构化存储：每个点带自己的热点几何（圆心世界坐标/半径/形状/休眠）。
-- 热点休眠时几何与固定点仍保留，鱼群迁徙回来可据此重新点亮。
-- 本 PR 只建列、不灌数据；新列默认 [] 不影响任何现有读写路径。
ALTER TABLE fish_paint ADD COLUMN zone_fixed_points_json TEXT NOT NULL DEFAULT '[]';
