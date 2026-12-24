package admin

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
)

// TestHotspotDiagnosticsDisabledPaintAndBoostSource 锁定 00120 总开关移除后的两个诊断口径：
//  1. enabled=0 的画笔即使保留 zone_enabled 与固定点也不参与诊断热点折算（与判鱼一致）；
//  2. 诊断倍率以已物化的 fish_active_boost.boost 为准（手改基础值后不再按权重/来源前缀重算），
//     缺行回退使用 tunable fish_hotspot_boost_base（与判鱼侧同源）。
func TestHotspotDiagnosticsDisabledPaintAndBoostSource(t *testing.T) {
	db := testDB(t)
	if _, err := db.SQL.Exec(`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES
			('lake','off','禁用画笔鱼',1,1),('lake','hot','正常热点鱼',1,1);
		INSERT INTO loc_fish(loc,fish_key,catches) VALUES('lake','off',99),('lake','hot',20);
		INSERT INTO fish_water_mask(loc,gx,gz,depth) VALUES('lake',0,0,3),('lake',1,0,3),('lake',2,0,3),('lake',3,0,3);
		INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled,zone_enabled,zone_depth_bands_json,zone_fixed_points_json) VALUES
			('lake','off','global',10,0,1,'[]','[{"x":4,"z":4,"radius":2,"shape":"lure","active":true}]'),
			('lake','hot','global',20,1,1,'[]','[{"x":4,"z":4,"radius":2,"shape":"lure","active":true}]');
		INSERT INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled) VALUES
			('hot','{}','[0.5,0.5,0.5,0.5]',15,1);
		INSERT OR REPLACE INTO tunables(key,value) VALUES('fish_hotspot_boost_base','8')`); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(config.Admin{JWTSecret: "test"}, db, logging.Discard(), WebFS())
	ctx := context.Background()
	q := fishPointQuery{endpoint: pointBaitDrop, loc: "lake", gx: 0, gz: 0}
	pt := srv.loadFishPointContext(ctx, q)
	if pt == nil {
		t.Fatal("名册为空")
	}
	byKey := func(pt *fishPointContext) map[string]fishPointWeight {
		rows, _ := pt.computeWeights(4, 4)
		m := map[string]fishPointWeight{}
		for _, r := range rows {
			m[r.key] = r
		}
		return m
	}
	first := byKey(pt)
	if off := first["off"]; off.baseW != 99 || off.hotW != 99 || off.hotspotApplied {
		t.Fatalf("enabled=0 的画笔不应参与诊断热点折算: %+v", off)
	}
	if got := pt.boostByFish["hot"]; math.Abs(got-4) > 1e-9 {
		t.Fatalf("缺行回退应按 tunable 8 ÷ 昼夜四项和 2 = 4，实得 %v", got)
	}
	if hot := first["hot"]; math.Abs(hot.hotW-80) > 1e-9 {
		t.Fatalf("正常热点鱼热权重应为 20×4=80，实得 %v", hot.hotW)
	}

	// 手改基础值 12 → 物化倍率 6；source 仍是 fish_config_all 自动前缀，诊断必须读库值 6。
	if _, err := db.SQL.Exec(`INSERT INTO fish_active_boost(loc,fish_key,boost,boost_base,boost_base_manual,rarity_class,source,updated_ts)
		VALUES('lake','hot',6,12,1,4,'fish_config_all_manual_test',0)`); err != nil {
		t.Fatal(err)
	}
	pt2 := srv.loadFishPointContext(ctx, q)
	if got := pt2.boostByFish["hot"]; math.Abs(got-6) > 1e-9 {
		t.Fatalf("诊断应读取已物化的 boost=6，实得 %v", got)
	}
	if hot := byKey(pt2)["hot"]; math.Abs(hot.hotW-120) > 1e-9 {
		t.Fatalf("手改基础值后热权重应为 20×6=120，实得 %v", hot.hotW)
	}
}

