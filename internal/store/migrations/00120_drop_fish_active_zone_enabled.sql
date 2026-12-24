-- 删除 fish_active_zone_enabled（热点总开关）的 tunables 行。
-- 该开关由 00089 写入默认 0，UI 入口已在 PR-3 移除，
-- 导致未手工改过 tunables 的库热点折算静默失效（不出鱼报障）。
-- 删除后判鱼链与诊断接口无条件走固定点热点折算（保留 forcedSpecies 与鱼级 zone_enabled 守卫）。
DELETE FROM tunables WHERE key='fish_active_zone_enabled';
