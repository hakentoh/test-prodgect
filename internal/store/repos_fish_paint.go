package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	baitfirst "rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
)

// 鱼群设置的领域类型、校验与热点几何算法全部封装在 rf4server/internal/ecology/paint。
// 这里只保留 SQLite 读写，类型用别名保持旧调用方源码兼容。
type FishPaint = paint.FishPaint

type FishBoost = paint.FishBoost

// decodeFixedPoints 反序列化一列固定点 JSON，并按写侧同口径归一：
// 历史点缺 x/z 时依据 GX/GZ 回推格心、夹取坐标，避免读侧拿到 undefined 坐标
// 导致固定点「读得到却命不中」。shared=true 用同科临时点的归一函数（会重写 Source）。
func decodeFixedPoints(raw string, shared bool) []paint.FixedPoint {
	if raw == "" || raw == "[]" {
		return nil
	}
	var pts []paint.FixedPoint
	if err := json.Unmarshal([]byte(raw), &pts); err != nil || len(pts) == 0 {
		return nil
	}
	p := paint.FishPaint{}
	if shared {
		p.SharedPoints = pts
		p.NormalizeSharedPoints()
		return p.SharedPoints
	}
	p.FixedPoints = pts
	p.NormalizeFixedPoints()
	return p.FixedPoints
}

// FishPaintWeightLimit 返回该水域修复权重表中的最大预设值，仅作数据参考：
// 鱼群设置权重上限统一为 paint.PaintWeightCap（100，服务器静态原值），预设只决定新配置初值。
func (d *DB) FishPaintWeightLimit(ctx context.Context, loc string) int {
	var w int
	if err := d.SQL.QueryRowContext(ctx, `SELECT MAX(weight) FROM brush_weight_preset WHERE loc=?`, loc).Scan(&w); err == nil && w > 0 {
		return w
	}
	if err := d.SQL.QueryRowContext(ctx, `SELECT MAX(weight) FROM brush_weight_preset`).Scan(&w); err == nil && w > 0 {
		return w
	}
	return 100
}

// FishPaintPresetWeight 返回服务器鱼种权重表里该鱼在该水域的权重（新配置初值）。
// 覆盖表缺行时依次回退统计基线与静态渔获数；找不到返回 ok=false。
func (d *DB) FishPaintPresetWeight(ctx context.Context, loc, fishKey string) (int, bool) {
	var w float64
	queries := []string{
		`SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=? AND enabled=1 AND weight>0`,
		`SELECT weight FROM fish_weight_base WHERE loc=? AND fish_key=? AND weight>0`,
		`SELECT catches FROM loc_fish WHERE loc=? AND fish_key=? AND catches>0`,
	}
	for _, q := range queries {
		if err := d.SQL.QueryRowContext(ctx, q, loc, fishKey).Scan(&w); err == nil {
			if v := fishPresetWeightValue(w); v > 0 {
				return v, true
			}
		}
	}
	return 0, false
}

// fishPresetWeightValue 把任意来源权重收敛到生态编辑器整数范围 [1,100]。
// 正权重即使小于 0.5 也必须落到 1：返回 0 会让调用方跳过同步，
// 判鱼侧继续用旧生态权重覆盖新覆盖值。非正数仍返回 0 表示缺权重。
func fishPresetWeightValue(w float64) int {
	if w <= 0 || math.IsNaN(w) || math.IsInf(w, 0) {
		return 0
	}
	v := int(math.Round(w))
	if v < 1 {
		return 1
	}
	if v > paint.PaintWeightCap {
		return paint.PaintWeightCap
	}
	return v
}

// FishPaintPresets 返回该水域全部预设权重，供后台前端给新配置取初值。
// 真源是服务器鱼种权重表 fish_weight_override；缺行才回退统计基线或静态渔获数，
// 不再使用早期人工生成的 brush_weight_preset。
func (d *DB) FishPaintPresets(ctx context.Context, loc string) map[string]int {
	out := map[string]int{}
	load := func(query string, args ...any) {
		rows, err := d.SQL.QueryContext(ctx, query, args...)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			var w float64
			if rows.Scan(&k, &w) == nil {
				if _, exists := out[k]; exists {
					continue
				}
				if v := fishPresetWeightValue(w); v > 0 {
					out[k] = v
				}
			}
		}
	}
	load(`SELECT fish_key, weight FROM fish_weight_override WHERE loc=? AND enabled=1 AND weight>0`, loc)
	load(`SELECT fish_key, weight FROM fish_weight_base WHERE loc=? AND weight>0`, loc)
	load(`SELECT fish_key, catches FROM loc_fish WHERE loc=? AND catches>0`, loc)
	return out
}

