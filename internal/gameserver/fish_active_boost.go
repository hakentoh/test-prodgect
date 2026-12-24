package gameserver

import (
	"context"
	"math"
	"time"

	baitfirst "rf4server/internal/ecology/baitfirst"
	"rf4server/internal/store"
)

// fishActiveBoostFor 读取 (水域,鱼种) 的活跃倍率真源。缓存整水域一份，
// 30 秒 TTL 对齐 tunables 热更；库里没有该鱼种时 ok=false，由调用方回退全局 boost。
// 自动行在启动生态初始化及鱼群设置权重保存时刷新，手改行保持库值；不随重掷改变。
func (s *Server) fishActiveBoostFor(ctx context.Context, loc, fishKey string) (boost float64, rarityClass int64, ok bool) {
	if s.DB == nil || loc == "" || fishKey == "" {
		return 0, 0, false
	}
	s.fishBoostMu.RLock()
	if s.fishBoostCache != nil && s.fishBoostCache[loc] != nil && time.Since(s.fishBoostAt) < 30*time.Second {
		b, hit := s.fishBoostCache[loc][fishKey]
		s.fishBoostMu.RUnlock()
		if hit {
			return b.Boost, b.RarityClass, true
		}
		return 0, 0, false
	}
	s.fishBoostMu.RUnlock()

	s.fishBoostMu.Lock()
	defer s.fishBoostMu.Unlock()
	if s.fishBoostCache == nil || time.Since(s.fishBoostAt) >= 30*time.Second {
		all := make(map[string]map[string]store.FishActiveBoost)
		rows, err := s.DB.SQL.QueryContext(ctx, `
			SELECT b.loc,b.fish_key,b.boost,b.rarity_class
			  FROM fish_active_boost b`)
		if err == nil {
			for rows.Next() {
				var b store.FishActiveBoost
				if err2 := rows.Scan(&b.Loc, &b.FishKey, &b.Boost, &b.RarityClass); err2 == nil {
					if all[b.Loc] == nil {
						all[b.Loc] = make(map[string]store.FishActiveBoost)
					}
					all[b.Loc][b.FishKey] = b
				}
			}
			_ = rows.Close()
		}
		// 缺行回退与 store.defaultBoostTx / 后台诊断同源：普通档基础值取 tunable（默认 15），
		// 不能写死编译期常量，否则改过 fish_hotspot_boost_base 的库两侧倍率不一致。
		commonBase := s.tunableF("fish_hotspot_boost_base", baitfirst.DefaultBoostBase)
		if commonBase <= 0 || math.IsNaN(commonBase) || math.IsInf(commonBase, 0) {
			commonBase = baitfirst.DefaultBoostBase
		}
		paintRows, paintErr := s.DB.SQL.QueryContext(ctx, `
			SELECT p.loc,p.fish_key,p.weight,COALESCE(e.diel_curve,'')
			  FROM fish_paint p
			  LEFT JOIN fish_ecology e ON e.fish_key=p.fish_key`)
		if paintErr == nil {
			for paintRows.Next() {
				var loc, fishKey, dielCurve string
				var weight float64
				if paintRows.Scan(&loc, &fishKey, &weight, &dielCurve) != nil || weight <= 0 {
					continue
				}
				if all[loc] != nil {
					if _, configured := all[loc][fishKey]; configured {
						continue
					}
				} else {
					all[loc] = make(map[string]store.FishActiveBoost)
				}
				boost, rarity := fishActiveBoostDefault(weight, dielCurve, commonBase)
				all[loc][fishKey] = store.FishActiveBoost{
					Loc: loc, FishKey: fishKey, Boost: boost, RarityClass: rarity,
				}
			}
			_ = paintRows.Close()
		}
		s.fishBoostCache = all
		s.fishBoostAt = time.Now()
	}
	if b, hit := s.fishBoostCache[loc][fishKey]; hit {
		return b.Boost, b.RarityClass, true
	}
	return 0, 0, false
}

// fishActiveBoostDefault 按档位基础值（6/8/可调普通档 commonBase）÷ 昼夜四项和算缺省倍率，
// 与 store 的 defaultBoostTx 同口径，不走旧 HotspotBoostFor 入口。
func fishActiveBoostDefault(weight float64, dielCurve string, commonBase float64) (boost float64, rarityClass int64) {
	rarityClass = baitfirst.RarityClassForWeight(weight)
	boost = baitfirst.DefaultHotspotBoost(
		baitfirst.BoostBaseForRarity(rarityClass, commonBase),
		baitfirst.DielCurveSum(dielCurve))
	return boost, rarityClass
}

// invalidateFishActiveBoosts 清倍率缓存，供后台单鱼编辑与 reload_tunables 后失效。
func (s *Server) invalidateFishActiveBoosts() {
	s.fishBoostMu.Lock()
	s.fishBoostCache = nil
	s.fishBoostAt = time.Time{}
	s.fishBoostMu.Unlock()
}
