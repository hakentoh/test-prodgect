-- 为已存在的画笔权重补默认热点分档；运行期仍会按同样规则兜底缺行。
-- 默认倍率 = 档位基础值（1–5→6、6–12→8、13+→15）÷ 该鱼昼夜曲线四项和，保留两位小数。
-- 四项先夹到 0~1 再相加；曲线缺失/非法/长度不为 4/和不为正时按全天活跃四项和=4。
-- 必须 CAST AS REAL，避免 SQLite 整数除法截断。
INSERT OR IGNORE INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
SELECT p.loc,p.fish_key,
       ROUND(
           CAST(CASE WHEN p.weight<=5 THEN 6 WHEN p.weight<=12 THEN 8 ELSE 15 END AS REAL) /
           COALESCE((
               SELECT CASE WHEN COUNT(*)=4 AND SUM(v)>0 THEN SUM(v) END
                 FROM (
                       SELECT MIN(MAX(CAST(x.value AS REAL),0),1) AS v
                         FROM json_each(
                                CASE WHEN json_valid((
                                           SELECT e.diel_curve FROM fish_ecology e WHERE e.fish_key=p.fish_key
                                       ))
                                     THEN (SELECT e.diel_curve FROM fish_ecology e WHERE e.fish_key=p.fish_key)
                                     ELSE '[]' END) x
                      )
           ),4),2),
       CASE
           WHEN p.weight<=5 THEN 1
           WHEN p.weight<=12 THEN 2
           ELSE 4
       END,
       'fish_config_all_20261202_tier6_8_15',0
  FROM brush_weight_preset p
 WHERE p.weight>0;
