package store

import (
	"context"
	"encoding/json"
	"testing"

	"rf4server/internal/ecology/paint"
)

// TestFixedPointsEndToEnd 锁定审核第 1 条：读路径整行读能拿到库内固定点/共享点，
// 显式提供的空数组能真正清空（FixedPointsProvided），同科临时点写入后可读回。
// 全部走真实 store，不用 fake Deps——fake 返回 nil 会掩盖 SELECT 漏列。
func TestFixedPointsEndToEnd(t *testing.T) {
	db := openMigratedTestDB(t)
	// 隔离 00117 内置数据：本用例只验证自己写入的行（ListAllFishPaint 是全表读）。
	if _, err := db.SQL.Exec(`DELETE FROM fish_paint`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// 一条 area 鱼，带两个自身热点（有真实 x/z/radius）。
	p := FishPaint{Loc: "lake", FishKey: "carp", Mode: "area", Weight: 20,
		Color: "#fff", Enabled: true, ZoneEnabled: true,
		DepthBands: [][2]float64{{0, 10}},
		FixedPoints: []paint.FixedPoint{
			{X: 100, Z: 100, Radius: 8, Shape: "round", Active: true, Source: "manual"},
			{X: 200, Z: 200, Radius: 8, Shape: "round", Active: true, Source: "manual"},
		},
	}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}

	// 读：必须拿到两个自身热点。
	rows, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(rows) != 1 || len(rows[0].FixedPoints) != 2 {
		t.Fatalf("ListFishPaint 读固定点失败: rows=%d pts=%v err=%v",
			len(rows), len(rows[0].FixedPoints), err)
	}
	all, err := db.ListAllFishPaint(ctx)
	if err != nil || len(all) != 1 || len(all[0].FixedPoints) != 2 {
		t.Fatalf("ListAllFishPaint 读固定点失败: rows=%d pts=%v err=%v",
			len(all), len(all[0].FixedPoints), err)
	}

	// 同科重算的产物（临时热点）写入后必须可读回。
	shared := []paint.FixedPoint{{X: 100, Z: 100, Radius: 8, Shape: "round", Active: true, Source: "group_shared"}}
	if err := db.SetFishPaintSharedPoints(ctx, "lake", "carp", shared, "test"); err != nil {
		t.Fatal(err)
	}
	rows, _ = db.ListFishPaint(ctx, "lake")
	if len(rows[0].SharedPoints) != 1 {
		t.Fatalf("同科临时热点读回失败: %v", rows[0].SharedPoints)
	}

	// 写：显式提供固定点字段 + 空数组 = 清空，不能被 reconcileInvisibleCols 回填。
	empty := FishPaint{Loc: "lake", FishKey: "carp", Mode: "area", Weight: 20,
		Color: "#fff", Enabled: true, ZoneEnabled: true,
		DepthBands: [][2]float64{{0, 10}}, FixedPointsProvided: true,
	}
	if err := db.SaveFishPaint(ctx, &empty, "test"); err != nil {
		t.Fatal(err)
	}
	rows, _ = db.ListFishPaint(ctx, "lake")
	if len(rows[0].FixedPoints) != 0 {
		t.Fatalf("显式空数组应清空自身热点，实得 %v", rows[0].FixedPoints)
	}
	// 显式提供空数组同样清空同科临时点（recomputeGroupShared 移出科组时走这条）。
	// 四列拆标记后清空 shared 要置 SharedPointsProvided（整行保存由 UnmarshalJSON 置位）。
	intent := FishPaint{Loc: "lake", FishKey: "carp", Mode: "area", Weight: 20,
		Color: "#fff", Enabled: true, ZoneEnabled: true,
		DepthBands: [][2]float64{{0, 10}}, SharedPointsProvided: true}
	if err := db.SaveFishPaint(ctx, &intent, "test"); err != nil {
		t.Fatal(err)
	}
	rows, _ = db.ListFishPaint(ctx, "lake")
	if len(rows[0].SharedPoints) != 0 {
		t.Fatalf("显式空数组应清空同科临时点，实得 %v", rows[0].SharedPoints)
	}
}

