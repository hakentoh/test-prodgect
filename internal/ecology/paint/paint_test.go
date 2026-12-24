package paint

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"net/http"
	"strings"
	"testing"

	"rf4server/internal/ecology/baitfirst"
)

// testDeps 是 paint.Service 的最小内存实现，供服务层规则测试使用。
type testDeps struct {
	queues            []string
	audits            []string
	water             []WaterCell
	replacedRows      []FishPaint
	replacedBoosts    map[string]FishBoost
	saveCalls         int
	savedWeights      []int // SaveFishPaint 每次保存的基础权重副本
	clearCalls        int
	replaceCalls      int
	waterCalls        int
	paintCalls        int
	paintRows         []FishPaint
	pushErr           error
	waterErr          error
	curBoost          float64 // FishBoostFor 返回的当前倍率；0 时默认 3.75
	previewBoost      float64 // PreviewFishBoost 返回的目标倍率；由测试设置
	setBaseCalls      int
	setRarityCalls    int
	updateBoostCalls  int
	fixedPointWrites  [][]FixedPoint // SetFishPaintFixedPoints 每次写入的点副本
	sharedPointWrites [][]FixedPoint // SetFishPaintSharedPoints 每次写入的点副本
	savedFixedPoints  [][]FixedPoint // SaveFishPaint 每次保存的点副本（SetFixedPoints 走整行 upsert）
	savedSharedPoints [][]FixedPoint // SaveFishPaint 每次保存的共享点副本
	zoneEnabledWrites int            // SetFishPaintZoneEnabled 调用次数（P3-4 断言被拒时不写）
	fixedPointErr     error          // SetFishPaintFixedPoints 注入失败：休眠落库失败时开关必须不写
	mapHalfWidthM     float64        // MapHalfWidthM 返回值；>0 视为已知地图
}

func (d *testDeps) ListFishPaint(context.Context, string) ([]FishPaint, error) {
	d.paintCalls++
	return append([]FishPaint(nil), d.paintRows...), nil
}
func (d *testDeps) FishPaintWeightLimit(context.Context, string) int        { return 100 }
func (d *testDeps) FishPaintPresets(context.Context, string) map[string]int { return nil }
func (d *testDeps) FishExists(context.Context, string) (bool, error)        { return true, nil }
func (d *testDeps) ReplaceFishPaintLoc(_ context.Context, _ string, rows []FishPaint, boosts map[string]FishBoost, _ string) error {
	d.replaceCalls++
	d.replacedRows = append([]FishPaint(nil), rows...)
	d.replacedBoosts = boosts
	return nil
}
func (d *testDeps) DeleteFishPaint(context.Context, string, string) error { return nil }
func (d *testDeps) ClearFishPaintLoc(context.Context, string) error {
	d.clearCalls++
	return nil
}
func (d *testDeps) SetFishPaintFixedPoints(_ context.Context, _, _ string, points []FixedPoint, _ string) error {
	d.fixedPointWrites = append(d.fixedPointWrites, append([]FixedPoint(nil), points...))
	return d.fixedPointErr
}
func (d *testDeps) SaveFishPaint(_ context.Context, p *FishPaint, _ string) error {
	d.saveCalls++
	d.savedWeights = append(d.savedWeights, p.Weight)
	d.savedFixedPoints = append(d.savedFixedPoints, append([]FixedPoint(nil), p.FixedPoints...))
	d.savedSharedPoints = append(d.savedSharedPoints, append([]FixedPoint(nil), p.SharedPoints...))
	return nil
}
func (d *testDeps) SetFishPaintSharedPoints(_ context.Context, _, _ string, points []FixedPoint, _ string) error {
	d.sharedPointWrites = append(d.sharedPointWrites, append([]FixedPoint(nil), points...))
	return nil
}
func (d *testDeps) SetFishPaintGroup(context.Context, string, string, string, string) error {
	return nil
}
func (d *testDeps) FishLayer(context.Context, string) (float64, float64, float64, bool) {
	return 0, 0, 0, false
}
func (d *testDeps) FishPaintGroupFor(context.Context, string, string) string { return "" }
func (d *testDeps) FishPaintGroupKeys(context.Context, string, string, string) ([]string, error) {
	return nil, nil
}
func (d *testDeps) SetFishPaintZoneEnabled(context.Context, string, string, bool) error {
	d.zoneEnabledWrites++
	return nil
}
func (d *testDeps) ListFishWaterCells(context.Context, string) ([]WaterCell, error) {
	d.waterCalls++
	if d.waterErr != nil {
		return nil, d.waterErr
	}
	return append([]WaterCell(nil), d.water...), nil
}
func (d *testDeps) ReplaceFishWaterCells(context.Context, string, []WaterCell) error {
	return nil
}
func (d *testDeps) TrimGlobalHotspotsToWater(context.Context, string, []WaterCell, string) (int, int, error) {
	return 0, 0, nil
}
func (d *testDeps) UpdateFishBoost(context.Context, string, string, float64, string) error {
	d.updateBoostCalls++
	return nil
}
func (d *testDeps) FishBoostFor(context.Context, string, string) (float64, string, bool) {
	cur := d.curBoost
	if cur == 0 {
		cur = 3.75
	}
	return cur, "fish_config_all_20261202_tier6_8_15", true
}
func (d *testDeps) FishBoostBaseFor(context.Context, string, string) float64 { return 15 }
func (d *testDeps) SetFishBoostBase(context.Context, string, string, float64, string) error {
	d.setBaseCalls++
	return nil
}
func (d *testDeps) FishRarityOverrideFor(context.Context, string, string) int64 { return 0 }
func (d *testDeps) SetFishRarityOverride(context.Context, string, string, int64, string) error {
	d.setRarityCalls++
	return nil
}
func (d *testDeps) PreviewFishBoost(_ context.Context, _, _ string, baseOverride float64, rarityOverride int64) float64 {
	if d.previewBoost > 0 {
		return d.previewBoost
	}
	// 未显式设置时，按传入候选做一个可预期的最低限度模拟（仅供不受封顶约束的用例）。
	return 3.75
}
func (d *testDeps) Hotspots(context.Context, string) ([]HotSpotRow, error) { return nil, nil }
func (d *testDeps) MapHalfWidthM(context.Context, string) (float64, bool) {
	if d.mapHalfWidthM > 0 {
		return d.mapHalfWidthM, true
	}
	return 0, false
}
func (d *testDeps) TunableGet(context.Context, string) (string, bool, error) {
	return "", false, nil
}
func (d *testDeps) TunableSet(context.Context, string, string, string) error { return nil }
func (d *testDeps) QueuePush(_ context.Context, payload string) error {
	if d.pushErr != nil {
		return d.pushErr
	}
	d.queues = append(d.queues, payload)
	return nil
}
func (d *testDeps) Audit(_ context.Context, _, action, _, detail string) error {
	d.audits = append(d.audits, action+" "+detail)
	return nil
}
func (d *testDeps) Warn(string, ...any)        {}
func (d *testDeps) Actor(*http.Request) string { return "test" }

