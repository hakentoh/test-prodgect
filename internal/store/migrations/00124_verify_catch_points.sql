-- 旧编辑器拖动中心后仍保留 catch_table。只信任同水域、同鱼种、原始坐标一致的点。
-- 由迁移器将 00117 的固定数据插入临时表，现有玩家配置不参与生成基准。
CREATE TEMP TABLE IF NOT EXISTS original_paint AS SELECT * FROM fish_paint WHERE 0;
-- seed:00117
CREATE UNIQUE INDEX IF NOT EXISTS temp.original_paint_key ON original_paint(loc, fish_key);

-- 跳过与种子完全相同的整行及无法解析的旧 JSON。仅替换来源，保留数组顺序和未知字段。
UPDATE fish_paint AS p
SET zone_fixed_points_json = (
    SELECT json_group_array(json(CASE
        WHEN pt.type <> 'object' THEN p.zone_fixed_points_json -> pt.key
        WHEN trim(pt.value->>'source', char(9,10,13,32)) = 'catch_table' AND NOT EXISTS (
            SELECT 1 FROM original_paint AS orig, json_each(orig.zone_fixed_points_json) AS ref
            WHERE orig.loc = p.loc AND orig.fish_key = p.fish_key
              AND ref.value->>'source' = 'catch_table'
              AND ref.value->>'x' = pt.value->>'x'
              AND ref.value->>'z' = pt.value->>'z'
        ) THEN json_set(pt.value, '$.source', 'manual')
        ELSE pt.value END) ORDER BY pt.key)
    FROM json_each(p.zone_fixed_points_json) AS pt
)
WHERE EXISTS (SELECT 1 FROM original_paint)
  AND CASE WHEN json_valid(p.zone_fixed_points_json) AND p.zone_fixed_points_json <> '[]'
      THEN json_type(p.zone_fixed_points_json) = 'array' AND EXISTS (
          SELECT 1 FROM json_each(p.zone_fixed_points_json) AS item
          WHERE item.type = 'object' AND trim(item.value->>'source', char(9,10,13,32)) = 'catch_table'
      ) END
  AND NOT EXISTS (
      SELECT 1 FROM original_paint AS orig WHERE orig.loc = p.loc AND orig.fish_key = p.fish_key
      AND orig.zone_fixed_points_json = p.zone_fixed_points_json
  );

DROP TABLE temp.original_paint;
