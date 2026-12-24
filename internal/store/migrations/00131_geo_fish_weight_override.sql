-- 地理生态优化鱼权重的 602 行数据放在 assets/geo_fish_weight_seed.csv，
-- 由 seed.Ensure 在静态名册 loc_wiki_fish 导入后一次性初始化。
-- 迁移阶段名册尚未就绪，直接 JOIN 会命中空表并漏掉全部权重；此处只建初始化标记表。
-- 已是 v130 的库升级时也会执行本迁移，随后由 seed.Ensure 补齐权重，不依赖迁移重放。
CREATE TABLE IF NOT EXISTS fish_weight_geo_seed_state(applied INTEGER NOT NULL DEFAULT 0);