// floorCapArea 是 floorDeps 场景按面积口径（与判鱼/前端同源）的封顶值：
// act=10 格×64 m²、hot=三个 r=1 点的并集采样面积、w=10 → ClusterMaxBoost(w*act, w*hot, w)。
// 用与实现同一个 ActiveHotspotArea 几何函数取面积，避免手写 πr² 与 0.5 m 采样口径不符；
// 旧格心口径的 3.1 已废弃（审核 P2-3）。
var floorCapArea = func() float64 {
	p := &FishPaint{Weight: 10, FixedPoints: []FixedPoint{
		{X: 4, Z: 4, Radius: 1, Shape: "round", Active: true},
		{X: 12, Z: 4, Radius: 1, Shape: "round", Active: true},
		{X: 20, Z: 4, Radius: 1, Shape: "round", Active: true},
	}}
	return baitfirst.ClusterMaxBoost(10*(10*CellArea), 10*ActiveHotspotArea(p.EffectiveHotspots()), 10)
}()

// floorDeps 构造固定点封顶场景：area 鱼 10 格水域权重各 10，3 个半径 1 米热点。
func floorDeps(preview float64, cur float64) *testDeps {
	water := make([]WaterCell, 0, 10)
	for i := 0; i < 10; i++ {
		water = append(water, WaterCell{GX: i, GZ: 0, Depth: 10})
	}
	points := make([]FixedPoint, 0, 3)
	for i := 0; i < 3; i++ {
		points = append(points, FixedPoint{X: float64(i*8) + 4, Z: 4, Radius: 1, Shape: "round", Active: true, Source: "manual"})
	}
	p := FishPaint{Loc: "loc", FishKey: "fish", Mode: "area", Weight: 10,
		Enabled: true, ZoneEnabled: true, DepthBands: [][2]float64{{0, 20}}, FixedPoints: points}
	return &testDeps{paintRows: []FishPaint{p}, water: water, previewBoost: preview, curBoost: cur}
}

// TestHotspotFloorMaxBoostUsesFixedPoints 封顶口径：与判鱼/前端同为面积口径，
// 分母取深度带覆盖水域面积，热点取固定点几何并集面积；无冷格/无热点时不夹取。
func TestHotspotFloorMaxBoostUsesFixedPoints(t *testing.T) {
	ctx := context.Background()
	d := floorDeps(0, 0)
	p := &d.paintRows[0]
	if got := NewService(d).hotspotFloorMaxBoost(ctx, "loc", p); math.Abs(got-floorCapArea) > 1e-9 {
		t.Fatalf("面积口径封顶应为 %v，实得 %v", floorCapArea, got)
	}
	narrow := *p
	narrow.DepthBands = [][2]float64{{0, 6}}
	if got := NewService(d).hotspotFloorMaxBoost(ctx, "loc", &narrow); got != 0 {
		t.Fatalf("无冷格应返回 0，实得 %v", got)
	}
	empty := *p
	empty.FixedPoints = nil
	if got := NewService(d).hotspotFloorMaxBoost(ctx, "loc", &empty); got != 0 {
		t.Fatalf("无热点应返回 0，实得 %v", got)
	}
	noBand := *p
	noBand.DepthBands = nil
	d.waterCalls = 0
	// 面积口径与判鱼 hotspotActivityOf 同构：先取 water 再算活动区；
	// area 空带 → FishActivityArea=0 → cap=0（不夹取）。查一次水纹属预期。
	if got := NewService(d).hotspotFloorMaxBoost(ctx, "loc", &noBand); got != 0 || d.waterCalls != 1 {
		t.Fatalf("空带应返回 0 且取一次水纹: cap=%v calls=%d", got, d.waterCalls)
	}
}

// TestSavePaintUsesDepthBandsForBudget 空深度带从旧行回填后，预算按带内格算。
func TestSavePaintUsesDepthBandsForBudget(t *testing.T) {
	ctx := context.Background()
	water := []WaterCell{
		{GX: 0, GZ: 0, Kind: "river", Depth: 5},
		{GX: 1, GZ: 0, Kind: "river", Depth: 5},
		{GX: 2, GZ: 0, Kind: "river", Depth: 5},
	}
	old := FishPaint{Loc: "loc", FishKey: "fish", Mode: "area", Weight: 10,
		Enabled: true, ZoneEnabled: true, DepthBands: [][2]float64{{0, 10}},
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 5, Shape: "round", Active: true, Source: "manual"}}}
	d := &testDeps{paintRows: []FishPaint{old}, water: water, curBoost: 1}
	req := FishPaint{Loc: "loc", FishKey: "fish", Mode: "area", Weight: 10,
		Enabled: true, ZoneEnabled: true,
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 5, Shape: "round", Active: true, Source: "manual"}}}
	slept, _, err := NewService(d).SavePaint(ctx, &req, "test")
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if len(req.DepthBands) != 1 || len(slept) != 0 {
		t.Fatalf("空带应回填且 3 格 192 m² 不休眠: bands=%+v slept=%+v", req.DepthBands, slept)
	}
}

