package gameserver

import (
	"math"
	"math/rand"
	"reflect"
	"testing"
	"time"

	"rf4server/internal/store"
)

// 固定时刻、候选顺序和随机流。GUID 也使用 math/rand，next 是返回后的首个 Int63。
const rollGoldenSeed = 20261104
const rollGoldenFirst = 2462687910882145237
const rollGoldenLoc = "level_900_rules"

func rollPipelineFixture(t *testing.T) (*Server, fishRollContext) {
	t.Helper()
	t.Setenv("GODEBUG", "randseednop=0")
	s, db := seedBaitWeightTest(t)
	setBaitRuleSwitch(t, s, "0")
	setBiteGateSwitch(t, s, "0")
	if _, err := db.SQL.Exec("DELETE FROM fish_weight_override WHERE loc='rules-test'"); err != nil {
		t.Fatal(err)
	}
	cache := newFishingRollCache()
	// 固定候选顺序，覆盖表仍从测试库实时读取。
	cache.rosters["rules-test"] = []*store.FishRosterRow{{FishKey: "c.roach", Catches: 3}, {FishKey: "frog", Catches: 1}}
	return s, fishRollContext{now: time.Unix(1735704000, 0).UTC(), cache: cache, runtime: &fishRollRuntime{}, audit: &fishRollAudit{}, gateBlocked: new(bool)}
}

