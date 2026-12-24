package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

func cafeBountyTestSlots() []cafeBountySlotView {
	out := make([]cafeBountySlotView, 0, store.CafeBountySlotCount)
	for i := 0; i < store.CafeBountySlotCount; i++ {
		species := "bream"
		if i%2 == 1 {
			species = "roach"
		}
		out = append(out, cafeBountySlotView{
			Slot: i, Species: species, MinWeightG: int64(100 + i*10),
			Quantity: int64(1 + i%3), RewardCents: int64(1000 + i),
			PeriodSeconds: int64(3600 + 60*i),
		})
	}
	return out
}

func TestCafeBountyAdminSaveAndReset(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()
	if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO loc_alias(alias,loc) VALUES('level_900_test','测试湖'),('level_001_lake','克马羚诺也湖')`,
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh) VALUES('测试湖','bream','欧鳊'),('测试湖','roach','拟鲤'),('克马羚诺也湖','bream','欧鳊'),('克马羚诺也湖','roach','拟鲤')`,
		`INSERT INTO loc_fish(loc,fish_key,name_zh,catches) VALUES('测试湖','bream','欧鳊',20),('测试湖','roach','拟鲤',10)`,
		`INSERT INTO species_weight(fish_key,min_g,max_g) VALUES('bream',200,5000),('roach',30,1500)`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	base := "http://" + srv.Addr()
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(method, path, token, body string) (int, []byte) {
		t.Helper()
		r, _ := http.NewRequest(method, base+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.Bytes()
	}

	code, body := call("GET", "/api/cafe/bounties?water=level_900_test", "", "")
	if code != 200 {
		t.Fatalf("匿名读取失败: %d %s", code, body)
	}
	var view struct {
		Water      string                 `json:"water"`
		Overridden bool                   `json:"overridden"`
		Version    int64                  `json:"version"`
		HasBuiltin bool                   `json:"has_builtin"`
		Slots      []cafeBountySlotView   `json:"slots"`
		Species    []store.CafeRosterFish `json:"species"`
		Waters     []cafeBountyWaterView  `json:"waters"`
	}
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatal(err)
	}
	if view.Water != "level_900_test" || view.Overridden || view.HasBuiltin || len(view.Slots) != 0 || len(view.Species) != 2 || len(view.Waters) != 2 {
		t.Fatalf("初始读取异常: %+v", view)
	}
	// level_001_lake 在编译期资产里有内置报价：has_builtin 必须与覆盖状态无关地返回 true。
	code, body = call("GET", "/api/cafe/bounties?water=level_001_lake", "", "")
	if code != 200 {
		t.Fatalf("内置水域读取失败: %d %s", code, body)
	}
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatal(err)
	}
	if view.Water != "level_001_lake" || !view.HasBuiltin || view.Overridden {
		t.Fatalf("内置水域 has_builtin 错误: %+v", view)
	}

	code, body = call("POST", "/api/login", "", `{"username":"admin","password":"admin123"}`)
	if code != 200 {
		t.Fatalf("登录失败: %d %s", code, body)
	}
	var login struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(body, &login)
	token := login.Token
	if token == "" {
		t.Fatal("登录未返回 token")
	}

	payload, _ := json.Marshal(map[string]any{"water": "level_900_test", "slots": cafeBountyTestSlots()})
	if code, body = call("POST", "/api/cafe/bounties", "", string(payload)); code != 401 {
		t.Fatalf("未登录保存应 401: %d %s", code, body)
	}
	if code, body = call("POST", "/api/cafe/bounties", token, string(payload)); code != 200 {
		t.Fatalf("保存失败: %d %s", code, body)
	}
	code, body = call("GET", "/api/cafe/bounties?water=level_900_test", "", "")
	if code != 200 {
		t.Fatalf("保存后读取失败: %d %s", code, body)
	}
	_ = json.Unmarshal(body, &view)
	if !view.Overridden || view.Version != 1 || len(view.Slots) != store.CafeBountySlotCount {
		t.Fatalf("保存后状态异常: %+v", view)
	}
	if view.Slots[0].Species != "bream" || view.Slots[0].RewardCents != 1000 || view.Slots[1].Species != "roach" {
		t.Fatalf("槽位内容异常: %+v", view.Slots[:2])
	}

	// 有内置报价的水域保存覆盖后，has_builtin 仍应为 true（与覆盖状态无关）。
	payload, _ = json.Marshal(map[string]any{"water": "level_001_lake", "slots": cafeBountyTestSlots()})
	if code, body = call("POST", "/api/cafe/bounties", token, string(payload)); code != 200 {
		t.Fatalf("内置水域保存覆盖失败: %d %s", code, body)
	}
	code, body = call("GET", "/api/cafe/bounties?water=level_001_lake", "", "")
	if code != 200 {
		t.Fatalf("内置水域覆盖后读取失败: %d %s", code, body)
	}
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatal(err)
	}
	if !view.Overridden || !view.HasBuiltin {
		t.Fatalf("覆盖后 has_builtin 被误报为 false: %+v", view)
	}

	invalid := []struct {
		name   string
		slots  []cafeBountySlotView
		mutate func([]cafeBountySlotView)
	}{
		{name: "槽位不足", slots: cafeBountyTestSlots()[:9]},
		{name: "名册外鱼种", slots: cafeBountyTestSlots(), mutate: func(s []cafeBountySlotView) { s[0].Species = "pike" }},
		{name: "周期过短", slots: cafeBountyTestSlots(), mutate: func(s []cafeBountySlotView) { s[0].PeriodSeconds = 30 }},
		{name: "周期过长", slots: cafeBountyTestSlots(), mutate: func(s []cafeBountySlotView) { s[0].PeriodSeconds = store.CafeBountyMaxPeriodSeconds + 1 }},
		{name: "重量超上限", slots: cafeBountyTestSlots(), mutate: func(s []cafeBountySlotView) { s[0].MinWeightG = store.CafeBountyMaxWeightG + 1 }},
		{name: "悬赏超上限", slots: cafeBountyTestSlots(), mutate: func(s []cafeBountySlotView) { s[0].RewardCents = store.CafeBountyMaxRewardCents + 1 }},
		{name: "条数超上限", slots: cafeBountyTestSlots(), mutate: func(s []cafeBountySlotView) { s[0].Quantity = store.CafeBountyMaxQuantity + 1 }},
		{name: "槽位重复", slots: cafeBountyTestSlots(), mutate: func(s []cafeBountySlotView) { s[1].Slot = 0 }},
	}
	for _, tc := range invalid {
		slots := make([]cafeBountySlotView, len(tc.slots))
		copy(slots, tc.slots)
		if tc.mutate != nil {
			tc.mutate(slots)
		}
		payload, _ := json.Marshal(map[string]any{"water": "level_900_test", "slots": slots})
		if code, body = call("POST", "/api/cafe/bounties", token, string(payload)); code != 400 {
			t.Fatalf("%s 应 400: %d %s", tc.name, code, body)
		}
	}

	// 静态 max_g 不是发鱼硬上限，内置报价里本身有超过它的行；后台必须允许同规格。
	aboveMax := cafeBountyTestSlots()
	aboveMax[0].MinWeightG = 9000
	payload, _ = json.Marshal(map[string]any{"water": "level_900_test", "slots": aboveMax})
	if code, body = call("POST", "/api/cafe/bounties", token, string(payload)); code != 200 {
		t.Fatalf("超过静态 max_g 的合法重量应保存成功: %d %s", code, body)
	}
	var saved struct {
		Version int64 `json:"version"`
		Changed bool  `json:"changed"`
	}
	if err := json.Unmarshal(body, &saved); err != nil || saved.Version != 2 || !saved.Changed {
		t.Fatalf("保存响应异常: %+v %v", saved, err)
	}
	// 完全相同的内容再保存一次：不递增版本、不写审计。
	if code, body = call("POST", "/api/cafe/bounties", token, string(payload)); code != 200 {
		t.Fatalf("重复保存应成功: %d %s", code, body)
	}
	if err := json.Unmarshal(body, &saved); err != nil || saved.Version != 2 || saved.Changed {
		t.Fatalf("重复保存应返回未变更: %+v %v", saved, err)
	}

	// 立即刷单：版本递增并记录锚点与序号，GET 能读到同一个锚点。
	if code, body = call("POST", "/api/cafe/bounties/refresh", token, `{"water":"level_900_test"}`); code != 200 {
		t.Fatalf("立即刷单失败: %d %s", code, body)
	}
	var refreshed struct {
		Version     int64 `json:"version"`
		Seq         int64 `json:"seq"`
		RefreshedAt int64 `json:"refreshed_at"`
	}
	if err := json.Unmarshal(body, &refreshed); err != nil || refreshed.Version != 3 || refreshed.Seq != 1 || refreshed.RefreshedAt <= 0 {
		t.Fatalf("立即刷单响应异常: %+v %v", refreshed, err)
	}
	code, body = call("GET", "/api/cafe/bounties?water=level_900_test", "", "")
	if code != 200 {
		t.Fatalf("刷单后读取失败: %d %s", code, body)
	}
	var refreshedView struct {
		Version     int64 `json:"version"`
		RefreshedAt int64 `json:"refreshed_at"`
	}
	if err := json.Unmarshal(body, &refreshedView); err != nil || refreshedView.Version != refreshed.Version || refreshedView.RefreshedAt != refreshed.RefreshedAt {
		t.Fatalf("刷单后 GET 未反映锚点: %+v %v", refreshedView, err)
	}

	if code, body = call("GET", "/api/cafe/bounties?water=level_999_missing", "", ""); code != 400 {
		t.Fatalf("未知水域应 400: %d %s", code, body)
	}
	if code, body = call("POST", "/api/cafe/bounties/reset", token, `{"water":"level_999_missing"}`); code != 400 {
		t.Fatalf("重置未知水域应 400: %d %s", code, body)
	}

	if code, body = call("POST", "/api/cafe/bounties/reset", token, `{"water":"level_900_test"}`); code != 200 {
		t.Fatalf("重置失败: %d %s", code, body)
	}
	code, body = call("GET", "/api/cafe/bounties?water=level_900_test", "", "")
	if code != 200 {
		t.Fatalf("重置后读取失败: %d %s", code, body)
	}
	_ = json.Unmarshal(body, &view)
	if view.Overridden || view.Version != 0 || len(view.Slots) != 0 {
		t.Fatalf("重置后仍有覆盖: %+v", view)
	}
	// 恢复内置后，无内置报价的水域刷单必须拒绝：否则会写一个空锚点、
	// 返回 200，游戏服却下发空订单列表。
	if code, body = call("POST", "/api/cafe/bounties/refresh", token, `{"water":"level_900_test"}`); code != 400 {
		t.Fatalf("无内置报价水域刷单应 400: %d %s", code, body)
	}
	var anchored int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM cafe_bounty_refresh WHERE level_key='level_900_test' AND refreshed_at > 0`).Scan(&anchored); err != nil {
		t.Fatal(err)
	}
	if anchored != 0 {
		t.Fatalf("拒绝刷单仍写了锚点: %d", anchored)
	}

	// 有内置报价的水域恢复内置后仍可刷单。
	if code, body = call("POST", "/api/cafe/bounties/reset", token, `{"water":"level_001_lake"}`); code != 200 {
		t.Fatalf("重置内置水域失败: %d %s", code, body)
	}
	if code, body = call("POST", "/api/cafe/bounties/refresh", token, `{"water":"level_001_lake"}`); code != 200 {
		t.Fatalf("内置报价水域刷单失败: %d %s", code, body)
	}
	var builtinRefresh struct {
		Version     int64 `json:"version"`
		Seq         int64 `json:"seq"`
		RefreshedAt int64 `json:"refreshed_at"`
	}
	if err := json.Unmarshal(body, &builtinRefresh); err != nil || builtinRefresh.Version != 0 || builtinRefresh.Seq != 1 || builtinRefresh.RefreshedAt <= 0 {
		t.Fatalf("内置水域刷单响应异常: %+v %v", builtinRefresh, err)
	}
	if code, body = call("POST", "/api/cafe/bounties/refresh", token, `{"water":"level_999_missing"}`); code != 400 {
		t.Fatalf("未知水域刷单应 400: %d %s", code, body)
	}

	var audits int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action IN ('cafe_bounty_save','cafe_bounty_refresh','cafe_bounty_reset')`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 7 {
		t.Fatalf("审计行数错误: %d", audits)
	}
}
