package paint

// WeightAt 是鱼群设置层对指定鱼在当前落点的权重系数（PR-4 深度带口径）。
// 0 表示这条鱼在此不出；-1 表示没有配置（调用方保持原权重）。
// global 全域鱼在场；area 鱼只有落饵点水深落在 DepthBands 内才在场。
//
// 旧涂格、auto/band 兼容开关、deep/DeepMinM 模式已随旧涂色模型删除。
// depthM 必须来自 c.depthCM/100 或图一毫米真源，不能是坐标哈希模拟值。
func WeightAt(p FishPaint, depthKnown bool, depthM float64) float64 {
	if !p.Enabled {
		return -1
	}
	switch p.Mode {
	case "global":
		return float64(p.Weight)
	case "area":
		// 没配带 = 没有活动区，这条鱼不出。
		if len(p.DepthBands) == 0 {
			return 0
		}
		// 拿不到本格水深时按「在活动区」放行，避免遮罩缺失把整图鱼干空。
		if !depthKnown {
			return float64(p.Weight)
		}
		if !p.InDepthBand(depthM) {
			return 0
		}
		return float64(p.Weight)
	}
	return -1
}
