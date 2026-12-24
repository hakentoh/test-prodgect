package admin

import (
	"math"
	"net/http/httptest"
	"testing"

	"rf4server/internal/ecology/paint"
)

// 鱼情弹框三诊断共用的落点换算：传了合法 wx/wz 必须用真实落点（与判鱼 c.x/c.z 同口径），
// 没传/非法才回退格中心。这个契约断了会让热点命中判定恒错，前端就只剩基础权重。
func TestFishInfoDropPoint(t *testing.T) {
	gx, gz := 32, 49
	cx, cz := (float64(gx)+0.5)*paint.CellM, (float64(gz)+0.5)*paint.CellM

	cases := []struct {
		name      string
		query     string
		wantX     float64
		wantZ     float64
		wantExact bool
	}{
		{"真实落点", "?wx=256.7&wz=395.6", 256.7, 395.6, true},
		{"零坐标合法", "?wx=0&wz=0", 0, 0, true},
		{"未传回退", "", cx, cz, false},
		{"非数回退", "?wx=NaN&wz=395.6", cx, cz, false},
		{"越界回退", "?wx=999999&wz=395.6", cx, cz, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/fish/bait-drop-weights"+tc.query, nil)
			x, z, exact := fishInfoDropPoint(r, gx, gz)
			if math.Abs(x-tc.wantX) > 1e-9 || math.Abs(z-tc.wantZ) > 1e-9 || exact != tc.wantExact {
				t.Fatalf("got (%g,%g,%v), want (%g,%g,%v)", x, z, exact, tc.wantX, tc.wantZ, tc.wantExact)
			}
			wantSource := "cell_center"
			if tc.wantExact {
				wantSource = "drop_point"
			}
			if got := fishInfoPointSource(exact); got != wantSource {
				t.Fatalf("point_source got %q want %q", got, wantSource)
			}
		})
	}
}

// 热点命中必须走固定点几何（含同科临时点、休眠点不算），而不是旧涂格 zone_cells。
func TestFishInfoHotspotHitUsesFixedPoints(t *testing.T) {
	p := paint.FishPaint{
		Weight: 30,
		FixedPoints: []paint.FixedPoint{
			{X: 100, Z: 200, Radius: 8, Shape: "round"},
			{X: 300, Z: 400, Radius: 6, Shape: "lure"},
		},
		SharedPoints: []paint.FixedPoint{
			{X: 500, Z: 600, Radius: 10, Shape: "round"},
		},
	}
	cases := []struct {
		name string
		x, z float64
		want bool
	}{
		{"自身圆内", 100, 200, true},
		{"自身圆边缘", 108, 200, true},
		{"自身圆外", 120, 200, false},
		{"同科临时点", 505, 600, true},
		{"方块按边长", 305, 405, true},
		{"方块外", 310, 405, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fishInfoHotspotHit(p, tc.x, tc.z); got != tc.want {
				t.Fatalf("hit(%g,%g)=%v want %v", tc.x, tc.z, got, tc.want)
			}
		})
	}
	if got := fishInfoActiveHotspotCount(p); got != 3 {
		t.Fatalf("active hotspot count=%d want 3", got)
	}

	// 休眠点不计入命中，也不计入热点数。
	p.FixedPoints[0].Dormant = true
	if fishInfoHotspotHit(p, 100, 200) {
		t.Fatal("dormant hotspot must not hit")
	}
	if got := fishInfoActiveHotspotCount(p); got != 2 {
		t.Fatalf("active count after dormant=%d want 2", got)
	}
}
