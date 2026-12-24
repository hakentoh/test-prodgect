package gameserver

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"rf4server/internal/store"
)

// TestFishActiveBoostFallbackUsesTunableBase 缺 fish_active_boost 行时，判鱼侧回退必须与
// store.defaultBoostTx / 后台诊断同源（普通档基础值取 tunable fish_hotspot_boost_base），
// 不能写死编译期 15。tunable=8、昼夜四项和 2 → 倍率 4。
func TestFishActiveBoostFallbackUsesTunableBase(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	setBaitRuleTunable(t, s, "fish_hotspot_boost_base", "8")
	ctx := context.Background()
	if _, err := db.SQL.Exec(`INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled,zone_enabled)
		VALUES('rules-test','basefish','global',20,1,0);
		INSERT INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled)
		VALUES('basefish','{}','[0.5,0.5,0.5,0.5]',15,1)`); err != nil {
		t.Fatal(err)
	}
	s.invalidateFishActiveBoosts()
	boost, _, ok := s.fishActiveBoostFor(ctx, "rules-test", "basefish")
	if !ok || math.Abs(boost-4) > 1e-9 {
		t.Fatalf("缺行回退应为 tunable 8 ÷ 2 = 4，实得 %v (ok=%v)", boost, ok)
	}
}

// TestApplyFishHotspotLargeWaterReusesCache 大水域（94,800 水域格 × 28 条热点候选鱼）：
// 水域格与活动区面积按水域缓存复用，整轮折算不应逐鱼重扫整图；旧实现会在 300ms 内超时漏算。
func TestApplyFishHotspotLargeWaterReusesCache(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := context.Background()
	cells := make([]store.WaterCell, 0, 94800)
	for gz := 0; gz < 316; gz++ {
		for gx := 0; gx < 300; gx++ {
			cells = append(cells, store.WaterCell{GX: gx, GZ: gz, Kind: "river", Depth: 10})
		}
	}
	if err := db.ReplaceFishWaterCells(ctx, "rules-test", cells); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, 28)
	for i := 0; i < 28; i++ {
		key := fmt.Sprintf("hot_%02d", i)
		keys = append(keys, key)
		if _, err := db.SQL.Exec(`INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled,zone_enabled,zone_fixed_points_json)
			VALUES('rules-test',?,'global',10,1,1,'[{"x":4,"z":4,"radius":2,"shape":"round","active":true}]')`, key); err != nil {
			t.Fatal(err)
		}
	}
	s.invalidateFishPaint()
	base := make([]float64, len(keys))
	for i := range base {
		base[i] = 10
	}
	pos := fishRollContext{hasPos: true, x: 4, z: 4}
	// 预热缓存；随后带 300ms 截止时间的同轮重算必须完成全部 28 条候选折算。
	s.applyFishHotspot(ctx, "rules-test", keys, append([]float64(nil), base...), pos)
	timeoutCtx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	wts := append([]float64(nil), base...)
	s.applyFishHotspot(timeoutCtx, "rules-test", keys, wts, pos)
	changed := 0
	for i := range wts {
		if wts[i] != base[i] {
			changed++
		}
	}
	if changed != len(keys) {
		t.Fatalf("大水域热点折算应全部生效: %d/%d（ctx err=%v）", changed, len(keys), timeoutCtx.Err())
	}
}

// TestReloadTunablesInvalidatesFishBoostCache reload_tunables 必须清掉判鱼侧倍率缓存：
// 缺行回退依赖 tunable fish_hotspot_boost_base，后台改基础值后下次读取应立即生效，
// 不能沿用旧值最长 30 秒（复评 P3）。
func TestReloadTunablesInvalidatesFishBoostCache(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	setBaitRuleTunable(t, s, "fish_hotspot_boost_base", "8")
	ctx := context.Background()
	if _, err := db.SQL.Exec(`INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled,zone_enabled)
		VALUES('rules-test','basefish','global',20,1,0);
		INSERT INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled)
		VALUES('basefish','{}','[0.5,0.5,0.5,0.5]',15,1)`); err != nil {
		t.Fatal(err)
	}
	s.invalidateFishActiveBoosts()
	boost, _, ok := s.fishActiveBoostFor(ctx, "rules-test", "basefish")
	if !ok || math.Abs(boost-4) > 1e-9 {
		t.Fatalf("初始缺行回退应为 8 ÷ 2 = 4，实得 %v (ok=%v)", boost, ok)
	}

	if _, err := db.SQL.Exec(`UPDATE tunables SET value='12' WHERE key='fish_hotspot_boost_base'`); err != nil {
		t.Fatal(err)
	}
	s.execAdminCmd(&AdminCommand{Op: "reload_tunables"})
	boost, _, ok = s.fishActiveBoostFor(ctx, "rules-test", "basefish")
	if !ok || math.Abs(boost-6) > 1e-9 {
		t.Fatalf("reload_tunables 后应使用新基础值 12 ÷ 2 = 6，实得 %v (ok=%v)", boost, ok)
	}
}
