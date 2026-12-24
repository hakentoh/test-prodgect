package gameserver

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// cafeScene 将咖啡厅场景绑定到自己的水域，不能回退到玩家当前水域。
func (s *Server) cafeScene(ctx context.Context, uid int64, tree *proto.Value) (scene, level string) {
	if tree != nil {
		if a := tree.ArgItem(0); a != nil && a.Str != nil {
			scene = strings.TrimSpace(*a.Str)
		}
	}
	if scene == "" {
		level = s.currentLevel(uid)
		if level == "" {
			level = spawnLevelKey
		}
		scene = level
	}
	if strings.HasPrefix(scene, "fmarket_") || strings.HasPrefix(scene, "fishmarket_") || strings.HasPrefix(scene, "level_") {
		parts := strings.Split(scene, "_")
		if len(parts) > 1 {
			if n, err := strconv.Atoi(parts[1]); err == nil && n > 0 && n < 1000 {
				level = s.DB.ResolveLevelKey(ctx, fmt.Sprintf("loc%d_01", n))
				if level == "" {
					defs, _ := loadMapDefs()
					for key := range defs {
						if strings.HasPrefix(key, fmt.Sprintf("level_%03d_", n)) {
							level = key
							break
						}
					}
				}
			} else {
				// fishmarket_volhov / fishmarket_sura：少数水域的咖啡厅场景名
				// 带河名后缀而非编号（2026-11-29 实机 20/3 抓包），数字解析
				// 失败时按地图键中的河名片段兜底；否则 level 留空、订单静默
				// 为空且无任何日志。
				level = cafeLevelByNameFragment(parts[1])
			}
		}
	} else {
		level = s.DB.ResolveLevelKey(ctx, scene)
	}
	if level == "" {
		return "", ""
	}
	// 同一水域不同入口共享订单，避免换入口重复领取。
	return level, level
}

func cafeRandom(key string) *rand.Rand {
	h := sha256.Sum256([]byte(key))
	return rand.New(rand.NewSource(int64(binary.LittleEndian.Uint64(h[:8]))))
}