// 读整行（含固定点/共享点/偏爱水深/深度带），窄写入口看不见这几列，
// 若 SELECT 漏列，读侧会把库内几何当成空，写回时会被抹掉。
const fishPaintSelect = `SELECT loc,fish_key,mode,weight,color,enabled,updated_ts,updated_by,group_name,zone_enabled,
	zone_depth_bands_json,zone_fixed_points_json,zone_shared_points_json,zone_pref_depth
	FROM fish_paint`

// ListFishPaint 按水域取全部鱼群设置，包含停用行。
func (d *DB) ListFishPaint(ctx context.Context, loc string) ([]FishPaint, error) {
	rows, err := d.SQL.QueryContext(ctx, fishPaintSelect+` WHERE loc=? ORDER BY fish_key`, loc)
	if err != nil {
		return nil, err
	}
	return scanFishPaintRows(rows)
}

// ListAllFishPaint 供判鱼侧一次性加载所有水域中启用的鱼群设置。
func (d *DB) ListAllFishPaint(ctx context.Context) ([]FishPaint, error) {
	rows, err := d.SQL.QueryContext(ctx, fishPaintSelect+` WHERE enabled=1 ORDER BY loc,fish_key`)
	if err != nil {
		return nil, err
	}
	return scanFishPaintRows(rows)
}

func scanFishPaintRows(rows *sql.Rows) ([]FishPaint, error) {
	defer rows.Close()
	var out []FishPaint
	for rows.Next() {
		var p FishPaint
		var bands, fixed, shared string
		var enabled, zoneEnabled int
		if err := rows.Scan(&p.Loc, &p.FishKey, &p.Mode, &p.Weight, &p.Color,
			&enabled, &p.UpdatedTs, &p.UpdatedBy, &p.Group, &zoneEnabled,
			&bands, &fixed, &shared, &p.PrefDepth); err != nil {
			return nil, err
		}
		p.Enabled = enabled != 0
		p.ZoneEnabled = zoneEnabled != 0
		if bands != "" {
			_ = json.Unmarshal([]byte(bands), &p.DepthBands)
		}
		p.FixedPoints = decodeFixedPoints(fixed, false)
		p.SharedPoints = decodeFixedPoints(shared, true)
		out = append(out, p)
	}
	return out, rows.Err()
}

