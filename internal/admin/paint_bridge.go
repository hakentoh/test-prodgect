package admin

import (
	"context"
	"net/http"

	"rf4server/internal/ecology/paint"
	"rf4server/internal/fishmaps"
)

// paintBridge 是原生服务端与 rf4server/internal/ecology/paint 的唯一接口实现。
// 全部方法只做委托：DB 读写、队列推送、审计与日志仍走原有基础设施；
// 文件里不含任何鱼群设置/水域/活跃区业务规则。
type paintBridge struct {
	s *Server
}

func (b *paintBridge) ListFishPaint(ctx context.Context, loc string) ([]paint.FishPaint, error) {
	return b.s.db.ListFishPaint(ctx, loc)
}

func (b *paintBridge) FishPaintWeightLimit(ctx context.Context, loc string) int {
	return b.s.db.FishPaintWeightLimit(ctx, loc)
}

func (b *paintBridge) FishPaintPresets(ctx context.Context, loc string) map[string]int {
	return b.s.db.FishPaintPresets(ctx, loc)
}

func (b *paintBridge) FishExists(ctx context.Context, fishKey string) (bool, error) {
	var n int
	if err := b.s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM species_weight WHERE fish_key=?`, fishKey).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (b *paintBridge) SaveFishPaint(ctx context.Context, p *paint.FishPaint, by string) error {
	return b.s.db.SaveFishPaint(ctx, p, by)
}

func (b *paintBridge) ReplaceFishPaintLoc(ctx context.Context, loc string, rows []paint.FishPaint, boosts map[string]paint.FishBoost, by string) error {
	return b.s.db.ReplaceFishPaintLoc(ctx, loc, rows, boosts, by)
}

func (b *paintBridge) DeleteFishPaint(ctx context.Context, loc, fishKey string) error {
	return b.s.db.DeleteFishPaint(ctx, loc, fishKey)
}

func (b *paintBridge) ClearFishPaintLoc(ctx context.Context, loc string) error {
	return b.s.db.ClearFishPaintLoc(ctx, loc)
}

func (b *paintBridge) SetFishPaintFixedPoints(ctx context.Context, loc, fishKey string, points []paint.FixedPoint, by string) error {
	return b.s.db.SetFishPaintFixedPoints(ctx, loc, fishKey, points, by)
}

func (b *paintBridge) SetFishPaintSharedPoints(ctx context.Context, loc, fishKey string, points []paint.FixedPoint, by string) error {
	return b.s.db.SetFishPaintSharedPoints(ctx, loc, fishKey, points, by)
}

func (b *paintBridge) SetFishPaintGroup(ctx context.Context, loc, fishKey, group string, by string) error {
	return b.s.db.SetFishPaintGroup(ctx, loc, fishKey, group, by)
}

// FishLayer 读鱼种静态活跃水层比例；只给「新增鱼默认水层」用，判鱼侧不读。
func (b *paintBridge) FishLayer(ctx context.Context, fishKey string) (float64, float64, float64, bool) {
	var minL, prefL, maxL float64
	if err := b.s.db.SQL.QueryRowContext(ctx,
		`SELECT layer_min, layer_pref, layer_max FROM fish_ecology WHERE fish_key=?`, fishKey).
		Scan(&minL, &prefL, &maxL); err != nil {
		return 0, 0, 0, false
	}
	return minL, prefL, maxL, true
}

func (b *paintBridge) FishPaintGroupFor(ctx context.Context, loc, fishKey string) string {
	return b.s.db.FishPaintGroupFor(ctx, loc, fishKey)
}

func (b *paintBridge) FishPaintGroupKeys(ctx context.Context, loc, group, exclude string) ([]string, error) {
	return b.s.db.FishPaintGroupKeys(ctx, loc, group, exclude)
}

func (b *paintBridge) SetFishPaintZoneEnabled(ctx context.Context, loc, fishKey string, enabled bool) error {
	return b.s.db.SetFishPaintZoneEnabled(ctx, loc, fishKey, enabled)
}

func (b *paintBridge) ListFishWaterCells(ctx context.Context, loc string) ([]paint.WaterCell, error) {
	return b.s.db.ListFishWaterCells(ctx, loc)
}

func (b *paintBridge) ReplaceFishWaterCells(ctx context.Context, loc string, cells []paint.WaterCell) error {
	return b.s.db.ReplaceFishWaterCells(ctx, loc, cells)
}

func (b *paintBridge) TrimGlobalHotspotsToWater(ctx context.Context, loc string, cells []paint.WaterCell, by string) (int, int, error) {
	return b.s.db.TrimGlobalHotspotsToWater(ctx, loc, cells, by)
}

func (b *paintBridge) UpdateFishBoost(ctx context.Context, loc, fishKey string, boost float64, source string) error {
	return b.s.db.UpdateFishActiveBoostValue(ctx, loc, fishKey, boost, source)
}

func (b *paintBridge) FishBoostFor(ctx context.Context, loc, fishKey string) (float64, string, bool) {
	boost, _, source, found := b.s.db.FishActiveBoostInfoFor(ctx, loc, fishKey)
	return boost, source, found
}

func (b *paintBridge) FishBoostBaseFor(ctx context.Context, loc, fishKey string) float64 {
	return b.s.db.FishBoostBaseFor(ctx, loc, fishKey)
}

func (b *paintBridge) SetFishBoostBase(ctx context.Context, loc, fishKey string, base float64, by string) error {
	return b.s.db.SetFishBoostBase(ctx, loc, fishKey, base, by)
}

func (b *paintBridge) FishRarityOverrideFor(ctx context.Context, loc, fishKey string) int64 {
	return b.s.db.FishRarityOverrideFor(ctx, loc, fishKey)
}

func (b *paintBridge) SetFishRarityOverride(ctx context.Context, loc, fishKey string, rarity int64, by string) error {
	return b.s.db.SetFishActiveBoostRarity(ctx, loc, fishKey, rarity, by)
}

func (b *paintBridge) PreviewFishBoost(ctx context.Context, loc, fishKey string, baseOverride float64, rarityOverride int64) float64 {
	return b.s.db.PreviewFishBoost(ctx, loc, fishKey, baseOverride, rarityOverride)
}

func (b *paintBridge) Hotspots(ctx context.Context, loc string) ([]paint.HotSpotRow, error) {
	rows, err := b.s.db.SQL.QueryContext(ctx,
		`SELECT fish_key, spot, SUM(catches) FROM spot_fish WHERE loc=? GROUP BY fish_key, spot ORDER BY fish_key, SUM(catches) DESC, spot`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byFish := make(map[string][]paint.HotSpot)
	order := make([]string, 0)
	for rows.Next() {
		var key, spot string
		var n int64
		if err := rows.Scan(&key, &spot, &n); err != nil {
			return nil, err
		}
		if _, ok := byFish[key]; !ok {
			order = append(order, key)
		}
		byFish[key] = append(byFish[key], paint.HotSpot{Spot: spot, Catches: n})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]paint.HotSpotRow, 0, len(order))
	for _, key := range order {
		out = append(out, paint.HotSpotRow{FishKey: key, Spots: byFish[key]})
	}
	return out, nil
}

// MapHalfWidthM 给 paint 写入链注入地图半宽（米）作固定点半径上限。
// paint 包不 import fishmaps，这里做唯一桥接：写入链传来的 loc 是中文水域名
// （loc_alias.loc），必须先 ResolveLevelKeyByName 换成 level key 再查 Scenes。
// 内陆图用 Scenes[level].Size/2（level_001_lake=300、level_011_ladoga_02=1500），
// 海图不在 Scenes 特判 2695；解析失败或未知地图 ok=false，paint 侧回落保守默认档。
func (b *paintBridge) MapHalfWidthM(ctx context.Context, loc string) (float64, bool) {
	level := b.s.db.ResolveLevelKeyByName(ctx, loc)
	if level == "" {
		return 0, false
	}
	if level == "level_012_north_sea" {
		return 2695, true
	}
	if sc, ok := fishmaps.Scenes[level]; ok && sc.Size > 0 {
		return sc.Size / 2, true
	}
	return 0, false
}

func (b *paintBridge) TunableGet(ctx context.Context, key string) (string, bool, error) {
	return b.s.db.TunableGet(ctx, key)
}

func (b *paintBridge) TunableSet(ctx context.Context, key, value, by string) error {
	return b.s.db.TunableSet(ctx, key, value, by)
}

func (b *paintBridge) QueuePush(ctx context.Context, payload string) error {
	return b.s.db.QueuePush(ctx, payload)
}

func (b *paintBridge) Audit(ctx context.Context, by, action, loc, detail string) error {
	return b.s.db.AuditLogWrite(ctx, by, action, loc, detail)
}

func (b *paintBridge) Warn(msg string, kv ...any) {
	b.s.log.l.Warn(msg, kv...)
}

func (b *paintBridge) Actor(r *http.Request) string {
	return adminOf(r)
}

var _ paint.Deps = (*paintBridge)(nil)
