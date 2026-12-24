package admin

import (
	"context"
	"math"
	"net/http"
	"sort"
	"time"

	baitfirst "rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
	"rf4server/internal/gameserver"
)

// 点位鱼获预期：给鱼群编辑器鱼情浮框用的「大概预期」只读接口。
//
// 口径（2026-12-03 修订：逐格独立计算 + 鱼/饵双视角）：
//   - 每次只算查询格本身（gx,gz），不再挪到「最近的热点格」；该格是否在热点内、
//     是否落在活动区/水深范围，都直接决定这一格的底权重与零和因子。点不同格子
//     结果自然不同，非热点格/活动区外会得到各自的数值（甚至 0）。
//   - 鱼种视角（传 fish_key）：目标是一条鱼，饵由这条鱼的最适口饵自动给出（好饵优先）。
//     占比 = 这条鱼鱼获 ÷ 用同款饵在本格钓到的全部鱼鱼获。
//   - 鱼饵视角（传 bait）：目标是这款饵，分子 = 用这款饵在本格钓到的全部鱼鱼获；
//     分母 = 本格「满配」鱼获（每条鱼各用自己最适口饵的理论钓获之和），占比反映
//     这款饵对本格鱼口的覆盖效率。
//   - 逐游戏小时重算点位权重链（底权重 → 热点零和 → 昼夜生态）与抽鱼命中概率，
//     分母和判鱼一致：本格在场鱼基础权重之和（含不吃这款饵的鱼）；
//   - 浮钓/底钓按 3 竿、路亚按 1 竿；每条鱼按自己对目标饵的适口档取等待与概率门，
//     与判鱼「按鱼定档」一致；份额超过分母按必中计；
//   - 白天/夜里分开累计，不返回杂鱼明细。
// 这是给调热点/选饵时的粗估，不掷骰、不写库，也不模拟收线/溜鱼/换饵耗时。

// hotspotExpectHandlingSec 一条鱼上钩后的溜鱼/入护/重新抛投折算时间。
// 一昼夜鱼获是「持续守竿」的粗估，不计这段等待会得到失真的上千条。
const hotspotExpectHandlingSec = 18.0

// hotspotExpectPace 按适口档取该鱼的平均等待与概率门，与判鱼「按鱼定档」同口径。
// pace 关闭时所有档回到同一等待窗、概率门恒为 1。
func hotspotExpectPace(tier int, lure bool, paceOn bool, tunables map[string]string) (meanWait, prob float64) {
	if !paceOn {
		if fixed := baitDropFloat(tunables["bite_delay_fixed"], 0); fixed > 0 {
			return fixed, 1
		}
		var lo, hi float64
		if lure {
			lo = 1.5
			hi = math.Min(6, baitDropFloat(tunables["bite_delay_lure_max"], 6))
		} else {
			lo, hi = baitDropFloat(tunables["bite_delay_min"], 6), baitDropFloat(tunables["bite_delay_max"], 20)
		}
		return (lo + hi) / 2 * baitDropFloat(tunables["bite_delay_scale"], 1), 1
	}
	if lure {
		var lo, hi float64
		switch tier {
		case baitfirst.TierGood:
			lo = math.Max(1.5, baitDropFloat(tunables["pace_lure_min"], 1.5))
			hi = math.Min(baitDropFloat(tunables["pace_lure_max"], 6), math.Min(6, baitDropFloat(tunables["bite_delay_lure_max"], 6)))
			prob = baitDropFloat(tunables["pace_lure_prob_good"], 1)
		case baitfirst.TierMid:
			lo = baitDropFloat(tunables["pace_lure_mid_min"], 10)
			hi = baitDropFloat(tunables["pace_lure_mid_max"], 60)
			prob = baitDropFloat(tunables["pace_lure_prob_mid"], 0.5)
		default:
			lo = baitDropFloat(tunables["pace_lure_bad_min"], 20)
			hi = baitDropFloat(tunables["pace_lure_bad_max"], 60)
			prob = baitDropFloat(tunables["pace_lure_prob_bad"], 0.12)
		}
		if hi < lo {
			hi = lo
		}
		return (lo + hi) / 2, baitDropClamp(prob, 0, 1)
	}
	var lo, hi float64
	switch tier {
	case baitfirst.TierGood:
		lo, hi = baitDropFloat(tunables["pace_good_min"], 6), baitDropFloat(tunables["pace_good_max"], 60)
		prob = baitDropFloat(tunables["pace_prob_good"], 1)
	case baitfirst.TierMid:
		lo, hi = baitDropFloat(tunables["pace_mid_min"], 10), baitDropFloat(tunables["pace_mid_max"], 60)
		prob = baitDropFloat(tunables["pace_prob_mid"], 0.5)
	default:
		lo, hi = baitDropFloat(tunables["pace_bad_min"], 20), baitDropFloat(tunables["pace_bad_max"], 60)
		prob = baitDropFloat(tunables["pace_prob_bad"], 0.12)
	}
	return (lo + hi) / 2, baitDropClamp(prob, 0, 1)
}

