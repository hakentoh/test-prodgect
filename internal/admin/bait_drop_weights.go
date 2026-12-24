package admin

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	baitfirst "rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
	"rf4server/internal/gameserver"
)

// 饵落点查看：按编辑器点选的 8m 格，给出当前鱼饵下所有本图鱼种的点位权重。
// 口径与生态化发鱼链一致：
//   鱼群设置过滤后的在场鱼基础权重之和 → 概率分母；
//   再由热点/窝料/钓点/环境/食性修正候选分子。
// 分母含不吃这款饵的本格在场鱼；热点与环境等只改分子。
// suppress/inhibit/污染池已废弃；诊断接口只读，不掷骰、不写库。

// baitDropTierBlocked 表示这款饵被规则判定为不吃（无权重）。
const baitDropTierBlocked = 3

type baitDropWeightRow struct {
	FishKey  string `json:"fish_key"`
	FishName string `json:"fish_name"`
	Tier     int    `json:"tier"`
	TierName string `json:"tier_name"`
	// 三档权重（口径见上方注释）：
	//   基础权重 = 纸面权重，任意因子都不含；
	//   热点权重 = 基础权重 × 热点倍率；
	//   真实权重 = 热点权重 × 昼夜/环境 × 食性强度（本行真正用于抽鱼的值）。
	BaseWeight    float64 `json:"base_weight"`
	HotspotWeight float64 `json:"hotspot_weight"`
	RealWeight    float64 `json:"real_weight"`
	// Weight 保留为真实权重的别名，旧调用方无需改。
	Weight float64 `json:"weight"`
	Share  float64 `json:"share"`
	Active bool    `json:"active"`
	Reason string  `json:"reason"`
}

type baitDropEvidence struct {
	bait string
	tier int
	ev   int
}

type baitDropEcology struct {
	enabled   bool
	dietJSON  string
	dielCurve string
	dielMask  int64
}

func baitDropTierName(tier int) string {
	switch tier {
	case baitfirst.TierGood:
		return "好饵组"
	case baitfirst.TierMid:
		return "中饵组"
	case baitfirst.TierBad:
		return "差饵组"
	default:
		return "不吃组"
	}
}

func baitDropFloat(v string, def float64) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return def
	}
	return f
}

func baitDropClamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// fishInfoDropPoint 是三个鱼情诊断接口共用的落点换算：编辑器把鼠标点击的真实
// 世界坐标（米）作为 wx/wz 传来时，直接用它算热点命中，与判鱼 c.x/c.z 同口径；
// 老调用方没传或传了非法值时才回退格中心。gx/gz 仍用于水纹深度查询（水深按格存）。
func fishInfoDropPoint(r *http.Request, gx, gz int) (x, z float64, exact bool) {
	wx, e1 := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("wx")), 64)
	wz, e2 := strconv.ParseFloat(strings.TrimSpace(r.URL.Query().Get("wz")), 64)
	limit := float64(paint.FishCellAbsMax+1) * paint.CellM
	if e1 == nil && e2 == nil && !math.IsNaN(wx) && !math.IsNaN(wz) &&
		!math.IsInf(wx, 0) && !math.IsInf(wz, 0) && math.Abs(wx) <= limit && math.Abs(wz) <= limit {
		return wx, wz, true
	}
	return (float64(gx) + 0.5) * paint.CellM, (float64(gz) + 0.5) * paint.CellM, false
}

func fishInfoPointSource(exact bool) string {
	if exact {
		return "drop_point"
	}
	return "cell_center"
}

// fishInfoHotspotBudget 用当前 paint 包的新几何算一条鱼的热点预算三元组：
// 活动区权重和 S、激活热点权重和 Sh、非热点格最低权重 minCold。
// 单位与判鱼 hotspotActivityFor 一致：面积（m²）× 基础权重。
func fishInfoHotspotBudget(p paint.FishPaint, water []paint.WaterCell) (total, hotSum, minCold float64) {
	w := float64(p.Weight)
	return w * paint.FishActivityArea(&p, water), w * paint.ActiveHotspotArea(p.EffectiveHotspots()), w
}

