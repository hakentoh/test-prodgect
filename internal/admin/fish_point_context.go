package admin

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
	"rf4server/internal/gameserver"
	"rf4server/internal/store"
)

type fishPointEndpoint int

const (
	pointBaitDrop fishPointEndpoint = iota
	pointBaitRanks
	pointCatchExpect
)

type fishPointQuery struct {
	endpoint             fishPointEndpoint
	loc, fishKey, baitID string
	gx, gz               int
}

func parseFishPointQuery(values url.Values, endpoint fishPointEndpoint) (fishPointQuery, string) {
	gx, errX := strconv.Atoi(values.Get("gx"))
	gz, errZ := strconv.Atoi(values.Get("gz"))
	q := fishPointQuery{
		endpoint: endpoint, loc: strings.TrimSpace(values.Get("loc")), gx: gx, gz: gz,
		fishKey: strings.TrimSpace(values.Get("fish_key")), baitID: strings.TrimSpace(values.Get("bait")),
	}
	invalid := q.loc == "" || errX != nil || errZ != nil
	switch endpoint {
	case pointBaitDrop:
		if invalid {
			return q, "参数错误：需要 loc、gx、gz"
		}
	case pointBaitRanks:
		if invalid || q.fishKey == "" {
			return q, "参数错误：需要 loc、gx、gz 和 fish_key"
		}
	case pointCatchExpect:
		if invalid || (q.fishKey == "" && q.baitID == "") {
			return q, "参数错误：需要 loc、gx、gz，以及 fish_key 或 bait 之一"
		}
	}
	if gx < -paint.FishCellAbsMax || gx > paint.FishCellAbsMax || gz < -paint.FishCellAbsMax || gz > paint.FishCellAbsMax {
		return q, "格子坐标超出合理范围"
	}
	return q, ""
}

type fishPointContext struct {
	tunables    map[string]string
	denomFloor  float64
	ecologyOn   bool
	forecast    bool
	hour        int64
	roster      []*store.FishRosterRow
	names       map[string]string
	paints      map[string]paint.FishPaint
	overrides   map[string]store.FishWeightOverride
	depth       float64
	depthKnown  bool
	ecology     map[string]baitDropEcology
	boostByFish map[string]float64
	water       []paint.WaterCell
}

// 只有名册读取失败或为空时返回 nil。其余数据沿用各自的缺省值。
func (s *Server) loadFishPointContext(ctx context.Context, q fishPointQuery) *fishPointContext {
	loc := q.loc
	tunables, _ := s.db.TunableList(ctx)
	enabled := gameserver.ExportedTunableFloat(tunables["bait_first_denom_floor_enabled"], 0) == 1
	raw := gameserver.ExportedTunableFloat(tunables["bait_first_denom_floor"], 124)
	denomFloor := baitfirst.ResolveDenomFloor(enabled, raw)
	ecologyOn := strings.TrimSpace(tunables["fish_ecology_enabled"]) == "1"
	forecast := q.endpoint == pointCatchExpect
	var hour int64
	if !forecast {
		hour = gameserver.ExportedWorldHour(time.Now().Unix())
	}

	roster, err := s.db.LocRoster(ctx, loc)
	if err != nil || len(roster) == 0 {
		return nil
	}
	names := map[string]string{}
	if rows, e := s.db.SQL.QueryContext(ctx, `SELECT fish_key,COALESCE(fish_zh,'') FROM loc_wiki_fish WHERE loc=?`, loc); e == nil {
		for rows.Next() {
			var k, n string
			if rows.Scan(&k, &n) == nil {
				names[k] = n
			}
		}
		rows.Close()
	}

	paints := map[string]paint.FishPaint{}
	if all, e := s.db.ListFishPaint(ctx, loc); e == nil {
		for _, p := range all {
			paints[p.FishKey] = p
		}
	}
	overrides, _ := s.db.FishWeightOverrides(ctx, loc)

	// 即时查询先单独读水深，之后再读热点预算。鱼获预期只用后一次查询。
	depth, depthKnown := 0.0, false
	if !forecast {
		if cells, err := s.db.ListFishWaterCells(ctx, loc); err == nil {
			depth, depthKnown = fishPointDepth(cells, q.gx, q.gz)
		}
	}

	ecology := map[string]baitDropEcology{}
	if rows, e := s.db.SQL.QueryContext(ctx,
		`SELECT fish_key,COALESCE(diet_json,'{}'),COALESCE(diel_curve,''),COALESCE(diel_mask,0),COALESCE(enabled,0) FROM fish_ecology`); e == nil {
		for rows.Next() {
			var key, diet, curve string
			var mask int64
			var enabled int
			if rows.Scan(&key, &diet, &curve, &mask, &enabled) == nil {
				ecology[key] = baitDropEcology{enabled: enabled == 1, dietJSON: diet, dielCurve: curve, dielMask: mask}
			}
		}
		rows.Close()
	}

	// 聚团强度真源按 (水域,鱼种) 读；默认行按全局基础值÷昼夜四项和。
	boostByFish := s.ecologyPaintBoosts(ctx, loc, tunables["fish_hotspot_boost_base"])
	water, waterErr := s.db.ListFishWaterCells(ctx, loc)
	if forecast && waterErr == nil {
		depth, depthKnown = fishPointDepth(water, q.gx, q.gz)
	}
	return &fishPointContext{
		tunables: tunables, denomFloor: denomFloor, ecologyOn: ecologyOn,
		forecast: forecast, hour: hour,
		roster: roster, names: names, paints: paints, overrides: overrides,
		depth: depth, depthKnown: depthKnown, ecology: ecology, boostByFish: boostByFish, water: water,
	}
}

