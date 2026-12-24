package paint

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

func TestFishBundleCatchPointRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("ref/paper_maps", 0755); err != nil {
		t.Fatal(err)
	}
	p := FishPaint{Loc: "亚马河", FishKey: "keta", Mode: "global", Weight: 30, ZoneEnabled: true}
	if err := json.Unmarshal([]byte(`[
		{"source":"catch_table","x":1122.7315327143374,"z":999.9604037562412,"radius":16},
		{"source":"catch_table","x":null,"z":205,"radius":12},
		{"source":"catch_table","x":155,"radius":10},
		{"source":"catch_table","x":0,"z":0,"radius":8}
	]`), &p.FixedPoints); err != nil {
		t.Fatal(err)
	}
	p.NormalizeFixedPoints()
	d := &testDeps{paintRows: []FishPaint{p}}
	sv := NewService(d)
	out, err := sv.ExportFishBundle(t.Context(), p.Loc)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(out["path"].(string))
	if err != nil {
		t.Fatal(err)
	}
	var bundle FishBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		t.Fatal(err)
	}
	check := func(pts []FixedPoint) {
		t.Helper()
		if len(pts) != 4 || pts[1].Source != "manual" || pts[2].Source != "manual" {
			t.Fatalf("无效来源或点数错误: %+v", pts)
		}
		x, z, ok := pts[0].CatchPosition()
		if !ok || x != 1122.7315327143374 || z != 999.9604037562412 || math.Floor(x/40) != 28 || math.Floor(z/40) != 24 {
			t.Fatalf("亚马河渔获跨格: %v %v %v", x, z, ok)
		}
		if x, z, ok := pts[3].CatchPosition(); !ok || x != 0 || z != 0 {
			t.Fatalf("零坐标失效: %+v", pts[3])
		}
	}
	check(bundle.Rows[0].FixedPoints)
	if _, err := sv.ImportFishBundle(t.Context(), &bundle, p.Loc, "test"); err != nil {
		t.Fatal(err)
	}
	got := d.replacedRows[0]
	check(got.FixedPoints)
	if got.FixedPoints[0].Z != 1000 || p.FixedPoints[0].Z != 1000 {
		t.Fatal("导入导出改变了热点几何")
	}
	var saved []FixedPoint
	if err := json.Unmarshal([]byte(got.FixedPointsJSON()), &saved); err != nil {
		t.Fatal(err)
	}
	check(saved)
}

func TestFishBundleUnverifiedCatchPoint(t *testing.T) {
	for _, tc := range []struct{ name, loc, rowLoc, fish string }{
		{"跨图", "river", "river", "carp"},
		{"行来源不同", "lake", "river", "carp"},
		{"未知来源", "", "", "carp"},
		{"另一鱼种", "lake", "lake", "bream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			point := FixedPoint{Source: "catch_table", X: 12, Z: 25, XPresent: true, ZPresent: true, Radius: 9}
			d := &testDeps{paintRows: []FishPaint{{FishKey: "carp", FixedPoints: []FixedPoint{point}}}}
			b := FishBundle{Format: FishBundleFormat, Version: BundleVersion, Loc: tc.loc,
				Rows: []FishPaint{{Loc: tc.rowLoc, FishKey: tc.fish, Mode: "global", Weight: 10, FixedPoints: []FixedPoint{point}}}}
			if _, err := NewService(d).ImportFishBundle(t.Context(), &b, "lake", "test"); err != nil {
				t.Fatal(err)
			}
			if got := d.replacedRows[0].FixedPoints[0]; got.Source != "manual" || got.X != 12 || got.Z != 25 || got.Radius != 9 {
				t.Fatalf("导入后应保留手绘热点: %+v", got)
			}
		})
	}
}