// fishInfoHotspotHit 判断真实落点是否命中该鱼任一激活热点（圆/方块按半径判），
// 含同科临时点，口径与判鱼 hotspotHitXY 一致。
func fishInfoHotspotHit(p paint.FishPaint, wx, wz float64) bool {
	for _, fp := range p.EffectiveHotspots() {
		if paint.HotspotHit(fp, wx, wz) {
			return true
		}
	}
	return false
}

func fishInfoActiveHotspotCount(p paint.FishPaint) int {
	return paint.ActiveHotspotCount(p.EffectiveHotspots())
}

func (s *Server) ecologyPaintBoosts(ctx context.Context, loc, baseRaw string) map[string]float64 {
	out := map[string]float64{}
	// 有效倍率真源与判鱼一致：fish_active_boost.boost 是已物化值（含逐鱼手改基础值/手动档位），
	// 有行直接读库；缺行时按档位基础值（极其罕见 6 / 罕见 8 / 普通 tunable 默认 15）
	// ÷ 该鱼昼夜四项和回退。
	base := baitDropFloat(baseRaw, baitfirst.DefaultBoostBase)
	rows, err := s.db.SQL.QueryContext(ctx, `
		SELECT p.fish_key,p.weight,COALESCE(b.boost,0),COALESCE(b.rarity_override,0),COALESCE(e.diel_curve,'')
		  FROM fish_paint p
		  LEFT JOIN fish_active_boost b ON b.loc=p.loc AND b.fish_key=p.fish_key
		  LEFT JOIN fish_ecology e ON e.fish_key=p.fish_key
		 WHERE p.loc=?`, loc)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var key, curve string
		var weight, stored float64
		var override int64
		if rows.Scan(&key, &weight, &stored, &override, &curve) != nil {
			continue
		}
		var boost float64
		switch {
		case stored > 0 && !math.IsNaN(stored) && !math.IsInf(stored, 0):
			boost = stored
		case override > 0:
			boost = baitfirst.DefaultHotspotBoost(baitfirst.BoostBaseForRarity(override, base), baitfirst.DielCurveSum(curve))
		default:
			boost = baitfirst.DefaultHotspotBoost(baitfirst.BoostBaseForWeight(weight, base), baitfirst.DielCurveSum(curve))
		}
		if boost > 0 {
			out[key] = boost
		}
	}
	return out
}

// diagnosticBoostFallback 与判鱼侧 fishActiveBoostDefault 同口径：
// 档位基础值（按鱼基础权重取 6/8/可调普通档）÷ 该鱼昼夜四项和，两位小数收敛。
func diagnosticBoostFallback(p paint.FishPaint, baseRaw, dielCurve string) float64 {
	base := baitDropFloat(baseRaw, baitfirst.DefaultBoostBase)
	return baitfirst.DefaultHotspotBoost(
		baitfirst.BoostBaseForWeight(float64(p.Weight), base), baitfirst.DielCurveSum(dielCurve))
}

// baitDropDenom 与判鱼共用一个概率分母口径：权重合计不足下限就按下限算。
func baitDropDenom(totalWeight, floor float64) float64 {
	if floor > 0 && totalWeight < floor {
		return floor
	}
	return totalWeight
}

// baitDropEvaluate 对「一条鱼 × 一款饵」给出档位、偏好强度与中文理由。
// 规则判定与档位排序都复用判鱼侧导出函数，避免预览和实际发鱼两套口径。
func baitDropEvaluate(fishName, baitID string, cand baitCatalogEntry, data baitDropData, dietJSON string, carnivore bool) (int, float64, string) {
	canonical := gameserver.ExportedCanonicalBaitID(cand.ItemID)
	lureType, baitType := int64(0), int64(0)
	if cand.Category == 17 {
		lureType = cand.Sub
	} else {
		baitType = cand.Sub
	}
	baitName := cand.NameZh
	if baitName == "" {
		baitName = cand.ItemID
	}
	verdict, strength, reason := gameserver.ExportedBaitVerdict(
		fishName, cand.ItemID, baitName, cand.Category, lureType, baitType,
		data.official[canonical], evidenceTier(data.evidence, canonical), carnivore)
	tier := baitfirst.TierBad
	switch verdict {
	case "blocked":
		tier = baitDropTierBlocked
	case "bite", "fallback":
		tier = previewTier(baitID, canonical, data, dietJSON, cand.Category == 17, carnivore)
	}
	return tier, strength, reason
}