// TestSavePaintClampsInheritedSharedRadius 锁定共享点继承顺序：
// 同科旧共享点是在请求体之外继承的，必须和自身点一起经过地图半宽夹取后再落库。
func TestSavePaintClampsInheritedSharedRadius(t *testing.T) {
	ctx := context.Background()
	old := FishPaint{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 20,
		Enabled: true, ZoneEnabled: true, Group: "cyprinidae",
		SharedPoints: []FixedPoint{{X: 40, Z: 40, Radius: 50, Shape: "round", Source: "group_shared"}}}
	d := &testDeps{paintRows: []FishPaint{old}, mapHalfWidthM: 8}
	req := FishPaint{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 20,
		Enabled: true, ZoneEnabled: true, Group: "cyprinidae",
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 1, Shape: "round"}}}
	if _, _, err := NewService(d).SavePaint(ctx, &req, "test"); err != nil {
		t.Fatal(err)
	}
	if len(d.savedSharedPoints) == 0 || len(d.savedSharedPoints[0]) != 1 {
		t.Fatalf("共享点未落库: %+v", d.savedSharedPoints)
	}
	if got := d.savedSharedPoints[0][0].Radius; got != 8 {
		t.Fatalf("继承共享点半径应夹到地图半宽 8，实得 %v", got)
	}
}

func TestWebFS(t *testing.T) {
	f, err := fs.ReadFile(WebFS(), "paint.js")
	if err != nil {
		t.Fatalf("embed paint.js: %v", err)
	}
	if len(f) < 1000 {
		t.Fatal("embedded paint.js looks empty")
	}
}