type hotspotCatchSegment struct {
	Hours    int     `json:"hours"`
	Target   float64 `json:"target"`
	Total    float64 `json:"total"`
	SharePct float64 `json:"share_pct"`
}

// hotspotDielPhase 是鱼种昼夜习性的一个阶段系数，供鱼情弹框顶部展示。
type hotspotDielPhase struct {
	Label  string  `json:"label"`  // 阶段名（晨/昏/夜/日）
	Factor float64 `json:"factor"` // 该阶段生效系数，与判鱼 fishDielWeight 同源
	Active bool    `json:"active"` // 是否为当前游戏时段
}

type hotspotCatchExpectResponse struct {
	OK             bool                `json:"ok"`
	WX             float64             `json:"wx"`
	WZ             float64             `json:"wz"`
	PointSource    string              `json:"point_source"`
	View           string              `json:"view"` // fish=鱼种视角（目标是鱼）；bait=鱼饵视角（目标是饵）
	FishKey        string              `json:"fish_key"`
	FishName       string              `json:"fish_name"`
	Bait           string              `json:"bait"`
	BaitName       string              `json:"bait_name"`
	BaitTier       int                 `json:"bait_tier"`
	Method         string              `json:"method"`
	Rods           int                 `json:"rods"`
	MeanWaitSec    float64             `json:"mean_wait_sec"`
	CycleSec       float64             `json:"cycle_sec"`
	ZoneCells      int                 `json:"zone_cells"`
	HotspotCount   int                 `json:"hotspot_count"`
	EffectiveBoost float64             `json:"effective_boost"`
	Cell           [2]int              `json:"cell"`
	CellInHotspot  bool                `json:"cell_in_hotspot"`
	CellFactor     float64             `json:"cell_factor"` // 目标鱼在本格的零和因子：热点 hf / 非热点 cf / 无热点 1
	Diel           []hotspotDielPhase  `json:"diel"`        // 目标鱼昼夜习性四阶段（鱼种视角才有）
	Day            hotspotCatchSegment `json:"day"`
	Night          hotspotCatchSegment `json:"night"`
	All            hotspotCatchSegment `json:"all"`
	Note           string              `json:"note"`
}

// activeHotspotCount 返回这条鱼处于激活状态的热点个数（休眠点不算）。
// 临时热点在本鱼身上按正常热点计：热点个数也包含同科共享过来的生效点。
func activeHotspotCount(p paint.FishPaint) int {
	return fishInfoActiveHotspotCount(p)
}

type hotspotExpectVerdict struct {
	tier     int
	strength float64
}

type hotspotExpectCandidate struct {
	key   string
	share float64
	tier  int
}

// hotspotBestBait 给一条鱼挑最适口饵：档位最好优先，同档按官服占比+证据等级+食性强度。
// 分档口径与 bait-drop-weights / fish-bait-ranks 一致，供目标饵与「满配」分母共用。
func hotspotBestBait(fishName, dietJSON string, allBaits []baitCatalogEntry, data baitDropData) (baitCatalogEntry, int) {
	carnivore := gameserver.ExportedCarnivoreByDiet(dietJSON)
	chosen := baitCatalogEntry{}
	bestScore := math.Inf(-1)
	bestTier := baitDropTierBlocked + 1
	for _, cand := range allBaits {
		tier, strength, _ := baitDropEvaluate(fishName, cand.ItemID, cand, data, dietJSON, carnivore)
		if tier == baitDropTierBlocked || strength <= 0 {
			continue
		}
		if tier < bestTier {
			bestTier, bestScore = tier, math.Inf(-1)
		}
		if tier != bestTier {
			continue
		}
		canonical := gameserver.ExportedCanonicalBaitID(cand.ItemID)
		score := data.official[canonical] + float64(evidenceTier(data.evidence, canonical))*5 + strength
		if score > bestScore {
			bestScore, chosen = score, cand
		}
	}
	return chosen, bestTier
}

