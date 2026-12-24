package gameserver

import (
	"context"
	"time"

	"rf4server/internal/ecology/paint"

	"rf4server/internal/store"
)

// 鱼群设置分布（以鱼为中心）：后台给每条鱼配深度带/全域/深水模式，
// 判鱼时在水域名册与后台覆盖之后设置基础权重，再应用咬钩门与区域倍率。
//
// PR-4 判鱼链只走 WeightAt：热区一律按固定点+半径生效，活动区按深度带判定。
// 水层判定深度只认 c.depthCM（厘米，/100 转米）或图一毫米真源 measuredWaterDepthM；
// c.spotEnv.DepthM 是按 (loc,spot,x,z) 哈希生成的模拟值，不作水层判据。

const (
	fishPaintCellM    = paint.CellM // 8 米细格（原区域 40m 的 1/5）
	fishPaintCacheTTL = 30 * time.Second
)

// fishPaintFor 取当前水域的鱼群设置（按鱼 key 索引），带 TTL 缓存。
func (s *Server) fishPaintFor(ctx context.Context, loc string) map[string]store.FishPaint {
	if s.DB == nil || loc == "" {
		return nil
	}
	s.fishPaintMu.RLock()
	if s.fishPaintCache != nil && time.Since(s.fishPaintAt) < fishPaintCacheTTL {
		m := s.fishPaintCache[loc]
		s.fishPaintMu.RUnlock()
		return m
	}
	s.fishPaintMu.RUnlock()

	s.fishPaintMu.Lock()
	defer s.fishPaintMu.Unlock()
	if s.fishPaintCache != nil && time.Since(s.fishPaintAt) < fishPaintCacheTTL {
		return s.fishPaintCache[loc]
	}
	all, err := s.DB.ListAllFishPaint(ctx)
	if err != nil {
		s.log.Warn("读取鱼群设置分布失败", "err", err)
		all = nil
	}
	m := map[string]map[string]store.FishPaint{}
	for _, p := range all {
		if m[p.Loc] == nil {
			m[p.Loc] = make(map[string]store.FishPaint, len(all))
		}
		m[p.Loc][p.FishKey] = p
	}
	s.fishPaintCache = m
	s.fishPaintAt = time.Now()
	s.invalidateFishHotspotCaches()
	return m[loc]
}

func (s *Server) invalidateFishPaint() {
	s.fishPaintMu.Lock()
	s.fishPaintCache = nil
	s.fishPaintMu.Unlock()
	s.invalidateFishHotspotCaches()
}

// fishPaintWeightFor 返回鱼群设置层对指定鱼在当前落点的权重系数：
// 返回值 = 0 表示这条鱼在此不出；-1 表示没有配置（调用方保持原权重）。
// weight 是 1..该图预设上限（loc_fish.catches 最大值，后台 FishPaintWeightLimit 给出），
// 直接作为相对权重乘子（同一水域各鱼之间按值竞争，越高越多）。上限只取预设的最大值，
// 不照搬预设权重的分布。
// fishPaintDepthM 返回鱼群设置层判定用的水深（米）与是否已知。
// 只认客户端钓深 c.depthCM（厘米 /100 转米）和图一毫米真源 measuredWaterDepthM；
// spotEnv.DepthM 是坐标哈希模拟值，禁止作水层判据。
func fishPaintDepthM(c fishRollContext) (float64, bool) {
	if c.depthCM > 0 {
		return float64(c.depthCM) / 100, true
	}
	if c.measuredWaterDepthM > 0 {
		return c.measuredWaterDepthM, true
	}
	return 0, false
}

func fishPaintWeightFor(p store.FishPaint, c fishRollContext) float64 {
	depthM, known := fishPaintDepthM(c)
	return paint.WeightAt(p, known, depthM)
}

// applyFishPaint 在食性、水层和区域修正前设置本格的基础权重。
// 只覆盖在水域中启用的鱼，不能让已禁用的鱼重新进入候选或分母。
// changed 表示至少一条正权重候选应用了鱼群设置。
func (s *Server) applyFishPaint(ctx context.Context, statLoc string, keys []string, wts []float64, c fishRollContext) ([]string, []float64, bool) {
	paints := s.fishPaintFor(ctx, statLoc)
	if len(paints) == 0 {
		return keys, wts, false
	}
	changed := false
	outKeys := make([]string, 0, len(keys))
	outWts := make([]float64, 0, len(wts))
	for i, key := range keys {
		w := wts[i]
		if p, ok := paints[key]; ok && w > 0 {
			if pw := fishPaintWeightFor(p, c); pw >= 0 {
				w = pw
				changed = true
			}
		}
		if w > 0 {
			outKeys = append(outKeys, key)
			outWts = append(outWts, w)
		}
	}
	return outKeys, outWts, changed
}
