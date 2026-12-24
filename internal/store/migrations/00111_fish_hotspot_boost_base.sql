-- 普通鱼倍率基础值：可调输入 fish_hotspot_boost_base，缺省 15。
-- 极其罕见(权重<=5)=6、罕见(权重<=12)=8 两档固定，只有普通档(权重>12)取本值。
-- 本迁移只补 tunable 种子；倍率的物化重算由 store 初始化按新口径统一执行，
-- 不在迁移里套旧公式，避免新旧公式分叉。历史手改行（source 非默认前缀）不受影响。
INSERT OR IGNORE INTO tunables(key,value,updated_by,updated_ts)
VALUES('fish_hotspot_boost_base','15','migration00111',0);
