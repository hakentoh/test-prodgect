package gameserver

import "testing"

// 真源（图一毫米网格）未命中时，不能把 spotEnv.DepthM 覆盖成 0：
// spotEnv.DepthM 是 fishSpotEnvironmentFor 生成的哈希模拟值（Known=true），
// 清零会让它变成「已知但水深为 0」，下游（鱼猎窝料、声呐、鱼群深度门）拿到假值。
// measuredWaterDepthM 保持 0 表示真源未知，这条语义不变。
func TestPrepareFishRollRuntimeKeepsHashDepthWhenCastSourceMisses(t *testing.T) {
	s, _ := newStaticRigTestServer(t)
	// 非图一水域：localCastWaterDepthM 硬校验 level_001_lake，必然 miss。
	c := fishRollContext{loc: "lvl2_01", rigType: 1, x: 100, z: 100, hasPos: true}
	s.prepareFishRollRuntime(t.Context(), &c, "")
	if !c.spotEnv.Known {
		t.Fatal("spotEnv 应已知（哈希模拟值）")
	}
	if c.spotEnv.DepthM <= 0 {
		t.Fatalf("真源 miss 时哈希水深被清零: spotEnv.DepthM=%v measured=%v levelKey=%q",
			c.spotEnv.DepthM, c.measuredWaterDepthM, c.runtime.levelKey)
	}
	if c.measuredWaterDepthM != 0 {
		t.Fatalf("真源 miss 时 measuredWaterDepthM 应为 0: %v", c.measuredWaterDepthM)
	}
}
