package admin

import (
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/ecology/paint"
	"rf4server/internal/logging"
)

// 内置水域与 00117 固定点必须可以原样导出再导入，不得因无变化导入触发水外裁剪。
func TestBuiltInWaterMaskRoundTripKeepsFixedPoints(t *testing.T) {
	db := testDB(t)
	srv := NewServer(config.Admin{JWTSecret: "test"}, db, logging.Discard(), nil)
	bridge := &paintBridge{s: srv}
	svc := paint.NewService(bridge)
	ctx := t.Context()

	rows, err := db.SQL.QueryContext(ctx, `SELECT DISTINCT loc FROM fish_water_mask ORDER BY loc`)
	if err != nil {
		t.Fatal(err)
	}
	var locs []string
	for rows.Next() {
		var loc string
		if err := rows.Scan(&loc); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		locs = append(locs, loc)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(locs) != 17 {
		t.Fatalf("内置水域种子应为 17 张图，实得 %d", len(locs))
	}

	pointCount := func(loc string) int {
		t.Helper()
		paints, err := bridge.ListFishPaint(ctx, loc)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, p := range paints {
			n += len(p.FixedPoints) + len(p.SharedPoints)
		}
		return n
	}

	for _, loc := range locs {
		list, err := svc.ListWater(ctx, loc)
		if err != nil {
			t.Fatal(err)
		}
		cells, _ := list["rows"].([]paint.WaterCell)
		before := pointCount(loc)
		bundle := &paint.WaterBundle{
			Format: paint.WaterBundleFormat, Version: paint.BundleVersion,
			Loc: loc, Cells: cells,
		}
		out, err := svc.ImportWaterBundle(ctx, bundle, loc, "test")
		if err != nil {
			t.Fatalf("%s 原样导入失败: %v", loc, err)
		}
		after := pointCount(loc)
		if after != before {
			t.Fatalf("%s 原样导入丢失固定点: %d -> %d (trim=%v)", loc, before, after, out["trim_cells"])
		}
		if trim := out["trim_cells"]; trim != 0 {
			t.Fatalf("%s 原样导入 trim_cells=%v，期望 0", loc, trim)
		}
	}
}