// reconcileInvisibleCols 回填老前端看不见的列（固定点/共享点/偏爱水深/深度带）。
// 单条保存是 upsert、旧行还在，直接在库里按「本次没携带且为空才回填」取旧值；
// 与整图导入 ReplaceFishPaintLoc 的回填口径完全相同，避免两条写入路径规则漂移——
// 两处都读四个 Provided 标记（见 FishPaint.UnmarshalJSON），只补其一会让「A 服删空
// →导出→导入 B 服」被 B 服旧值顶回。回填后调用方会统一归一，库里历史上缺 x/z 的
// 旧点因此能被 NormalizeFixedPoints 回推成合法坐标，ValidateFixedPoints 不会误伤现网数据。
//
// 四个 Provided 标记表示本次请求显式携带了该列（含空数组/0）：空值是清空意图，
// 不再用库内旧值回填；老前端不带这些键时标记保持 false，走回填保护历史数据。
// SetFixedPoints 手动置位，整行保存由 FishPaint.UnmarshalJSON 按 key 出现置位。
func (d *DB) reconcileInvisibleCols(ctx context.Context, p *FishPaint) {
	var fixed, bands, shared string
	var pref float64
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(zone_fixed_points_json,'[]'), COALESCE(zone_depth_bands_json,'[]'),
		        COALESCE(zone_shared_points_json,'[]'), COALESCE(zone_pref_depth,0)
		   FROM fish_paint WHERE loc=? AND fish_key=?`, p.Loc, p.FishKey).Scan(
		&fixed, &bands, &shared, &pref); err != nil {
		return
	}
	if !p.FixedPointsProvided && len(p.FixedPoints) == 0 && fixed != "" && fixed != "[]" {
		_ = json.Unmarshal([]byte(fixed), &p.FixedPoints)
	}
	if !p.DepthBandsProvided && len(p.DepthBands) == 0 && bands != "" && bands != "[]" {
		_ = json.Unmarshal([]byte(bands), &p.DepthBands)
	}
	if !p.SharedPointsProvided && len(p.SharedPoints) == 0 && shared != "" && shared != "[]" {
		_ = json.Unmarshal([]byte(shared), &p.SharedPoints)
	}
	if !p.PrefDepthProvided && p.PrefDepth == 0 && pref != 0 {
		p.PrefDepth = pref
	}
}

// SaveFishPaint 整行 upsert。
func (d *DB) SaveFishPaint(ctx context.Context, p *FishPaint, who string) error {
	p.NormalizeDepthBands()
	p.NormalizeFixedPoints()
	p.NormalizeSharedPoints()
	p.NormalizePrefDepth()
	// reconcileInvisibleCols 回填的库内旧值可能含历史脏点（缺 x/z），
	// 再归一一次补齐；各 Normalize 幂等，重复调用无副作用。
	d.reconcileInvisibleCols(ctx, p)
	p.NormalizeDepthBands()
	p.NormalizeFixedPoints()
	p.NormalizeSharedPoints()
	p.NormalizePrefDepth()
	if err := p.Validate(); err != nil {
		return err
	}
	now := float64(time.Now().UnixNano()) / 1e9
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 只在本条生态配置已存在且基础权重真的变化时，才把权重写回人工覆盖表。
	// 改颜色/固定点等非权重字段不应把覆盖表里 150、0 等原始值改写成夹取后的整数。
	var oldWeight sql.NullInt64
	if err := tx.QueryRowContext(ctx,
		`SELECT weight FROM fish_paint WHERE loc=? AND fish_key=?`, p.Loc, p.FishKey).Scan(&oldWeight); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	weightChanged := !oldWeight.Valid || int(oldWeight.Int64) != p.Weight
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,color,enabled,updated_ts,updated_by,group_name,zone_enabled,zone_fixed_points_json,zone_depth_bands_json,zone_pref_depth,zone_shared_points_json)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   mode=excluded.mode, weight=excluded.weight, color=excluded.color,
		   enabled=excluded.enabled, updated_ts=excluded.updated_ts, updated_by=excluded.updated_by,
		   group_name=excluded.group_name, zone_enabled=excluded.zone_enabled,
		   zone_fixed_points_json=excluded.zone_fixed_points_json,
		   zone_depth_bands_json=excluded.zone_depth_bands_json,
		   zone_pref_depth=excluded.zone_pref_depth,
		   zone_shared_points_json=excluded.zone_shared_points_json`,
		p.Loc, p.FishKey, p.Mode, p.Weight, p.Color,
		boolInt(p.Enabled), now, who, p.Group, boolInt(p.ZoneEnabled),
		p.FixedPointsJSON(), p.DepthBandsJSON(), p.PrefDepth, p.SharedPointsJSON()); err != nil {
		return err
	}
	if weightChanged {
		// 生态编辑器改基础权重即改服务器人工覆盖权重；只更新权重，不碰 enabled，
		// 避免把鱼种页里显式关闭的鱼重新打开。
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_ts,updated_by)
			VALUES(?,?,?,1,?,?)
			ON CONFLICT(loc,fish_key) DO UPDATE SET
				weight=excluded.weight, updated_ts=excluded.updated_ts, updated_by=excluded.updated_by
			 WHERE abs(fish_weight_override.weight-excluded.weight) > 1e-9`,
			p.Loc, p.FishKey, float64(p.Weight), now, who); err != nil {
			return err
		}
		// 权重变了，判鱼侧派生配置要在同一事务内跟随；手设行由刷新函数自行保留。
		if err := d.refreshAutoFishActiveBoostTx(ctx, tx, p.Loc, p.FishKey, float64(p.Weight)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReplaceFishPaintLoc 在一个事务里整图替换鱼群设置，供 JSON 导入使用。
func (d *DB) ReplaceFishPaintLoc(ctx context.Context, loc string, rows []FishPaint, boosts map[string]FishBoost, who string) error {
	now := float64(time.Now().UnixNano()) / 1e9
	weights := make(map[string]float64, len(rows))
	for i := range rows {
		p := &rows[i]
		p.Loc = loc
		// 老导出包不带深度带：Validate 之前先从旧行回填，否则区域鱼会被判为无活动区。
		// 但显式带 [] 的新包是「删空深度带」意图（Provided=true），不能被旧值顶回；
		// 否则与下面的四列回填、单条 SaveFishPaint 三处口径漂移。
		if !p.DepthBandsProvided && len(p.DepthBands) == 0 {
			var bands string
			if err := d.SQL.QueryRowContext(ctx,
				`SELECT COALESCE(zone_depth_bands_json,'[]') FROM fish_paint WHERE loc=? AND fish_key=?`,
				loc, p.FishKey).Scan(&bands); err == nil && bands != "" && bands != "[]" {
				_ = json.Unmarshal([]byte(bands), &p.DepthBands)
			}
		}
		p.NormalizeDepthBands()
		p.NormalizeFixedPoints()
		p.NormalizeSharedPoints()
		p.NormalizePrefDepth()
		// 深度带为空时复用库内旧值（仅限本次没携带该键），避免老导出包把已配置的带抹掉。
		if err := p.Validate(); err != nil {
			return err
		}
		weights[p.FishKey] = float64(p.Weight)
	}

	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// PR-1~PR-3 的老前端/老导出文件不认识这四列，导入行里恒为空。DELETE 之前先
	// 按 fish_key 留住旧值；插入时只在导入值为空时回填，新前端带来的非空值仍然生效。
	type extraCols struct {
		fixed, bands, shared string
		pref                 float64
		weight               int
	}
	old := map[string]extraCols{}
	oldRows, err := tx.QueryContext(ctx,
		`SELECT fish_key, COALESCE(zone_fixed_points_json,'[]'), COALESCE(zone_depth_bands_json,'[]'),
		        zone_pref_depth, COALESCE(zone_shared_points_json,'[]'), weight
		   FROM fish_paint WHERE loc=?`, loc)
	if err != nil {
		return err
	}
	for oldRows.Next() {
		var key string
		var e extraCols
		if err := oldRows.Scan(&key, &e.fixed, &e.bands, &e.pref, &e.shared, &e.weight); err != nil {
			_ = oldRows.Close()
			return err
		}
		old[key] = e
	}
	if err := oldRows.Err(); err != nil {
		_ = oldRows.Close()
		return err
	}
	_ = oldRows.Close()

	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_paint WHERE loc=?`, loc); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_active_boost WHERE loc=?`, loc); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,color,enabled,updated_ts,updated_by,group_name,zone_enabled,zone_fixed_points_json,zone_depth_bands_json,zone_pref_depth,zone_shared_points_json)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i := range rows {
		p := &rows[i]
		fixed, bands, shared := p.FixedPointsJSON(), p.DepthBandsJSON(), p.SharedPointsJSON()
		pref := p.PrefDepth
		if e, ok := old[p.FishKey]; ok {
			// 与 reconcileInvisibleCols 同一口径：只有「本次没携带该列」（老包/老前端
			// 不带键、Provided=false）才回填库内旧值。整图包经 JSON decode 时
			// FishPaint.UnmarshalJSON 按 key 出现与否置位，显式 []/0 是清空意图，
			// 不能被目标库旧值顶回。去掉四个字段的 omitempty 后新导出包恒带键。
			if !p.FixedPointsProvided && fixed == "[]" {
				fixed = e.fixed
			}
			if !p.DepthBandsProvided && bands == "[]" {
				bands = e.bands
			}
			if !p.PrefDepthProvided && pref == 0 {
				pref = e.pref
			}
			if !p.SharedPointsProvided && shared == "[]" {
				shared = e.shared
			}
		}
		if _, err := stmt.ExecContext(ctx,
			loc, p.FishKey, p.Mode, p.Weight, p.Color,
			boolInt(p.Enabled), now, who, p.Group, boolInt(p.ZoneEnabled),
			fixed, bands, pref, shared); err != nil {
			return err
		}
		// 与单条保存同口径：只有旧生态行存在且权重真的变化才写回；整图导入里
		// 颜色/固定点变化不应改写人工覆盖权重，更不能把 150、0 夹成 100/1。
		if e, ok := old[p.FishKey]; !ok || e.weight != p.Weight {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_ts,updated_by)
				VALUES(?,?,?,1,?,?)
				ON CONFLICT(loc,fish_key) DO UPDATE SET
					weight=excluded.weight, updated_ts=excluded.updated_ts, updated_by=excluded.updated_by
				 WHERE abs(fish_weight_override.weight-excluded.weight) > 1e-9`,
				loc, p.FishKey, float64(p.Weight), now, who); err != nil {
				return err
			}
		}
	}
	for fishKey, boost := range boosts {
		if boost.Boost <= 0 {
			return fmt.Errorf("%s 热点倍率必须大于 0", fishKey)
		}
		rarityClass := baitfirst.RarityClassForWeight(weights[fishKey])
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
			 VALUES(?,?,?,?,?,?)`,
			loc, fishKey, boost.Boost, rarityClass, boost.Source, now); err != nil {
			return err
		}
	}
	for i := range rows {
		p := &rows[i]
		if boost, ok := boosts[p.FishKey]; ok &&
			!strings.HasPrefix(boost.Source, autoFishActiveBoostPrefix) {
			continue
		}
		if err := d.refreshAutoFishActiveBoostTx(ctx, tx, loc, p.FishKey, weights[p.FishKey]); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// TrimGlobalHotspotsToWater 水域更新后裁剪所有鱼落在水外的固定点
// （自身热点与同科临时热点同判）。返回被裁剪的鱼数与点数。
// 水域为空表示全图皆水域，不做裁剪。热点来自真实数据，这里只做裁剪不做硬校验。
func (d *DB) TrimGlobalHotspotsToWater(ctx context.Context, loc string, water []WaterCell, who string) (int, int, error) {
	if len(water) == 0 {
		return 0, 0, nil
	}
	valid := make(map[[2]int]bool, len(water))
	for _, c := range water {
		if c.Depth > 0 {
			valid[[2]int{c.GX, c.GZ}] = true
		}
	}
	paints, err := d.ListFishPaint(ctx, loc)
	if err != nil {
		return 0, 0, err
	}
	fishes, points := 0, 0
	keep := func(list []paint.FixedPoint) ([]paint.FixedPoint, int) {
		out := make([]paint.FixedPoint, 0, len(list))
		dropped := 0
		for _, fp := range list {
			g := [2]int{int(math.Floor(fp.X / paint.CellM)), int(math.Floor(fp.Z / paint.CellM))}
			if valid[g] {
				out = append(out, fp)
			} else {
				dropped++
			}
		}
		return out, dropped
	}
	for i := range paints {
		p := &paints[i]
		fixed, n1 := keep(p.FixedPoints)
		shared, n2 := keep(p.SharedPoints)
		if n1 == 0 && n2 == 0 {
			continue
		}
		if err := d.SetFishPaintFixedPoints(ctx, loc, p.FishKey, fixed, who); err != nil {
			return fishes, points, err
		}
		if err := d.SetFishPaintSharedPoints(ctx, loc, p.FishKey, shared, who); err != nil {
			return fishes, points, err
		}
		fishes++
		points += n1 + n2
	}
	return fishes, points, nil
}

// DeleteFishPaint 删除一条鱼的配置。
func (d *DB) DeleteFishPaint(ctx context.Context, loc, fishKey string) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		return err
	}
	return tx.Commit()
}

// ClearFishPaintLoc 清空整张地图的鱼群设置（后台「清空此图」用）。
func (d *DB) ClearFishPaintLoc(ctx context.Context, loc string) error {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_paint WHERE loc=?`, loc); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM fish_active_boost WHERE loc=?`, loc); err != nil {
		return err
	}
	return tx.Commit()
}

// FishPaintGroupFor 返回一条鱼当前所属分组；未配置或空组返回空串。
func (d *DB) FishPaintGroupFor(ctx context.Context, loc, fishKey string) string {
	var group string
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(TRIM(group_name),'') FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&group); err != nil {
		return ""
	}
	return strings.TrimSpace(group)
}

// FishPaintGroupKeys 返回同组其它鱼的 key（不含 exclude），用于把活跃区设置同步整组。
func (d *DB) FishPaintGroupKeys(ctx context.Context, loc, group, exclude string) ([]string, error) {
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, nil
	}
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT fish_key FROM fish_paint WHERE loc=? AND TRIM(group_name)=? AND fish_key<>? ORDER BY fish_key`, loc, group, exclude)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []string{}
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && k != "" {
			keys = append(keys, k)
		}
	}
	return keys, rows.Err()
}

