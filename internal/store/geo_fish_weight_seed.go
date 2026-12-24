package store

import (
	"context"
	_ "embed"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
)

// 地理生态优化鱼权重不放在迁移里直接 JOIN loc_wiki_fish：
// 迁移先于静态资料导入执行，新库的名册表此时为空，会把 602 行全部漏掉。
// 这里把同一份数据放到 assets，由 seed.Ensure 在名册就绪后一次性初始化。
//
//go:embed assets/geo_fish_weight_seed.csv
var geoFishWeightSeedCSV string

const geoFishWeightTag = "fish_config_all_geo_20261217"

type geoFishWeightRow struct {
	loc     string
	fishKey string
	weight  float64
	enabled int
}

func parseGeoFishWeightSeed() ([]geoFishWeightRow, error) {
	r := csv.NewReader(strings.NewReader(geoFishWeightSeedCSV))
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) < 2 || strings.Join(records[0], ",") != "loc,fish_key,weight,enabled" {
		return nil, fmt.Errorf("地理权重种子表头错误: %v", records[0])
	}
	out := make([]geoFishWeightRow, 0, len(records)-1)
	for i, rec := range records[1:] {
		if len(rec) != 4 {
			return nil, fmt.Errorf("地理权重种子第 %d 行列数=%d", i+2, len(rec))
		}
		w, err := strconv.ParseFloat(rec[2], 64)
		if err != nil || w <= 0 {
			return nil, fmt.Errorf("地理权重种子第 %d 行权重非法: %q", i+2, rec[2])
		}
		enabled, err := strconv.Atoi(rec[3])
		if err != nil || (enabled != 0 && enabled != 1) {
			return nil, fmt.Errorf("地理权重种子第 %d 行启用标记非法: %q", i+2, rec[3])
		}
		out = append(out, geoFishWeightRow{loc: rec[0], fishKey: rec[1], weight: w, enabled: enabled})
	}
	return out, nil
}

// EnsureGeoFishWeights 在静态名册就绪后一次性导入地理生态优化权重。
// 幂等：已标记完成，或旧库已带同标签覆盖行（说明此前已导入）时，只补标记不重写，
// 避免把管理员在鱼种页手改过的权重冲掉。名册为空时跳过且不落标记，等下次名册导入后重试。
func (d *DB) EnsureGeoFishWeights(ctx context.Context) error {
	var roster int
	if err := d.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM loc_wiki_fish`).Scan(&roster); err != nil {
		return err
	}
	if roster == 0 {
		return nil
	}
	if _, err := d.SQL.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS fish_weight_geo_seed_state(applied INTEGER NOT NULL DEFAULT 0)`); err != nil {
		return err
	}
	var applied int
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(applied),0) FROM fish_weight_geo_seed_state`).Scan(&applied); err != nil {
		return err
	}
	if applied > 0 {
		return nil
	}
	var legacy int
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM fish_weight_override WHERE updated_by LIKE 'fish_config_all_geo%'`).Scan(&legacy); err != nil {
		return err
	}
	if legacy > 0 {
		_, err := d.SQL.ExecContext(ctx, `INSERT INTO fish_weight_geo_seed_state(applied) VALUES(1)`)
		return err
	}
	seed, err := parseGeoFishWeightSeed()
	if err != nil {
		return err
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// 00071 的内置默认值可以更新。旧库中管理员写入的同名行及其画笔配置必须保持原样。
	for _, row := range seed {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_ts,updated_by)
			VALUES(?,?,?,?,0,?)
			ON CONFLICT(loc,fish_key) DO UPDATE SET
				weight=excluded.weight, enabled=excluded.enabled,
				updated_ts=excluded.updated_ts, updated_by=excluded.updated_by
			WHERE fish_weight_override.updated_by='rf4info' AND fish_weight_override.updated_ts=1795000000`,
			row.loc, row.fishKey, row.weight, row.enabled, geoFishWeightTag); err != nil {
			return err
		}
	}
	// 只同步已存在的生态配置行；静态渔获数与统计基线不改，只作缺行兜底。
	// 只认 enabled=1 且 weight>0 的覆盖行：禁用或零权重不写进生态配置，
	// 否则 MAX(1,...) 会把「不出鱼」翻成权重 1，凭空造出抽象鱼数并抬高分母。
	if _, err := tx.ExecContext(ctx, `
		UPDATE fish_paint
		   SET weight=MIN(100,MAX(1,CAST(ROUND((SELECT o.weight FROM fish_weight_override o
		        WHERE o.loc=fish_paint.loc AND o.fish_key=fish_paint.fish_key
		          AND o.enabled=1 AND o.weight>0)) AS INTEGER))),
		       updated_ts=0, updated_by=?
		 WHERE EXISTS (SELECT 1 FROM fish_weight_override o
		        WHERE o.loc=fish_paint.loc AND o.fish_key=fish_paint.fish_key
		          AND o.enabled=1 AND o.weight>0
		          AND (o.updated_by=? OR (o.updated_by='rf4info' AND o.updated_ts=1795000000)))`, geoFishWeightTag, geoFishWeightTag); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE brush_weight_preset
		   SET weight=MIN(100,MAX(1,CAST(ROUND((SELECT o.weight FROM fish_weight_override o
		        WHERE o.loc=brush_weight_preset.loc AND o.fish_key=brush_weight_preset.fish_key
		          AND o.enabled=1 AND o.weight>0)) AS INTEGER)))
		 WHERE EXISTS (SELECT 1 FROM fish_weight_override o
		        WHERE o.loc=brush_weight_preset.loc AND o.fish_key=brush_weight_preset.fish_key
		          AND o.enabled=1 AND o.weight>0
		          AND (o.updated_by=? OR (o.updated_by='rf4info' AND o.updated_ts=1795000000)))`, geoFishWeightTag); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fish_weight_geo_seed_state(applied) VALUES(1)`); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// 权重已变，判鱼侧派生配置按同一口径刷新；启动重算脚本会跳过手设基础值与手动档位。
	return d.RecomputeAutoFishActiveBoosts(ctx)
}
