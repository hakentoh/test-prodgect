package admin

import (
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"rf4server/internal/ecology/baitfirst"
)

func TestPreviewTier(t *testing.T) {
	const diet = `{"lure":0.6,"plant":0.09}`
	cand := baitCatalogEntry{ItemID: "lure", Category: 17, Sub: 1}
	for _, tc := range []struct {
		name string
		ev   []baitDropEvidence
		pct  float64
		best int
	}{
		{"no sample", nil, -1, 0},
		{"zero", nil, 0, 0},
		{"low", nil, .5, 0},
		{"mid", nil, 1, 0},
		{"good", nil, 5, 0},
		{"bad evidence", []baitDropEvidence{{bait: "lure", tier: 1}}, 5, baitfirst.TierBad},
		{"best evidence", []baitDropEvidence{{bait: "lure", tier: 2}, {bait: "lure", tier: 3}}, .5, baitfirst.TierGood},
	} {
		data := baitDropData{evidence: tc.ev}
		if tc.pct >= 0 {
			data.byID = map[string]float64{"lure": tc.pct}
		}
		want := baitfirst.ClassifyTier(len(tc.ev) > 0, tc.best, tc.pct, tc.pct >= 0, true, true, nil)
		got := previewTier("lure", "lure", data, diet, true, true)
		evaluated, _, _ := baitDropEvaluate("测试鱼", "lure", cand, data, diet, true)
		if got != want || evaluated != want {
			t.Errorf("%s: preview=%d evaluated=%d want=%d", tc.name, got, evaluated, want)
		}
	}
}

func TestPreviewTierAliases(t *testing.T) {
	const id = "craft_bait_dough_garlic"
	data := baitDropData{
		byID:        map[string]float64{"dough_garlic": 5},
		byCanonical: map[string]float64{id: 5},
	}
	if got := previewTier(id, id, data, "", false, false); got != baitfirst.TierGood {
		t.Fatalf("alias fallback tier=%d", got)
	}
	data.plantBoilie = map[string]bool{id: true}
	for _, tier := range []int{2, 3} {
		data.evidence = []baitDropEvidence{{bait: "dough_garlic", tier: tier}}
		if got := previewTier(id, id, data, "", false, true); got != baitfirst.TierBad {
			t.Errorf("carnivore evidence %d: got tier %d", tier, got)
		}
	}
}

func TestFishPointTierEndpoints(t *testing.T) {
	db := testDB(t)
	if err := db.EnsureAdmin(t.Context(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	// 5/1000 达到样本门槛但低于 1%。4/1000 仍按未知处理。
	// 蒜味面团的别名故意标为虫饵，验证判档还会检查标准定义。
	for _, q := range []string{
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES ('lake','pred','测试鱼',1,1)`,
		`INSERT INTO loc_fish(loc,fish_key,catches) VALUES ('lake','pred',20)`,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled) VALUES ('lake','pred','global',10,1)`,
		`INSERT INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled) VALUES ('pred','{"lure":1,"plant":0}','[1,1,1,1]',15,1)`,
		`INSERT INTO item_def(numeric_id,item_id,category,attrs_json) VALUES
        (999911,'low',17,'{"mbemakijdeh":1}'),(999912,'unknown',17,'{"mbemakijdeh":1}'),
        (999913,'dough_garlic',27,'{"fopbhlmkcpe":6}'),(999914,'craft_bait_dough_garlic',27,'{"fopbhlmkcpe":8}'),
        (999915,'rare',17,'{"mbemakijdeh":1}'),(999916,'craft_bait_med_testo',27,'{"fopbhlmkcpe":6}')`,
		`INSERT INTO item_catalog(item_id,name_zh) VALUES ('dough_garlic','A'),('craft_bait_dough_garlic','Z')`,
		`INSERT INTO companion_bait_fish(bait_id,fish_key,tier,evidence) VALUES ('craft_bait_dough_garlic','pred',3,20)`,
		`WITH RECURSIVE series(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM series WHERE i<1000)
        INSERT INTO rf4records_catch(fish_name_en,fish_key,bait_name,bait_id,weight_g,fetched_at)
        SELECT 'Pred','pred','Sample',CASE WHEN i<=5 THEN 'low' WHEN i<=9 THEN 'rare' WHEN i<=19 THEN 'dough_honey'
        WHEN i<=79 THEN 'craft_bait_med_testo' ELSE 'other' END,i,'2026-01-01' FROM series`,
		`INSERT OR REPLACE INTO tunables(key,value) VALUES ('bait_first_denom_floor_enabled',' 1.0 '),('bait_first_denom_floor','0.5'),
        ('bite_pace_enabled','1'),('bait_share_min_count','5')`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	base, token := startQueueTestServer(t, db)
	client := &http.Client{Timeout: 15 * time.Second}
	get := func(endpoint, query string, out any) {
		t.Helper()
		req, err := http.NewRequest("GET", base+"/api/fish/"+endpoint+"?loc=lake&gx=0&gz=0&"+query, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %s", endpoint, resp.Status)
		}
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		bait string
		want int
	}{
		{"low", baitfirst.TierBad}, {"unknown", baitfirst.TierMid}, {"rare", baitfirst.TierMid},
		{"dough_garlic", baitfirst.TierBad}, {"dough_honey", baitfirst.TierMid}, {"craft_bait_med_testo", baitfirst.TierGood},
	} {
		var drop struct {
			Floor float64 `json:"denom_floor"`
			Denom float64
			Rows  []baitDropWeightRow
		}
		get("bait-drop-weights", "bait="+tc.bait, &drop)
		if drop.Floor != 124 || drop.Denom != 124 || len(drop.Rows) != 1 || drop.Rows[0].Tier != tc.want || drop.Rows[0].Weight <= 0 ||
			math.Abs(drop.Rows[0].Share-drop.Rows[0].Weight/124*100) > 1e-10 {
			t.Errorf("%s: got %+v, want tier %d and denominator 124", tc.bait, drop, tc.want)
		}
	}
	var ranks struct {
		Denom float64
		Rows  []fishBaitRankRow
	}
	get("fish-bait-ranks", "fish_key=pred", &ranks)
	want := map[string]int{"low": 2, "unknown": 1, "rare": 1, "dough_garlic": 2, "craft_bait_med_testo": 0}
	for _, row := range ranks.Rows {
		tier, ok := want[row.ItemID]
		if !ok || row.Tier != tier || ranks.Denom != 124 || math.Abs(row.Share-row.Weight/124*100) > 1e-10 {
			t.Errorf("rank %+v", row)
		}
		if row.ItemID == "dough_garlic" && (row.Strength != .6 || row.EvidenceTier != 3 || row.Reason != "玩家实测常用") {
			t.Errorf("verdict changed: %+v", row)
		}
		delete(want, row.ItemID)
	}
	if len(want) > 0 {
		t.Errorf("missing ranks: %v", want)
	}
	// 24 小时共 3600 秒，单竿份额 1/124，按每档周期和命中率折算。
	for _, tc := range []struct {
		bait         string
		tier         int
		wait, target float64
	}{{"unknown", baitfirst.TierMid, 35, .3}, {"low", baitfirst.TierBad, 40, .1}} {
		var expect hotspotCatchExpectResponse
		get("hotspot-catch-expect", "bait="+tc.bait, &expect)
		if expect.BaitTier != tc.tier || expect.MeanWaitSec != tc.wait || expect.All.Target != tc.target {
			t.Errorf("%s: %+v", tc.bait, expect)
		}
	}
}
