package paint

import (
	"context"
	"testing"
)

// TestClampRadiusToMap 锁定审核收紧口径：半径上限按地图半宽注入（Deps.MapHalfWidthM），
// 不再有固定 200 硬夹；未知地图才回落到保守默认档。
func TestClampRadiusToMap(t *testing.T) {
	ctx := context.Background()

	// 大图：半宽 1500，半径 900（旧硬夹 200 会误伤）应原样保留，超限的 1800 夹到 1500。
	d := &testDeps{mapHalfWidthM: 1500}
	p := &FishPaint{
		Loc: "level_011_ladoga_02",
		FixedPoints: []FixedPoint{
			{X: 100, Z: 100, Radius: 900, Shape: "round"},
			{X: 200, Z: 200, Radius: 1800, Shape: "lure"},
		},
		SharedPoints: []FixedPoint{
			{X: 300, Z: 300, Radius: 2200, Shape: "round", Source: "group_shared"},
		},
	}
	NewService(d).clampRadiusToMap(ctx, p)
	if got := p.FixedPoints[0].Radius; got != 900 {
		t.Fatalf("大图内半径 900 应保留，实得 %v", got)
	}
	if got := p.FixedPoints[1].Radius; got != 1500 {
		t.Fatalf("超半宽半径应夹到 1500，实得 %v", got)
	}
	if got := p.SharedPoints[0].Radius; got != 1500 {
		t.Fatalf("同科临时点超半宽应夹到 1500，实得 %v", got)
	}

	// 未知地图：ok=false，回落到保守默认档 200。
	d2 := &testDeps{mapHalfWidthM: 0}
	p2 := &FishPaint{Loc: "unknown", FixedPoints: []FixedPoint{{X: 0, Z: 0, Radius: 500}}}
	NewService(d2).clampRadiusToMap(ctx, p2)
	if got := p2.FixedPoints[0].Radius; got != defaultHalfWidthM {
		t.Fatalf("未知地图应回落默认档 %v，实得 %v", defaultHalfWidthM, got)
	}
}

// TestMaxHotspotsTightened 锁定数量上限从 2000 收紧到 999（三处引用同判）。
func TestMaxHotspotsTightened(t *testing.T) {
	if MaxHotspots != 999 {
		t.Fatalf("MaxHotspots 应为 999，实得 %d", MaxHotspots)
	}
	p := FishPaint{FixedPoints: make([]FixedPoint, MaxHotspots+1)}
	if err := p.ValidateFixedPoints(); err == nil {
		t.Fatal("超过 MaxHotspots 应被 ValidateFixedPoints 拒绝")
	}
}

// TestClampRadiusBeforeBudget 锁定审核 P2-3：SetFixedPoints 必须先夹半径再算休眠预算。
// 旧顺序用超限半径把点判成超额并休眠，夹小半径后不重算 -> 留下错误的 dormant。
// 由 PR-3（#751）引入，合并时以 PR-4 的 testDeps 为基底补回，避免门禁抓不到的顺序回退。
func TestClampRadiusBeforeBudget(t *testing.T) {
	ctx := context.Background()
	d := &testDeps{mapHalfWidthM: 8}
	// 活动区 200 格 × 64 = 12800 m²：半径 200 的热点(125664 m²×3.75)会超额，
	// 夹到 8 后(约 201 m²×3.75)远在预算内。
	d.water = make([]WaterCell, 200)
	for i := range d.water {
		d.water[i] = WaterCell{GX: i, GZ: 0, Depth: 10}
	}
	d.paintRows = []FishPaint{{Loc: "lake", FishKey: "carp", Mode: "global", ZoneEnabled: true,
		Weight: 20, FixedPoints: []FixedPoint{{X: 100, Z: 100, Radius: 200, Shape: "round", XPresent: true, ZPresent: true, Active: true}}}}
	points := []FixedPoint{{X: 100, Z: 100, XPresent: true, ZPresent: true}}

	saved, slept, err := NewService(d).SetFixedPoints(ctx, "lake", "carp", points, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(slept) != 0 {
		t.Fatalf("夹半径后应回到预算内、不再休眠，实得 slept=%v", slept)
	}
	if len(saved) != 1 || saved[0].Radius != 8 || saved[0].Dormant {
		t.Fatalf("落库点应是夹后半径 8 且未休眠，实得 %+v", saved)
	}
}
