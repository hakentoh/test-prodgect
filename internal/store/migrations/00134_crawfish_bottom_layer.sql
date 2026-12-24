-- 仅替换 v5 原始水层，保留自定义档案及其余生态字段。
UPDATE fish_ecology
SET layer_min = 0.90, layer_pref = 0.98, layer_max = 1.0
WHERE fish_key = 'crawfish' AND profile_version = 5
  AND layer_min = 0.30 AND layer_pref = 0.615 AND layer_max = 0.72;
