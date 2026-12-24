package gameserver

import (
	"context"
	"math"
	"time"

	"rf4server/internal/ecology/baitfirst"
	"rf4server/internal/ecology/paint"
)

// 生态化热点区折算（PR-4 固定点几何口径）。
//
// 热区唯一来源是 fish_paint.zone_fixed_points 的固定点 + 半径几何
// （EffectiveHotspots：自身未休眠点 + 同科临时点），不再有涂格热区、
// 3 天重掷或随机方块。落点命中按 HotspotHit（圆/方块）判定。
// 聚团是零和的：热区内该鱼权重 ×hotFactor，其余 ×coldFactor，总权重不变；
// 分母用活动区面积、热点用热点几何并集面积，与后台诊断同口径。
// 强度取 fish_active_boost（档位基础值 ÷ 昼夜四项和），缺行回落档位默认，
// 环境只改咬钩意愿（开口率），不改位置，不进这里的权重折算。
//
// 关于审核项「保存清空旧热点格 / 固定点未接判鱼链」（P1）：旧涂格列
// （cells_json / zone_cells_json 等）与派生表 fish_active_zone 已在 PR-4 删除，
// 保存侧不再规范化或清空涂格；判鱼链就在本文件 hotspotHitXY / applyFishHotspot
// 直接读 EffectiveHotspots() 固定点几何。P1 两条均已在 PR-4 消化，不回灌 PR-3
// （把判鱼链接到固定点属于 PR-4 拆分边界）。

// hotspotActivity 是一条鱼在某水域的活动区权重和 S、热点权重和 Sh，
// 以及非热点格里最低的基础权重 minCold（用来保证折算后不低于 1）。
type hotspotActivity struct {
	total   float64
	hot     float64
	minCold float64
}

// hotspotHitXY 判断真实落点是否命中该鱼任一激活热点（含同科临时点），
// 圆/方块按 FixedPoint 半径判，口径与后台诊断 fishInfoHotspotHit 一致。
func hotspotHitXY(p paint.FishPaint, wx, wz float64) bool {
	if !p.ZoneEnabled {
		return false
	}
	for _, fp := range p.EffectiveHotspots() {
		if paint.HotspotHit(fp, wx, wz) {
			return true
		}
	}
	return false
}

// hotspotActivityWithWater 用已取好的水域格算活动区口径，不查库。
func hotspotActivityWithWater(p paint.FishPaint, water []paint.WaterCell) hotspotActivity {
	w := float64(p.Weight)
	return hotspotActivity{
		total:   w * paint.FishActivityArea(&p, water),
		hot:     w * paint.ActiveHotspotArea(p.EffectiveHotspots()),
		minCold: w,
	}
}

// hotspotActivityOf 用面积口径算活动区权重和 S、热点权重和 Sh、非热点最低权重 minCold：
//   - S = 基础权重 × 活动区面积（深度带/全域下水域格面积）；
//   - Sh = 基础权重 × 激活热点几何并集面积（含同科临时点）；
//   - minCold = 基础权重（冷格按最低一格算，保证折算后不低于 1）。
//
// 与后台诊断 fishInfoHotspotBudget 逐字同口径，避免判鱼与展示分叉。
func (s *Server) hotspotActivityOf(ctx context.Context, loc string, p paint.FishPaint) hotspotActivity {
	water, err := s.fishWaterFor(ctx, loc)
	if err != nil {
		water = nil
	}
	return hotspotActivityWithWater(p, water)
}

const fishWaterCacheTTL = fishPaintCacheTTL

// fishWaterFor 按水域取水域格（TTL 缓存，与 fishPaint 缓存同生命周期），
// 避免逐鱼、逐候选点重复扫描整张地图；与 fishPaint 缓存一起失效。
// 读库失败返回 error，由调用方整轮跳过热点折算（不把失败当作空水域）。
func (s *Server) fishWaterFor(ctx context.Context, loc string) ([]paint.WaterCell, error) {
	if s.DB == nil || loc == "" {
		return nil, nil
	}
	s.fishWaterMu.RLock()
	if s.fishWaterCache != nil && time.Since(s.fishWaterAt) < fishWaterCacheTTL {
		if w, ok := s.fishWaterCache[loc]; ok {
			s.fishWaterMu.RUnlock()
			return w, nil
		}
	}
	s.fishWaterMu.RUnlock()

	s.fishWaterMu.Lock()
	defer s.fishWaterMu.Unlock()
	if s.fishWaterCache == nil || time.Since(s.fishWaterAt) >= fishWaterCacheTTL {
		s.fishWaterCache = make(map[string][]paint.WaterCell)
		s.fishWaterAt = time.Now()
	}
	if w, ok := s.fishWaterCache[loc]; ok {
		return w, nil
	}
	w, err := s.DB.ListFishWaterCells(ctx, loc)
	if err != nil {
		return nil, err
	}
	s.fishWaterCache[loc] = w
	return w, nil
}

