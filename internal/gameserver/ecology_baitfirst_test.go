package gameserver

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"

	"rf4server/internal/config"
	baitfirst "rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

func TestBaitFirstRollDefaultsOff(t *testing.T) {
	if (&Server{}).baitFirstEnabled() {
		t.Fatal("bait-first roll must be disabled without an explicit tunable")
	}
}

func TestBaitFirstChanceUsesBaseActivityAndHappyHour(t *testing.T) {
	if got := baitFirstChance(.2, 0); got != .2 {
		t.Fatalf("base chance=%v, want .2", got)
	}
	if got := baitFirstChance(.2, .1); math.Abs(got-.22) > 1e-9 {
		t.Fatalf("happy-hour chance=%v, want .22", got)
	}
}

func TestBaitFirstActivityUsesWeatherWhenEcologyOff(t *testing.T) {
	s, _ := seedBaitRuleTest(t)
	setBaitRuleTunable(t, s, "fish_weather_enabled", "1")
	setBaitRuleTunable(t, s, "fish_ecology_enabled", "0")
	c := fishRollContext{
		now: weatherTimeAt(12), weather: weatherActivitySample(fishingWeatherThunderstorm, 22), rigType: 12,
		cache: newFishingRollCache(),
	}
	want := s.weatherFishActivity("c.roach", c)
	if want >= 1 {
		t.Fatalf("fixture does not produce adverse weather: activity=%v", want)
	}
	got := s.baitFirstBaseActivity(context.Background(), c, "c.roach")
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("weather activity lost when ecology is off: got=%v want=%v", got, want)
	}
}

func TestBaitFirstCandidateTableAppliesDielOnceInNumerator(t *testing.T) {
	// 同一组鱼只改昼夜曲线（全 1 → 全 0.5）：分子份额精确减半，分母不受昼夜影响。
	run := func(curve string) (map[string]float64, float64) {
		s, db := seedBaitRuleTest(t)
		setBaitRuleTunable(t, s, "fish_ecology_enabled", "1")
		for _, key := range []string{"c.roach", "frog"} {
			if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled) VALUES(?, '{"worm":1}', ?, 15, 1)`, key, curve); err != nil {
				t.Fatal(err)
			}
			if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts) VALUES('rules-test', ?, 10, 1, 'test', 0)`, key); err != nil {
				t.Fatal(err)
			}
		}
		dbCtx, cancelDB := newDBContext()
		reloadErr := s.reloadFishEcologyCache(dbCtx)
		cancelDB()
		if reloadErr != nil {
			t.Fatal(reloadErr)
		}
		ctx := context.Background()
		c := fishRollContext{
			loc: "level_900_rules", baits: []string{"rule_worm"},
			now: time.Unix(worldDayEpochUnix+12*int64(realSecPerGameHour), 0),
			x:   100, z: 100, hasPos: true, rigType: 12, cache: newFishingRollCache(),
		}
		statLoc := s.cachedResolveStatLoc(ctx, c, c.loc)
		cands, shares, _, denom, ok := s.baitFirstCandidateTable(ctx, c, statLoc, neutralFishingSkillBonus())
		if !ok {
			t.Fatal("candidate table unavailable")
		}
		got := map[string]float64{}
		for i, cand := range cands {
			got[cand.FishKey] = shares[i]
		}
		return got, denom
	}
	fullShare, fullDenom := run("[1,1,1,1]")
	halfShare, halfDenom := run("[0.5,0.5,0.5,0.5]")
	for _, key := range []string{"c.roach", "frog"} {
		if math.Abs(halfShare[key]*2-fullShare[key]) > 0.01 {
			t.Fatalf("%s diel must enter numerator exactly once: full=%v half=%v", key, fullShare[key], halfShare[key])
		}
	}
	if math.Abs(halfDenom-fullDenom) > 1e-9 {
		t.Fatalf("diel must not enter denominator: full=%v half=%v", fullDenom, halfDenom)
	}
}

