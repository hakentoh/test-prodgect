package admin

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"time"

	"rf4server/internal/gameserver"
)

// 鱼情弹框的「鱼种视角」：同一格子、同一条鱼，列出它会吃的所有鱼饵，
// 按好/中/差三档排名，并给出饵效参数（判定强度、证据等级、官服占比、型号）。
// 权重链与 bait_drop_weights.go / 判鱼侧同序：底权重(override/paint) →
// 手涂热点零和 → 环境咬钩意愿；不做食性过滤，食性只在逐饵评估时用。
// 只读诊断接口，不掷骰、不写库。

type fishBaitRankRow struct {
	ItemID       string  `json:"item_id"`
	NameZh       string  `json:"name_zh"`
	Category     int64   `json:"category"`
	Sub          int64   `json:"sub"`
	SubLabel     string  `json:"sub_label"`
	CategoryName string  `json:"category_name"`
	Tier         int     `json:"tier"`
	TierName     string  `json:"tier_name"`
	Strength     float64 `json:"strength"`
	// DietStrength 是后台「鱼饵偏好 → 鱼的习性（按类）」里的食性数值，
	// 与档位系数 Strength（×1/×0.6/×0.1）不是同一个东西。
	DietKey      string  `json:"diet_key"`
	DietLabel    string  `json:"diet_label"`
	DietStrength float64 `json:"diet_strength"`
	EvidenceTier int     `json:"evidence_tier"`
	OfficialPct  float64 `json:"official_pct"`
	Reason       string  `json:"reason"`
	// 三档权重（全仓统一）：基础权重=纸面权重；热点权重=基础×热点倍率；
	// 真实权重=热点权重×其它因子（昼夜/环境）× 食性强度（本行真正用于抽鱼的值）。
	BaseWeight    float64 `json:"base_weight"`
	HotspotWeight float64 `json:"hotspot_weight"`
	RealWeight    float64 `json:"real_weight"`
	// Weight 保留为真实权重的别名。
	Weight      float64 `json:"weight"`
	Share       float64 `json:"share"`
	ShareInFish float64 `json:"share_in_fish"`
}

// fishBaitRankMax 每档最多返回条目，避免一条鱼上千款证据饵把弹框撑爆。
const fishBaitRankMax = 80

// 与后台「鱼饵偏好」页「鱼的习性（按类）」列同一套中文名。
var fishBaitDietLabels = map[string]string{
	"lure": "拟饵", "worm": "蠕虫", "fish": "饵鱼", "boilie": "煮饵",
	"plant": "植物", "crustacean": "甲壳", "plankton": "浮游",
}