func fishPointDepth(water []paint.WaterCell, gx, gz int) (float64, bool) {
	for _, c := range water {
		if c.GX == gx && c.GZ == gz {
			return c.Depth, c.Depth > 0
		}
	}
	return 0, false
}

func (pt *fishPointContext) dielOf(key string, hour int64) float64 {
	if !pt.ecologyOn {
		return 1
	}
	row := pt.ecology[key]
	return gameserver.ExportedFishDielWeight(key, hour, row.dielCurve, row.dielMask)
}

type fishPointWeight struct {
	key            string
	baseW, hotW    float64
	realW          float64 // 即时鱼情含昼夜的权重，鱼获预期逐小时另算
	factor         float64
	hotspotApplied bool // 已做零和折算，包括冷区
	inHotspot      bool // 落点命中激活热点
}

// 按名册顺序保留每条有效基础权重，分母只计鱼群设置覆盖后、热点折算前的权重。
func (pt *fishPointContext) computeWeights(x, z float64) ([]fishPointWeight, float64) {
	weights := make([]fishPointWeight, 0, len(pt.roster))
	denomKeys := make([]string, 0, len(pt.roster))
	denomWts := make([]float64, 0, len(pt.roster))
	for _, rr := range pt.roster {
		key := rr.FishKey
		baseW := rr.Catches
		if ov, ok := pt.overrides[key]; ok {
			if ov.Enabled && ov.Weight > 0 {
				baseW = ov.Weight
			} else {
				baseW = 0
			}
		}
		p, hasPaint := pt.paints[key]
		if hasPaint && baseW > 0 {
			if pw := paint.WeightAt(p, pt.depthKnown, pt.depth); pw >= 0 {
				baseW = pw
			}
		}
		if baseW <= 0 || math.IsNaN(baseW) || math.IsInf(baseW, 0) {
			continue
		}
		row := fishPointWeight{key: key, baseW: baseW, factor: 1}
		if hasPaint && p.Enabled && p.ZoneEnabled && paint.ActiveHotspotArea(p.EffectiveHotspots()) > 0 {
			total, hotSum, minCold := fishInfoHotspotBudget(p, pt.water)
			boost := pt.boostByFish[key]
			if boost <= 0 {
				boost = diagnosticBoostFallback(p, pt.tunables["fish_hotspot_boost_base"], pt.ecology[key].dielCurve)
			}
			if hf, cf, active := baitfirst.ClusterRedistributeWithFloor(total, hotSum, minCold, boost); active {
				row.hotspotApplied = true
				row.inHotspot = fishInfoHotspotHit(p, x, z)
				if row.inHotspot {
					row.factor = hf
				} else {
					row.factor = cf
				}
			}
		}
		denomKeys = append(denomKeys, key)
		denomWts = append(denomWts, baseW)
		row.hotW = baseW * row.factor
		if !pt.forecast {
			row.realW = pt.realWeight(row, pt.hour)
		}
		weights = append(weights, row)
	}
	return weights, gameserver.ExportedBaitFirstDenomSum(denomKeys, denomWts)
}