func TestSavePaintWarningLevels(t *testing.T) {
	base := func() *FishPaint {
		return &FishPaint{Loc: "琥珀湖", FishKey: "carp", Mode: "global", Weight: 20, Color: "#fff"}
	}
	// 缓存推送失败：主记录已落库，记 error 级 warning，不阻断。
	d := &testDeps{pushErr: errors.New("queue down")}
	slept, warnings, err := NewService(d).SavePaint(context.Background(), base(), "test")
	if err != nil || slept != nil || d.saveCalls != 1 {
		t.Fatalf("queue failure should not block: err=%v slept=%v calls=%d", err, slept, d.saveCalls)
	}
	if len(warnings) != 1 || warnings[0].Level != "error" || !strings.Contains(warnings[0].Message, "缓存刷新指令未送达") {
		t.Fatalf("cache failure warning: %+v", warnings)
	}
	// 水外热点只告警、不硬拦；告警进 warnings，不阻断落库。
	d2 := &testDeps{water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	p2 := base()
	p2.ZoneEnabled = true
	p2.FixedPoints = []FixedPoint{{X: 500, Z: 500, Radius: 5, Shape: "round"}}
	_, warnings, err = NewService(d2).SavePaint(context.Background(), p2, "test")
	if err != nil || d2.saveCalls != 1 {
		t.Fatalf("water warning should not block: err=%v calls=%d", err, d2.saveCalls)
	}
	if len(warnings) != 1 || warnings[0].Level != "warn" || !strings.Contains(warnings[0].Message, "水域之外") {
		t.Fatalf("outside hotspot warning: warnings=%+v", warnings)
	}
}

func TestSavePaintReusesWaterCellsOnce(t *testing.T) {
	d := &testDeps{water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	p := &FishPaint{Loc: "琥珀湖", FishKey: "carp", Mode: "global", Weight: 20, Color: "#fff"}
	if _, _, err := NewService(d).SavePaint(context.Background(), p, "test"); err != nil {
		t.Fatal(err)
	}
	// 一次保存只查一次全图水纹；同科成员复用调用方传入的 cells。
	if d.waterCalls != 1 {
		t.Fatalf("水纹查询 %d 次，期望 1 次", d.waterCalls)
	}
}

func TestSavePaintPushesInvalidateWithLoc(t *testing.T) {
	d := &testDeps{water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	p := &FishPaint{Loc: "琥珀湖", FishKey: "carp", Mode: "global", Weight: 20, Color: "#fff"}
	if _, _, err := NewService(d).SavePaint(context.Background(), p, "test"); err != nil {
		t.Fatal(err)
	}
	if len(d.queues) != 1 || !strings.Contains(d.queues[0], `"op":"invalidate_fish_paint"`) || !strings.Contains(d.queues[0], "琥珀湖") {
		t.Fatalf("queue: %+v", d.queues)
	}
}

func TestSavePaintWaterCellsFailureWarns(t *testing.T) {
	d := &testDeps{waterErr: errors.New("water table locked")}
	p := &FishPaint{Loc: "琥珀湖", FishKey: "carp", Mode: "global", Weight: 20, Color: "#fff"}
	_, warnings, err := NewService(d).SavePaint(context.Background(), p, "test")
	if err != nil || d.saveCalls != 1 {
		t.Fatalf("water failure should not block: err=%v calls=%d", err, d.saveCalls)
	}
	if len(warnings) != 1 || warnings[0].Level != "warn" || !strings.Contains(warnings[0].Message, "水纹读取失败") {
		t.Fatalf("water failure warning: warnings=%+v", warnings)
	}
}

// TestSetBoostFloorAllowsDowngrade：cur 已超限的历史态，三入口降档（target 仍高于
// cap 但低于 cur）应放行；cap 按面积口径动态计算，避免写死数值随公式漂移。

func TestSetBoostFloorAllowsDowngrade(t *testing.T) {
	cap := floorCapArea
	// cur 高于 cap；downgrade 仍高于 cap 但低于 cur → 三入口都应放行。
	cur, downgrade := cap+2, cap+1
	if !(downgrade > cap+0.005 && downgrade < cur+0.005) {
		t.Fatalf("测试数据无效：cap=%v cur=%v downgrade=%v", cap, cur, downgrade)
	}
	ctx := context.Background()
	// SetBoost：target 直接用入参。
	d1 := floorDeps(0, cur)
	if err := NewService(d1).SetBoost(ctx, "loc", "fish", downgrade, "test"); err != nil {
		t.Fatalf("SetBoost 降档应放行，实得 %v", err)
	}
	if d1.updateBoostCalls != 1 {
		t.Fatalf("SetBoost 降档未落库，calls=%d", d1.updateBoostCalls)
	}
	// SetBoostBase：target 经 PreviewFishBoost 换算。
	d2 := floorDeps(downgrade, cur)
	if err := NewService(d2).SetBoostBase(ctx, "loc", "fish", 50, "test"); err != nil {
		t.Fatalf("SetBoostBase 降档应放行，实得 %v", err)
	}
	if d2.setBaseCalls != 1 {
		t.Fatalf("SetBoostBase 降档未落库，calls=%d", d2.setBaseCalls)
	}
	// SetRarity：同上；SetRarity(0) 方向不定也走同一比较，不硬拦。
	d3 := floorDeps(downgrade, cur)
	if err := NewService(d3).SetRarity(ctx, "loc", "fish", 0, "test"); err != nil {
		t.Fatalf("SetRarity(0) 降档应放行，实得 %v", err)
	}
	if d3.setRarityCalls != 1 {
		t.Fatalf("SetRarity 降档未落库，calls=%d", d3.setRarityCalls)
	}
	// 审核 P2-2：三个倍率入口必须推同一个 op，SetBoost 不再推已删除的
	// invalidate_fish_active_zones（mailbox 不认，倍率缓存不会清）。
	for i, d := range []*testDeps{d1, d2, d3} {
		if len(d.queues) != 1 || !strings.Contains(d.queues[0], `"op":"invalidate_fish_paint"`) || !strings.Contains(d.queues[0], "loc") {
			t.Fatalf("入口 %d 失效指令错误: %+v", i, d.queues)
		}
	}
}

// TestSetBoostFloorBlocksUpgrade 是上条的对照：target 同时高于封顶与当前值时，
// 三入口都必须拦下，确认共用护栏没有把保护力一起放宽。

func TestSetBoostFloorBlocksUpgrade(t *testing.T) {
	// cur 合法（<cap）；target 同时高于 cap 与 cur → 三入口都应拦下。
	cur, upgrade := floorCapArea-1, floorCapArea+2
	ctx := context.Background()
	cases := []struct {
		name string
		run  func(*testDeps) error
	}{
		{"SetBoost", func(d *testDeps) error {
			return NewService(d).SetBoost(ctx, "loc", "fish", upgrade, "test")
		}},
		{"SetBoostBase", func(d *testDeps) error {
			return NewService(d).SetBoostBase(ctx, "loc", "fish", 60, "test")
		}},
		{"SetRarity", func(d *testDeps) error {
			return NewService(d).SetRarity(ctx, "loc", "fish", 1, "test")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := floorDeps(upgrade, cur)
			if err := tc.run(d); err == nil {
				t.Fatal("三入口升档越过封顶应被拦，实得放行")
			}
			if d.updateBoostCalls+d.setBaseCalls+d.setRarityCalls != 0 {
				t.Fatal("被拦时不应落库")
			}
		})
	}
}

// TestSetFixedPointsServiceWriteAndClear 锁定复审 P2-3：SetFixedPoints 服务层缺口。
// 写点：落在已有热点半径内被接受，并继承宿主的 radius/shape；
// 清空：传空数组必须向 store 写入空切片（p.FixedPointsProvided 语义，空数组能真正清掉）。

func TestSetFixedPointsRejectsOutsidePoint(t *testing.T) {
	// 无任何宿主热点（半径全 0）时上送任意点：HotspotNearest 返回 -1，
	// 应被越界分支拒绝，错误文案含「越界点」，且绝不写库。
	p := FishPaint{Loc: "loc", FishKey: "fish", Mode: "global", Weight: 10,
		Enabled: true, ZoneEnabled: true,
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 0, Source: "manual"}}}
	d := &testDeps{paintRows: []FishPaint{p}}
	sv := NewService(d)
	ctx := context.Background()

	_, _, err := sv.SetFixedPoints(ctx, "loc", "fish", []FixedPoint{{GX: 9, GZ: 9}}, "test")
	if err == nil || !strings.Contains(err.Error(), "越界点") {
		t.Fatalf("无宿主越界点应被拒并提示越界点，实得 err=%v", err)
	}
	if d.saveCalls != 0 {
		t.Fatalf("越界点被拒时不应写库，saveCalls=%d", d.saveCalls)
	}

	// 有宿主但点在半径外：X=40,Z=40 距宿主 (4,4) 36 >20。
	host := FixedPoint{X: 4, Z: 4, Radius: 20, Shape: "round", Active: true, Source: "manual"}
	d2 := &testDeps{paintRows: []FishPaint{{Loc: "loc", FishKey: "fish", Mode: "global",
		Weight: 10, Enabled: true, ZoneEnabled: true,
		FixedPoints: []FixedPoint{host}}}}
	sv2 := NewService(d2)
	_, _, err = sv2.SetFixedPoints(ctx, "loc", "fish", []FixedPoint{{GX: 5, GZ: 5, X: 40, Z: 40}}, "test")
	if err == nil || !strings.Contains(err.Error(), "越界点") {
		t.Fatalf("半径外点应被拒并提示越界点，实得 err=%v", err)
	}
	if d2.saveCalls != 0 {
		t.Fatalf("越界点被拒时不应写库，saveCalls=%d", d2.saveCalls)
	}
}

func TestSetFixedPointsServiceWriteAndClear(t *testing.T) {
	// 宿主带休眠/隐藏/站位/来源，验证写点继承这些字段（不只 radius/shape）。
	host := FixedPoint{X: 4, Z: 4, Radius: 20, Shape: "round", Active: true, Source: "manual",
		Dormant: true, Hidden: true, PX: 1.5, PZ: 2.5}
	p := FishPaint{Loc: "loc", FishKey: "fish", Mode: "global", Weight: 10,
		Enabled: true, ZoneEnabled: true, FixedPoints: []FixedPoint{host}}
	d := &testDeps{paintRows: []FishPaint{p}}
	sv := NewService(d)
	ctx := context.Background()

	// 写点落宿主半径内（X=5,Z=4 距中心 1 <20）。
	accepted, _, err := sv.SetFixedPoints(ctx, "loc", "fish", []FixedPoint{{GX: 0, GZ: 0, X: 5, Z: 4}}, "test")
	if err != nil {
		t.Fatalf("写点应成功: %v", err)
	}
	if len(accepted) != 1 {
		t.Fatalf("应接受 1 个点，实得 %d", len(accepted))
	}
	if accepted[0].Radius != host.Radius || accepted[0].Shape != host.Shape {
		t.Fatalf("写点应继承宿主 radius/shape，实得 %+v", accepted[0])
	}
	if !accepted[0].Dormant || !accepted[0].Hidden {
		t.Fatalf("写点应继承宿主 dormant/hidden，实得 %+v", accepted[0])
	}
	if accepted[0].PX != host.PX || accepted[0].PZ != host.PZ {
		t.Fatalf("写点应继承宿主站位 px/pz，实得 %+v", accepted[0])
	}
	if accepted[0].Source != host.Source {
		t.Fatalf("写点应保留宿主 source，实得 %+v", accepted[0])
	}
	if len(d.savedFixedPoints) == 0 || len(d.savedFixedPoints[0]) != 1 {
		t.Fatalf("写点未落库: saved=%+v", d.savedFixedPoints)
	}

	// 清空：空数组 → SaveFishPaint 保存 0 个点（FixedPointsProvided 标记由服务层置位，
	// store 的 reconcileInvisibleCols 见到它不再回填旧点，见 repos_paint_fixedpoints_test.go）。
	_, _, err = sv.SetFixedPoints(ctx, "loc", "fish", []FixedPoint{}, "test")
	if err != nil {
		t.Fatalf("清空应成功: %v", err)
	}
	last := d.savedFixedPoints[len(d.savedFixedPoints)-1]
	if len(last) != 0 {
		t.Fatalf("清空应保存 0 个点，实得 %d", len(last))
	}
}

// TestSetZoneEnabledAppliesBudgetAndFloor 锁定第 3 轮 P3-4：启用热点必须走预算 + 封顶。
// 关闭态的软件几何超预算，启用时应休眠并落库；倍率超封顶则应拒绝且不改 zone_enabled；
// 正常配置启用保持轻量，不产生 slept。
// TestSaveWaterRecomputesBudgets 锁定审核补充 S-1：改水域后活动区变了，
// 必须对本 loc 有几何的鱼重算休眠预算；且只置休眠、不自动唤醒（扩水后仍休眠）。
// TestPersistHotspotDormancyRefreshesActive 锁定审核 N1：改 Dormant/ZoneEnabled 后
// 落库几何必须先 refreshFixedPoints，否则 active 会与 dormant/zone_enabled 自相矛盾。

func TestPersistHotspotDormancyRefreshesActive(t *testing.T) {
	ctx := context.Background()
	p := &FishPaint{Loc: "loc", FishKey: "fish", ZoneEnabled: true,
		FixedPoints:  []FixedPoint{{X: 4, Z: 4, Radius: 30, Active: false, Source: "manual"}},
		SharedPoints: []FixedPoint{{X: 8, Z: 8, Radius: 30, Active: false, Source: "group_shared"}}}
	d := &testDeps{}
	if err := NewService(d).persistHotspotDormancy(ctx, "loc", "fish", "test", p); err != nil {
		t.Fatal(err)
	}
	if len(d.fixedPointWrites) != 1 || !d.fixedPointWrites[0][0].Active ||
		len(d.sharedPointWrites) != 1 || !d.sharedPointWrites[0][0].Active {
		t.Fatalf("开启且未休眠的点应落库 active=true: own=%+v shared=%+v", d.fixedPointWrites, d.sharedPointWrites)
	}
	p.FixedPoints[0].Dormant = true
	p.SharedPoints[0].Dormant = true
	if err := NewService(d).persistHotspotDormancy(ctx, "loc", "fish", "test", p); err != nil {
		t.Fatal(err)
	}
	if len(d.fixedPointWrites) != 2 || d.fixedPointWrites[1][0].Active ||
		len(d.sharedPointWrites) != 2 || d.sharedPointWrites[1][0].Active {
		t.Fatalf("休眠点应落库 active=false: own=%+v shared=%+v", d.fixedPointWrites, d.sharedPointWrites)
	}
}

// TestFixedPointsUpperBound 锁定审核 N2：ValidateFixedPoints 与 handler/服务层同判上限，
// 防止误粘贴/恶意请求把单连接库打满。手工在宿主半径内逐点输入不受影响。

func TestFixedPointsUpperBound(t *testing.T) {
	ctx := context.Background()
	p := FishPaint{}
	for i := 0; i <= MaxHotspots; i++ {
		p.FixedPoints = append(p.FixedPoints, FixedPoint{X: 4, Z: 4, Radius: 30})
	}
	if err := p.ValidateFixedPoints(); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("ValidateFixedPoints 应拒超上限，实得 %v", err)
	}
	_, _, err := NewService(&testDeps{}).SetFixedPoints(ctx, "loc", "fish", p.FixedPoints, "test")
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("服务层应拒超上限，实得 %v", err)
	}
}

