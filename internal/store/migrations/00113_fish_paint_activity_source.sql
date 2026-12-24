-- 活动区口径开关 fish_paint_activity_source：auto（默认，涂格优先回落深度带）/
-- band（只看深度带）。本迁移只补 tunable 种子，不改任何旧列数据；
-- INSERT OR IGNORE 保证旧库升级不覆盖管理员已切到的 band。
-- PR-4 删开关时删本 seed 与 auto 分支，其余代码零改动。
INSERT OR IGNORE INTO tunables(key,value,updated_by,updated_ts)
VALUES('fish_paint_activity_source','auto','migration00113',0);