// TestClearFixedPointsViaJSONBody 锁定审核 P2-1 真实路径：编辑器 cfgBody 整行保存
// 走 JSON decode，删空热点后带 zone_fixed_points:[]，store 不得用库内旧点回填。
func TestClearFixedPointsViaJSONBody(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()

	// 先落一条带两个热点的鱼。
	seed := FishPaint{Loc: "lake", FishKey: "carp", Mode: "area", Weight: 20,
		Color: "#fff", Enabled: true, ZoneEnabled: true, DepthBands: [][2]float64{{0, 10}},
		FixedPointsProvided: true,
		FixedPoints: []paint.FixedPoint{
			{X: 100, Z: 100, Radius: 8, Shape: "round", Active: true, Source: "manual"},
			{X: 200, Z: 200, Radius: 8, Shape: "round", Active: true, Source: "manual"},
		}}
	if err := db.SaveFishPaint(ctx, &seed, "test"); err != nil {
		t.Fatal(err)
	}

	// 模拟 cfgBody：显式带 zone_fixed_points:[]，先经 JSON decode。
	var body FishPaint
	if err := json.Unmarshal([]byte(`{"loc":"lake","fish_key":"carp","mode":"area","weight":20,
		"color":"#fff","enabled":true,"zone_enabled":true,"zone_depth_bands":[[0,10]],
		"zone_fixed_points":[]}`), &body); err != nil {
		t.Fatal(err)
	}
	if !body.FixedPointsProvided {
		t.Fatal("JSON 带 zone_fixed_points 应置 FixedPointsProvided=true")
	}
	if err := db.SaveFishPaint(ctx, &body, "test"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(rows) != 1 {
		t.Fatalf("读回失败: rows=%d err=%v", len(rows), err)
	}
	if len(rows[0].FixedPoints) != 0 {
		t.Fatalf("整行保存带空数组应清空自身热点，实得 %v", rows[0].FixedPoints)
	}

	// 反向：老前端不带该键的整行保存仍回填旧点（保护数据）。
	if err := db.SaveFishPaint(ctx, &seed, "test"); err != nil {
		t.Fatal(err)
	}
	var legacy FishPaint
	if err := json.Unmarshal([]byte(`{"loc":"lake","fish_key":"carp","mode":"area","weight":20,
		"color":"#fff","enabled":true,"zone_enabled":true,"zone_depth_bands":[[0,10]]}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.FixedPointsProvided {
		t.Fatal("不带 zone_fixed_points 应保持 FixedPointsProvided=false")
	}
	if err := db.SaveFishPaint(ctx, &legacy, "test"); err != nil {
		t.Fatal(err)
	}
	rows, _ = db.ListFishPaint(ctx, "lake")
	if len(rows[0].FixedPoints) != 2 {
		t.Fatalf("不带该键应回填库内旧点（2 个），实得 %v", rows[0].FixedPoints)
	}
}

// TestReplaceFishPaintLocRespectsProvided 锁定整图导入口径与单条保存一致：
// A 服删空四列→导出包（显式 []/0）→导入 B 服（有旧值）必须清空，不被 B 服旧值顶回；
// 老包（无四列键，Provided=false）仍回填保护历史数据。修前 ReplaceFishPaintLoc
// 只比字符串 fixed=="[]"，空包被回填，两条写入路径规则漂移。
func TestReplaceFishPaintLocRespectsProvided(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()

	// B 服旧行：一条鱼有 5 个自身热点 + 深度带 + 偏爱水深。
	old := FishPaint{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 20,
		Color: "#fff", Enabled: true,
		FixedPointsProvided: true, SharedPointsProvided: true, DepthBandsProvided: true, PrefDepthProvided: true,
		FixedPoints: []paint.FixedPoint{
			{X: 100, Z: 100, Radius: 8, Shape: "round", Active: true, Source: "manual"},
			{X: 110, Z: 110, Radius: 8, Shape: "round", Active: true, Source: "manual"},
			{X: 120, Z: 120, Radius: 8, Shape: "round", Active: true, Source: "manual"},
			{X: 130, Z: 130, Radius: 8, Shape: "round", Active: true, Source: "manual"},
			{X: 140, Z: 140, Radius: 8, Shape: "round", Active: true, Source: "manual"},
		},
		SharedPoints: []paint.FixedPoint{{X: 200, Z: 200, Radius: 8, Shape: "round", Active: true, Source: "group_shared"}},
		DepthBands:   [][2]float64{{0, 10}}, PrefDepth: 8}
	if err := db.SaveFishPaint(ctx, &old, "test"); err != nil {
		t.Fatal(err)
	}

	// 导入包走真实 JSON decode：新导出包四列显式写 []/0 → Provided 全 true。
	var rows []FishPaint
	if err := json.Unmarshal([]byte(`[{"loc":"lake","fish_key":"carp","mode":"global","weight":20,"color":"#fff","enabled":true,
		"zone_fixed_points":[],"zone_shared_points":[],"zone_depth_bands":[],"zone_pref_depth":0}]`), &rows); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, nil, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(got) != 1 {
		t.Fatalf("读回失败: rows=%d err=%v", len(got), err)
	}
	if len(got[0].FixedPoints) != 0 || len(got[0].SharedPoints) != 0 || len(got[0].DepthBands) != 0 || got[0].PrefDepth != 0 {
		t.Fatalf("新包显式清空应生效，不被 B 服旧值顶回: fixed=%d shared=%d bands=%d pref=%v",
			len(got[0].FixedPoints), len(got[0].SharedPoints), len(got[0].DepthBands), got[0].PrefDepth)
	}

	// 老包场景：无四列键 → Provided=false → 回填旧值，保护历史数据。
	old2 := old
	if err := db.SaveFishPaint(ctx, &old2, "test"); err != nil {
		t.Fatal(err)
	}
	var legacy []FishPaint
	if err := json.Unmarshal([]byte(`[{"loc":"lake","fish_key":"carp","mode":"global","weight":20,"color":"#fff","enabled":true}]`), &legacy); err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", legacy, nil, "test"); err != nil {
		t.Fatal(err)
	}
	got, err = db.ListFishPaint(ctx, "lake")
	if err != nil || len(got) != 1 {
		t.Fatalf("老包读回失败: rows=%d err=%v", len(got), err)
	}
	if len(got[0].FixedPoints) != 5 || len(got[0].DepthBands) != 1 || got[0].PrefDepth != 8 {
		t.Fatalf("老包无键应回填旧值: fixed=%d bands=%d pref=%v",
			len(got[0].FixedPoints), len(got[0].DepthBands), got[0].PrefDepth)
	}
}

// TestClearInvisibleColsViaJSONBody 锁定四列系统性口径：整行保存经 JSON decode
// 显式带空数组/0 的四列都能真正清空，不被库内旧值回填。
func TestClearInvisibleColsViaJSONBody(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	seed := FishPaint{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 20,
		Color: "#fff", Enabled: true,
		FixedPointsProvided: true, SharedPointsProvided: true, DepthBandsProvided: true, PrefDepthProvided: true,
		FixedPoints:  []paint.FixedPoint{{X: 100, Z: 100, Radius: 8, Shape: "round", Active: true, Source: "manual"}},
		SharedPoints: []paint.FixedPoint{{X: 200, Z: 200, Radius: 8, Shape: "round", Active: true, Source: "group_shared"}},
		DepthBands:   [][2]float64{{0, 10}}, PrefDepth: 8}
	if err := db.SaveFishPaint(ctx, &seed, "test"); err != nil {
		t.Fatal(err)
	}
	var body FishPaint
	if err := json.Unmarshal([]byte(`{"loc":"lake","fish_key":"carp","mode":"global","weight":20,"color":"#fff","enabled":true,
		"zone_fixed_points":[],"zone_shared_points":[],"zone_depth_bands":[],"zone_pref_depth":0}`), &body); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveFishPaint(ctx, &body, "test"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(rows) != 1 {
		t.Fatalf("读回失败: rows=%d err=%v", len(rows), err)
	}
	got := rows[0]
	if len(got.FixedPoints) != 0 || len(got.SharedPoints) != 0 || len(got.DepthBands) != 0 || got.PrefDepth != 0 {
		t.Fatalf("四列显式清空应生效: fixed=%v shared=%v bands=%v pref=%v",
			got.FixedPoints, got.SharedPoints, got.DepthBands, got.PrefDepth)
	}
}