func TestRollPipelineDB(t *testing.T) {
	for _, tt := range []struct {
		name      string
		cap, luck float64
		want      *RolledFish
		next      int64
		bites     int
	}{
		{name: "normal", next: 8010381174302647193, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 1186, Grade: 2, LengthM: 0.34523, FishGUID: "64181f0351a59ea7234450327d582996", BiteQuality: "solid", HookHoldP: 1}},
		{name: "luck", cap: .42, luck: 1, next: 1511248768889155858, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 405, Grade: 2, LengthM: 0.26273, FishGUID: "9df350e029d2921c965568f00b62b7fe", BiteQuality: "solid", HookHoldP: 1}},
		{name: "ratio", luck: 1, next: 6067682202614262490, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 643, Grade: 2, LengthM: 0.29548, FishGUID: "2b16818c96e29914351718ecda699f98", BiteQuality: "solid", HookHoldP: 1}},
		{name: "retry", cap: .5, next: 1511248768889155858, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 469, Grade: 2, LengthM: 0.27271, FishGUID: "9df350e029d2921c965568f00b62b7fe", BiteQuality: "solid", HookHoldP: 1}},
		{name: "restore", next: 8010381174302647193, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 1186, Grade: 2, LengthM: 0.34523, FishGUID: "64181f0351a59ea7234450327d582996", BiteQuality: "solid", HookHoldP: 1}},
		{name: "forced", next: 8010381174302647193, bites: 0, want: &RolledFish{Species: "frog", WeightG: 1625, Grade: 3, LengthM: 0.2515, FishGUID: "64181f0351a59ea7234450327d582996", BiteQuality: "solid", HookHoldP: 1}},
		{name: "promised", next: 8010381174302647193, bites: 0, want: &RolledFish{Species: "c.roach", WeightG: 1186, Grade: 2, LengthM: 0.34523, FishGUID: "64181f0351a59ea7234450327d582996", BiteQuality: "solid", HookHoldP: 1}},
		{name: "happy", next: 8010381174302647193, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 1186, Grade: 2, LengthM: 0.34523, FishGUID: "64181f0351a59ea7234450327d582996", BiteQuality: "solid", HookHoldP: 1}},
		{name: "hunt", next: 6067682202614262490, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 141, Grade: 1, LengthM: 0.20093, FishGUID: "2b16818c96e29914351718ecda699f98", BiteQuality: "solid", HookHoldP: 1, HookSpawnMatched: true, HuntStageKnown: true, HuntLoc: "original", HuntSpot: 0x200000000}},
		{name: "randomBite", next: 9096234990080600110, bites: 0, want: &RolledFish{Species: "c.roach", WeightG: 1186, Grade: 2, LengthM: 0.34523, FishGUID: "a7234450327d982996e02d5146589923", BiteQuality: "solid", HookHoldP: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := rollPipelineFixture(t)
			bonus := neutralFishingSkillBonus()
			bonus.TrophyLuck = tt.luck
			bites := 0
			c.forRig = true
			c.biteRoll = func() float64 {
				bites++
				if tt.name == "happy" {
					return .8
				}
				return 0
			}
			switch tt.name {
			case "ratio":
				setBaitRuleTunable(t, s, "grade_ratio_enabled", "1")
			case "retry":
				if _, err := s.DB.SQL.Exec("INSERT INTO species_weight(fish_key,trophy_g,trophy_line_g,super_trophy_line_g) VALUES('weight_heavy',10000,20000,40000)"); err != nil {
					t.Fatal(err)
				}
				c.cache.rosters["rules-test"] = []*store.FishRosterRow{{FishKey: "weight_heavy", Catches: 1e12}, {FishKey: "c.roach", Catches: 1}}
			case "restore":
				if _, err := s.DB.SQL.Exec("INSERT INTO fish_weight_override(loc,fish_key,weight,enabled) VALUES('rules-test','c.roach',0,0),('rules-test','frog',0,0),('rules-test','new',0,0)"); err != nil {
					t.Fatal(err)
				}
			case "forced":
				c.forcedSpecies = "frog"
				if _, err := s.DB.SQL.Exec("INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled) VALUES('rules-test','frog','area',10,1)"); err != nil {
					t.Fatal(err)
				}
				s.invalidateFishPaint()
				c.depthCM = 5000
				setBaitRuleTunable(t, s, "fish_distribution_enabled", "1")
			case "promised":
				c.lurePromised = true
			case "happy":
				setBaitRuleSwitch(t, s, "1")
				c.happyBite = .1
			case "hunt":
				c.uid = 731
				c.loc = "original"
				c.spot = 13
				setBaitRuleTunable(t, s, tunableHookSpawnMatchStrength, "1")
			case "randomBite":
				c.biteRoll = nil
			}
			rand.Seed(rollGoldenSeed)
			got := s.rollFishFromDBWithRules(rollGoldenLoc, "rule_worm", tt.cap, bonus, c)
			if tt.name == "forced" && s.fishPaintCache == nil {
				t.Fatal("预抽鱼仍需读取鱼群设置")
			}
			checkRollGolden(t, s, c, got, tt.want, tt.next, bites, tt.bites)
		})
	}
}