func TestBaitFirstCandidateTableHasNoDielHardGate(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	setBaitRuleTunable(t, s, "fish_ecology_enabled", "1")
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled) VALUES
		('c.roach','{"worm":1}','[0.08,0.08,0.08,0.08]',15,1)`); err != nil {
		t.Fatal(err)
	}
	dbCtx, cancelDB := newDBContext()
	reloadErr := s.reloadFishEcologyCache(dbCtx)
	cancelDB()
	if reloadErr != nil {
		t.Fatal(reloadErr)
	}
	ctx := context.Background()
	c := fishRollContext{
		loc: "level_900_rules", baits: []string{"rule_worm"},
		now: time.Unix(worldDayEpochUnix+12*int64(realSecPerGameHour), 0),
		x:   100, z: 100, hasPos: true, rigType: 12, cache: newFishingRollCache(),
	}
	statLoc := s.cachedResolveStatLoc(ctx, c, c.loc)
	for i := 0; i < 20; i++ {
		c.cache = newFishingRollCache()
		cands, _, _, _, ok := s.baitFirstCandidateTable(ctx, c, statLoc, neutralFishingSkillBonus())
		if !ok || len(cands) == 0 {
			t.Fatalf("low diel fish must stay in candidate table without a random hard gate")
		}
	}
}

func TestBaitFirstCandidateTableAppliesFishZones(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	saveZoneForTest(t, db, store.FishZone{
		Loc: "rules-test", Name: "拟鲤专区", Kind: "grid_rect",
		GX0: 2, GZ0: 2, GX1: 4, GZ1: 4, Mode: "exclusive", Enabled: true,
		Fish: []store.FishZoneFish{{FishKey: "c.roach", Weight: 1, Enabled: true}},
	})
	reloadZonesForTest(t, s)
	ctx := context.Background()
	c := fishRollContext{
		loc: "level_900_rules", baits: []string{"rule_worm"}, now: time.Now(),
		x: 100, z: 100, hasPos: true, cache: newFishingRollCache(),
	}
	statLoc := s.cachedResolveStatLoc(ctx, c, c.loc)
	cands, _, _, _, ok := s.baitFirstCandidateTable(ctx, c, statLoc, neutralFishingSkillBonus())
	if !ok || len(cands) == 0 {
		t.Fatalf("candidate table unavailable: ok=%v cands=%d", ok, len(cands))
	}
	for _, cand := range cands {
		if cand.FishKey != "c.roach" {
			t.Fatalf("exclusive zone leaked %q into bait-first candidates", cand.FishKey)
		}
	}
}

func TestBaitFirstCandidateTableAppliesBiteGates(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_ecology(fish_key,diet_json,enabled) VALUES
		('c.roach','{"worm":0.9,"lure":0.5}',1),
		('frog','{"worm":0.1,"lure":0.2}',1)`); err != nil {
		t.Fatal(err)
	}
	dbCtx, cancelDB := newDBContext()
	reloadErr := s.reloadFishEcologyCache(dbCtx)
	cancelDB()
	if reloadErr != nil {
		t.Fatal(reloadErr)
	}
	setBiteGateSwitch(t, s, "1")
	setBaitRuleTunable(t, s, "bite_gate_diet_floor", "0")
	ctx := context.Background()
	c := fishRollContext{
		loc: "level_900_rules", baits: []string{"rule_worm"}, now: time.Now(),
		x: 100, z: 100, hasPos: true, rigType: 12, cache: newFishingRollCache(),
	}
	statLoc := s.cachedResolveStatLoc(ctx, c, c.loc)
	cands, _, _, _, ok := s.baitFirstCandidateTable(ctx, c, statLoc, neutralFishingSkillBonus())
	if !ok {
		t.Fatal("candidate table unavailable")
	}
	foundRoach := false
	for _, cand := range cands {
		if cand.FishKey == "c.roach" {
			foundRoach = true
		}
		if cand.FishKey == "frog" {
			t.Fatal("bite gate let lure-nonpredator frog into bait-first candidates")
		}
	}
	if !foundRoach {
		t.Fatal("bite gate removed a valid worm-eating candidate")
	}
}