// cafeLevelByNameFragment 按场景名尾段在地图键里找河名匹配："volhov" →
// level_005_volhov、"sura" → level_008_sura_river。段级匹配（"_frag_" 或
// 尾部 "_frag"）避免短片段误命中；排序保证多命中时结果确定。
func cafeLevelByNameFragment(frag string) string {
	frag = strings.ToLower(strings.TrimSpace(frag))
	if frag == "" {
		return ""
	}
	defs, _ := loadMapDefs()
	keys := make([]string, 0, len(defs))
	for key := range defs {
		lk := strings.ToLower(key)
		if strings.Contains(lk, "_"+frag+"_") || strings.HasSuffix(lk, "_"+frag) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	return keys[0]
}

// cafeBountyPricingBase 把后台配置版本号抬离内置报价的 pricingVersion，
// 避免两种来源在 cafe_order 的 (batch,period,ordinal,pricing_version) 键上撞车。
const cafeBountyPricingBase int64 = 1_000_000

// cafeBountyBuiltinRefreshBase 是内置报价「立即刷单」的版本区间：内置资产版本号
// 不能随刷单变化，用刷单序号占一个独立区间，保证每次刷单都生成新订单行，
// 也避免同秒连点或相位回退命中上一轮的行。
const cafeBountyBuiltinRefreshBase int64 = 500_000

// cafeTemplates 优先使用管理后台按水域保存的槽位；没有启用覆盖时回退内置报价。
// 两条路径都认「立即刷单」的锚点与序号。
func (s *Server) cafeTemplates(ctx context.Context, level string, now int64) ([]store.CafeOrderTemplate, error) {
	st, err := s.DB.GetCafeBountyState(ctx, level)
	if err != nil {
		return nil, err
	}
	if st.Active && len(st.Slots) > 0 {
		return s.cafeBountyTemplates(ctx, level, st, now)
	}
	return s.calibratedCafeTemplates(ctx, level, now, st.RefreshedAt, st.RefreshSeq)
}

// cafeBountyTemplates 把后台槽位转成订单模板：数量、重量、银币直接取配置，
// 刷新周期取槽位自己的 period_seconds。没有刷单锚点时相位按 (water, slot)
// 确定性推导；有锚点时把相位钉到锚点，使当前这一轮从锚点重新计时。
func (s *Server) cafeBountyTemplates(ctx context.Context, level string, st store.CafeBountyState, now int64) ([]store.CafeOrderTemplate, error) {
	present := make(map[int]store.CafeBountySlot, len(st.Slots))
	for _, row := range st.Slots {
		if row.Slot < 0 || row.Slot >= store.CafeBountySlotCount {
			return nil, fmt.Errorf("咖啡厅后台配置的水域%s槽位非法", level)
		}
		if _, dup := present[row.Slot]; dup {
			return nil, fmt.Errorf("咖啡厅后台配置的水域%s槽位重复", level)
		}
		present[row.Slot] = row
	}
	// 槽位缺失会让 ordinal 错位，宁可整板不下单也不下发半套订单。
	if len(present) != store.CafeBountySlotCount {
		return nil, fmt.Errorf("咖啡厅后台配置的水域%s槽位不完整", level)
	}
	out := make([]store.CafeOrderTemplate, 0, store.CafeBountySlotCount)
	for slot := 0; slot < store.CafeBountySlotCount; slot++ {
		row := present[slot]
		species := strings.TrimSpace(row.Species)
		if species == "" || row.MinWeightG < store.CafeBountyMinWeightG || row.MinWeightG > store.CafeBountyMaxWeightG ||
			row.Quantity < 1 || row.Quantity > store.CafeBountyMaxQuantity ||
			row.RewardCents < store.CafeBountyMinRewardCents || row.RewardCents > store.CafeBountyMaxRewardCents ||
			row.PeriodSeconds < store.CafeBountyMinPeriodSeconds || row.PeriodSeconds > store.CafeBountyMaxPeriodSeconds {
			return nil, fmt.Errorf("咖啡厅后台配置的水域%s槽位%d取值非法", level, slot)
		}
		clock := cafeRandom(fmt.Sprintf("cafe-bounty/%s/%d", level, slot))
		phase := clock.Int63n(row.PeriodSeconds)
		if st.RefreshedAt > 0 {
			phase = st.RefreshedAt % row.PeriodSeconds
		}
		v, t, b := s.DB.GradeLines(ctx, species)
		out = append(out, store.CafeOrderTemplate{
			Species:        species,
			MinWeightG:     row.MinWeightG,
			Quantity:       row.Quantity,
			RewardCents:    row.RewardCents,
			OfferSize:      gradeFromLines(v, t, b, row.MinWeightG),
			PeriodSeconds:  row.PeriodSeconds,
			PhaseSeconds:   phase,
			PricingVersion: cafeBountyPricingBase + st.Version,
		})
	}
	return out, nil
}

func hCafeLots(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	cctx, cancel := ctx.Sess.newPushContext()
	defer cancel()
	scene, level := srv.cafeScene(cctx, ctx.Sess.Userid, ctx.Tree)
	out := proto.Args(proto.S("110"))
	if scene != "" {
		now := time.Now().Unix()
		templates, err := srv.cafeTemplates(cctx, level, now)
		if err != nil {
			ctx.Log.Warn("咖啡厅生成订单失败", "err", err)
			return nil, false
		}
		if len(templates) == 0 {
			body, err := proto.EncodeValue(out, ctx.Sess.Table())
			return body, err == nil
		}
		orders, err := srv.DB.GetCafeOrders(cctx, ctx.Sess.Userid, scene, level, now, 3600, templates)
		if err != nil {
			ctx.Log.Warn("咖啡厅读取订单失败", "err", err)
			return nil, false
		}
		for _, o := range orders {
			completed := uint32(0)
			if o.Completed {
				completed = 1
			}
			out.Items = append(out.Items, wiregen.MustMakeObj("jbfajcjlfek", map[int]*proto.Value{
				0: proto.Guid(o.ID), 1: proto.StrVal(o.Level), 2: proto.U64(uint64(o.ExpiresAt+11644473600) * 10000000),
				3: proto.U32(completed), 4: proto.StrVal(o.Species), 5: proto.U32(uint32(o.OfferSize)),
				6: proto.U32(proto.F32Bits(float32(o.MinWeightG) / 1000)), 7: proto.U32(uint32(o.Quantity)), 8: proto.U64(uint64(o.RewardCents)),
			}))
		}
	}
	body, err := proto.EncodeValue(out, ctx.Sess.Table())
	return body, err == nil
}

func pushCafeLots(ctx *Ctx) {
	if body, ok := hCafeLots(ctx); ok {
		ctx.Sess.PushRaw(20, 3, body)
	}
}

func hCafeSubmit(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	cctx, cancel := ctx.Sess.newPushContext()
	defer cancel()
	scene, _ := srv.cafeScene(cctx, ctx.Sess.Userid, ctx.Tree)
	if scene == "" || ctx.Tree == nil || ctx.Tree.ArgItem(1) == nil || ctx.Tree.ArgItem(2) == nil || ctx.Tree.ArgItem(2).Kind != proto.KindGuidArr {
		return encodeMarketSellOfferResult(ctx, 0, 1)
	}
	// 保留重复GUID交给事务校验，不能去重后冒充有效交付。
	guids := deepGUIDs(ctx.Tree.ArgItem(2))
	res, err := srv.DB.SubmitCafeOrder(cctx, ctx.Sess.Userid, scene, ctx.Tree.ArgItem(1).GuidHex(), guids, time.Now().Unix())
	if err != nil {
		ctx.Log.Warn("咖啡厅交鱼失败", "err", err)
		return encodeMarketSellOfferResult(ctx, 0, 1)
	}
	if !res.Replayed {
		st := srv.stateFor(ctx.Sess.Userid)
		st.mu.Lock()
		kept := st.Keepnet[:0]
		for _, k := range st.Keepnet {
			if !containsGUID(res.RemovedGUIDs, k.FishGUID) {
				kept = append(kept, k)
			}
		}
		st.Keepnet = kept
		st.mu.Unlock()
		ctx.Sess.Push2_1()
		ctx.Sess.Push4_21(res.RemovedGUIDs)
	}
	// 交单成功后重推 20/3：面板上「已完成 / 数量」读的是这份列表里的
	// jbfajcjlfek.f3，只推 2/1（银币）和 4/21（移除鱼）时客户端仍持交单前
	// 的旧快照，玩家看到的已完成数量不变化。重推放在 Replayed 分支外，
	// 回执重放时同样让客户端刷新到最新状态。
	pushCafeLots(ctx)
	return encodeMarketSellOfferResult(ctx, res.RewardCents, 0)
}