// TestSetFixedPointsRefreshesActiveAfterBudget 锁定 N1 的整行保存路径：
// SetFixedPoints 不走窄写 helper，预算休眠后整行 upsert 前也必须重算 Active。

func TestSetFixedPointsRefreshesActiveAfterBudget(t *testing.T) {
	ctx := context.Background()
	host := FishPaint{Loc: "loc", FishKey: "fish", Mode: "global", Weight: 10,
		Enabled: true, ZoneEnabled: true,
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 30, Shape: "round", Source: "manual"}}}
	d := &testDeps{paintRows: []FishPaint{host},
		water: []WaterCell{{GX: 0, GZ: 0, Kind: "river", Depth: 20}}, curBoost: 1}
	var points []FixedPoint
	if err := json.Unmarshal([]byte(`[{"gx":0,"gz":0,"x":4,"z":4}]`), &points); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewService(d).SetFixedPoints(ctx, "loc", "fish", points, "test"); err != nil {
		t.Fatal(err)
	}
	if len(d.savedFixedPoints) != 1 || len(d.savedFixedPoints[0]) != 1 {
		t.Fatalf("整行保存未发生: %+v", d.savedFixedPoints)
	}
	fp := d.savedFixedPoints[0][0]
	if !fp.Dormant || fp.Active {
		t.Fatalf("预算休眠后整行保存应 active=false,dormant=true，实得 %+v", fp)
	}
}