func TestRollPipelinePool(t *testing.T) {
	for _, tt := range []struct {
		name      string
		cap, luck float64
		want      *RolledFish
		next      int64
		bites     int
	}{
		{name: "default", next: 910295445842925727, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 175, Grade: 1, LengthM: 0.21227, FishGUID: "8af7ec77a2a4902b16818c96e2791435"}},
		{name: "luck", cap: .09, luck: 1, next: 9082500729624555966, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 83, Grade: 1, LengthM: 0.17561, FishGUID: "14351718ecda999f981f92e204a2da6a"}},
		{name: "strict", next: 910295445842925727, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 199, Grade: 1, LengthM: 0.21932, FishGUID: "8af7ec77a2a4902b16818c96e2791435"}},
		{name: "promised", next: 910295445842925727, bites: 0, want: &RolledFish{Species: "c.roach", WeightG: 175, Grade: 1, LengthM: 0.21227, FishGUID: "8af7ec77a2a4902b16818c96e2791435"}},
		{name: "randomBite", next: 6067682202614262490, bites: 0, want: &RolledFish{Species: "c.roach", WeightG: 336, Grade: 2, LengthM: 0.25055, FishGUID: "2b16818c96e29914351718ecda699f98"}},
		{name: "hunt", next: 910295445842925727, bites: 1, want: &RolledFish{Species: "c.roach", WeightG: 175, Grade: 1, LengthM: 0.21227, FishGUID: "8af7ec77a2a4902b16818c96e2791435", HuntStageKnown: true, HuntLoc: "unmapped-pool", HuntSpot: 0x200000000}},
		{name: "cap", cap: .03, next: rollGoldenFirst, bites: 0},
		{name: "gate", cap: .045, next: rollGoldenFirst, bites: 0},
		{name: "distribution", next: rollGoldenFirst, bites: 0},
		{name: "strictEmpty", next: rollGoldenFirst, bites: 0},
		{name: "reject", next: 1034767741482804293, bites: 1},
		{name: "NaN", next: 5827838935521097610, bites: 1},
		{name: "+Inf", next: 5827838935521097610, bites: 1},
		{name: "1e300", next: 5827838935521097610, bites: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := rollPipelineFixture(t)
			bonus := neutralFishingSkillBonus()
			bonus.TrophyLuck = tt.luck
			bites := 0
			c.forRig = true
			c.biteRoll = func() float64 {
				bites++
				if tt.name == "reject" {
					return 1
				}
				return 0
			}
			c.loc = "original"
			switch tt.name {
			case "strict":
				setBaitRuleSwitch(t, s, "1")
				c.baits = []string{"rule_worm"}
			case "strictEmpty":
				setBaitRuleSwitch(t, s, "1")
				c.baits = []string{}
			case "gate":
				setBiteGateSwitch(t, s, "1")
				c.baits = []string{"rule_lure"}
				c.cache.fishEcologyLoaded["freshwater_mussel"] = true
			case "distribution":
				setBaitRuleTunable(t, s, "fish_distribution_enabled", "1")
			case "promised":
				c.lurePromised = true
			case "randomBite":
				c.biteRoll = nil
			case "hunt":
				c.uid = 731
				c.spot = 13
			case "NaN", "+Inf", "1e300":
				setBaitRuleTunable(t, s, "fish_weight_scale", tt.name)
			}
			rand.Seed(rollGoldenSeed)
			got := s.rollFishPoolsWithRules("unmapped-pool", tt.cap, bonus, c)
			checkRollGolden(t, s, c, got, tt.want, tt.next, bites, tt.bites)
		})
	}
}

func checkRollGolden(t *testing.T, s *Server, c fishRollContext, got, want *RolledFish, next int64, bites, wantBites int) {
	t.Helper()
	r := rand.Int63()
	if c.audit.runtime != c.runtime || !reflect.DeepEqual(got, want) || r != next || bites != wantBites || c.audit.emptyReason != "" || *c.gateBlocked {
		t.Errorf("got %+v next=%d bites=%d audit=%+v blocked=%v want %+v next=%d bites=%d", got, r, bites, c.audit, *c.gateBlocked, want, next, wantBites)
	}
	if c.uid > 0 && got != nil {
		mu := &s.huntLocks[uint8(c.uid)]
		if !mu.TryLock() {
			t.Fatal("hunt lock held after return")
		}
		mu.Unlock()
		h := s.loadFishHuntState(t.Context(), c.uid, got.HuntLoc, got.HuntSpot)
		if h.ValidBites != 1 {
			t.Fatalf("hunt bites=%d", h.ValidBites)
		}
	}
}