// SetFishPaintZoneEnabled 只切换一条鱼的活跃区总开关，不碰其它鱼群设置字段。
func (d *DB) SetFishPaintZoneEnabled(ctx context.Context, loc, fishKey string, enabled bool) error {
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE fish_paint SET zone_enabled=? WHERE loc=? AND fish_key=?`,
		boolInt(enabled), loc, fishKey)
	return err
}

// existingPointQuota 读取本鱼库里已有的热点几何计数，供所有写入口保留历史重复点。
// 新上送的重复点仍由 Dedup* 收敛；只有库里本来就有多个的才留多个。
// shared 选择同科临时热点列；列名只取下面两个固定字面量，不拼接外部输入。
func (d *DB) existingPointQuota(ctx context.Context, loc, fishKey string, shared bool) map[string]int {
	column := "zone_fixed_points_json"
	if shared {
		column = "zone_shared_points_json"
	}
	var raw string
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT `+column+` FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey,
	).Scan(&raw); err != nil || raw == "" {
		return nil
	}
	var pts []paint.FixedPoint
	if err := json.Unmarshal([]byte(raw), &pts); err != nil || len(pts) == 0 {
		return nil
	}
	p := paint.FishPaint{}
	if shared {
		p.SharedPoints = pts
		p.NormalizeSharedPoints()
		pts = p.SharedPoints
	} else {
		p.FixedPoints = pts
		p.NormalizeFixedPoints()
		pts = p.FixedPoints
	}
	quota := make(map[string]int, len(pts))
	for _, fp := range pts {
		quota[paint.FixedPointGeomKey(fp)]++
	}
	return quota
}

// existingFixedPointQuota 是自身热点的快捷入口（SaveFishPaint / ReplaceFishPaintLoc / SetFishPaintFixedPoints 共用）。
func (d *DB) existingFixedPointQuota(ctx context.Context, loc, fishKey string) map[string]int {
	return d.existingPointQuota(ctx, loc, fishKey, false)
}

// SetFishPaintFixedPoints 只覆盖本鱼的热点几何 JSON，不动水带/pref/权重/模式/开关。
// 去重统一在这里做：service 的 SetFixedPoints 拿不到库，这里按库里既有名额保留重复点，
// 否则编辑器「只存热点几何」会删掉历史重复点。
func (d *DB) SetFishPaintFixedPoints(ctx context.Context, loc, fishKey string, points []paint.FixedPoint, who string) error {
	p := paint.FishPaint{FixedPoints: points}
	p.NormalizeFixedPoints()
	p.DedupFixedPoints(d.existingFixedPointQuota(ctx, loc, fishKey))
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE fish_paint SET zone_fixed_points_json=?, updated_ts=?, updated_by=? WHERE loc=? AND fish_key=?`,
		p.FixedPointsJSON(), float64(time.Now().UnixNano())/1e9, who, loc, fishKey)
	return err
}