// hotspotActivityFor 取（或算一次）指定鱼的活动区口径缓存：水域与活动区面积都随
// fishPaint 缓存同生命周期失效，同一轮判鱼/同一查询的多次重试不再重复扫描整图。
func (s *Server) hotspotActivityFor(loc, key string, p paint.FishPaint, water []paint.WaterCell) hotspotActivity {
	s.fishHotspotMu.RLock()
	if s.fishHotspotAct != nil && time.Since(s.fishHotspotAt) < fishWaterCacheTTL {
		if m := s.fishHotspotAct[loc]; m != nil {
			if a, ok := m[key]; ok {
				s.fishHotspotMu.RUnlock()
				return a
			}
		}
	}
	s.fishHotspotMu.RUnlock()

	act := hotspotActivityWithWater(p, water)
	s.fishHotspotMu.Lock()
	if s.fishHotspotAct == nil || time.Since(s.fishHotspotAt) >= fishWaterCacheTTL {
		s.fishHotspotAct = make(map[string]map[string]hotspotActivity)
		s.fishHotspotAt = time.Now()
	}
	if s.fishHotspotAct[loc] == nil {
		s.fishHotspotAct[loc] = make(map[string]hotspotActivity)
	}
	s.fishHotspotAct[loc][key] = act
	s.fishHotspotMu.Unlock()
	return act
}

// invalidateFishHotspotCaches 清掉水域格与活动区面积缓存（与 fishPaint 同源失效）。
func (s *Server) invalidateFishHotspotCaches() {
	s.fishWaterMu.Lock()
	s.fishWaterCache = nil
	s.fishWaterAt = time.Time{}
	s.fishWaterMu.Unlock()
	s.fishHotspotMu.Lock()
	s.fishHotspotAct = nil
	s.fishHotspotAt = time.Time{}
	s.fishHotspotMu.Unlock()
}

// applyFishHotspot 把落点按固定点热点几何零和折算进本点位候选：
// 命中任一激活热点（EffectiveHotspots + HotspotHit）×hf，否则 ×cf。
// 不再读手涂格（涂格模型已删）。wts 入参是聚团前的真实点位权重（尚未乘环境因子）。
func (s *Server) applyFishHotspot(ctx context.Context, statLoc string, keys []string, wts []float64, c fishRollContext) {
	if !c.hasPos || math.IsNaN(c.x) || math.IsNaN(c.z) || statLoc == "" {
		return
	}
	paints := s.fishPaintFor(ctx, statLoc)
	water, waterErr := s.fishWaterFor(ctx, statLoc)
	if waterErr != nil {
		s.log.Warn("读取水域标记失败，本轮跳过热点折算", "loc", statLoc, "err", waterErr)
		return
	}

	for i, key := range keys {
		if wts[i] <= 0 || math.IsNaN(wts[i]) || math.IsInf(wts[i], 0) {
			continue
		}
		p, ok := paints[key]
		if !ok || !p.ZoneEnabled || paint.ActiveHotspotArea(p.EffectiveHotspots()) <= 0 {
			continue
		}
		act := s.hotspotActivityFor(statLoc, key, p, water)
		boost, _, hasBoost := s.fishActiveBoostFor(ctx, statLoc, key)
		if !hasBoost || boost <= 0 || math.IsNaN(boost) || math.IsInf(boost, 0) {
			boost = baitfirst.DefaultBoostBase
		}
		hf, cf, active := baitfirst.ClusterRedistributeWithFloor(act.total, act.hot, act.minCold, boost)
		if !active {
			continue
		}
		if hotspotHitXY(p, c.x, c.z) {
			wts[i] *= hf
		} else {
			wts[i] *= cf
		}
	}
}
