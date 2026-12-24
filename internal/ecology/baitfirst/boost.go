package baitfirst

import (
	"encoding/json"
	"math"
)

// 热点倍率的档位基础值：极其罕见 6、罕见 8、普通默认 15。
// 旧版 3/6/12 是开发期占位参数，不是运营基线。
// 普通档基础值缺省为 BoostCommonBase，可由可调输入 fish_hotspot_boost_base 覆盖；
// 6/8 两档固定，不受可调值影响。
const (
	BoostRareBase     = 6
	BoostUncommonBase = 8
	BoostCommonBase   = 15
	DefaultBoostBase  = BoostCommonBase
)

// RarityClassForWeight 按鱼群设置基础权重返回稀有度档位（1 极其罕见、2 罕见、4 普通）。
func RarityClassForWeight(weight float64) int64 {
	switch {
	case weight <= 5:
		return 1
	case weight <= 12:
		return 2
	default:
		return 4
	}
}

// BoostBaseForRarity 返回档位对应的基础值。
// commonBase 是普通档的可调基础值（tunable fish_hotspot_boost_base，缺省 15），必传：
// 调用方必须显式决定用可调值还是缺省值，不能漏传后被静默按 15 处理。
// 非法（NaN/Inf/非正）时回落到 BoostCommonBase，只影响普通档，6/8 两档固定不变。
func BoostBaseForRarity(rarityClass int64, commonBase float64) float64 {
	if math.IsNaN(commonBase) || math.IsInf(commonBase, 0) || commonBase <= 0 {
		commonBase = BoostCommonBase
	}
	switch rarityClass {
	case 1:
		return BoostRareBase
	case 2:
		return BoostUncommonBase
	default:
		return commonBase
	}
}

// BoostBaseForWeight 按权重直接取该鱼基础值（RarityClassForWeight + BoostBaseForRarity 的封装）。
func BoostBaseForWeight(weight float64, commonBase float64) float64 {
	return BoostBaseForRarity(RarityClassForWeight(weight), commonBase)
}

// DielCurveSum 返回昼夜四项系数之和，作为热点倍率的除数。
// 四项直接相加，不逐项夹取、不对合法和设下界；曲线缺失、非法 JSON、长度不是 4、
// 任一项为 null/NaN/Inf 或最终和≤0 时按全天活跃返回 4。
// null 必须整体回 4 而不是当 0 累加：启动重算 SQL（recompute_fish_active_boost_v2.sql）
// 要求四项 typeof 均为 integer/real、遇 null 整体回 4；Go 侧若把 null 读成 0 会算出
// base/3 而 SQL 算出 base/4，重启一次物化倍率就翻面。两侧口径必须一致。
// 返回值只对上面列出的可识别脏数据兜底，不夹取单项、不设上界，也不检查求和溢出：
// 四项均为有限数但相加溢出到 +Inf 时，本函数会原样返回 +Inf。调用方 DefaultHotspotBoost
// 对除数再做一次 <=0/NaN/Inf 兜底，那才是溢出情形的实际防线。
func DielCurveSum(raw string) float64 {
	var values []*float64
	if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) != 4 {
		return 4
	}
	sum := 0.0
	for _, vp := range values {
		if vp == nil || math.IsNaN(*vp) || math.IsInf(*vp, 0) {
			return 4
		}
		sum += *vp
	}
	if sum <= 0 {
		return 4
	}
	return sum
}

// DefaultHotspotBoost 按「档位基础值 ÷ 昼夜四项和」算倍率，两位小数收敛。
// base 由 BoostBaseForRarity/BoostBaseForWeight 给出（非法可调值已在其内回落），
// 本函数不为 base 兜底，调用方须保证它是正的有限数。
// dielSum 通常由 DielCurveSum 给出，但本函数不依赖其取值域，也不假设它已收敛：
// DielCurveSum 对四项有限值相加溢出成 +Inf 不做拦截，其它调用方也可能直接传值。
// 这里对 <=0/NaN/Inf 一律兜底为 4，是除数合法性的最后一道防线，避免裸除得到
// 无穷大倍率并落库。
func DefaultHotspotBoost(base, dielSum float64) float64 {
	if math.IsNaN(dielSum) || math.IsInf(dielSum, 0) || dielSum <= 0 {
		dielSum = 4
	}
	return math.Round(base/dielSum*100) / 100
}
