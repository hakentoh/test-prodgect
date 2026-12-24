package paint

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// 本文件只测本 PR 新增的模型方法；旧 WeightAt/Cells 口径由既有 paint_test.go 覆盖。

// TestFishPaintMarshalEmitsInvisibleCols 锁定导出侧前提：四个隐形列不带 omitempty，
// 空 FishPaint 序列化后也必须写出 []/0 四个键。否则 A 服删空热点导出时该鱼包内无键，
// B 服导入 decode 后 Provided=false，会被库内旧值顶回（真 bug：两条写入路径口径漂移）。
func TestFishPaintMarshalEmitsInvisibleCols(t *testing.T) {
	// 用显式空切片模拟「删空四列」的真实导出行。零值 nil 切片会 marshal 成 null，
	// 无法表达「显式写空数组」的语义，也不能证明 omitempty 回归会被抓住。
	b, err := json.Marshal(FishPaint{
		Loc: "x", FishKey: "y", Mode: "global",
		FixedPoints: []FixedPoint{}, SharedPoints: []FixedPoint{}, DepthBands: [][2]float64{},
	})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	// 键存在 + 值为 []/0 同时锁定：有人把 omitempty 加回去时键消失会红，
	// 有人改成 null 时值断言会红——两条回归路径都挡住。
	for _, want := range []string{
		`"zone_fixed_points":[]`, `"zone_shared_points":[]`,
		`"zone_depth_bands":[]`, `"zone_pref_depth":0`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("导出必须显式写 %s: %s", want, b)
		}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"zone_fixed_points", "zone_shared_points", "zone_depth_bands", "zone_pref_depth"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("导出包缺键 %q（omitempty 不得用于四列）: %s", key, b)
		}
	}
	// round-trip：导出的空包 decode 后四列 Provided 必须全 true，导入侧才不回填。
	var p FishPaint
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if !p.FixedPointsProvided || !p.SharedPointsProvided || !p.DepthBandsProvided || !p.PrefDepthProvided {
		t.Fatalf("导出包 round-trip 后 Provided 未置位: %t/%t/%t/%t",
			p.FixedPointsProvided, p.SharedPointsProvided, p.DepthBandsProvided, p.PrefDepthProvided)
	}
}