// handleBaitDropWeights GET /api/fish/bait-drop-weights?loc=&gx=&gz=&bait=
// bait 留空表示「点位鱼情」视角：不做食性过滤，返回本格全部在场鱼及真实权重
// （tier=4、TierName=在场鱼、Weight=真实权重、Share=该鱼在分母中的占比）。
func (s *Server) handleBaitDropWeights(w http.ResponseWriter, r *http.Request) {
	q, msg := parseFishPointQuery(r.URL.Query(), pointBaitDrop)
	if msg != "" {
		httpError(w, 400, msg)
		return
	}
	loc, gx, gz, baitID := q.loc, q.gx, q.gz, q.baitID
	cat, _ := strconv.ParseInt(r.URL.Query().Get("cat"), 10, 64)
	sub, _ := strconv.ParseInt(r.URL.Query().Get("sub"), 10, 64)
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	point := s.loadFishPointContext(ctx, q)
	if point == nil {
		httpError(w, 500, "读取本图鱼种名册失败")
		return
	}
	x, z, exactPoint := fishInfoDropPoint(r, gx, gz)
	weights, denomBase := point.computeWeights(x, z)
	allBaits, _ := s.loadBaitCatalog(ctx)
	data := s.loadBaitEvidence(ctx, point, allBaits)
	candidates := make([]baitCatalogEntry, 0, 1)
	baitName := baitID
	if baitID == "" {
		// 未选饵：不评估食性，只列本格在场鱼。
		baitName = "点位全部鱼（未选饵）"
	} else if baitID == "__series__" {
		// 系列汇总：在当前大类/二级系列里逐饵评估，每条鱼取最好的一档。
		for _, b := range allBaits {
			if cat != 0 && b.Category != cat {
				continue
			}
			if sub != 0 && b.Sub != sub {
				continue
			}
			candidates = append(candidates, b)
		}
		if len(candidates) == 0 {
			httpError(w, 400, "这个系列没有可用鱼饵")
			return
		}
		if sub != 0 {
			baitName = baitSubLabel(cat, sub) + "（系列汇总）"
		} else if cat != 0 {
			baitName = baitCategoryLabel(cat) + "（系列汇总）"
		} else {
			baitName = "全部鱼饵（系列汇总）"
		}
	} else {
		catalog := baitCatalogEntry{}
		want := gameserver.ExportedCanonicalBaitID(baitID)
		for _, b := range allBaits {
			if b.ItemID == baitID || gameserver.ExportedCanonicalBaitID(b.ItemID) == want {
				catalog = b
				break
			}
		}
		if catalog.ItemID == "" {
			catalog.ItemID = baitID
		}
		candidates = append(candidates, catalog)
		if catalog.NameZh != "" {
			baitName = catalog.NameZh
		}
	}

	rows := make([]baitDropWeightRow, 0, len(weights))
	presentWeight := 0.0 // 点位上所有会出现的鱼的真实权重合计（含不吃这款饵的鱼）
	for _, row := range weights {
		key := row.key
		realW := row.realW
		if realW <= 0 {
			continue
		}
		eco := point.ecology[key]
		active, baseW, hotW := row.inHotspot, row.baseW, row.hotW
		// 分母取样在食性判定之前：鱼都在场，不吃饵的鱼也要撑大分母。
		presentWeight += realW

		// 未选饵的点位鱼情：直接给真实权重，不做食性过滤。
		if baitID == "" {
			rows = append(rows, baitDropWeightRow{
				FishKey: key, FishName: point.names[key], Tier: 4, TierName: "在场鱼",
				BaseWeight: baseW, HotspotWeight: hotW, RealWeight: realW, Weight: realW,
				Active: active, Reason: "本格在场鱼（未选饵）",
			})
			continue
		}

		bestTier, bestWeight, bestReason := baitDropTierBlocked, 0.0, ""
		carnivore := gameserver.ExportedCarnivoreByDiet(eco.dietJSON)
		for _, cand := range candidates {
			id := baitID
			if id == "__series__" {
				id = cand.ItemID
			}
			tier, strength, reason := baitDropEvaluate(
				point.names[key], id, cand, data[key], eco.dietJSON, carnivore)
			effective := realW
			if tier == baitDropTierBlocked || strength <= 0 {
				effective = 0
			} else {
				effective *= strength
			}
			// 系列汇总取「档位最好、同档权重最高」的那一款饵。
			if tier < bestTier || (tier == bestTier && effective > bestWeight) {
				bestTier, bestWeight, bestReason = tier, effective, reason
			}
		}
		rows = append(rows, baitDropWeightRow{
			FishKey: key, FishName: point.names[key], Tier: bestTier, TierName: baitDropTierName(bestTier),
			BaseWeight: baseW, HotspotWeight: hotW, RealWeight: bestWeight, Weight: bestWeight,
			Active: active, Reason: bestReason,
		})
	}

	// totalWeight 仍是吃这款饵的有效权重合计，仅作展示；
	// denom 由 denomBase 计算；presentWeight 仅作诊断展示。
	totalWeight := 0.0
	for _, row := range rows {
		if row.Weight > 0 {
			totalWeight += row.Weight
		}
	}
	denom := baitDropDenom(denomBase, point.denomFloor)
	if denom > 0 {
		for i := range rows {
			rows[i].Share = rows[i].Weight / denom * 100
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Tier != rows[j].Tier {
			return rows[i].Tier < rows[j].Tier
		}
		if math.Abs(rows[i].Weight-rows[j].Weight) > 1e-9 {
			return rows[i].Weight > rows[j].Weight
		}
		return rows[i].FishKey < rows[j].FishKey
	})

	writeJSON(w, map[string]any{
		"loc": loc, "gx": gx, "gz": gz, "wx": x, "wz": z, "point_source": fishInfoPointSource(exactPoint),
		"bait": baitID, "bait_name": baitName,
		"hour":        point.hour,
		"denom_floor": point.denomFloor, "denom": denom, "denom_base": denomBase,
		"present_weight": presentWeight, "total_weight": totalWeight,
		"rows": rows,
	})
}

