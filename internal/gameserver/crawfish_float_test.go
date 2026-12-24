package gameserver

import (
	"slices"
	"testing"
	"time"
)

func TestCrawfishFloatCandidates(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	setBaitRuleSwitch(t, s, "1")
	// 白河无实测水深。静态库中苍蝇和蜉蝣有历史记录，不能据此重新入池。
	for _, gate := range []string{"0", "1"} {
		setBiteGateSwitch(t, s, gate)
		for _, id := range []string{"fly", "gadfly", "gadfly_little", "mayfly", "worm_01", "naiad"} {
			c := fishRollContext{loc: "level_010_belaya", now: time.Now(), rigType: 1, depthCM: 18,
				baits: []string{id}, cache: newFishingRollCache(), pityEnv: true}
			want := id == "worm_01" || id == "naiad"
			r := dbFishRoll{s: s, c: c, strict: true}
			roster := r.loadRoster(t.Context(), c.loc)
			r.buildCandidates(t.Context(), roster)
			if !slices.Contains(r.keys, "crawfish") {
				t.Fatal("白河名册缺河螯虾")
			}
			got := r.applyGates(t.Context()) && r.applyBaitRules() && slices.Contains(r.keys, "crawfish")
			if got != want {
				t.Errorf("普通判鱼 gate=%s bait=%s got=%v want=%v", gate, id, got, want)
			}
			_, _, byKey, _, ok := s.baitFirstCandidateTable(t.Context(), c, r.statLoc, neutralFishingSkillBonus())
			if _, got := byKey["crawfish"]; !ok || got != want {
				t.Errorf("饵优先 gate=%s bait=%s ok=%v got=%v want=%v", gate, id, ok, got, want)
			}
		}
	}
}

func TestCrawfishBottomDistance(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	setBiteGateSwitch(t, s, "1")
	for _, tc := range []struct {
		rig, depth int64
		water      float64
		bait       string
		want       bool
	}{
		{1, 18, 2, "worm_01", false},
		{1, 18, .20, "worm_01", true},
		{2, 18, .28, "worm_01", true},
		{2, 18, .281, "worm_01", false},
		{1, 18, .18, "fly", false},
		{1, 18, 0, "gadfly", false},
		{1, 18, 0, "worm_01", true},
		{1, 0, 2, "worm_01", true},
		{12, 18, 2, "worm_01", true},
	} {
		blocked := false
		c := fishRollContext{rigType: tc.rig, depthCM: tc.depth, measuredWaterDepthM: tc.water,
			baits: []string{tc.bait}, pityEnv: true, gateBlocked: &blocked, now: time.Now()}
		r := dbFishRoll{s: s, c: c, statLoc: "白河", keys: []string{"crawfish"}, wts: []float64{1}}
		if got := r.applyGates(t.Context()); got != tc.want || blocked == tc.want {
			t.Errorf("%+v got=%v gateBlocked=%v", tc, got, blocked)
		}
	}
	setBiteGateSwitch(t, s, "0")
	c := fishRollContext{rigType: 1, depthCM: 18, measuredWaterDepthM: 2, baits: []string{"fly"}}
	r := dbFishRoll{s: s, c: c, statLoc: "白河", keys: []string{"crawfish"}, wts: []float64{1}}
	if !r.applyGates(t.Context()) || !r.applyBaitRules() {
		t.Fatal("关闭硬门和食性规则时应保留原候选")
	}
}

func TestCrawfishBaitRules(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	setBaitRuleSwitch(t, s, "1")
	for _, id := range []string{
		"worm_01", "muckworm", "worm_sur", "worm_msor", "worm_orlen", "vypolzok_01",
		"bloodworm", "naiad", "fish_pieces", "fb_mussel", "unio_crassus", "crawfish_meat", "bread",
	} {
		c := fishRollContext{rigType: 12, baits: []string{id}}
		k, _ := s.filterFishBaitSet("白河", c.baits, []string{"crawfish"}, []float64{1}, time.Now(), c)
		if (len(k) == 1) != (id != "bread") {
			t.Errorf("底钓 %s 候选=%v", id, k)
		}
	}
	for _, ids := range [][]string{{"fly", "worm_01"}, {"worm_01", "fly"}} {
		c := fishRollContext{rigType: 1, baits: ids, baitScores: make(map[string]baitScores)}
		s.filterFishBaitSet("白河", ids, []string{"crawfish"}, []float64{1}, time.Now(), c)
		if got := c.baitScores["crawfish"].ids; !slices.Equal(got, []string{"worm_01"}) {
			t.Errorf("组合饵 %v 应只归属蚯蚓，得到 %v", ids, got)
		}
	}
	p := defaultFishEcology("crawfish")
	if p.LayerMin != .90 || p.LayerPref != .98 || p.LayerMax != 1 {
		t.Errorf("河螯虾水层 %g/%g/%g", p.LayerMin, p.LayerPref, p.LayerMax)
	}
}

func TestCrawfishMixedBaitAttribution(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	setBaitRuleSwitch(t, s, "0")
	for _, gate := range []string{"0", "1"} {
		setBiteGateSwitch(t, s, gate)
		for _, scale := range []string{"0", "1"} {
			setBaitRuleTunable(t, s, "bait_pref_scale", scale)
			c := fishRollContext{rigType: 1, depthCM: 18, baits: []string{"fly", "worm_01"},
				now: time.Now(), forcedSpecies: "crawfish", cache: newFishingRollCache()}
			for range 20 {
				f := s.rollFishForHook("level_010_belaya", 0, neutralFishingSkillBonus(), c)
				if f == nil || f.Species != "crawfish" || f.BaitItem != "worm_01" {
					t.Fatalf("组合饵应归属蚯蚓，gate=%s scale=%s fish=%+v", gate, scale, f)
				}
			}
		}
	}
}

func TestCrawfishMixedBottomBaitGate(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	setBiteGateSwitch(t, s, "1")
	setBaitRuleSwitch(t, s, "1")
	c := fishRollContext{rigType: 12, baits: []string{"fly", "worm_01"}, now: time.Now(), cache: newFishingRollCache()}
	r := dbFishRoll{s: s, c: c, statLoc: "白河", keys: []string{"crawfish"}, wts: []float64{1}}
	if !r.applyGates(t.Context()) || len(r.keys) != 1 || r.keys[0] != "crawfish" {
		t.Fatalf("底钓混挂成虫与蚯蚓时，硬门不应整鱼剔除河螯虾: keys=%v", r.keys)
	}
	for _, rules := range []string{"0", "1"} {
		setBaitRuleSwitch(t, s, rules)
		for _, gate := range []string{"0", "1"} {
			setBiteGateSwitch(t, s, gate)
			c := fishRollContext{rigType: 12, baits: []string{"fly", "worm_01"},
				now: time.Now(), forcedSpecies: "crawfish", cache: newFishingRollCache()}
			for range 20 {
				f := s.rollFishForHook("level_010_belaya", 0, neutralFishingSkillBonus(), c)
				if f == nil || f.Species != "crawfish" || f.BaitItem != "worm_01" {
					t.Fatalf("底钓组合饵应归属蚯蚓，rules=%s gate=%s fish=%+v", rules, gate, f)
				}
			}
		}
	}
}
