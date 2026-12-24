-- 鱼的水深活动带：JSON 数组 [[min,max],...]（米，闭区间，可多段）。
-- 海图/群岛图不画活动区：落饵点水深在带内即算活动区，带外没有这条鱼。
-- 本 PR 只建列、不灌数据；新列默认 [] 不影响任何现有读写路径。
ALTER TABLE fish_paint ADD COLUMN zone_depth_bands_json TEXT NOT NULL DEFAULT '[]';