// SetFishPaintGroup 只改本鱼的科组归属，不碰权重/水带/自身热点。
func (d *DB) SetFishPaintGroup(ctx context.Context, loc, fishKey, group string, who string) error {
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE fish_paint SET group_name=?, updated_ts=?, updated_by=? WHERE loc=? AND fish_key=?`,
		strings.TrimSpace(group), float64(time.Now().UnixNano())/1e9, who, loc, fishKey)
	return err
}

// SetFishPaintSharedPoints 只覆盖一条鱼的同科临时热点 JSON。
// 与自身热点同口径：系统重算同科点时也要保住库里已有的重复名额。
func (d *DB) SetFishPaintSharedPoints(ctx context.Context, loc, fishKey string, points []paint.FixedPoint, who string) error {
	p := paint.FishPaint{SharedPoints: points}
	p.NormalizeSharedPoints()
	p.DedupSharedPoints(d.existingPointQuota(ctx, loc, fishKey, true))
	_, err := d.SQL.ExecContext(ctx,
		`UPDATE fish_paint SET zone_shared_points_json=?, updated_ts=?, updated_by=? WHERE loc=? AND fish_key=?`,
		p.SharedPointsJSON(), float64(time.Now().UnixNano())/1e9, who, loc, fishKey)
	return err
}
