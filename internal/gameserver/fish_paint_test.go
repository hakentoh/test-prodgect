package gameserver

import (
	"testing"

	"rf4server/internal/store"
)

// C1 判鱼链只认 c.depthCM（厘米 /100 转米）与图一真源 measuredWaterDepthM；
// spotEnv.DepthM 是哈希模拟值，不得作水层判据。
func TestFishPaintDepthSource(t *testing.T) {
	c := fishRollContext{depthCM: 500, measuredWaterDepthM: 2,
		spotEnv: fishSpotEnvironment{Known: true, DepthM: 200}}
	if d, ok := fishPaintDepthM(c); !ok || d != 5 {
		t.Fatalf("depthCM 应优先并 /100 转米: d=%v ok=%v", d, ok)
	}
	c.depthCM = 0
	if d, ok := fishPaintDepthM(c); !ok || d != 2 {
		t.Fatalf("应回落图一真源: d=%v ok=%v", d, ok)
	}
	c.measuredWaterDepthM = 0
	if d, ok := fishPaintDepthM(c); ok || d != 0 {
		t.Fatalf("两个真源都缺应返回 unknown: d=%v ok=%v", d, ok)
	}
}

// 带外鱼不能被哈希水深误放：spotEnv.DepthM=200 但真源 depthCM=5000（50m），
// 适配带 [1,10] 的 area 鱼必须返回 0。
func TestFishPaintWeightIgnoresHashDepth(t *testing.T) {
	p := store.FishPaint{
		Enabled: true, Mode: "area", Weight: 40,
		DepthBands: [][2]float64{{1, 10}},
	}
	c := fishRollContext{depthCM: 5000, spotEnv: fishSpotEnvironment{Known: true, DepthM: 2}}
	if w := fishPaintWeightFor(p, c); w != 0 {
		t.Fatalf("带外鱼被哈希水深放行: w=%v", w)
	}
	c.depthCM = 500
	if w := fishPaintWeightFor(p, c); w != 40 {
		t.Fatalf("带内鱼应放行: w=%v", w)
	}
}