// TestFishPaintUnmarshalFixedPointsProvided 锁定审核 P2-1 系统性口径：整行保存 decode 后，
// 四个隐形列哪个键出现哪个 Provided 就为 true（空数组/0/null 也算显式），store 因此
// 不再用库内旧值回填；老前端不带键时保持 false 走回填保护。
func TestFishPaintUnmarshalFixedPointsProvided(t *testing.T) {
	cases := []struct {
		name                       string
		body                       string
		fixed, shared, bands, pref bool
	}{
		{"四列空值=清空", `{"zone_fixed_points":[],"zone_shared_points":[],"zone_depth_bands":[],"zone_pref_depth":0}`, true, true, true, true},
		{"固定点有值", `{"zone_fixed_points":[{"x":1,"z":2,"radius":4}]}`, true, false, false, false},
		{"null 也视为显式提供", `{"zone_fixed_points":null}`, true, false, false, false},
		{"只带深度带", `{"zone_depth_bands":[[1,20]]}`, false, false, true, false},
		{"缺字段=老前端回填保护", `{"weight":10}`, false, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p FishPaint
			if err := json.Unmarshal([]byte(tc.body), &p); err != nil {
				t.Fatal(err)
			}
			if p.FixedPointsProvided != tc.fixed || p.SharedPointsProvided != tc.shared ||
				p.DepthBandsProvided != tc.bands || p.PrefDepthProvided != tc.pref {
				t.Fatalf("Provided 标记: got %t/%t/%t/%t want %t/%t/%t/%t",
					p.FixedPointsProvided, p.SharedPointsProvided, p.DepthBandsProvided, p.PrefDepthProvided,
					tc.fixed, tc.shared, tc.bands, tc.pref)
			}
		})
	}
	// FixedPoint 自身的 UnmarshalJSON（XPresent/ZPresent）在 FishPaint 内仍照常调用。
	var p FishPaint
	if err := json.Unmarshal([]byte(`{"zone_fixed_points":[{"x":0,"z":0,"radius":4}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.FixedPoints) != 1 || !p.FixedPoints[0].XPresent || !p.FixedPoints[0].ZPresent {
		t.Fatalf("内层 FixedPoint 坐标标记丢失: %+v", p.FixedPoints)
	}
}

func TestNewModelFixedPointZeroCoordKept(t *testing.T) {
	// 显式写 0 是合法世界坐标，不能被当成「缺坐标」回推格中心。
	var fp FixedPoint
	if err := json.Unmarshal([]byte(`{"gx":0,"gz":25,"x":0,"z":200,"radius":4}`), &fp); err != nil {
		t.Fatal(err)
	}
	if !fp.XPresent || !fp.ZPresent {
		t.Fatalf("XPresent/ZPresent = %t/%t, want true/true", fp.XPresent, fp.ZPresent)
	}
	p := &FishPaint{FixedPoints: []FixedPoint{fp}}
	p.NormalizeFixedPoints()
	if len(p.FixedPoints) != 1 || p.FixedPoints[0].X != 0 || p.FixedPoints[0].Z != 200 {
		t.Fatalf("合法 0 坐标被搬走: %+v", p.FixedPoints)
	}
}

func TestNewModelNormalizeAndDedupAreSeparate(t *testing.T) {
	// 读取侧只归一、不删点：两个完全相同的点经 Normalize 后仍是 2 个。
	p := &FishPaint{FixedPoints: []FixedPoint{
		{X: 10, Z: 10, Radius: 5, Shape: "round", Active: true},
		{X: 10, Z: 10, Radius: 5, Shape: "round", Active: true},
		{X: 30, Z: 30, Radius: 5, Shape: "round", Active: true},
	}}
	p.NormalizeFixedPoints()
	if len(p.FixedPoints) != 3 {
		t.Fatalf("NormalizeFixedPoints 删了点: len=%d", len(p.FixedPoints))
	}
	p.DedupFixedPoints()
	if len(p.FixedPoints) != 2 {
		t.Fatalf("DedupFixedPoints 未收敛重复点: len=%d", len(p.FixedPoints))
	}
}

func TestNewModelDedupPreserveQuota(t *testing.T) {
	// preserve 名额保留库里已有的重复点，只收敛新上送的重复点。
	p := &FishPaint{FixedPoints: []FixedPoint{
		{X: 10, Z: 10, Radius: 5, Shape: "round"},
		{X: 10, Z: 10, Radius: 5, Shape: "round"},
		{X: 10, Z: 10, Radius: 5, Shape: "round"},
	}}
	quota := map[string]int{FixedPointGeomKey(p.FixedPoints[0]): 2}
	p.DedupFixedPoints(quota)
	if len(p.FixedPoints) != 2 {
		t.Fatalf("preserve 名额未生效: len=%d", len(p.FixedPoints))
	}
}

func TestNewModelDepthBandsNormalizeAndHit(t *testing.T) {
	p := &FishPaint{DepthBands: [][2]float64{
		{8, 2},   // 反向 → 归一为 [2,8]
		{2.5, 6}, // 与上一段重叠 → 合并
		{19, 19}, // hi-lo<0.01 → 丢弃
	}}
	p.NormalizeDepthBands()
	if len(p.DepthBands) != 1 || p.DepthBands[0][0] != 2 || p.DepthBands[0][1] != 8 {
		t.Fatalf("深度带归一/合并错误: %+v", p.DepthBands)
	}
	if !p.InDepthBand(5) || p.InDepthBand(15) {
		t.Fatalf("InDepthBand 判定错误: bands=%+v", p.DepthBands)
	}
	// 无带 = 不限制。
	empty := FishPaint{}
	if !empty.InDepthBand(999) {
		t.Fatal("无深度带时应不限制")
	}
}

func TestNewModelEffectiveHotspots(t *testing.T) {
	p := &FishPaint{
		FixedPoints:  []FixedPoint{{X: 10, Z: 10, Radius: 5, Shape: "round"}},
		SharedPoints: []FixedPoint{{X: 10, Z: 10, Radius: 5, Shape: "round"}, {X: 30, Z: 30, Radius: 4, Shape: "round"}},
	}
	got := p.EffectiveHotspots()
	if len(got) != 2 {
		t.Fatalf("EffectiveHotspots 去重/合并错误: len=%d %+v", len(got), got)
	}
}

func TestNewModelWeightAt(t *testing.T) {
	base := FishPaint{Enabled: true, Mode: "global", Weight: 40}
	if got := WeightAt(base, false, 0); got != 40 {
		t.Fatalf("global: %v", got)
	}
	base.Mode = "area"
	if got := WeightAt(base, true, 5); got != 0 {
		t.Fatalf("area 无带应不出: %v", got)
	}
	base.DepthBands = [][2]float64{{2, 8}}
	if got := WeightAt(base, true, 5); got != 40 {
		t.Fatalf("area 带内: %v", got)
	}
	if got := WeightAt(base, true, 15); got != 0 {
		t.Fatalf("area 带外: %v", got)
	}
	if got := WeightAt(base, false, 15); got != 40 {
		t.Fatalf("area 水深未知应放行: %v", got)
	}
	base.Enabled = false
	if got := WeightAt(base, true, 5); got != -1 {
		t.Fatalf("disabled: %v", got)
	}
}

func TestNewModelWorldCoordinateGuard(t *testing.T) {
	// 格上限 8192 不能当米数用：合法世界坐标 24000 米（第 3000 格）不能被搬走。
	p := &FishPaint{FixedPoints: []FixedPoint{{GX: 3000, GZ: 3000, X: 24000, Z: 24000, Radius: 4}}}
	p.NormalizeFixedPoints()
	got := p.FixedPoints[0]
	if got.X != 24000 || got.Z != 24000 || got.GX != 3000 || got.GZ != 3000 {
		t.Fatalf("合法世界坐标被搬走: %+v", got)
	}
	if err := p.ValidateFixedPoints(); err != nil {
		t.Fatalf("合法坐标校验失败: %v", err)
	}

	// 未经归一的脏数据必须在校验阶段被发现，而不是只查派生格号。
	bad := FishPaint{FixedPoints: []FixedPoint{{X: 1e9, Z: 0}}}
	if err := bad.ValidateFixedPoints(); err == nil {
		t.Fatal("X=1e9 应被 ValidateFixedPoints 拒绝")
	}

	// 同科临时热点沿用同一米数上限。
	s := &FishPaint{SharedPoints: []FixedPoint{{X: 24000, Z: 24000, Radius: 4}}}
	s.NormalizeSharedPoints()
	if len(s.SharedPoints) != 1 || s.SharedPoints[0].X != 24000 || s.SharedPoints[0].GX != 3000 {
		t.Fatalf("SharedPoints 世界坐标被搬走: %+v", s.SharedPoints)
	}
}

func TestNewModelValidateNormalizesLegacyDirtyPoints(t *testing.T) {
	// P2-2：现网库 500 行热点里有少数点缺 x/z。这类脏点经 Validate() 内的归一
	// 回推成合法坐标后应通过校验，不能因为挂了 ValidateFixedPoints 就把老数据
	// 的「读→存」打挂（否则相当于一保存就丢整条鱼的配置）。
	var fp []FixedPoint
	if err := json.Unmarshal([]byte(`[{"gx":3,"gz":4,"active":true,"radius":5}]`), &fp); err != nil {
		t.Fatal(err)
	}
	if fp[0].XPresent || fp[0].ZPresent {
		t.Fatalf("缺坐标应记录为 false: %+v", fp[0])
	}
	p := FishPaint{Loc: "lake", FishKey: "salvel_l", Mode: "area", Weight: 40,
		Enabled: true, DepthBands: [][2]float64{{0, 10}}, FixedPoints: fp}
	if err := p.Validate(); err != nil {
		t.Fatalf("历史缺点归一后应通过 Validate: %v", err)
	}
	if got := p.FixedPoints[0]; math.Abs(got.X-28) > 1e-6 || math.Abs(got.Z-36) > 1e-6 {
		t.Fatalf("缺点应按格中心回推: %+v", got)
	}
	if err := p.ValidateFixedPoints(); err != nil {
		t.Fatalf("归一后固定点应过校验: %v", err)
	}
}

func TestNewModelPrefDepthNormalize(t *testing.T) {
	p := &FishPaint{PrefDepth: 100.126}
	p.NormalizePrefDepth()
	if p.PrefDepth != 100.13 {
		t.Fatalf("最爱水深应按厘米取整: %v", p.PrefDepth)
	}
	p.PrefDepth = -5
	p.NormalizePrefDepth()
	if p.PrefDepth != 0 {
		t.Fatalf("负水深应收敛到 0: %v", p.PrefDepth)
	}
	p.PrefDepth = 999
	p.NormalizePrefDepth()
	if p.PrefDepth != 500 {
		t.Fatalf("超上限应收敛到 500: %v", p.PrefDepth)
	}
}

func TestNewModelInDepthBandReversed(t *testing.T) {
	p := FishPaint{DepthBands: [][2]float64{{8, 2}}}
	if !p.InDepthBand(5) || p.InDepthBand(9) {
		t.Fatalf("反向区间应交换两端后判定: bands=%+v", p.DepthBands)
	}
}