// handleHotspotCatchExpect GET /api/fish/hotspot-catch-expect?loc=&gx=&gz=&fish_key=[&bait=]
// fish_key 与 bait 至少给一个：传鱼种走鱼种视角，否则按鱼饵视角（可用 bait 覆盖）。
func (s *Server) handleHotspotCatchExpect(w http.ResponseWriter, r *http.Request) {
	q, msg := parseFishPointQuery(r.URL.Query(), pointCatchExpect)
	if msg != "" {
		httpError(w, 400, msg)
		return
	}
	gx, gz, fishKey, baitID := q.gx, q.gz, q.fishKey, q.baitID
	view := "bait"
	if fishKey != "" {
		view = "fish"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()

	point := s.loadFishPointContext(ctx, q)
	if point == nil {
		httpError(w, 500, "读取本图鱼种名册失败")
		return
	}
	tunables, roster, names, ecology := point.tunables, point.roster, point.names, point.ecology
	cell := [2]int{gx, gz}
	x, z, exactPoint := fishInfoDropPoint(r, gx, gz)
	weights, denomBase := point.computeWeights(x, z)
	bases := make(map[string]fishPointWeight, len(weights))
	zoneCells, hotspotFishCount := 0, 0
	cellInHotspot, cellFactor := false, 1.0
	for _, row := range weights {
		bases[row.key] = row
		if row.inHotspot {
			hotspotFishCount++
		}
		if row.key == fishKey && row.hotspotApplied {
			zoneCells = activeHotspotCount(point.paints[row.key])
			cellInHotspot, cellFactor = row.inHotspot, row.factor
		}
	}

	fishName := names[fishKey]
	if fishName == "" {
		fishName = fishKey
	}
	allBaits, _ := s.loadBaitCatalog(ctx)
	data := s.loadBaitEvidence(ctx, point, allBaits)
	note := ""
	chosen := baitCatalogEntry{}
	bestTier := baitDropTierBlocked + 1
	if view == "fish" {
		// 鱼种视角：自动给这条鱼挑最适口饵（好饵优先，其次官服占比/证据/强度）。
		eco := ecology[fishKey]
		chosen, bestTier = hotspotBestBait(fishName, eco.dietJSON,
			allBaits, data[fishKey])
		if chosen.ItemID == "" {
			httpError(w, 422, "这条鱼没有可用的吃饵，无法估算鱼获")
			return
		}
		baitID = chosen.ItemID
		if bestTier != baitfirst.TierGood {
			note = "这条鱼没有好饵，按现有最适口饵估算。"
		}
	} else {
		// 鱼饵视角：用前端选中的这款饵；每条鱼按自己对这款饵的适口档等待与判定。
		want := gameserver.ExportedCanonicalBaitID(baitID)
		for _, b := range allBaits {
			if b.ItemID == baitID || gameserver.ExportedCanonicalBaitID(b.ItemID) == want {
				chosen = b
				break
			}
		}
		if chosen.ItemID == "" {
			chosen = baitCatalogEntry{ItemID: baitID}
		}
	}
	baitName := chosen.NameZh
	if baitName == "" {
		baitName = chosen.ItemID
	}

	// 一款饵对全图鱼的适口档，逐小时复用。
	verdicts := map[string]hotspotExpectVerdict{}
	for _, rr := range roster {
		key := rr.FishKey
		name := names[key]
		if name == "" {
			name = key
		}
		tier, strength, _ := baitDropEvaluate(name, baitID, chosen, data[key], ecology[key].dietJSON,
			gameserver.ExportedCarnivoreByDiet(ecology[key].dietJSON))
		verdicts[key] = hotspotExpectVerdict{tier: tier, strength: strength}
	}
	// 鱼饵视角的分母：本格每条鱼各用自己最适口饵的理论钓获之和（「满配」鱼口）。
	// 目标饵的钓获 ÷ 满配钓获 = 这款饵对本格鱼口的覆盖效率。
	verdictsFull := map[string]hotspotExpectVerdict{}
	if view == "bait" {
		for _, rr := range roster {
			key := rr.FishKey
			name := names[key]
			if name == "" {
				name = key
			}
			ecoRow := ecology[key]
			best, _ := hotspotBestBait(name, ecoRow.dietJSON, allBaits, data[key])
			if best.ItemID == "" {
				continue
			}
			tier, strength, _ := baitDropEvaluate(name, best.ItemID, best, data[key], ecoRow.dietJSON,
				gameserver.ExportedCarnivoreByDiet(ecoRow.dietJSON))
			if tier != baitDropTierBlocked && strength > 0 {
				verdictsFull[key] = hotspotExpectVerdict{tier: tier, strength: strength}
			}
		}
	}

	// 钓组族与竿数：路亚族单竿，其它按浮/底钓 3 竿。展示的等待/周期取目标鱼的适口档。
	lure := chosen.Category == 17
	rods, method := 3, "浮钓/底钓"
	if lure {
		rods, method = 1, "路亚"
	}
	paceOn := baitDropFloat(tunables["bite_pace_enabled"], 0) == 1
	displayTier := bestTier
	if view == "bait" {
		displayTier = baitfirst.TierBad
		for _, v := range verdicts {
			if v.tier < displayTier {
				displayTier = v.tier
			}
		}
	}
	meanWait, _ := hotspotExpectPace(displayTier, lure, paceOn, tunables)
	if meanWait < 0.05 {
		meanWait = 0.05
	}
	cycle := meanWait + hotspotExpectHandlingSec

	res := &hotspotCatchExpectResponse{
		OK: true, WX: x, WZ: z, PointSource: fishInfoPointSource(exactPoint),
		View: view, FishKey: fishKey, FishName: fishName, Bait: chosen.ItemID, BaitName: baitName,
		BaitTier: displayTier, Method: method, Rods: rods,
		MeanWaitSec: math.Round(meanWait*100) / 100, CycleSec: math.Round(cycle*100) / 100,
		Cell: cell, ZoneCells: zoneCells, HotspotCount: zoneCells, Note: note,
		CellInHotspot: cellInHotspot, CellFactor: math.Round(cellFactor*100) / 100,
	}
	if view == "bait" {
		res.ZoneCells = hotspotFishCount // 鱼饵视角：本格命中几条鱼的热点区
		res.HotspotCount = hotspotFishCount
		res.CellInHotspot = hotspotFishCount > 0
	}
	// 有效倍率只在目标鱼真正参与热点折算时上报：hotspotApplied 由 computeWeights
	// 按 p.Enabled && p.ZoneEnabled && 有效热点面积 决定，与判鱼链同源。
	// 禁用/关闭热点的画笔即使配置了固定点与倍率，也不得上报 effective_boost，
	// 否则会与同一响应里的 cell_factor=1 / zone_cells=0 自相矛盾。
	if p, ok := point.paints[fishKey]; ok && view == "fish" && bases[fishKey].hotspotApplied {
		total, hotSum, minCold := fishInfoHotspotBudget(p, point.water)
		if hotSum > 0 && total > hotSum {
			configured := point.boostByFish[fishKey]
			if configured <= 0 {
				configured = diagnosticBoostFallback(p, point.tunables["fish_hotspot_boost_base"], point.ecology[fishKey].dielCurve)
			}
			res.EffectiveBoost = math.Round(math.Min(configured, baitfirst.ClusterMaxBoost(total, hotSum, minCold))*100) / 100
		}
	}

	// 鱼种视角：把目标鱼的昼夜习性四阶段系数带给前端展示。系数直接取判鱼链同一个
	// ExportedFishDielWeight（带曲线 clamp、低活跃硬上限、夜行鱼昼段上限），不是另造一套。
	// 阶段顺序按用户口径排成 晨/昏/夜/日；bit 映射见 fishActivityForHour：1=晨 3=昏 0=夜 2=昼。
	if view == "fish" {
		eco := ecology[fishKey]
		curHour := gameserver.ExportedWorldHour(time.Now().Unix())
		curBit := 0 // 夜 20–05
		switch {
		case curHour >= 5 && curHour < 9:
			curBit = 1 // 晨
		case curHour >= 9 && curHour < 16:
			curBit = 2 // 昼
		case curHour >= 16 && curHour < 20:
			curBit = 3 // 昏
		}
		phases := []struct {
			label string
			bit   int
			hour  int64
		}{
			{"晨", 1, 7}, {"昏", 3, 18}, {"夜", 0, 22}, {"日", 2, 12},
		}
		for _, ph := range phases {
			res.Diel = append(res.Diel, hotspotDielPhase{
				Label:  ph.label,
				Factor: math.Round(gameserver.ExportedFishDielWeight(fishKey, ph.hour, eco.dielCurve, eco.dielMask)*100) / 100,
				Active: ph.bit == curBit,
			})
		}
	}

	// 逐小时累计 24 个游戏小时的白天/夜间鱼获。
	// targetKey 为空 = 全部上钩鱼都算目标（鱼饵视角）；否则只算这一条鱼（鱼种视角）。
	accumulate := func(vs map[string]hotspotExpectVerdict, targetKey string) (day, night hotspotCatchSegment) {
		for hour := 0; hour < 24; hour++ {
			unix := gameserver.ExportedWorldUnixForHour(hour)
			cands := make([]hotspotExpectCandidate, 0, len(roster))
			for _, rr := range roster {
				key := rr.FishKey
				b, ok := bases[key]
				if !ok {
					continue
				}
				w := point.realWeight(b, int64(hour))
				if w <= 0 {
					continue
				}
				v := vs[key]
				if v.tier == baitDropTierBlocked || v.strength <= 0 {
					continue
				}
				cands = append(cands, hotspotExpectCandidate{key: key, share: w * v.strength, tier: v.tier})
			}
			denom := baitDropDenom(denomBase, point.denomFloor)
			if !(denom > 0) || len(cands) == 0 {
				continue
			}
			sort.SliceStable(cands, func(i, j int) bool {
				if cands[i].tier != cands[j].tier {
					return cands[i].tier < cands[j].tier
				}
				return cands[i].share > cands[j].share
			})
			surv, pTarget, pAll := 1.0, 0.0, 0.0
			targetCatch, allCatch := 0.0, 0.0
			for _, c := range cands {
				p := c.share / denom
				if !(p > 0) {
					continue
				}
				if p > 1 {
					p = 1 // 份额超分母必中，与 SequentialPick 同口径
				}
				hit := surv * p
				surv *= 1 - p
				if hit <= 0 {
					continue
				}
				wait, prob := hotspotExpectPace(c.tier, lure, paceOn, tunables)
				if wait < 0.05 {
					wait = 0.05
				}
				perBite := gameserver.ExportedGameRealSecPerHour() / (wait + hotspotExpectHandlingSec)
				catch := perBite * prob * hit * float64(rods)
				pAll += hit * prob
				allCatch += catch
				if targetKey == "" || c.key == targetKey {
					pTarget += hit * prob
					targetCatch += catch
				}
			}
			if pTarget <= 0 && pAll <= 0 {
				continue
			}
			seg := &day
			if gameserver.ExportedWorldIsNight(unix) {
				seg = &night
			}
			seg.Hours++
			seg.Target += targetCatch
			seg.Total += allCatch
		}
		return
	}

	day, night := accumulate(verdicts, fishKey)
	res.Day, res.Night = day, night
	res.Note = "等待与判定按每条鱼对目标饵的适口档分别计算，顶部 s/轮 仅为目标档示例。" + res.Note
	if view == "bait" {
		// 占比分母换成「满配」钓获：每条鱼各用自己最适口饵的上限。
		fullDay, fullNight := accumulate(verdictsFull, "")
		res.Day.Total, res.Night.Total = fullDay.Target, fullNight.Target
		if res.Day.Total <= 0 {
			res.Day.Total = res.Day.Target
		}
		if res.Night.Total <= 0 {
			res.Night.Total = res.Night.Target
		}
		res.Note = "占比 = 这款饵钓获 ÷ 本格满配钓获（每条鱼各用自己最适口饵）。" + res.Note
	}
	res.All.Hours, res.All.Target, res.All.Total = res.Day.Hours+res.Night.Hours, res.Day.Target+res.Night.Target, res.Day.Total+res.Night.Total
	roundSeg := func(seg *hotspotCatchSegment) {
		seg.Target = math.Round(seg.Target*10) / 10
		seg.Total = math.Round(seg.Total*10) / 10
		if seg.Total > 0 {
			seg.SharePct = math.Round(seg.Target/seg.Total*1000) / 10
		}
	}
	roundSeg(&res.Day)
	roundSeg(&res.Night)
	roundSeg(&res.All)
	writeJSON(w, res)
}