// 即时鱼情用查询时的世界钟，鱼获预期按 24 个游戏小时分别计算。
func (pt *fishPointContext) realWeight(row fishPointWeight, hour int64) float64 {
	w := row.hotW * pt.dielOf(row.key, hour)
	if !(w > 0) || math.IsNaN(w) || math.IsInf(w, 0) {
		return 0
	}
	return w
}

// baitDropData 保留展示和规则打分所用的原始口径，分档单独按主服样本门槛查询。
type baitDropData struct {
	evidence          []baitDropEvidence
	official          map[string]float64
	byID, byCanonical map[string]float64
	plantBoilie       map[string]bool
}

func (s *Server) loadBaitEvidence(ctx context.Context, point *fishPointContext, catalog []baitCatalogEntry) map[string]baitDropData {
	plant := map[string]bool{}
	for _, b := range catalog {
		if gameserver.ExportedPlantBoilieBait(b.Category, b.Sub) {
			plant[b.ItemID] = true
		}
	}
	data := map[string]baitDropData{}
	// 即使鱼没有任何记录，也要按标准定义判定肉食鱼的别名饵。
	for key := range point.ecology {
		data[key] = baitDropData{plantBoilie: plant}
	}
	if rows, e := s.db.SQL.QueryContext(ctx, `SELECT fish_key,bait_id,tier,evidence FROM companion_bait_fish`); e == nil {
		for rows.Next() {
			var fish, bait string
			var tier, ev int
			if rows.Scan(&fish, &bait, &tier, &ev) == nil {
				d := data[fish]
				d.evidence = append(d.evidence, baitDropEvidence{bait: bait, tier: tier, ev: ev})
				data[fish] = d
			}
		}
		rows.Close()
	}
	if rows, e := s.db.SQL.QueryContext(ctx,
		`SELECT fish_key,bait_id,COUNT(*) FROM rf4records_catch WHERE fish_key<>'' AND bait_id<>'' GROUP BY fish_key,bait_id`); e == nil {
		for rows.Next() {
			var fish, bait string
			var n float64
			if rows.Scan(&fish, &bait, &n) == nil {
				d := data[fish]
				if d.official == nil {
					d.official = map[string]float64{}
					d.byID = map[string]float64{}
					data[fish] = d
				}
				d.official[gameserver.ExportedCanonicalBaitID(bait)] = n
				d.byID[bait] = n
			}
		}
		rows.Close()
	}
	minCount := max(1, int(gameserver.ExportedTunableFloat(point.tunables["bait_share_min_count"], 5)))
	for fish, d := range data {
		if len(d.byID) == 0 {
			continue
		}
		// official_pct、判食性和同档排序继续使用原有 canonical 归一化结果。
		total := 0.0
		for _, n := range d.official {
			total += n
		}
		for bait, n := range d.official {
			d.official[bait] = n / total * 100
		}
		// 与 loadRf4Share 一致，所有已映射的原始 ID 都计入分母，仅过滤分子样本。
		total = 0
		for _, n := range d.byID {
			total += n
		}
		d.byCanonical = map[string]float64{}
		for bait, n := range d.byID {
			if n < float64(minCount) {
				delete(d.byID, bait)
				continue
			}
			pct := 100 * n / total
			d.byID[bait] = pct
			id := gameserver.ExportedCanonicalBaitID(bait)
			d.byCanonical[id] = max(d.byCanonical[id], pct)
		}
		data[fish] = d
	}
	return data
}