func TestSaveWaterRecomputesBudgets(t *testing.T) {
	ctx := context.Background()
	twoCells := []WaterCell{
		{GX: 0, GZ: 0, Kind: "river", Depth: 20},
		{GX: 1, GZ: 0, Kind: "river", Depth: 20},
	}
	oneCell := []WaterCell{{GX: 0, GZ: 0, Kind: "river", Depth: 20}}
	// 半径 5 圆热点 ≈78.5 m²，倍率 1：2 格水域 128 m² 不休眠，缩到 1 格 64 m² 超预算。
	newFish := func(dormant bool) FishPaint {
		return FishPaint{Loc: "loc", FishKey: "fish", Mode: "global", Weight: 10,
			Enabled: true, ZoneEnabled: true,
			FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 5, Shape: "round", Dormant: dormant, Source: "manual"}}}
	}

	// 缩水：保存后该点被休眠并落库。
	d1 := &testDeps{paintRows: []FishPaint{newFish(false)}, curBoost: 1}
	if _, _, err := NewService(d1).SaveWater(ctx, "loc", oneCell, "test"); err != nil {
		t.Fatalf("缩水保存失败: %v", err)
	}
	if len(d1.fixedPointWrites) != 1 || len(d1.fixedPointWrites[0]) != 1 || !d1.fixedPointWrites[0][0].Dormant {
		t.Fatalf("水域缩小后应新增休眠并落库，实得 %+v", d1.fixedPointWrites)
	}
	if d1.fixedPointWrites[0][0].Active {
		t.Fatalf("休眠点落库必须 active=false，不能写出 active:true,dormant:true：%+v", d1.fixedPointWrites[0])
	}

	// 扩水：已休眠的点不会自动唤醒，保持 Dormant=true。
	d2 := &testDeps{paintRows: []FishPaint{newFish(true)}, curBoost: 1}
	if _, _, err := NewService(d2).SaveWater(ctx, "loc", twoCells, "test"); err != nil {
		t.Fatalf("扩水保存失败: %v", err)
	}
	if len(d2.fixedPointWrites) != 0 {
		t.Fatalf("不自动唤醒：无新增休眠时不应写热点几何，实得 %+v", d2.fixedPointWrites)
	}

	// 预算充足时不休眠、不写几何（确认不是无条件重算落库）。
	d3 := &testDeps{paintRows: []FishPaint{newFish(false)}, curBoost: 1}
	if _, _, err := NewService(d3).SaveWater(ctx, "loc", twoCells, "test"); err != nil {
		t.Fatalf("充足水域保存失败: %v", err)
	}
	if len(d3.fixedPointWrites) != 0 {
		t.Fatalf("预算充足不应写休眠状态，实得 %+v", d3.fixedPointWrites)
	}
}

