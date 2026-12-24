package admin

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"rf4server/internal/gameserver"
)

func TestFishPointEndpoints(t *testing.T) {
	db := testDB(t)
	if err := db.EnsureAdmin(t.Context(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	// 使用虚构鱼种避开图鉴的昼夜上限。四段曲线恒定且不全为 1，
	// 既能检验昼夜乘数，又不会让点位权重随运行时间漂移。
	for _, q := range []string{
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES
            ('lake','spot','测试热点鱼',1,1),('lake','plain','测试全域鱼',1,1),
            ('lake','extra','测试覆盖鱼',1,1),('lake','off','测试禁用鱼',1,1)`,
		`INSERT INTO loc_fish(loc,fish_key,catches) VALUES
            ('lake','spot',99),('lake','plain',9),('lake','extra',2),('lake','off',10)`,
		`INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts) VALUES
            ('lake','extra',7,1,'test',0),('lake','off',5,0,'test',0),('lake','spot',3,1,'test',0)`,
		`INSERT INTO fish_water_mask(loc,gx,gz,depth) VALUES
            ('lake',0,0,3),('lake',1,0,4),('lake',2,0,3),('lake',3,0,9)`,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,enabled,zone_enabled,zone_depth_bands_json,zone_fixed_points_json) VALUES
            ('lake','spot','area',20,1,1,'[[2,5]]','[{"x":4,"z":4,"radius":2,"shape":"lure","active":true}]'),
            ('lake','plain','global',8,1,0,'[]','[]'),
            ('lake','off','global',10,1,0,'[]','[]')`,
		`INSERT INTO fish_ecology(fish_key,diet_json,diel_curve,diel_mask,enabled) VALUES
            ('spot','{"worm":0.9,"plant":0.7,"lure":0.1}','[0.5,0.5,0.5,0.5]',15,1),
            ('plain','{"lure":1,"plant":0}','[1,1,1,1]',15,1),
            ('extra','{"worm":1}','[0.75,0.75,0.75,0.75]',15,0)`,
		`INSERT INTO companion_bait_fish(bait_id,fish_key,tier,evidence) VALUES
            ('worm','spot',2,100),('worm','extra',3,80)`,
		`INSERT INTO rf4records_catch(fish_name_en,fish_key,bait_name,bait_id,weight_g,fetched_at) VALUES
            ('Spot','spot','Dough','dough_garlic',100,'2026-01-01'),('Spot','spot','Dough','dough_garlic',110,'2026-01-01'),
            ('Spot','spot','Worm','worm',120,'2026-01-01'),('Spot','spot','Other','other',130,'2026-01-01'),
            ('Spot','spot','Unknown','',140,'2026-01-01')`,
		`INSERT OR REPLACE INTO tunables(key,value) VALUES
            ('bait_first_denom_floor_enabled',' 1 '),('bait_first_denom_floor',' 80 '),
            ('fish_ecology_enabled',' 1 '),
            ('fish_hotspot_boost_base','8'),('bite_pace_enabled','1')`,
		`INSERT INTO item_def(numeric_id,item_id,category,attrs_json) VALUES
            (999901,'worm',27,'{"fopbhlmkcpe":6}'),(999902,'craft_bait_dough_garlic',27,'{"fopbhlmkcpe":8}'),
            (999903,'lure',17,'{"mbemakijdeh":1}')`,
		`INSERT INTO item_catalog(item_id,name_zh) VALUES
            ('worm','蚯蚓'),('craft_bait_dough_garlic','蒜味面团'),('lure','测试拟饵')`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatalf("seed %s: %v", q, err)
		}
	}

	data, err := os.ReadFile("testdata/fish_point.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden map[string]json.RawMessage
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}

	base, token := startQueueTestServer(t, db)
	client := &http.Client{Timeout: 15 * time.Second}
	const (
		drop   = "bait-drop-weights"
		ranks  = "fish-bait-ranks"
		expect = "hotspot-catch-expect"
		hot    = "?loc=lake&gx=0&gz=0"
		cold   = "?loc=lake&gx=1&gz=0"
		fish   = "&fish_key=spot"
		bounds = `{"error":"格子坐标超出合理范围"}`
		empty  = `{"error":"读取本图鱼种名册失败"}`
	)
	for _, tc := range []struct {
		name, path string
		status     int
		body       string
	}{
		{"all", drop + hot, 200, ""},
		{"bait", drop + cold + "&bait=dough_garlic", 200, ""},
		{"series", drop + hot + "&bait=__series__&cat=27&sub=6", 200, ""},
		{"depth", drop + "?loc=lake&gx=3&gz=0", 200, ""},
		{"ranks", ranks + cold + fish, 200, ""},
		{"ranks_exact", ranks + hot + fish + "&wx=4.5&wz=4", 200, ""},
		{"fish_hot", expect + hot + fish + "&bait=worm", 200, ""},
		{"fish_cold", expect + cold + fish, 200, ""},
		{"bait_hot", expect + hot + "&bait=lure", 200, ""},
		{"drop_missing", drop + "?loc=lake&gx=0", 400, `{"error":"参数错误：需要 loc、gx、gz"}`},
		{"ranks_missing", ranks + hot, 400, `{"error":"参数错误：需要 loc、gx、gz 和 fish_key"}`},
		{"expect_missing", expect + hot, 400, `{"error":"参数错误：需要 loc、gx、gz，以及 fish_key 或 bait 之一"}`},
		{"invalid_number", drop + "?loc=lake&gx=x&gz=0", 400, `{"error":"参数错误：需要 loc、gx、gz"}`},
		{"missing_before_bounds", expect + "?loc=lake&gx=8193&gz=0&bait=+", 400, `{"error":"参数错误：需要 loc、gx、gz，以及 fish_key 或 bait 之一"}`},
		{"drop_bounds", drop + "?loc=lake&gx=-8193&gz=0", 400, bounds},
		{"ranks_bounds", ranks + "?loc=lake&gx=0&gz=8193" + fish, 400, bounds},
		{"expect_bounds", expect + "?loc=lake&gx=8193&gz=0&bait=worm", 400, bounds},
		{"drop_empty", drop + "?loc=empty&gx=0&gz=0", 500, empty},
		{"ranks_empty", ranks + "?loc=empty&gx=0&gz=0" + fish, 500, empty},
		{"expect_empty", expect + "?loc=empty&gx=0&gz=0" + fish, 500, empty},
		{"empty_series", drop + hot + "&bait=__series__&cat=99", 400, `{"error":"这个系列没有可用鱼饵"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest("GET", base+"/api/fish/"+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			before := gameserver.ExportedWorldHour(time.Now().Unix())
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.status {
				t.Fatalf("status %d, want %d: %s", resp.StatusCode, tc.status, body)
			}
			after := gameserver.ExportedWorldHour(time.Now().Unix())
			want := tc.body
			if want == "" {
				var compact bytes.Buffer
				if err := json.Compact(&compact, golden[tc.name]); err != nil {
					t.Fatal(err)
				}
				want = compact.String()
			}
			got := string(body)
			if got != fishPointGoldenAt(want, before) && got != fishPointGoldenAt(want, after) {
				t.Fatalf("got  %s\nwant %s", got, fishPointGoldenAt(want, before))
			}
		})
	}
}

// 仅 hour 和四段 active 来自实时时钟。请求跨游戏整点时允许前后两种完整响应，
// 既不跳过时间字段，也不改变生产时钟。
func fishPointGoldenAt(body string, hour int64) string {
	return strings.NewReplacer(
		`"$hour"`, strconv.FormatInt(hour, 10),
		`"$晨"`, strconv.FormatBool(hour >= 5 && hour < 9),
		`"$昏"`, strconv.FormatBool(hour >= 16 && hour < 20),
		`"$夜"`, strconv.FormatBool(hour >= 20 || hour < 5),
		`"$日"`, strconv.FormatBool(hour >= 9 && hour < 16),
	).Replace(body) + "\n"
}
