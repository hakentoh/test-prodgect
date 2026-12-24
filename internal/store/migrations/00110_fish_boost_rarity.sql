-- 稀有度手动 3 档覆盖（2026-12-09 用户拍板）：
-- 编辑器可手动把一条鱼标为极其罕见(1)/罕见(2)/普通(4)，只改稀有度标记、不改权重；
-- 之后所有按档位取的参数（热点倍率基础值 6/8/15、展示标签）都按手动档位走。
-- 0 = 未覆盖，仍按权重自动分档。
ALTER TABLE fish_active_boost ADD COLUMN rarity_override INTEGER NOT NULL DEFAULT 0;
