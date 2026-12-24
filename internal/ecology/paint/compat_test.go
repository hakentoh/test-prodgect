package paint

import (
	"math"
	"testing"
)

// 本文件锁定 PR-4 判鱼口径：活动区只看深度带，热区只看固定点几何。
// 旧涂格、auto/band 开关、deep/DeepMinM 模式均已删除。

func TestWeightAtDepthBandsOnly(t *testing.T) {
	area := FishPaint{Enabled: true, Mode: "area", Weight: 40,
		DepthBands: [][2]float64{{2, 8}}}
	if got := WeightAt(area, true, 5); got != 40 {
		t.Fatalf("带内应返回 40，实得 %v", got)
	}
	if got := WeightAt(area, true, 15); got != 0 {
		t.Fatalf("带外应返回 0，实得 %v", got)
	}
	area.DepthBands = nil
	if got := WeightAt(area, true, 5); got != 0 {
		t.Fatalf("双空应不出，实得 %v", got)
	}
}

func TestWeightAtFloatBands(t *testing.T) {
	// 库里真实例子：bream [0.05,5.0]、c_barbel [0.3,4.0] 都是浮点浅水带。
	p := FishPaint{Enabled: true, Mode: "area", Weight: 40,
		DepthBands: [][2]float64{{0.05, 5.0}}}
	if got := WeightAt(p, true, 0.18); got != 40 {
		t.Fatalf("浅水带 0.18 应命中，实得 %v", got)
	}
	if got := WeightAt(p, true, 5.01); got != 0 {
		t.Fatalf("带上沿外应不出，实得 %v", got)
	}
	if got := WeightAt(p, false, 0); got != 40 {
		t.Fatalf("水深未知应放行，实得 %v", got)
	}
}

func TestWeightAtGlobalUnaffected(t *testing.T) {
	p := FishPaint{Enabled: true, Mode: "global", Weight: 40,
		DepthBands: [][2]float64{{1, 4.8}}}
	for _, dm := range []float64{0, 3, 100} {
		if got := WeightAt(p, true, dm); got != 40 {
			t.Fatalf("global depth=%v: %v", dm, got)
		}
	}
}

func TestWeightAtDisabledAndUnknownMode(t *testing.T) {
	p := FishPaint{Enabled: true, Mode: "area", Weight: 40,
		DepthBands: [][2]float64{{1, 5}}}
	p.Enabled = false
	if got := WeightAt(p, true, 3); got != -1 {
		t.Fatalf("未启用应返回 -1，实得 %v", got)
	}
	p.Enabled = true
	p.Mode = "unknown"
	if got := WeightAt(p, true, 3); got != -1 {
		t.Fatalf("未知模式应返回 -1，实得 %v", got)
	}
	// NaN 水深按带外处理，不能误放行。
	p.Mode = "area"
	if got := WeightAt(p, true, math.NaN()); got != 0 {
		t.Fatalf("NaN 水深应返回 0，实得 %v", got)
	}
}

func TestValidateDepthBandWithHotspot(t *testing.T) {
	// 深度带 + 固定点热点应可保存；Validate 不再拿旧涂格当活动区。
	p := FishPaint{Loc: "lake", FishKey: "bream", Mode: "area", Weight: 40,
		Color: "#fff", Enabled: true,
		DepthBands:  [][2]float64{{0.05, 5}},
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 5, Shape: "round"}},
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("深度带 + 热点应可保存: %v", err)
	}
	if err := p.ValidateFixedPoints(); err != nil {
		t.Fatalf("固定点校验不应误报: %v", err)
	}
}
