package gameserver

import (
	"maps"
	"reflect"
	"testing"

	"rf4server/internal/store"
)

func TestFishRosterOverrides(t *testing.T) {
	type weights = map[string]float64
	base := weights{"c.roach": 3, "frog": 1}
	// 未覆盖的 frog 仍为正，不能把它当作正权重覆盖。
	const inactive = "('rules-test','c.roach',0,1),('rules-test','extra',9,0)"
	kept := weights{"c.roach": 0, "frog": 1, "extra": 0}
	for _, tt := range []struct {
		name, rows                    string
		strict, distribution, weather string
		want                          weights
	}{
		{"empty", "", "0", "0", "0", base},
		{"read-error", "('rules-test','frog','invalid',1)", "0", "0", "0", base},
		{"existing", "('rules-test','c.roach',7.5,1)", "0", "0", "0", weights{"c.roach": 7.5, "frog": 1}},
		{"added", "('rules-test','extra',5,1)", "0", "0", "0", weights{"c.roach": 3, "frog": 1, "extra": 5}},
		{"mixed", `('rules-test','c.roach',8,0),('rules-test','frog',-1,1),
            ('rules-test','a',5,1),('rules-test','b',7,1),('rules-test','c',0,1),('rules-test','d',9,0)`,
			"0", "0", "0", weights{"c.roach": 0, "frog": 0, "a": 5, "b": 7, "c": 0, "d": 0}},
		{"restore", inactive, "0", "0", "0", base},
		{"strict", inactive, "1", "0", "0", kept},
		{"distribution", inactive, "0", "1", "0", kept},
		{"weather", inactive, "0", "0", "1", kept},
		{"strict-distribution", inactive, "1", "1", "0", kept},
		{"strict-weather", inactive, "1", "0", "1", kept},
		{"distribution-weather", inactive, "0", "1", "1", kept},
		{"all", inactive, "1", "1", "1", kept},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := rollPipelineFixture(t)
			c.loc, c.baits = rollGoldenLoc, []string{"rule_worm"}
			setBaitRuleSwitch(t, s, tt.strict)
			setBaitRuleTunable(t, s, "fish_distribution_enabled", tt.distribution)
			setBaitRuleTunable(t, s, "fish_weather_enabled", tt.weather)
			if tt.rows != "" {
				if _, err := s.DB.SQL.Exec("INSERT INTO fish_weight_override(loc,fish_key,weight,enabled) VALUES " + tt.rows); err != nil {
					t.Fatal(err)
				}
			}

			const loc = "rules-test"
			roster := c.cache.rosters[loc]
			r := dbFishRoll{s: s, statLoc: loc, strict: tt.strict == "1", distribution: tt.distribution == "1"}
			r.buildCandidates(t.Context(), roster)
			if len(r.keys) != len(tt.want) || len(r.wts) != len(r.keys) || r.keys[0] != "c.roach" || r.keys[1] != "frog" {
				t.Fatalf("keys=%v weights=%v want=%v", r.keys, r.wts, tt.want)
			}
			got := weights{}
			for i, key := range r.keys {
				got[key] = r.wts[i]
			}
			if !maps.Equal(got, tt.want) {
				t.Fatalf("weights=%v want=%v", got, tt.want)
			}

			// 无鱼群设置时，饵优先分母应等于普通派鱼在门前的权重和。
			var sum float64
			for _, w := range r.wts {
				sum += w
			}
			_, _, byKey, denom, ok := s.baitFirstCandidateTable(t.Context(), c, loc, neutralFishingSkillBonus())
			if !ok || byKey == nil || denom != sum {
				t.Fatalf("ok=%v byKey=%v denom=%v want=%v", ok, byKey, denom, sum)
			}
			if tt.distribution == "0" && byKey["c.roach"].Weight != tt.want["c.roach"] {
				t.Fatalf("bait-first c.roach=%v want=%v", byKey["c.roach"], tt.want["c.roach"])
			}
			r.keys[0], r.wts[0] = "changed", -1
			original := []*store.FishRosterRow{{FishKey: "c.roach", Catches: 3}, {FishKey: "frog", Catches: 1}}
			if !reflect.DeepEqual(roster, original) || !reflect.DeepEqual(c.cache.rosters[loc], original) {
				t.Fatalf("roster=%+v cache=%+v", roster, c.cache.rosters[loc])
			}
		})
	}
}

func TestFishRosterWithoutDB(t *testing.T) {
	r := dbFishRoll{s: &Server{}}
	r.buildCandidates(t.Context(), []*store.FishRosterRow{{FishKey: "frog", Catches: 2.5}})
	if len(r.keys) != 1 || len(r.wts) != 1 || r.keys[0] != "frog" || r.wts[0] != 2.5 {
		t.Fatalf("keys=%v weights=%v", r.keys, r.wts)
	}
}