// evidenceTier 把当前饵在 companion 表里的证据档喂给规则判定，和判鱼缓存同源。
func evidenceTier(ev []baitDropEvidence, canonical string) int {
	for _, e := range ev {
		if gameserver.ExportedCanonicalBaitID(e.bait) == canonical {
			return e.tier
		}
	}
	return 0
}

// previewTier 保留请求中的原始 ID，目录可能只收录它的别名。
func previewTier(baitID, canonical string, data baitDropData, dietJSON string, lureBait, carnivore bool) int {
	// 主服的 baitDefinitionID 与 canonicalBaitID 使用同一映射。候选及所有
	// 匹配证据都查同一条定义，故一次检查即可排除肉食鱼的植物饵/煮饵证据。
	if carnivore && data.plantBoilie[canonical] {
		return baitfirst.TierBad
	}
	best, found := baitfirst.TierBad, false
	for _, e := range data.evidence {
		if gameserver.ExportedCanonicalBaitID(e.bait) == canonical {
			best = min(best, baitfirst.EvidenceTierToBaitTier(e.tier))
			found = true
		}
	}
	// rf4BaitShare 先按原 ID 命中，再取同 canonical 的最大占比。
	// 两表均缺失等价于主服的 -1；命中即已知，包括 0 和不足 1% 的值。
	pct, known := data.byID[baitID]
	if !known {
		pct, known = data.byCanonical[canonical]
	}
	lureOnly := !found && !known && lureBait && baitfirst.IsLureOnlyDiet(dietJSON)
	return baitfirst.ClassifyTier(found, best, pct, known, lureBait, lureOnly, nil)
}