func TestRollPipelineDBEmpty(t *testing.T) {
	for _, tt := range []struct {
		name, reason string
		blocked      bool
	}{
		{"gate", "食性/水层硬门", true},
		{"zone", "区域名册（独占区无交集）", true},
		{"paint", "鱼群设置分布（全被过滤）", true},
		{"strict", "饵料规则（strict）", false},
		{"distribution", "分布散布（本时段本格无鱼）", false},
		{"environment", "生态/窝料权重归零", false},
		{"reject", "逐鱼吃口骰未过", false},
		{"missing", "", false}, {"cap", "", false}, {"roster", "", false}, {"location", "", false}, {"weight", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := rollPipelineFixture(t)
			c.cache.rosters["rules-test"] = c.cache.rosters["rules-test"][:1]
			capKg := 0.
			switch tt.name {
			case "gate":
				setBiteGateSwitch(t, s, "1")
				c.baits = []string{"rule_lure"}
				c.cache.rosters["rules-test"][0].FishKey = "crucian"
			case "zone":
				c.hasPos = true
				saveZoneForTest(t, s.DB, store.FishZone{Loc: "rules-test", Name: "空区", Kind: "grid_rect", GX1: 9, GZ1: 9, Mode: "exclusive", Enabled: true, Fish: []store.FishZoneFish{{FishKey: "burbot", Weight: 1, Enabled: true}}})
				reloadZonesForTest(t, s)
			case "paint":
				c.depthCM = 5000
				s.fishPaintCache = map[string]map[string]store.FishPaint{"rules-test": {"c.roach": {Enabled: true, Mode: "area", Weight: 40, DepthBands: [][2]float64{{1, 10}}}}}
				s.fishPaintAt = time.Now()
			case "strict":
				setBaitRuleSwitch(t, s, "1")
				c.baits = []string{}
			case "distribution", "environment":
				if _, err := s.DB.SQL.Exec("INSERT INTO fish_weight_override(loc,fish_key,weight,enabled) VALUES('rules-test','c.roach',0,0)"); err != nil {
					t.Fatal(err)
				}
				if tt.name == "distribution" {
					setBaitRuleTunable(t, s, "fish_distribution_enabled", "1")
				} else {
					setBaitRuleTunable(t, s, "fish_weather_enabled", "1")
				}
			case "reject":
				c.forRig = true
				c.biteRoll = func() float64 { return 1 }
			case "missing":
				c.forcedSpecies = "missing"
			case "cap":
				capKg = .0009
			case "weight":
				capKg = .001
			case "roster":
				c.cache.rosters["rules-test"] = nil
			case "location":
				c.cache.statLocs[rollGoldenLoc] = ""
			}
			rand.Seed(rollGoldenSeed)
			f := s.rollFishFromDBWithRules(rollGoldenLoc, "rule_worm", capKg, neutralFishingSkillBonus(), c)
			next := rand.Int63()
			wantNext := int64(rollGoldenFirst)
			switch tt.name {
			case "reject":
				wantNext = 8696069697862309988
			case "weight":
				wantNext = 1034767741482804293
			}
			if next != wantNext {
				t.Errorf("next=%d want %d", next, wantNext)
			}
			if f != nil || c.audit.emptyReason != tt.reason || *c.gateBlocked != tt.blocked {
				t.Fatalf("fish=%+v reason=%q blocked=%v", f, c.audit.emptyReason, *c.gateBlocked)
			}
		})
	}
}

