package store

import (
	"context"
	"encoding/json"
	"math"
	"testing"
)

// 旧库升级路径：没有深度带/固定点数据的行，整行 upsert 时按空值处理，
// 有数据的行必须回填，不能把已配置的活动区与热点几何抹掉。

const (
	legacyFixedPoints = `[{"gx":1,"gz":2,"active":true,"x":12.5,"z":34.5,"radius":5,"shape":"round"}]`
	legacyDepthBands  = `[[0.05,5.0]]`
	legacySharedPoint = `[{"gx":2,"gz":3,"active":true,"x":20,"z":30,"radius":4,"shape":"round"}]`
)

func seedLegacyPaintRow(t *testing.T, db *DB, ctx context.Context) {
	t.Helper()
	_, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_paint(loc,fish_key,mode,weight,color,enabled,updated_ts,updated_by,group_name,zone_enabled,
		        zone_fixed_points_json,zone_depth_bands_json,zone_pref_depth,zone_shared_points_json)
		 VALUES('lake','bream','area',40,'#fff',1,0,'seed','',1,?,?,?,?)`,
		legacyFixedPoints, legacyDepthBands, 3.25, legacySharedPoint)
	if err != nil {
		t.Fatal(err)
	}
}

func assertLegacyColsKept(t *testing.T, p FishPaint) {
	t.Helper()
	if len(p.DepthBands) != 1 || math.Abs(p.DepthBands[0][0]-0.05) > 1e-9 {
		t.Fatalf("深度带丢失: %+v", p.DepthBands)
	}
	if len(p.FixedPoints) != 1 || math.Abs(p.FixedPoints[0].X-12.5) > 1e-9 {
		t.Fatalf("固定点丢失: %+v", p.FixedPoints)
	}
	if len(p.SharedPoints) != 1 || p.SharedPoints[0].X != 20 {
		t.Fatalf("同科临时点丢失: %+v", p.SharedPoints)
	}
	if math.Abs(p.PrefDepth-3.25) > 1e-9 {
		t.Fatalf("偏爱水深丢失: %v", p.PrefDepth)
	}
}

func TestSaveFishPaintBackfillsInvisibleCols(t *testing.T) {
	db, ctx := openMigratedTestDB(t), context.Background()
	seedLegacyPaintRow(t, db, ctx)
	p := FishPaint{Loc: "lake", FishKey: "bream", Mode: "area", Weight: 41, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	assertLegacyColsKept(t, rows[0])
}

func TestReplaceFishPaintLocKeepsInvisibleCols(t *testing.T) {
	db, ctx := openMigratedTestDB(t), context.Background()
	seedLegacyPaintRow(t, db, ctx)
	rows := []FishPaint{{Loc: "lake", FishKey: "bream", Mode: "area", Weight: 20, Color: "#fff", Enabled: true}}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, nil, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := db.ListFishPaint(ctx, "lake")
	if err != nil || len(got) != 1 {
		t.Fatalf("rows=%d err=%v", len(got), err)
	}
	assertLegacyColsKept(t, got[0])
}

// TestDropOldPaintColumnsNormalizesDeepMode 锁定 P3 旧库升级防御：
// 00116 删列后 Validate 只接受 global/area，历史库的 mode='deep' 行必须
// 在迁移里归一到 global，否则该行永久无法保存。实测现网 deep=0。
func TestDropOldPaintColumnsNormalizesDeepMode(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 114)
	if _, err := db.SQL.Exec(`
		INSERT INTO fish_paint(loc,fish_key,mode,weight,color,enabled,updated_ts,updated_by,group_name,zone_enabled)
		VALUES('lake','deepfish','deep',40,'#fff',1,0,'seed','',1)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := db.SQL.QueryRow(`SELECT mode FROM fish_paint WHERE fish_key='deepfish'`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "global" {
		t.Fatalf("deep 存量行未归一到 global: %s", mode)
	}
}

func TestDropOldPaintColumnsMigration(t *testing.T) {
	db, ctx := openMigratedTestDB(t), context.Background()
	for _, col := range []string{"cells_json", "zone_cells_json", "zone_mode", "zone_points_json", "deep_min_m"} {
		var n int
		if err := db.SQL.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('fish_paint') WHERE name=?`, col).Scan(&n); err != nil || n != 0 {
			t.Fatalf("旧列 %s 未删除: count=%d err=%v", col, n, err)
		}
	}
	var n int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='fish_active_zone'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("fish_active_zone 未删除: count=%d err=%v", n, err)
	}
	var raw string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT zone_depth_bands_json FROM fish_paint LIMIT 1`).Scan(&raw); err == nil {
		var bands [][2]float64
		if json.Unmarshal([]byte(raw), &bands) != nil {
			t.Fatalf("深度带 JSON 损坏: %s", raw)
		}
	}
}