// handleFishBaitRanks GET /api/fish/fish-bait-ranks?loc=&gx=&gz=&fish_key=
func (s *Server) handleFishBaitRanks(w http.ResponseWriter, r *http.Request) {
	q, msg := parseFishPointQuery(r.URL.Query(), pointBaitRanks)
	if msg != "" {
		httpError(w, 400, msg)
		return
	}
	loc, gx, gz, fishKey := q.loc, q.gx, q.gz, q.fishKey
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	point := s.loadFishPointContext(ctx, q)
	if point == nil {
		httpError(w, 500, "读取本图鱼种名册失败")
		return
	}
	x, z, exactPoint := fishInfoDropPoint(r, gx, gz)
	weights, denomBase := point.computeWeights(x, z)
	presentWeight := 0.0
	targetBase := 0.0  // 目标鱼的真实权重（热点×昼夜，不含食性）
	targetBaseW := 0.0 // 目标鱼的基础权重（纸面）
	targetHotW := 0.0  // 目标鱼的热点权重（基础×热点倍率）
	targetActive := false
	for _, row := range weights {
		// 排行的 active 表示目标鱼参与了热点折算，落在冷区也算。
		if row.key == fishKey && row.hotspotApplied {
			targetActive = true
		}
		realW := row.realW
		if realW > 0 {
			presentWeight += realW
			if row.key == fishKey {
				targetBase, targetBaseW, targetHotW = realW, row.baseW, row.hotW
			}
		}
	}

	fishName := point.names[fishKey]
	if fishName == "" {
		fishName = fishKey
	}
	eco := point.ecology[fishKey]
	// 习性饵强度真源：fish_ecology.diet_json，与「鱼饵偏好」页展示的按类数值一致。
	diet := map[string]float64{}
	_ = json.Unmarshal([]byte(eco.dietJSON), &diet)
	allBaits, _ := s.loadBaitCatalog(ctx)
	data := s.loadBaitEvidence(ctx, point, allBaits)[fishKey]
	carnivore := gameserver.ExportedCarnivoreByDiet(eco.dietJSON)
	rows := make([]fishBaitRankRow, 0, 256)
	denom := baitDropDenom(denomBase, point.denomFloor)
	for _, cand := range allBaits {
		tier, strength, reason := baitDropEvaluate(fishName, cand.ItemID, cand, data, eco.dietJSON, carnivore)
		if tier == baitDropTierBlocked || strength <= 0 {
			continue
		}
		// 一款饵可对应多个食性键（杂类），取这条鱼在该类里最高的习性强度展示。
		dietKey := ""
		dietStrength := 0.0
		for _, dk := range gameserver.ExportedBaitDietKeys(cand.Category, cand.Sub) {
			if v := diet[dk]; v > dietStrength {
				dietStrength, dietKey = v, dk
			}
		}
		canonical := gameserver.ExportedCanonicalBaitID(cand.ItemID)
		weight := targetBase * strength
		share := 0.0
		if denom > 0 {
			share = weight / denom * 100
		}
		shareInFish := 0.0
		if targetBase > 0 {
			shareInFish = strength * 100
		}
		rows = append(rows, fishBaitRankRow{
			ItemID: cand.ItemID, NameZh: cand.NameZh, Category: cand.Category, Sub: cand.Sub,
			SubLabel: cand.SubLabel, CategoryName: baitCategoryLabel(cand.Category),
			Tier: tier, TierName: baitDropTierName(tier), Strength: strength,
			DietKey: dietKey, DietLabel: fishBaitDietLabels[dietKey], DietStrength: dietStrength,
			EvidenceTier: evidenceTier(data.evidence, canonical),
			OfficialPct:  data.official[canonical], Reason: reason,
			BaseWeight: targetBaseW, HotspotWeight: targetHotW, RealWeight: weight, Weight: weight,
			Share: share, ShareInFish: shareInFish,
		})
	}
	total := len(rows)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Tier != rows[j].Tier {
			return rows[i].Tier < rows[j].Tier
		}
		if math.Abs(rows[i].Weight-rows[j].Weight) > 1e-9 {
			return rows[i].Weight > rows[j].Weight
		}
		return rows[i].ItemID < rows[j].ItemID
	})
	// 每档只留前 fishBaitRankMax 条，超出的在 total 里体现。
	perTier := [3]int{}
	kept := make([]fishBaitRankRow, 0, fishBaitRankMax*3)
	for _, row := range rows {
		if row.Tier >= 0 && row.Tier < 3 {
			if perTier[row.Tier] >= fishBaitRankMax {
				continue
			}
			perTier[row.Tier]++
		}
		kept = append(kept, row)
	}

	writeJSON(w, map[string]any{
		"loc": loc, "gx": gx, "gz": gz, "wx": x, "wz": z, "point_source": fishInfoPointSource(exactPoint),
		"fish_key": fishKey, "fish_name": fishName,
		"hour": point.hour, "active": targetActive,
		"denom_floor": point.denomFloor, "denom": denom, "denom_base": denomBase,
		"point_weight": targetBase, "present_weight": presentWeight,
		"total": total, "truncated_per_tier": fishBaitRankMax,
		"rows": kept,
	})
}