func TestRollPipelineQuery(t *testing.T) {
	for _, tt := range []struct {
		name                                                              string
		selection, acceptance, gradeShare, fishShare, chance, probability float64
		weights                                                           []fishQueryRegionalWeight
	}{
		{"db", .96380131161168, .8213971014492754, .9400442705954951, .997491442709508, .706988893179854, 0, nil},
		{"regional", .9781675969168849, .8213971014492754, .9400442705954951, .9985077237712607, .7175271690928101, .95, []fishQueryRegionalWeight{{"c.roach", 3.8643, .8213971014492754}, {"frog", .08625, .055}}},
		{"companion", .995798973082309, 1, .9400442705954951, .995798973082309, .9360951193109023, 1, []fishQueryRegionalWeight{{"c.roach", 192, 1}, {"frog", .81, 1}}},
		{"hotspot", .9944064636420137, 1, .9400442705954951, .9944064636420137, .9347860987898025, 1, []fishQueryRegionalWeight{{"c.roach", 160, 1}, {"frog", .9, 1}}},
		{"pool", 1, .6459710144927535, .8161868321066179, 1, .5008713841539617, .95, []fishQueryRegionalWeight{{"c.roach", 1.013, .6459710144927535}}},
		{"poolNilBaits", .25, .6376811594202899, .7277416356877323, .25, .11021594337589569, .95, []fishQueryRegionalWeight{
			{"crucian", 1, .6376811594202899}, {"c.roach", 1, .6376811594202899}, {"perch", 1, .6376811594202899}, {"freshwater_mussel", 1, .6376811594202899}}},
	} {
		name := tt.name
		t.Run(name, func(t *testing.T) {
			s, c := rollPipelineFixture(t)
			c.forRig = true
			c.happyBite = .1
			c.biteRoll = func() float64 { t.Fatal("query called biteRoll"); return 0 }
			c.query = &fishQueryCapture{fish: "c.roach", grade: 2, regional: name != "db"}
			c.baits = []string{"rule_worm"}
			switch name {
			case "regional", "db":
				setBaitRuleSwitch(t, s, "1")
				setBaitRuleTunable(t, s, "fish_distribution_enabled", "1")
			case "companion":
				c.baits = []string{"rule_other", "rule_worm"}
				c.baitScores = map[string]baitScores{}
				setBaitRuleTunable(t, s, "bait_pref_scale", "2")
			case "hotspot":
				c.x, c.z, c.hasPos = 4, 4, true
				var cells []store.WaterCell
				for x := range 40 {
					cells = append(cells, store.WaterCell{GX: x, Kind: "river", Depth: 10})
				}
				if err := s.DB.ReplaceFishWaterCells(t.Context(), "rules-test", cells); err != nil {
					t.Fatal(err)
				}
				if _, err := s.DB.SQL.Exec(`INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled,zone_enabled,zone_fixed_points_json) VALUES('rules-test','c.roach','global',10,1,1,'[{"x":4,"z":4,"radius":2,"shape":"round","active":true}]')`); err != nil {
					t.Fatal(err)
				}
				s.invalidateFishPaint()
			case "pool", "poolNilBaits":
				setBaitRuleSwitch(t, s, "1")
				if name == "poolNilBaits" {
					c.baits = nil
				}
			}
			rand.Seed(rollGoldenSeed)
			var f *RolledFish
			if name == "pool" || name == "poolNilBaits" {
				f = s.rollFishPoolsWithRules("unmapped-pool", .45, neutralFishingSkillBonus(), c)
			} else {
				f = s.rollFishFromDBWithRules(rollGoldenLoc, c.baits[0], .45, neutralFishingSkillBonus(), c)
			}
			q := c.query
			near := func(a, b float64) bool { return math.Abs(a-b) < 1e-12 }
			if !near(q.selection, tt.selection) || !near(q.acceptance, tt.acceptance) || !near(q.gradeShare, tt.gradeShare) || !near(q.fishShare, tt.fishShare) || !near(q.chance, tt.chance) || !near(q.biteProbability, tt.probability) || len(q.regionalWeights) != len(tt.weights) {
				t.Fatalf("query=%+v want %+v", q, tt)
			}
			for i, want := range tt.weights {
				got := q.regionalWeights[i]
				if got.key != want.key || !near(got.weight, want.weight) || !near(got.acceptance, want.acceptance) {
					t.Errorf("weight[%d]=%+v want %+v", i, got, want)
				}
			}
			if name == "companion" {
				want := map[string]baitScores{"c.roach": {ids: c.baits, weights: []float64{4, 64}}, "frog": {ids: c.baits, weights: []float64{.81, .81}}}
				if !reflect.DeepEqual(c.baitScores, want) {
					t.Errorf("scores=%+v", c.baitScores)
				}
			}
			if f != nil || rand.Int63() != rollGoldenFirst || c.audit.runtime != c.runtime || *c.gateBlocked || c.audit.emptyReason != "" {
				t.Fatalf("fish=%+v audit=%+v", f, c.audit)
			}
		})
	}
}
