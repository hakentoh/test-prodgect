package baitfirst

import (
	"encoding/json"
	"math"
)

// EvidenceTierToBaitTier 把 companion 证据等级转换为适口档。
func EvidenceTierToBaitTier(evTier int) int {
	switch {
	case evTier >= 3:
		return TierGood
	case evTier == 2:
		return TierMid
	default:
		return TierBad
	}
}

// ClassifyTier 优先采用已转换的最佳证据档。占比单位是百分数，已知的 0 也算差饵。
// 只有占比未知的纯拟饵鱼会掷骰，预览传 nil 固定展示中档。
func ClassifyTier(evidenceFound bool, evidenceTier int, pct float64, pctKnown, lureBait, lureOnly bool, rng func() float64) int {
	switch {
	case evidenceFound:
		return evidenceTier
	case pctKnown && pct >= 5:
		return TierGood
	case pctKnown && pct >= 1:
		return TierMid
	case !pctKnown && lureBait && lureOnly:
		if rng != nil && rng() < 0.5 {
			return TierGood
		}
		return TierMid
	default:
		return TierBad
	}
}

// IsLureOnlyDiet 要求拟饵权重至少为 0.6，其余各项都低于 0.1。
func IsLureOnlyDiet(dietJSON string) bool {
	var diet map[string]float64
	if dietJSON == "" || json.Unmarshal([]byte(dietJSON), &diet) != nil || diet["lure"] < 0.6 {
		return false
	}
	for k, v := range diet {
		if k != "lure" && v >= 0.1 {
			return false
		}
	}
	return true
}

// ResolveDenomFloor 关闭下限时返回 0，过小或非有限的配置回退到默认值。
func ResolveDenomFloor(enabled bool, raw float64) float64 {
	if !enabled {
		return 0
	}
	if math.IsNaN(raw) || math.IsInf(raw, 0) || raw < 1 {
		return 124
	}
	return min(raw, 100000)
}