func TestFishActiveBoostUsesPaintWeightFallback(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	p := store.FishPaint{
		Loc: "rules-test", FishKey: "c.roach", Mode: "global",
		Weight: 4, Color: "#fff", Enabled: true,
	}
	if err := db.SaveFishPaint(context.Background(), &p, "test"); err != nil {
		t.Fatal(err)
	}
	s.invalidateFishActiveBoosts()
	boost, rarity, ok := s.fishActiveBoostFor(context.Background(), "rules-test", "c.roach")
	if !ok || boost != 1.5 || rarity != 1 {
		t.Fatalf("paint fallback boost=%v rarity=%d ok=%v, want 1.5/1/true", boost, rarity, ok)
	}
	if boost, _, ok := s.fishActiveBoostFor(context.Background(), "rules-test", "frog"); ok {
		t.Fatalf("unexpected fallback boost for unconfigured fish: %v", boost)
	}
}

func TestSetDBRefreshesAutoBoostAfterEcologyInitialization(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fresh-boost.db")
	db, err := store.OpenWithStatic(path, staticTestDBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	var loc string
	var weight float64
	if err := db.SQL.QueryRow(`
		SELECT loc,CAST(weight AS REAL)
		  FROM brush_weight_preset
		 WHERE fish_key='a.sleeper' AND weight>0
		 LIMIT 1`).Scan(&loc, &weight); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "fresh-boost"}}, logging.Discard(), nil)
	srv.SetDB(db)
	var curve string
	if err := db.SQL.QueryRow(`SELECT COALESCE(diel_curve,'') FROM fish_ecology WHERE fish_key='a.sleeper'`).Scan(&curve); err != nil {
		t.Fatal(err)
	}
	wantRarity := baitfirst.RarityClassForWeight(weight)
	wantBoost := baitfirst.DefaultHotspotBoost(baitfirst.BoostBaseForRarity(wantRarity, baitfirst.DefaultBoostBase), baitfirst.DielCurveSum(curve))
	var boost float64
	var rarity int64
	if err := db.SQL.QueryRow(
		`SELECT boost,rarity_class FROM fish_active_boost WHERE loc=? AND fish_key='a.sleeper'`,
		loc,
	).Scan(&boost, &rarity); err != nil {
		t.Fatal(err)
	}
	if boost != wantBoost || rarity != wantRarity {
		t.Fatalf("fresh DB boost=%v rarity=%d, want %v/%d (curve=%s)", boost, rarity, wantBoost, wantRarity, curve)
	}
}

func TestFishActiveBoostCachePreservesManualValue(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	p := store.FishPaint{
		Loc: "克马羚诺也湖", FishKey: "midori_g", Mode: "global",
		Weight: 50, Color: "#fff", Enabled: true,
	}
	if err := db.SaveFishPaint(context.Background(), &p, "test"); err != nil {
		t.Fatal(err)
	}
	// 后台手改行直接读库，不按鱼群设置权重覆盖；自动行会在鱼群设置/生态更新时刷新。
	if _, err := db.SQL.Exec(`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		VALUES(?,?,9,4,'admin',0)
		ON CONFLICT(loc,fish_key) DO UPDATE SET boost=9, rarity_class=4, source='admin'`, p.Loc, p.FishKey); err != nil {
		t.Fatal(err)
	}
	s.invalidateFishActiveBoosts()
	boost, rarity, ok := s.fishActiveBoostFor(context.Background(), p.Loc, p.FishKey)
	if !ok || boost != 9 || rarity != 4 {
		t.Fatalf("cached boost=%v rarity=%d ok=%v, want 9/4/true", boost, rarity, ok)
	}
}

