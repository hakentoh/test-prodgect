-- PR-4 浮点米制：fish_water_mask.depth 从 INTEGER 刻度改为 REAL 米值（精度到厘米）。
-- 存量整数 1–255 原样搬入，语义仍是编辑器米制刻度；深度带/偏爱水深/deep_min_m
-- 本来就是 REAL，本迁移不动它们的数值。
-- 用 _legacy_00114 中间表重建；迁移按文件名只执行一次，重放时旧表不在则整段跳过。
ALTER TABLE fish_water_mask RENAME TO fish_water_mask_legacy_00114;

CREATE TABLE fish_water_mask(
    loc         TEXT    NOT NULL,
    gx          INTEGER NOT NULL,
    gz          INTEGER NOT NULL,
    kind        TEXT    NOT NULL DEFAULT 'river',
    depth       REAL    NOT NULL DEFAULT 20,
    updated_ts  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(loc, gx, gz)
);

INSERT INTO fish_water_mask(loc,gx,gz,kind,depth,updated_ts)
SELECT loc,gx,gz,kind,CAST(depth AS REAL),updated_ts FROM fish_water_mask_legacy_00114;

DROP TABLE fish_water_mask_legacy_00114;

CREATE INDEX IF NOT EXISTS idx_fish_water_mask_loc ON fish_water_mask(loc);