// TestHotspotCatchExpectDisabledPaintEffectiveBoost 锁定 hotspot-catch-expect 响应级口径：
// enabled=0 或 zone_enabled=0 的目标鱼即使配置了热点固定点与倍率，effective_boost 也必须为 0，
// 否则会与同一响应里的 cell_factor=1 / zone_cells=0 自相矛盾（复评 P2）。
func TestHotspotCatchExpectDisabledPaintEffectiveBoost(t *testing.T) {
	db := testDB(t)
	if err := db.EnsureAdmin(t.Context(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES
			('lake','off','禁用画笔鱼',1,1),('lake','zoneoff','关闭热点鱼',1,1),('lake','hot','正常热点鱼',1,1)`,
		`INSERT INTO loc_fish(loc,fish_key,catches) VALUES('lake','off',99),('lake','zoneoff',30),('lake','hot',20)`,
		`INSERT INTO fish_water_mask(loc,gx,gz,depth) VALUES('lake',0,0,3),('lake',1,0,3),('lake',2,0,3),('lake',3,0,3)`,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled,zone_enabled,zone_depth_bands_json,zone_fixed_points_json) VALUES
			('lake','off','global',10,0,1,'[]','[{"x":4,"z":4,"radius":2,"shape":"lure","active":true}]'),
			('lake','zoneoff','global',10,1,0,'[]','[{"x":4,"z":4,"radius":2,"shape":"lure","active":true}]'),
			('lake','hot','global',20,1,1,'[]','[{"x":4,"z":4,"radius":2,"shape":"lure","active":true}]')`,
		`INSERT INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled) VALUES
			('off','{"worm":1}','[0.5,0.5,0.5,0.5]',15,1),
			('zoneoff','{"worm":1}','[0.5,0.5,0.5,0.5]',15,1),
			('hot','{"worm":1}','[0.5,0.5,0.5,0.5]',15,1)`,
		`INSERT INTO item_def(numeric_id,item_id,category,attrs_json) VALUES(999901,'worm',27,'{"fopbhlmkcpe":6}')`,
		`INSERT INTO item_catalog(item_id,name_zh) VALUES('worm','蚯蚓')`,
		`INSERT INTO companion_bait_fish(bait_id,fish_key,tier,evidence) VALUES
			('worm','off',2,100),('worm','zoneoff',2,100),('worm','hot',2,100)`,
		`INSERT INTO rf4records_catch(fish_name_en,fish_key,bait_name,bait_id,weight_g,fetched_at) VALUES
			('Off','off','Worm','worm',100,'2026-01-01'),
			('ZoneOff','zoneoff','Worm','worm',100,'2026-01-01'),
			('Hot','hot','Worm','worm',100,'2026-01-01')`,
		`INSERT OR REPLACE INTO tunables(key,value) VALUES('fish_hotspot_boost_base','8'),('bite_pace_enabled','1')`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatalf("seed %s: %v", q, err)
		}
	}

	base, token := startQueueTestServer(t, db)
	client := &http.Client{Timeout: 15 * time.Second}
	get := func(fishKey string) hotspotCatchExpectResponse {
		t.Helper()
		req, err := http.NewRequest("GET", base+"/api/fish/hotspot-catch-expect?loc=lake&gx=0&gz=0&fish_key="+fishKey+"&bait=worm", nil)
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
			body, _ := json.Marshal(resp.Status)
			t.Fatalf("%s: status %s", fishKey, body)
		}
		var out hotspotCatchExpectResponse
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	for _, key := range []string{"off", "zoneoff"} {
		if got := get(key); got.EffectiveBoost != 0 || got.CellFactor != 1 || got.ZoneCells != 0 {
			t.Errorf("%s: 禁用/关闭热点的画笔不应上报有效倍率: %+v", key, got)
		}
	}
	if got := get("hot"); got.EffectiveBoost <= 0 {
		t.Errorf("hot: 正常热点鱼应上报有效倍率，实得 %+v", got)
	}
}