func TestAreaHotspotActivityUsesDepthBands(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := context.Background()
	cells := []store.WaterCell{{GX: 0, GZ: 0, Kind: "river", Depth: 5}, {GX: 1, GZ: 0, Kind: "river", Depth: 20}}
	for i := 2; i < 101; i++ {
		cells = append(cells, store.WaterCell{GX: i, GZ: 0, Kind: "river", Depth: 5})
	}
	if err := db.ReplaceFishWaterCells(ctx, "rules-test", cells); err != nil {
		t.Fatal(err)
	}
	// 区域鱼活动区只看深度带 [15,25]：只有 GX=1 一格入分母；热点几何按固定点半径算。
	p := store.FishPaint{Loc: "rules-test", FishKey: "c.roach", Mode: "area", Weight: 10,
		DepthBands:  [][2]float64{{15, 25}},
		ZoneEnabled: true,
		FixedPoints: []paint.FixedPoint{{X: 12, Z: 4, Radius: 1, Shape: "round", Active: true}}}
	act := s.hotspotActivityOf(ctx, "rules-test", p)
	if math.Abs(act.total-10*paint.CellArea) > 1e-6 {
		t.Fatalf("活动区权重和应只含一带内格: %v", act.total)
	}
	if math.Abs(act.hot-10*math.Pi) > 1e-6 {
		t.Fatalf("热点权重和应按固定点圆面积: %v", act.hot)
	}
	if act.minCold != 10 {
		t.Fatalf("冷格最低权重应为 10，实得 %v", act.minCold)
	}
}

func TestBaitFirstEvidenceRetriesAfterLoadFailure(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`ALTER TABLE companion_bait_fish RENAME TO companion_bait_fish_unavailable`); err != nil {
		t.Fatal(err)
	}
	s.loadBaitFirstEvidence(ctx)
	if s.baitFirstLoaded {
		t.Fatal("failed evidence load must remain retryable")
	}
	if _, err := db.SQL.Exec(`ALTER TABLE companion_bait_fish_unavailable RENAME TO companion_bait_fish`); err != nil {
		t.Fatal(err)
	}
	s.loadBaitFirstEvidence(ctx)
	if !s.baitFirstLoaded {
		t.Fatal("successful retry must mark evidence loaded")
	}
}

// 底层分母函数只按传入基准权重直接求和。
func TestBaitFirstDenominatorBaseIgnoresPointModifiers(t *testing.T) {
	s, _ := seedBaitRuleTest(t)
	ctx := context.Background()
	// 生态关闭时分母等于传入基准和。
	keys := []string{"c.roach", "frog"}
	wts := []float64{30, 10}
	got := s.baitFirstDenominatorBase(ctx, fishRollContext{now: time.Now()}, keys, wts)
	if math.Abs(got-40) > 1e-9 {
		t.Fatalf("denom base=%v, want 40 (传入基准和)", got)
	}
	// 传入大基准时按原样求和。
	if got2 := s.baitFirstDenominatorBase(ctx, fishRollContext{now: time.Now()}, []string{"c.roach", "frog"}, []float64{300, 1}); math.Abs(got2-301) > 1e-9 {
		t.Fatalf("denom base=%v, want 301 (原样基准和)", got2)
	}
	// 手算核对：在场鱼 7+35+12=54，不叠任何昼夜系数。
	if got4 := s.baitFirstDenominatorBase(ctx, fishRollContext{now: time.Now()}, []string{"ruffe_n", "bream", "frog"}, []float64{7, 35, 12}); math.Abs(got4-54) > 1e-9 {
		t.Fatalf("denom base=%v, want 54 (7+35+12)", got4)
	}
	// 无效/禁用权重不计入分母。
	if got3 := s.baitFirstDenominatorBase(ctx, fishRollContext{now: time.Now()}, []string{"c.roach", "frog"}, []float64{0, -5}); got3 != 0 {
		t.Fatalf("invalid weights must not enter denom, got=%v", got3)
	}
}

