package admin

import (
	"context"
	"encoding/json"
	"io/fs"
	"strings"
	"testing"

	"rf4server/internal/store"
)

func TestBaitOverrideAcrossLakes(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	for _, q := range []string{
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh) VALUES
			('克马羚诺也湖','c.carp','金鲫'),('铜湖','c.carp','金鲫'||char(65279)),('亚马河','valyok','真柱白鮭')`,
		`INSERT INTO loc_fish(loc,fish_key,name_zh,catches) VALUES('亚马河','valyok','真柱白鲑',1)`,
		`INSERT INTO fish_bait_override(fish_zh,rotate_sec,groups_json) VALUES('真柱白鲑',731,'[["红虫"],["蚯蚓"]]')`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	check := func(loc, name, source string, interval int64) {
		t.Helper()
		code, body := call("GET", "/api/bait/prefs?loc="+loc, token, "")
		var prefs struct{ Rows []baitPrefRow }
		if code != 200 || json.Unmarshal([]byte(body), &prefs) != nil || len(prefs.Rows) != 1 {
			t.Fatalf("%s 偏好列表: %d %s", loc, code, body)
		}
		row := prefs.Rows[0]
		if row.NameZh != name || row.Source != source || row.RotateSec != interval || row.Rotation.Enabled != (interval > 0) {
			t.Errorf("%s 偏好: name=%q source=%s interval=%d rotation=%t", loc, row.NameZh, row.Source, row.RotateSec, row.Rotation.Enabled)
		}
		code, body = call("GET", "/api/fish/config?loc="+loc, token, "")
		var cfg store.AdminFishConfig
		if code != 200 || json.Unmarshal([]byte(body), &cfg) != nil || len(cfg.Fish) != 1 {
			t.Fatalf("%s 钓场列表: %d %s", loc, code, body)
		}
		fish := cfg.Fish[0]
		if fish.NameZh != name || fish.BaitSource != source || fish.BaitRotSec != interval {
			t.Errorf("%s 钓场: name=%q source=%s interval=%d", loc, fish.NameZh, fish.BaitSource, fish.BaitRotSec)
		}
	}
	payload := `{"fish_zh":"金鲫","groups":[["红虫"],["蚯蚓"]],"rotate_sec":600,"enabled":true}`
	if code, body := call("PUT", "/api/bait/rules", token, payload); code != 200 {
		t.Fatalf("保存失败: %d %s", code, body)
	}
	check("克马羚诺也湖", "金鲫", "override", 600)
	check("铜湖", "金鲫", "override", 600)
	if code, body := call("POST", "/api/bait/rules/reset", token, `{"fish_zh":" 金鲫\ufeff "}`); code != 200 {
		t.Fatalf("重置失败: %d %s", code, body)
	}
	check("克马羚诺也湖", "金鲫", "default", 0)
	check("铜湖", "金鲫", "default", 0)
	// 另一种鱼只有渔获表旧名，重置图鉴名后两处都应显示默认。
	check("亚马河", "真柱白鮭", "override", 731)
	if code, body := call("POST", "/api/bait/rules/reset", token, `{"fish_zh":"真柱白鮭\ufeff"}`); code != 200 {
		t.Fatalf("重置失败: %d %s", code, body)
	}
	check("亚马河", "真柱白鮭", "default", 0)
	for method, path := range map[string]string{"PUT": "/api/bait/rules", "POST": "/api/bait/rules/reset"} {
		if code, _ := call(method, path, token, `{"fish_zh":" \ufeff\t"}`); code != 400 {
			t.Errorf("%s 空名返回 %d", path, code)
		}
	}
	if n := countQueue(t, db, "reload_bait_rules"); n != 3 {
		t.Fatalf("保存和两次重置应刷新三次缓存，实得 %d", n)
	}
}

func TestBaitOverrideLocalWikiPages(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	lakes := []struct{ loc, key, wiki, catch string }{
		{"沃尔霍夫河", "a_salmon", "大西洋鲑", "大西洋鲑鱼"},
		{"拉多加湖", "a_salmon", "大西洋鲑", "大西洋鲑鱼"},
		{"拉多加湖群岛", "a_salmon", "大西洋鲑鱼", "大西洋鲑鱼"},
		{"克马羚诺也湖", "vjun", "泥鳅鱼", "泥鳅"},
		{"阿赫图巴河", "vjun", "泥鳅", "泥鳅"},
	}
	for _, lake := range lakes {
		if _, err := db.SQL.Exec(`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh) VALUES(?,?,?)`, lake.loc, lake.key, lake.wiki); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO loc_fish(loc,fish_key,name_zh,catches) VALUES(?,?,?,1)`, lake.loc, lake.key, lake.catch); err != nil {
			t.Fatal(err)
		}
	}
	for _, overrides := range []map[string]int64{
		{"大西洋鲑": 731, "泥鳅": 731},
		{"大西洋鲑鱼": 913, "泥鳅鱼": 913},
		{"大西洋鲑": 731, "泥鳅": 731, "大西洋鲑鱼": 913, "泥鳅鱼": 913},
	} {
		if _, err := db.DeleteAllFishBaitOverrides(t.Context()); err != nil {
			t.Fatal(err)
		}
		for name, sec := range overrides {
			ov := baitRuleSaveReq{FishZh: name, RotateSec: sec, Enabled: true}
			if sec == 731 {
				ov.Allow = []string{"蚯蚓"}
			} else {
				ov.Deny = []string{"蚯蚓"}
			}
			payload, err := json.Marshal(ov)
			if err != nil {
				t.Fatal(err)
			}
			if code, body := call("PUT", "/api/bait/rules", token, string(payload)); code != 200 {
				t.Fatalf("保存 %s: %d %s", name, code, body)
			}
		}
		for _, lake := range lakes {
			code, body := call("GET", "/api/bait/prefs?loc="+lake.loc, token, "")
			var prefs struct{ Rows []baitPrefRow }
			if code != 200 || json.Unmarshal([]byte(body), &prefs) != nil || len(prefs.Rows) != 1 {
				t.Fatalf("%s 偏好列表: %d %s", lake.loc, code, body)
			}
			code, body = call("GET", "/api/fish/config?loc="+lake.loc, token, "")
			var cfg store.AdminFishConfig
			if code != 200 || json.Unmarshal([]byte(body), &cfg) != nil || len(cfg.Fish) != 1 {
				t.Fatalf("%s 钓场列表: %d %s", lake.loc, code, body)
			}
			pref, fish := prefs.Rows[0], cfg.Fish[0]
			sec := overrides[lake.wiki]
			if pref.NameZh != lake.wiki || fish.NameZh != lake.wiki || pref.RotateSec != sec || fish.BaitRotSec != sec ||
				pref.Source != fish.BaitSource || (pref.Source == "override") != (sec > 0) {
				t.Errorf("%s 期望 %s %ds，偏好 %s %ds，钓场 %s %ds", lake.loc, lake.wiki, sec, pref.NameZh, pref.RotateSec, fish.NameZh, fish.BaitRotSec)
			}
		}
	}
}

