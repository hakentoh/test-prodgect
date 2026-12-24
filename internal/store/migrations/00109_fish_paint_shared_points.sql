-- 同科临时热点：同科鱼共用全科热点，同步过来的点只作为本鱼的临时热点。
-- 各鱼互不影响，移出同科时清空；水深带/权重/自身几何不跨鱼复制。
-- 本 PR 只建列、不灌数据；新列默认 '[]' 与 SharedPointsJSON() 一致，读侧按空数组处理。
ALTER TABLE fish_paint ADD COLUMN zone_shared_points_json TEXT NOT NULL DEFAULT '[]';
