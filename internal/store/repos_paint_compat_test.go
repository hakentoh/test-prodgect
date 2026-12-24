package store

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"rf4server/internal/ecology/paint"
)

// PR-4 存储口径：深度带与固定点几何在两条写路径上都不丢，判鱼/预算同源。

func openEmptyFishPaintDB(t *testing.T) *DB {
	t.Helper()
	db := openMigratedTestDB(t)
	// 隔离 00117 内置数据：本用例只验证自己写入的行（ListAllFishPaint 是全表读）。
	if _, err := db.SQL.Exec(`DELETE FROM fish_paint`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestListFishPaintFiltersAndFields(t *testing.T) {
	db, ctx := openEmptyFishPaintDB(t), t.Context()
	// 编辑器按非零值解码 enabled，判鱼侧只加载恰为 1 的行。
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO fish_paint(loc,fish_key,enabled) VALUES
		('lake','perch',2), ('lake','bream',0)`); err != nil {
		t.Fatal(err)
	}
	if rows, err := db.ListAllFishPaint(ctx); err != nil || rows != nil {
		t.Fatalf("无启用行: rows=%+v err=%v", rows, err)
	}
	if rows, err := db.ListFishPaint(ctx, "missing"); err != nil || rows != nil {
		t.Fatalf("未知水域: rows=%+v err=%v", rows, err)
	}

	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO fish_paint(
		loc,fish_key,mode,weight,color,enabled,updated_ts,updated_by,group_name,zone_enabled,
		zone_depth_bands_json,zone_fixed_points_json,zone_shared_points_json,zone_pref_depth)
		VALUES
		('lake','pike','global',12,'#123',1,20,'bob','',0,'bad','{','bad',0),
		('bay','trout','deep',18,'#456',1,30,'sam','',1,'','','[]',0),
		('lake','carp','area',37,'#abcdef',1,1234.5,'alice','cyprinids',2,
		 '[[0.25,2],[4,7.5]]','[{"gx":-2,"gz":3,"source":" local "}]',
		 '[{"gx":1,"gz":-1,"source":"other"}]',5.75)`); err != nil {
		t.Fatal(err)
	}
	local, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(local) != 4 || local[0].FishKey != "bream" || local[0].Enabled ||
		local[2].FishKey != "perch" || !local[2].Enabled {
		t.Fatalf("分水域读取: rows=%+v err=%v", local, err)
	}
	all, err := db.ListAllFishPaint(ctx)
	if err != nil || len(all) != 3 || all[0].Loc != "bay" || all[0].FishKey != "trout" ||
		!all[0].Enabled || all[0].DepthBands != nil || all[0].FixedPoints != nil || all[0].SharedPoints != nil {
		t.Fatalf("全局读取: rows=%+v err=%v", all, err)
	}
	for _, rows := range [][]FishPaint{local, all} {
		p := rows[1]
		if p.Loc != "lake" || p.FishKey != "carp" || p.Mode != "area" || p.Weight != 37 ||
			p.Color != "#abcdef" || !p.Enabled || p.UpdatedTs != 1234.5 || p.UpdatedBy != "alice" ||
			p.Group != "cyprinids" || !p.ZoneEnabled || p.PrefDepth != 5.75 ||
			!slices.Equal(p.DepthBands, [][2]float64{{0.25, 2}, {4, 7.5}}) ||
			!slices.Equal(p.FixedPoints, []paint.FixedPoint{{GX: -2, GZ: 3, X: -12, Z: 28, Source: "local"}}) ||
			!slices.Equal(p.SharedPoints, []paint.FixedPoint{{GX: 1, GZ: -1, X: 12, Z: -4, Source: "group_shared"}}) {
			t.Fatalf("完整配置解码错误: %+v", p)
		}
		last := rows[len(rows)-1]
		if last.Loc != "lake" || last.FishKey != "pike" || !last.Enabled || last.ZoneEnabled ||
			last.DepthBands != nil || last.FixedPoints != nil || last.SharedPoints != nil {
			t.Fatalf("异常 JSON 兼容读取错误: %+v", last)
		}
	}
}

func TestListFishPaintErrors(t *testing.T) {
	db := openEmptyFishPaintDB(t)
	// 第二行的权重无法扫描为整数，不能返回已读到的第一行。
	if _, err := db.SQL.Exec(`INSERT INTO fish_paint(loc,fish_key,weight) VALUES
		('lake','carp',10), ('lake','pike','bad')`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, list := range []func(context.Context) ([]FishPaint, error){
		func(ctx context.Context) ([]FishPaint, error) { return db.ListFishPaint(ctx, "lake") },
		db.ListAllFishPaint,
	} {
		if rows, err := list(ctx); !errors.Is(err, context.Canceled) || rows != nil {
			t.Fatalf("取消查询: rows=%+v err=%v", rows, err)
		}
		if rows, err := list(t.Context()); err == nil || rows != nil {
			t.Fatalf("扫描失败: rows=%+v err=%v", rows, err)
		}
	}
}

func TestPaintDepthBandsAndFixedPointsReadBack(t *testing.T) {
	db, ctx := openEmptyFishPaintDB(t), context.Background()
	p := FishPaint{Loc: "lake", FishKey: "bream", Mode: "area", Weight: 40, Color: "#fff", Enabled: true,
		DepthBands:  [][2]float64{{0.05, 5.0}},
		FixedPoints: []paint.FixedPoint{{X: 12.5, Z: 34.5, Radius: 5, Shape: "round"}}}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	for _, list := range []func() ([]FishPaint, error){
		func() ([]FishPaint, error) { return db.ListFishPaint(ctx, "lake") },
		func() ([]FishPaint, error) { return db.ListAllFishPaint(ctx) },
	} {
		rows, err := list()
		if err != nil || len(rows) != 1 {
			t.Fatalf("read rows=%d err=%v", len(rows), err)
		}
		if len(rows[0].DepthBands) != 1 || math.Abs(rows[0].DepthBands[0][0]-0.05) > 1e-9 {
			t.Fatalf("浮点深度带读回失败: %+v", rows[0].DepthBands)
		}
		if len(rows[0].FixedPoints) != 1 || rows[0].FixedPoints[0].X != 12.5 {
			t.Fatalf("固定点几何读回失败: %+v", rows[0].FixedPoints)
		}
	}
}

func TestSaveFishPaintKeepsDepthBandsAndFixedPoints(t *testing.T) {
	db, ctx := openMigratedTestDB(t), context.Background()
	p := FishPaint{Loc: "lake", FishKey: "bream", Mode: "area", Weight: 40, Color: "#fff", Enabled: true,
		DepthBands:  [][2]float64{{0.05, 5.0}},
		FixedPoints: []paint.FixedPoint{{X: 12.5, Z: 34.5, Radius: 5, Shape: "round"}}}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	// 老调用方只带基础字段整行保存：未携带的带/几何必须从旧行回填。
	partial := FishPaint{Loc: "lake", FishKey: "bream", Mode: "area", Weight: 41, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &partial, "test"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	if rows[0].Weight != 41 || len(rows[0].DepthBands) != 1 || len(rows[0].FixedPoints) != 1 {
		t.Fatalf("upsert 未保留旧列: %+v", rows[0])
	}
}

func TestFishPaintLegacyPointRoundTrip(t *testing.T) {
	db, ctx := openMigratedTestDB(t), t.Context()
	p := FishPaint{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 20}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	// 模拟旧库中两列都只有格号与显式零坐标的混合数据。
	const raw = `[{"gx":-2,"gz":5,"z":0,"radius":350.06,"shape":"lure","source":" legacy "}]`
	if _, err := db.SQL.Exec(`UPDATE fish_paint SET zone_fixed_points_json=?, zone_shared_points_json=? WHERE loc=? AND fish_key=?`, raw, raw, p.Loc, p.FishKey); err != nil {
		t.Fatal(err)
	}
	want := paint.FixedPoint{X: -12, GX: -2, ZPresent: true, Radius: 350.1, Shape: "lure", Source: "legacy"}
	for pass := 1; pass <= 2; pass++ {
		rows, err := db.ListFishPaint(ctx, p.Loc)
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows=%d err=%v", len(rows), err)
		}
		got := rows[0]
		shared := want
		shared.Source = "group_shared"
		if len(got.FixedPoints) != 1 || got.FixedPoints[0] != want || len(got.SharedPoints) != 1 || got.SharedPoints[0] != shared {
			t.Fatalf("pass %d fixed=%+v shared=%+v", pass, got.FixedPoints, got.SharedPoints)
		}
		if pass == 1 {
			if err := db.SaveFishPaint(ctx, &got, "test"); err != nil {
				t.Fatal(err)
			}
			want.XPresent = true // 重新保存后 JSON 显式包含回推的 x。
		}
	}
}