// 分母只按手涂格筛选原始基准，不重算区域名册折算。
func TestBaitFirstPointDenominatorSkipsZoneFolding(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := context.Background()
	saveZoneForTest(t, db, store.FishZone{
		Loc: "rules-test", Name: "拟鲤增益区", Kind: "grid_rect",
		GX0: 2, GZ0: 2, GX1: 4, GZ1: 4, Mode: "boost", Boost: 3, KeepOthers: 0.5,
		Fish: []store.FishZoneFish{{FishKey: "c.roach", Weight: 2, Enabled: true}},
	})
	reloadZonesForTest(t, s)
	// 无手涂格时断言分母等于原始基准和。
	c := fishRollContext{loc: "level_900_rules", baits: []string{"rule_worm"}, now: time.Now(),
		x: 100, z: 100, hasPos: true, cache: newFishingRollCache()}
	_, _, got := s.baitFirstPointWeights(ctx, c, "rules-test",
		[]string{"c.roach", "frog"}, []float64{10, 10})
	if math.Abs(got-20) > 1e-9 {
		t.Fatalf("denom=%v, want 20 (原始基准和)，区域折算不应进分母", got)
	}
}

// 咬钩门剔除的「在场但不吃这款饵的鱼」仍计入分母。
func TestBaitFirstCandidateTableDenomIncludesBiteGateExcludedFish(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_ecology(fish_key,diet_json,enabled) VALUES
		('c.roach','{"worm":0.9,"lure":0.5}',1),
		('frog','{"worm":0.1,"lure":0.2}',1)`); err != nil {
		t.Fatal(err)
	}
	dbCtx, cancelDB := newDBContext()
	reloadErr := s.reloadFishEcologyCache(dbCtx)
	cancelDB()
	if reloadErr != nil {
		t.Fatal(reloadErr)
	}
	setBiteGateSwitch(t, s, "1")
	setBaitRuleTunable(t, s, "bite_gate_diet_floor", "0")
	// 两条鱼都手涂为在场基准权重 10。门开启会剔除 frog（拟饵非肉食）。
	for _, key := range []string{"c.roach", "frog"} {
		p := store.FishPaint{Loc: "rules-test", FishKey: key, Mode: "global",
			Weight: 10, Color: "#fff", Enabled: true}
		if err := db.SaveFishPaint(context.Background(), &p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	c := fishRollContext{
		loc: "level_900_rules", baits: []string{"rule_worm"}, now: time.Now(),
		x: 100, z: 100, hasPos: true, rigType: 12, cache: newFishingRollCache(),
	}
	statLoc := s.cachedResolveStatLoc(ctx, c, c.loc)
	cands, _, _, denom, ok := s.baitFirstCandidateTable(ctx, c, statLoc, neutralFishingSkillBonus())
	if !ok {
		t.Fatal("candidate table unavailable")
	}
	for _, cand := range cands {
		if cand.FishKey == "frog" {
			t.Fatal("test premise broken: frog should be excluded from candidates")
		}
	}
	if math.Abs(denom-20) > 1e-9 {
		t.Fatalf("denom=%v, want 20 (含被门剔除的 frog 10)，门剔除的鱼必须仍计入分母", denom)
	}
}

// 候选表分母取本格在场鱼：global 权重计入，area 本格没涂的不计入。
func TestBaitFirstCandidateTableDenomUsesPointFish(t *testing.T) {
	s, db := seedBaitRuleTest(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts)
		VALUES('rules-test','c.roach',30,1,'test',0),('rules-test','frog',10,1,'test',0)`); err != nil {
		t.Fatal(err)
	}
	// c.roach global=300 本格在场；frog area 深度带 [0,1]，本格 5 米带外。
	roach := store.FishPaint{Loc: "rules-test", FishKey: "c.roach", Mode: "global", Weight: 300, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &roach, "test"); err != nil {
		t.Fatal(err)
	}
	frog := store.FishPaint{Loc: "rules-test", FishKey: "frog", Mode: "area", Weight: 10,
		DepthBands: [][2]float64{{0, 1}}, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &frog, "test"); err != nil {
		t.Fatal(err)
	}
	c := fishRollContext{
		loc: "level_900_rules", baits: []string{"rule_worm"}, now: time.Now(),
		x: 12*paint.CellM + 4, z: 12*paint.CellM + 4, hasPos: true, depthCM: 500, cache: newFishingRollCache(),
	}
	statLoc := s.cachedResolveStatLoc(ctx, c, c.loc)
	_, _, _, denom, ok := s.baitFirstCandidateTable(ctx, c, statLoc, neutralFishingSkillBonus())
	if !ok {
		t.Fatal("candidate table unavailable")
	}
	// 分母应为 300。
	if math.Abs(denom-300) > 1e-9 {
		t.Fatalf("denom=%v, want 300 (本格在场鱼基准和)，不应含本格不出的 frog 10", denom)
	}
}