func mustOverride(fishZh string) store.FishBaitOverride {
	return store.FishBaitOverride{
		FishZh:     fishZh,
		Allow:      []string{"红蚯蚓"},
		Deny:       []string{},
		BottomOnly: []string{},
		Groups:     [][]string{{"红蚯蚓", "蚯蚓"}, {"鱼肉", "红虫"}},
		RotateSec:  600,
		RotateMode: "soft",
		Enabled:    true,
	}
}

// 鱼饵偏好页配置的轮换，必须在钓场鱼口页（/api/fish/config）同步可见：
// FishConfigRow 需要携带 fish_bait_override 的轮换组与开关，
// 否则钓场页只有权重和启用状态，无法显示轮换。
func TestFishConfigCarriesBaitRotation(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES('铜湖','c.roach','常见拟鲤',1,1)`,
		`INSERT INTO species_weight(fish_key,min_g,max_g) VALUES('c.roach',60,1200)`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	// 直接在库层写一条轮换覆盖（等价于后台保存的结果）。
	if err := db.SaveFishBaitOverride(ctx, mustOverride("常见拟鲤"), "test"); err != nil {
		t.Fatal(err)
	}

	cfg, err := db.GetAdminFishConfig(ctx, "铜湖")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range cfg.Fish {
		if f.FishKey != "c.roach" {
			continue
		}
		found = true
		if f.BaitSource != "override" {
			t.Fatalf("bait_source=%q，期望 override（钓场页据此判断有无轮换）", f.BaitSource)
		}
		if !f.BaitEnabled {
			t.Fatal("bait_enabled 应为 true")
		}
		if len(f.BaitGroups) != 2 {
			t.Fatalf("bait_groups 组数=%d，期望 2（实得 %v）", len(f.BaitGroups), f.BaitGroups)
		}
		if f.BaitRotSec != 600 {
			t.Fatalf("bait_rotate_sec=%d，期望 600", f.BaitRotSec)
		}
		if f.BaitRotMode != "soft" {
			t.Fatalf("bait_rotate_mode=%q，期望 soft", f.BaitRotMode)
		}
	}
	if !found {
		t.Fatalf("鱼口配置里没有 c.roach，实际 %d 条", len(cfg.Fish))
	}
}

// 没有覆盖时 bait_source 必须是 default，避免前端误显示轮换。
func TestFishConfigWithoutOverrideHasDefaultSource(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if _, err := db.SQL.Exec(
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh,in_map_roster,in_habitat) VALUES('铜湖','c.roach','常见拟鲤',1,1)`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	cfg, err := db.GetAdminFishConfig(ctx, "铜湖")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range cfg.Fish {
		if f.FishKey != "c.roach" {
			continue
		}
		if f.BaitSource != "default" {
			t.Fatalf("无覆盖时 bait_source=%q，期望 default", f.BaitSource)
		}
		if len(f.BaitGroups) != 0 {
			t.Fatalf("无覆盖时 bait_groups 应为空，实得 %v", f.BaitGroups)
		}
		return
	}
	t.Fatal("鱼口配置里没有 c.roach")
}

// 前端约束：当前生效的钓场模块必须渲染后端权威轮换数据，鱼饵偏好保存后必须重新加载。
func TestActiveFishPageRendersBaitRotation(t *testing.T) {
	waters, err := fs.ReadFile(WebFS(), "app/pages/waters.js")
	if err != nil {
		t.Fatal(err)
	}
	bait, err := fs.ReadFile(WebFS(), "app/pages/bait.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{
		"row.bait_groups",                    // 用后端权威轮换组
		"row.bait_rotate_sec",                // 轮换时间来自同一行
		"baitLine(f, baitByKey[f.fish_key])", // 钓场列表按鱼行渲染饵料摘要
	} {
		if !strings.Contains(string(waters), sub) {
			t.Errorf("当前钓场模块缺少轮换同步标记：%q", sub)
		}
	}
	for _, sub := range []string{
		"await put('/api/bait/rules'", // 保存覆盖规则
		"reload();",                   // 保存后刷新偏好列表
	} {
		if !strings.Contains(string(bait), sub) {
			t.Errorf("当前鱼饵模块缺少保存后刷新标记：%q", sub)
		}
	}
}
