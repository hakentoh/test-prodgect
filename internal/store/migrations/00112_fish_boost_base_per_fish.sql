-- 逐鱼倍率基础值：每条鱼自己的被除数，改一条只重算一条，不写全局 tunable。
-- boost_base_manual=1 表示该鱼被显式设过基础值，初始化/档位/权重重算时保留它；
-- =0 则基础值跟随当前档位默认值（6/8/普通档 tunable）。
-- boost_base=0 表示未初始化，读取时按档位默认回落。
ALTER TABLE fish_active_boost ADD COLUMN boost_base REAL NOT NULL DEFAULT 0;
ALTER TABLE fish_active_boost ADD COLUMN boost_base_manual INTEGER NOT NULL DEFAULT 0;