func TestBaitFirstTierBoundaries(t *testing.T) {
	_, db := seedBaitRuleTest(t)
	s := &Server{DB: db}
	for _, q := range []string{
		`INSERT INTO fish_ecology(fish_key,diet_json,enabled) VALUES
        ('pred','{"plant":0,"lure":0.6,"worm":0.09}',1),('mix','{"lure":0.6,"worm":0.1}',1)`,
		`INSERT INTO item_def(numeric_id,item_id,category,attrs_json) VALUES
        (999809,'craft_bait_dough_garlic',27,'{"fopbhlmkcpe":8}')`,
		`INSERT INTO companion_bait_fish(fish_key,bait_id,tier,evidence) VALUES
        ('pred','dough_garlic',3,1),('pred','rule_worm',1,1),
        ('mix','dough_garlic',2,1),('mix','craft_bait_dough_garlic',3,2)`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if !s.lureOnlyFish("pred") || s.lureOnlyFish("mix") {
		t.Fatal("unexpected lure-only diet")
	}
	s.rf4ShareLoaded, s.rf4ShareAt = true, time.Now()
	s.rf4ShareCache = map[string]map[string]float64{
		"pred": {"rule_worm": 6, "low": .5, "zero": 0, "one": 1, "five": 5, "dough_honey": 1, "craft_bait_med_testo": 8, "porridge_corn": 5},
	}
	for _, tc := range []struct {
		fish, bait string
		lure       bool
		want       int
	}{
		{"pred", "rule_worm", false, baitfirst.TierBad},
		{"pred", "dough_garlic", false, baitfirst.TierBad},
		{"mix", "dough_garlic", false, baitfirst.TierGood},
		{"pred", "low", true, baitfirst.TierBad},
		{"pred", "zero", true, baitfirst.TierBad},
		{"pred", "one", true, baitfirst.TierMid},
		{"pred", "five", true, baitfirst.TierGood},
		{"pred", "dough_honey", false, baitfirst.TierMid},
		{"pred", "craft_bait_kukuruz_kasha", false, baitfirst.TierGood},
		{"pred", "unknown", false, baitfirst.TierBad},
		{"mix", "unknown", true, baitfirst.TierBad},
	} {
		if got := s.baitFirstTier(tc.fish, tc.bait, fishRollContext{lureBait: tc.lure}); got != tc.want {
			t.Errorf("%s/%s: got %d, want %d", tc.fish, tc.bait, got, tc.want)
		}
	}
	if got := s.baitFirstTier("pred", "rule_lure", fishRollContext{lureBait: true}); got != baitfirst.TierGood && got != baitfirst.TierMid {
		t.Fatalf("unknown lure tier=%d", got)
	}
}

func TestBaitFirstDenomFloor(t *testing.T) {
	s, _ := seedBaitRuleTest(t)
	for _, tc := range []struct {
		enabled, raw string
		want         float64
	}{
		{"0", "80", 0}, {" 1.0 ", "80", 80}, {"1", "0.5", 124}, {"1", "-1", 124},
		{"1", "NaN", 124}, {"1", "1", 1}, {"1", "100000.1", 100000},
	} {
		setBaitRuleTunable(t, s, "bait_first_denom_floor_enabled", tc.enabled)
		setBaitRuleTunable(t, s, "bait_first_denom_floor", tc.raw)
		if got := s.baitFirstDenomFloor(); got != tc.want {
			t.Errorf("enabled=%q raw=%q: got %g, want %g", tc.enabled, tc.raw, got, tc.want)
		}
	}
}

func TestFishPaintKeepsPointAdjustments(t *testing.T) {
	s, db := seedFishZoneTest(t)
	ctx := t.Context()
	// 用两种鱼都接受的苍蝇，单独观察区域和食性倍率。
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO item_catalog(item_id,name_zh) VALUES('fly','苍蝇')`); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"c.roach", "frog"} {
		p := store.FishPaint{Loc: "rules-test", FishKey: key, Mode: "global", Weight: 10, Color: "#fff", Enabled: true}
		if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	saveZoneForTest(t, db, store.FishZone{
		Loc: "rules-test", Name: "拟鲤增益区", Kind: "grid_rect", GX0: 2, GZ0: 2, GX1: 4, GZ1: 4,
		Mode: "boost", Boost: 3, KeepOthers: .5, Enabled: true,
		Fish: []store.FishZoneFish{{FishKey: "c.roach", Weight: 2, Enabled: true}},
	})
	reloadZonesForTest(t, s)
	check := func(x, roach, frog, denom float64) {
		t.Helper()
		c := fishRollContext{loc: "level_900_rules", baits: []string{"fly"}, now: weatherTimeAt(12),
			x: x, z: 100, hasPos: true, cache: newFishingRollCache()}
		_, _, by, base, _ := s.baitFirstCandidateTable(ctx, c, "rules-test", neutralFishingSkillBonus())
		if math.Abs(by["c.roach"].Weight-roach) > 1e-9 || math.Abs(by["frog"].Weight-frog) > 1e-9 || base != denom {
			t.Errorf("预抽权重为 %v，分母 %v，期望拟鲤 %v、青蛙 %v、分母 %v", by, base, roach, frog, denom)
		}
		// 指定落点查鱼在常规判鱼抽样前截取结果，直接核对份额，避免随机误差。
		c.query = &fishQueryCapture{fish: "c.roach", grade: 1}
		s.rollFishWithRules(c.loc, "fly", 0, neutralFishingSkillBonus(), c)
		if want := roach / (roach + frog); math.Abs(c.query.selection-want) > 1e-9 {
			t.Errorf("常规判鱼拟鲤份额为 %v，期望 %v", c.query.selection, want)
		}
	}
	check(300, 10, 10, 20)
	check(100, 60, 5, 20)
	// 单票饵对青蛙只保留 10% 的权重。区域修正和食性折扣都只应进分子。
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_ecology(fish_key,diet_json,enabled) VALUES
  ('c.roach','{"worm":0.9}',1),('frog','{"worm":0.1}',1)`); err != nil {
		t.Fatal(err)
	}
	if err := s.reloadFishEcologyCache(ctx); err != nil {
		t.Fatal(err)
	}
	setBiteGateSwitch(t, s, "1")
	setBaitRuleTunable(t, s, "bite_gate_diet_floor", "0.1")
	check(100, 60, .5, 20)
	// 水域内已停用的鱼不能再通过鱼群基础权重回到候选或分母中。
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts)
  VALUES('rules-test','c.roach',1,1,'test',0),('rules-test','frog',0,0,'test',0)`); err != nil {
		t.Fatal(err)
	}
	check(100, 60, 0, 10)
}