func TestSetZoneEnabledAppliesBudgetAndFloor(t *testing.T) {
	ctx := context.Background()

	// 1) 超预算：global 鱼 2 格水纹（128 m²）+ 半径 30 圆热点（2827 m²），倍率 3.75，
	// 远超预算 → 启用时应休眠该点并随开关一起落库。
	over := FishPaint{Loc: "loc", FishKey: "fish", Mode: "global", Weight: 10,
		Enabled: true, ZoneEnabled: false,
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 30, Shape: "round", Active: false, Source: "manual"}}}
	d1 := &testDeps{paintRows: []FishPaint{over},
		water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}, {GX: 2, GZ: 1, Kind: "river", Depth: 20}}}
	slept1, err := NewService(d1).SetZoneEnabled(ctx, "loc", "fish", true, "test")
	if err != nil {
		t.Fatalf("超预算启用应成功: %v", err)
	}
	if len(slept1) != 1 || slept1[0].Shared {
		t.Fatalf("超预算应休眠 1 个自身点，实得 %+v", slept1)
	}
	if d1.zoneEnabledWrites != 1 {
		t.Fatalf("启用应写 zone_enabled 一次，实得 %d", d1.zoneEnabledWrites)
	}
	if len(d1.fixedPointWrites) != 1 || len(d1.fixedPointWrites[0]) != 1 || !d1.fixedPointWrites[0][0].Dormant {
		t.Fatalf("休眠状态未随启用落库: %+v", d1.fixedPointWrites)
	}
	if d1.fixedPointWrites[0][0].Active {
		t.Fatalf("启用后休眠点落库必须 active=false: %+v", d1.fixedPointWrites[0])
	}

	// 2) 超封顶：面积口径 cap=floorCapArea，当前倍率已超限 → 启用被拒，且 zone_enabled 未被写。
	d2 := floorDeps(0, floorCapArea+2)
	d2.paintRows[0].ZoneEnabled = false
	slept2, err := NewService(d2).SetZoneEnabled(ctx, "loc", "fish", true, "test")
	if err == nil || !strings.Contains(err.Error(), "热点倍率上限") {
		t.Fatalf("超封顶启用应被拒并提示上限，实得 err=%v", err)
	}
	if d2.zoneEnabledWrites != 0 {
		t.Fatalf("被拒时不应写 zone_enabled，实得 %d", d2.zoneEnabledWrites)
	}
	if len(slept2) != 0 {
		t.Fatalf("被拒时不应回传 slept: %+v", slept2)
	}

	// 3) 正常配置：无热点几何 → 启用轻量，slept 为空，行为与改动前一致。
	normal := FishPaint{Loc: "loc", FishKey: "fish", Mode: "global", Weight: 10,
		Enabled: true, ZoneEnabled: false}
	d3 := &testDeps{paintRows: []FishPaint{normal}, water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	slept3, err := NewService(d3).SetZoneEnabled(ctx, "loc", "fish", true, "test")
	if err != nil || len(slept3) != 0 || d3.zoneEnabledWrites != 1 {
		t.Fatalf("正常启用应轻量无 slept: err=%v slept=%+v writes=%d", err, slept3, d3.zoneEnabledWrites)
	}

	// 4) 关闭分支：不查配置、不算预算，仅写一开关。
	d4 := &testDeps{paintRows: []FishPaint{over}}
	slept4, err := NewService(d4).SetZoneEnabled(ctx, "loc", "fish", false, "test")
	if err != nil || len(slept4) != 0 || d4.paintCalls != 0 || d4.zoneEnabledWrites != 1 {
		t.Fatalf("关闭应轻量: err=%v slept=%+v paintCalls=%d writes=%d", err, slept4, d4.paintCalls, d4.zoneEnabledWrites)
	}

	// 5) 休眠落库失败：先落休眠再开开关，写失败时 zone_enabled 必须保持关闭态（不产生越权）。
	// 独立构造，避免复用 over 时其 FixedPoints 已被前面用例就地标成休眠。
	over5 := FishPaint{Loc: "loc", FishKey: "fish", Mode: "global", Weight: 10,
		Enabled: true, ZoneEnabled: false,
		FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 30, Shape: "round", Active: false, Source: "manual"}}}
	d5 := &testDeps{paintRows: []FishPaint{over5},
		water:         []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}, {GX: 2, GZ: 1, Kind: "river", Depth: 20}},
		fixedPointErr: errors.New("休眠落库失败")}
	slept5, err := NewService(d5).SetZoneEnabled(ctx, "loc", "fish", true, "test")
	if err == nil || len(slept5) != 0 || d5.zoneEnabledWrites != 0 {
		t.Fatalf("休眠落库失败不应开开关: err=%v slept=%+v writes=%d", err, slept5, d5.zoneEnabledWrites)
	}
}

// TestSavePaintUsesBandSourceForBudget 锁定第 3 轮 P3-3：ActivitySource 是 json:"-"，
// 请求体带不来；band 口径下必须用旧行/tunable 补齐，预算按深度带而非涂格算。
// 用边界配置区分两种口径：涂格 1 格（64 m²）会休眠，深度带覆盖 3 格（192 m²）不休眠。