func TestBundleFileNameSafe(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"map_level_001_lake", "map_level_001_lake.json"},
		{"../secret", "secret.json"},
		{"a/b\\c:d", "a_b_c_d.json"},
		{"", "unknown.json"},
	} {
		if got := bundleFileName(tc.in); got != tc.want {
			t.Fatalf("bundleFileName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if strings.Contains(bundleFileName("../../etc/passwd"), "..") {
		t.Fatal("文件名仍含路径穿越片段")
	}
}

func TestImportBundleValidation(t *testing.T) {
	d := &testDeps{}
	sv := NewService(d)
	ctx := context.Background()

	if _, err := sv.ImportFishBundle(ctx, &FishBundle{Format: "wrong", Version: BundleVersion}, "琥珀湖", "test"); err == nil {
		t.Fatal("错误 format 的鱼群文件应被拒绝")
	}
	if _, err := sv.ImportFishBundle(ctx, &FishBundle{Format: FishBundleFormat, Version: BundleVersion + 1}, "琥珀湖", "test"); err == nil {
		t.Fatal("未来版本的鱼群文件应被拒绝")
	}
	if _, err := sv.ImportWaterBundle(ctx, &WaterBundle{Format: "wrong", Version: BundleVersion}, "琥珀湖", "test"); err == nil {
		t.Fatal("错误 format 的水域文件应被拒绝")
	}

	fish := &FishBundle{
		Format: FishBundleFormat, Version: BundleVersion, Loc: "来源图",
		Rows: []FishPaint{{FishKey: "carp", Mode: "global", Weight: 10, Color: "#ff6b6b",
			FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 5, Shape: "round"}}}},
		Boosts: map[string]FishBoost{"carp": {Boost: 9, Source: "admin"}},
	}
	out, err := sv.ImportFishBundle(ctx, fish, "琥珀湖", "test")
	if err != nil {
		t.Fatalf("正常鱼群导入失败: %v", err)
	}
	if out["rows"] != 1 || fish.Rows[0].Loc != "琥珀湖" {
		t.Fatalf("导入未覆盖到当前地图: %+v / %+v", out, fish.Rows[0])
	}
	if out["hotspots"] != 1 {
		t.Fatalf("固定点热点未随导入写回: %+v", out)
	}
	if d.replaceCalls != 1 || d.clearCalls != 0 || d.saveCalls != 0 || len(d.replacedRows) != 1 {
		t.Fatalf("import must use one atomic replace: replace=%d clear=%d save=%d rows=%d",
			d.replaceCalls, d.clearCalls, d.saveCalls, len(d.replacedRows))
	}
	if d.replacedBoosts["carp"].Boost != 9 {
		t.Fatalf("fish boost was not imported: %+v", d.replacedBoosts)
	}

	water := &WaterBundle{
		Format: WaterBundleFormat, Version: BundleVersion, Loc: "来源图",
		Cells: []WaterCell{{GX: 1, GZ: 2, Kind: "river", Depth: 20}},
	}
	if _, err := sv.ImportWaterBundle(ctx, water, "琥珀湖", "test"); err != nil {
		t.Fatalf("正常水域导入失败: %v", err)
	}
}

func TestImportFishBundleWarnsHotspotOutsideWater(t *testing.T) {
	// 热点来自真实鱼实测数据，水深是模拟值：水外热点只告警，不得硬拦导入。
	d := &testDeps{water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	sv := NewService(d)
	b := &FishBundle{
		Format: FishBundleFormat, Version: BundleVersion,
		Rows: []FishPaint{{
			FishKey: "carp", Mode: "global", Weight: 10, Color: "#fff",
			ZoneEnabled: true,
			FixedPoints: []FixedPoint{{X: 76, Z: 76, Radius: 5, Shape: "round"}},
		}},
	}
	if _, err := sv.ImportFishBundle(context.Background(), b, "琥珀湖", "test"); err != nil {
		t.Fatalf("水外热点不应阻断导入: %v", err)
	}
	if d.replaceCalls != 1 {
		t.Fatalf("导入应走一次原子替换: %d", d.replaceCalls)
	}
	warned := false
	for _, a := range d.audits {
		if strings.Contains(a, "import_warning") {
			warned = true
		}
	}
	if !warned {
		t.Fatalf("水外热点应记审计告警: %v", d.audits)
	}
}
