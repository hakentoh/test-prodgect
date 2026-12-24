-- 把库里已有的热点倍率按新公式重算：档位基础值（<=5→6、<=12→8、其余→15）
-- ÷ 该鱼昼夜曲线四项和，保留两位小数；基础值写死、不读 tunables，保证同一版本
-- 在任何库上结果一致。四项先夹到 0~1 再相加；曲线缺失/非法/长度不为 4/和不为正时按 4。
-- 只重算 source 以 fish_config_all 开头的系统自动生成行，后台手改过的行不动；
-- UPDATE 结果固定，可重复执行。
UPDATE fish_active_boost
   SET boost = ROUND(
           CAST(CASE WHEN w.weight<=5 THEN 6 WHEN w.weight<=12 THEN 8 ELSE 15 END AS REAL) /
           COALESCE((
               SELECT CASE WHEN COUNT(*)=4 AND SUM(v)>0 THEN SUM(v) END
                 FROM (
                       SELECT MIN(MAX(CAST(x.value AS REAL),0),1) AS v
                         FROM json_each(
                                CASE WHEN json_valid((
                                           SELECT e.diel_curve FROM fish_ecology e WHERE e.fish_key=w.fish_key
                                       ))
                                     THEN (SELECT e.diel_curve FROM fish_ecology e WHERE e.fish_key=w.fish_key)
                                     ELSE '[]' END) x
                      )
           ),4),2),
       rarity_class = CASE WHEN w.weight<=5 THEN 1 WHEN w.weight<=12 THEN 2 ELSE 4 END
  FROM (
        SELECT loc,fish_key,CAST(weight AS REAL) AS weight FROM fish_paint WHERE weight>0
        UNION ALL
        SELECT b.loc,b.fish_key,CAST(b.weight AS REAL) AS weight
          FROM brush_weight_preset b
         WHERE b.weight>0
           AND NOT EXISTS (SELECT 1 FROM fish_paint p
                            WHERE p.loc=b.loc AND p.fish_key=b.fish_key AND p.weight>0)
       ) w
 WHERE fish_active_boost.loc = w.loc
   AND fish_active_boost.fish_key = w.fish_key
   AND fish_active_boost.source LIKE 'fish_config_all%';