func TestSetFixedPointsKeepsExplicitOrigin(t *testing.T) {
	host := FixedPoint{X: 0, Z: 0, GX: 0, GZ: 0, Radius: 50, Shape: "round", Active: true, Source: "manual"}
	base := func() *testDeps {
		return &testDeps{paintRows: []FishPaint{{Loc: "loc", FishKey: "fish", Mode: "global",
			Weight: 10, Enabled: true, ZoneEnabled: true,
			FixedPoints: []FixedPoint{host}}}}
	}
	ctx := context.Background()

	// 显式原点：{"x":0,"z":0} → XPresent/ZPresent=true，坐标原样保留。
	var explicit []FixedPoint
	if err := json.Unmarshal([]byte(`[{"gx":0,"gz":0,"x":0,"z":0}]`), &explicit); err != nil {
		t.Fatal(err)
	}
	if !explicit[0].XPresent || !explicit[0].ZPresent {
		t.Fatalf("json.Unmarshal 未置坐标标志位: %+v", explicit[0])
	}
	d := base()
	got, _, err := NewService(d).SetFixedPoints(ctx, "loc", "fish", explicit, "test")
	if err != nil {
		t.Fatalf("显式原点写点失败: %v", err)
	}
	if len(got) != 1 || got[0].X != 0 || got[0].Z != 0 {
		t.Fatalf("显式 (0,0) 被改写，实得 %+v", got)
	}
	if len(d.savedFixedPoints) == 0 || len(d.savedFixedPoints[0]) != 1 ||
		d.savedFixedPoints[0][0].X != 0 || d.savedFixedPoints[0][0].Z != 0 {
		t.Fatalf("落库的显式原点被改写: %+v", d.savedFixedPoints)
	}

	// 缺坐标：不带 x/z → 逐轴回推格心 ((0+0.5)*8=4, (0+0.5)*8=4)。
	var missing []FixedPoint
	if err := json.Unmarshal([]byte(`[{"gx":0,"gz":0}]`), &missing); err != nil {
		t.Fatal(err)
	}
	if missing[0].XPresent || missing[0].ZPresent {
		t.Fatalf("无 x/z 时标志位应为 false: %+v", missing[0])
	}
	d2 := base()
	got2, _, err := NewService(d2).SetFixedPoints(ctx, "loc", "fish", missing, "test")
	if err != nil {
		t.Fatalf("缺坐标写点失败: %v", err)
	}
	if len(got2) != 1 || got2[0].X != 4 || got2[0].Z != 4 {
		t.Fatalf("缺 x/z 应回推格心 (4,4)，实得 %+v", got2)
	}
}

func TestRecomputeGroupSharedLoadsPaintOnce(t *testing.T) {
	// 三个同科成员，各自带一个激活热点，验证重算时整表只加载一次、
	// cells 已预传时不再逐成员查全图水纹。
	rows := make([]FishPaint, 0, 3)
	for i, key := range []string{"carp", "bream", "roach"} {
		rows = append(rows, FishPaint{
			Loc: "琥珀湖", FishKey: key, Group: "cyprinidae",
			Mode: "global", Weight: 10, ZoneEnabled: true,
			FixedPoints: []FixedPoint{{X: float64(4 + i*8), Z: 4, Radius: 10}},
		})
	}
	d := &testDeps{paintRows: rows, water: []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}}
	sv := NewService(d)
	cells := []WaterCell{{GX: 1, GZ: 1, Kind: "river", Depth: 20}}
	sv.recomputeGroupShared(context.Background(), "琥珀湖", "cyprinidae", "test", cells, nil)
	if d.paintCalls != 1 {
		t.Fatalf("整表加载 %d 次，期望 1 次（改前为 1+k）", d.paintCalls)
	}
	if d.waterCalls != 0 {
		t.Fatalf("水纹查询 %d 次，cells 已传入时期望 0 次", d.waterCalls)
	}
}

// TestRecomputeGroupSharedClampsSharedRadius 锁定同科派生点写入：
// 从其他鱼自身热点复制出的共享点也必须按当前地图半宽夹取。
func TestRecomputeGroupSharedClampsSharedRadius(t *testing.T) {
	rows := []FishPaint{
		{Loc: "lake", FishKey: "carp", Group: "cyprinidae", Mode: "global", Weight: 10,
			ZoneEnabled: true, FixedPoints: []FixedPoint{{X: 40, Z: 40, Radius: 50, Shape: "round"}}},
		{Loc: "lake", FishKey: "bream", Group: "cyprinidae", Mode: "global", Weight: 10,
			ZoneEnabled: true, FixedPoints: []FixedPoint{{X: 4, Z: 4, Radius: 1, Shape: "round"}}},
	}
	d := &testDeps{paintRows: rows, mapHalfWidthM: 8}
	NewService(d).recomputeGroupShared(context.Background(), "lake", "cyprinidae", "test", nil, nil)
	if len(d.sharedPointWrites) != 2 {
		t.Fatalf("应为两条鱼各写一次共享点，实得 %+v", d.sharedPointWrites)
	}
	if len(d.sharedPointWrites[1]) != 1 || d.sharedPointWrites[1][0].Radius != 8 {
		t.Fatalf("复制共享点半径应夹到地图半宽 8，实得 %+v", d.sharedPointWrites[1])
	}
}

func TestCatchPointSaveKeepsOnlyUnmovedEvidence(t *testing.T) {
	old := FishPaint{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 20, Enabled: true, ZoneEnabled: true}
	if err := json.Unmarshal([]byte(`[
		{"source":"catch_table","x":1122.7315327143374,"z":999.9604037562412,"radius":16},
		{"source":"catch_table","x":809.3,"z":341.3,"radius":16}
	]`), &old.FixedPoints); err != nil {
		t.Fatal(err)
	}
	old.NormalizeFixedPoints()
	if old.FixedPoints[0].Z != 1000 {
		t.Fatal("生产热点应继续按 0.1 米取整")
	}
	d := &testDeps{paintRows: []FishPaint{old}}
	req := old
	req.FixedPoints = nil
	// 模拟旧编辑器保存：顺序变化，第一个点被拖动，第二个只调整半径和站位。
	if err := json.Unmarshal([]byte(`[
		{"source":"catch_table","x":142,"z":205,"radius":16},
		{"source":"catch_table","x":1122.7,"z":1000,"radius":12,"px":99,"pz":101}
	]`), &req.FixedPoints); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewService(d).SavePaint(t.Context(), &req, "test"); err != nil {
		t.Fatal(err)
	}
	var saved []FixedPoint
	if err := json.Unmarshal([]byte(req.FixedPointsJSON()), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 || saved[0].Source != "manual" || saved[1].Source != "catch_table" ||
		saved[1].X != 1122.7315327143374 || saved[1].Z != 999.9604037562412 || saved[1].Radius != 12 || saved[1].PX != 99 || saved[1].PZ != 101 {
		t.Fatalf("保存后落点来源或精度错误: %+v", saved)
	}
}
