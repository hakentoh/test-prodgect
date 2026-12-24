-- 启动重算脚本（assets/ 下，非迁移）：由 RecomputeAutoFishActiveBoosts 直接执行，
-- 00105 作为已应用的迁移保持原样。本文件只做一条幂等 UPDATE，不改列、不删列、
-- 不写 tunable，重复执行结果不变。
--
-- 与 Go 侧 baitfirst 使用同一口径：
--   倍率 = 该鱼有效基础值 ÷ 昼夜四项直接相加之和，两位小数，物化落库。
--   基础值优先逐鱼 boost_base（非 0），其次档位默认：权重<=5→6、<=12→8、
--   普通档取 tunable fish_hotspot_boost_base（非法/缺值回 15）。
--   四项不逐项夹取、不设合法和的下界：合法但越界的数值（如 1.5）按原值相加。
--   曲线缺失/非法 JSON/长度不是 4/SUM<=0，或任一项不是合法有限数字时按 4，
--   与 Go 侧 json.Unmarshal 失败、IsInf 失败整体回落 4 的口径一致；
--   注意不能按 [0,1] 过滤单项——那是夹取，会把 Go 侧照加的数值静默改掉。
--   boost_base_manual=1 或 rarity_override≠0 的行整行跳过：这类行的 boost 由服务层写入时
--   按同一口径算好，重启后的全量重算不能覆盖，否则列里留着手设基础值而 boost 被打回档位值。
UPDATE fish_active_boost
   SET boost = ROUND(
           CAST(COALESCE(NULLIF(fish_active_boost.boost_base, 0),
                    CASE WHEN w.weight <= 5 THEN 6
                         WHEN w.weight <= 12 THEN 8
                         ELSE COALESCE((
                             SELECT CASE WHEN CAST(t.value AS REAL) > 0
                                         THEN CAST(t.value AS REAL) END
                               FROM tunables t
                              WHERE t.key = 'fish_hotspot_boost_base'
                         ), 15)
                    END
           ) AS REAL) /
           COALESCE((
               SELECT CASE WHEN COUNT(*) = 4
                            -- 判据用 json_each 的 type 列，不能用 typeof(x.value)：
                            -- SQLite JSON1 把 true/false 物化成整数，typeof 得 'integer'，
                            -- 会让 SQL 接受布尔而 Go 侧 []*float64 解析失败整体回 4，重启翻面。
                            -- type 保留 JSON 原始类型，null/true/false/text 全部排除，与 Go 同集合。
                            AND SUM(CASE WHEN x.type IN ('integer','real')
                                          AND ABS(CAST(x.value AS REAL)) < 1e300
                                         THEN 1 ELSE 0 END) = 4
                            AND SUM(CAST(x.value AS REAL)) > 0
                           THEN SUM(CAST(x.value AS REAL)) END
                 FROM json_each(
                        CASE WHEN json_valid((
                                   SELECT e.diel_curve FROM fish_ecology e
                                    WHERE e.fish_key = w.fish_key
                               ))
                             THEN (SELECT e.diel_curve FROM fish_ecology e
                                    WHERE e.fish_key = w.fish_key)
                             ELSE '[]' END) x
           ), 4.0), 2),
       rarity_class = CASE WHEN w.weight <= 5 THEN 1
                           WHEN w.weight <= 12 THEN 2
                           ELSE 4 END
  FROM (
        SELECT loc, fish_key, CAST(weight AS REAL) AS weight FROM fish_paint WHERE weight > 0
        UNION ALL
        SELECT b.loc, b.fish_key, CAST(b.weight AS REAL) AS weight
          FROM brush_weight_preset b
         WHERE b.weight > 0
           AND NOT EXISTS (SELECT 1 FROM fish_paint p
                            WHERE p.loc = b.loc AND p.fish_key = b.fish_key AND p.weight > 0)
       ) w
 WHERE fish_active_boost.loc = w.loc
   AND fish_active_boost.fish_key = w.fish_key
   AND fish_active_boost.source LIKE 'fish_config_all%'
   AND COALESCE(fish_active_boost.boost_base_manual, 0) = 0
   AND COALESCE(fish_active_boost.rarity_override, 0) = 0;
