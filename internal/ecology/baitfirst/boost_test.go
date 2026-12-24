package baitfirst

import (
	"math"
	"testing"
)

func TestBoostTierAndBase(t *testing.T) {
	for _, tc := range []struct {
		weight float64
		rarity int64
		base   float64
	}{
		{5, 1, 6}, {5.01, 2, 8}, {12, 2, 8}, {12.01, 4, 15}, {100, 4, 15},
	} {
		if got := RarityClassForWeight(tc.weight); got != tc.rarity {
			t.Fatalf("weight=%v rarity=%d, want %d", tc.weight, got, tc.rarity)
		}
		if got := BoostBaseForRarity(tc.rarity, DefaultBoostBase); got != tc.base {
			t.Fatalf("rarity=%d base=%v, want %v", tc.rarity, got, tc.base)
		}
	}
}

func TestBoostBaseForRarityCommonBase(t *testing.T) {
	// 可调值必须显式传入；非法值回落缺省，且不影响 6/8 两个固定档。
	for _, tc := range []struct {
		commonBase float64
		want       float64
	}{
		{20, 20}, {0, 15}, {-1, 15}, {math.NaN(), 15}, {math.Inf(1), 15},
	} {
		if got := BoostBaseForRarity(4, tc.commonBase); got != tc.want {
			t.Fatalf("rarity=4 commonBase=%v base=%v, want %v", tc.commonBase, got, tc.want)
		}
		if got := BoostBaseForRarity(1, tc.commonBase); got != BoostRareBase {
			t.Fatalf("rarity=1 commonBase=%v base=%v, want %v", tc.commonBase, got, BoostRareBase)
		}
		if got := BoostBaseForRarity(2, tc.commonBase); got != BoostUncommonBase {
			t.Fatalf("rarity=2 commonBase=%v base=%v, want %v", tc.commonBase, got, BoostUncommonBase)
		}
	}
}

func TestDielCurveSum(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{`[1,0.5,0.2,0.3]`, 2},
		{`[-1,2,0.5,0.5]`, 2}, // 不逐项夹取，直接相加
		{`[1,1,1,1]`, 4},
		{`[2,0,0,0]`, 2},       // 单项大于 1 时不夹到 1
		{`[1,1,1,2]`, 5},       // 和不设上限
		{`[-1,-2,0.5,0.5]`, 4}, // 和≤0 回 4
		{`[0,0,0,0]`, 4},
		{`[1,0.5,0.2]`, 4},
		{`not-json`, 4},
		{``, 4},
	} {
		if got := DielCurveSum(tc.raw); got != tc.want {
			t.Fatalf("DielCurveSum(%s)=%v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestDefaultHotspotBoostDielSumFallback(t *testing.T) {
	// 脏数据绕过 DielCurveSum 时也不能裸除出无穷大倍率。
	for _, dielSum := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		if got := DefaultHotspotBoost(15, dielSum); got != 3.75 {
			t.Fatalf("dielSum=%v boost=%v, want 3.75", dielSum, got)
		}
	}
}

func TestBoostBaseAndDielCurve(t *testing.T) {
	for _, tc := range []struct {
		weight float64
		curve  string
		boost  float64
		rarity int64
	}{
		{10, `[1,0.5,0.2,0.3]`, 4, 2},
		{50, `[1,1,1,1]`, 3.75, 4},
		{4, `bad`, 1.5, 1},
		{3, `[1,0.64,0.9,0.67]`, 1.87, 1},
		// 手算核对：ruffe_n 权重 7、昼夜四项和 1.59 → 8÷1.59=5.03；
		// 全天活跃鱼权重 35、四项和 4 → 15÷4=3.75。
		{7, `[1,0.36,0.09,0.14]`, 5.03, 2},
		{35, `[1,1,1,1]`, 3.75, 4},
	} {
		rarity := RarityClassForWeight(tc.weight)
		boost := DefaultHotspotBoost(BoostBaseForRarity(rarity, DefaultBoostBase), DielCurveSum(tc.curve))
		t.Logf("手算核对 weight=%v curve=%s dielSum=%v base=%v boost=%v rarity=%d",
			tc.weight, tc.curve, DielCurveSum(tc.curve), BoostBaseForRarity(rarity, DefaultBoostBase), boost, rarity)
		if boost != tc.boost || rarity != tc.rarity {
			t.Fatalf("weight=%v curve=%s boost=%v rarity=%d, want %v/%d",
				tc.weight, tc.curve, boost, rarity, tc.boost, tc.rarity)
		}
	}
}
