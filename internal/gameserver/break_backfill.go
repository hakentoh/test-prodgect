package gameserver

// 服务端补判过载断件（specs/changes/server-break-backfill/spec.md）。
//
// 客户端锁轮后把普通泄力写最大有限值，张力上限换成"此刻最弱环"；只要鱼力
// 不超过它，客户端本地就不判超载、也不发 17/9，服务端此前全程静默。这里按
// 14/8 负载帧自己记一笔超载积分，累积到断件类别的容忍值就按最弱环断件，
// 与 17/9 共用同一条四态收尾。
//
// 计量用积分而不是绝对秒表：14/8 实测每 1.8~2.0 秒一条，0.7 秒级的阈值
// 用秒表根本采不到样。

import (
	"context"
	"math"
)

const (
	// 默认基准：100% 超载时可以撑住的秒数。
	backfillBaseBraid  = 0.7
	backfillBaseFluoro = 1.0
	backfillBaseNylon  = 1.2
	backfillBaseLeader = 1.0
	backfillBaseHard   = 0.7
	// 超载深度上限：超过 200% 不再加速，避免一条迟到帧把整段间隔一次记满。
	backfillOverCap = 2.0
	// 磨损只做时间微调：强度通道已按耐久降低最弱环，再大幅缩短是双重惩罚。
	backfillWearFloor = 0.90
	backfillWearSpan  = 0.10
)

// loadOverloadRatio 用 14/8 帧内的剩余体力与钓组最弱环，算本帧的过载倍率。
// 返回 0 表示没有过载（或帧字段缺失/坏帧）——两者都不该触发补判。
//
// 分子是标定拉力 × 剩余体力，不是实测张力：实测张力已经被泄力削平，
// 拿它当分子永远判不出超载（见 gear_assistant_stamina.go 的口径说明）。
// cap 是超载深度上限（tunable server_break_over_cap），防止一条迟到帧瞬断。
func loadOverloadRatio(body []byte, pullKgf, cap float64) float64 {
	limit, ok := fishRigLimitFromLoad(body)
	if !ok || limit <= 0 {
		return 0
	}
	stamina, ok := fishStaminaFromLoad(body)
	if !ok {
		return 0
	}
	current := pullKgf * stamina
	if current <= limit {
		return 0
	}
	return math.Min(current/limit-1, cap)
}

// backfillTunableBase 取断件类别的时间基准（tunable）。
// 非法值（0、负数、NaN、Inf）一律回落代码默认：0 在这里没有"立即断"的语义，
// 放行会让阈值变成 0 而整类断件静默失效，也会把 backfillTriggerFloor 拖成 0。
func (s *Server) backfillTunableBase(key string, def float64) float64 {
	v := s.tunableF(key, def)
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return def
	}
	return v
}

// backfillTriggerFloor 是进入裁决前的最小门槛：所有基准里最宽松的一档再
// 乘磨损下限。低于它不可能触发断件，所以正常搏鱼不会为此查库。
// 各档阈值都落在 [0.90×基准, 1.00×基准]，非法值已按默认收敛，因此这是一个
// 严格下界——不会出现"积分够了却不裁决"的窗口。
func (s *Server) backfillTriggerFloor() float64 {
	floor := math.Inf(1)
	for _, c := range []struct {
		key string
		def float64
	}{
		{"server_break_base_braid", backfillBaseBraid},
		{"server_break_base_fluoro", backfillBaseFluoro},
		{"server_break_base_nylon", backfillBaseNylon},
		{"server_break_base_leader", backfillBaseLeader},
		{"server_break_base_hardware", backfillBaseHard},
	} {
		if v := s.backfillTunableBase(c.key, c.def); v < floor {
			floor = v
		}
	}
	return floor * backfillWearFloor
}

// overloadProtectionForLoad 报告本帧是否处于「满红不爆」保护期。
// 开关落 kv，搏鱼期每 ~2 秒一帧，按竿缓存（同耐力播报的 staminaFlagCached）；
// 菜单切换时清缓存并清账。读库失败按「保护中」处理且不写缓存：宁可少记一帧，
// 也不在保护期攒出一次断件（与「关闭后不补记保护期间的损耗」同一口径）。
func (s *Server) overloadProtectionForLoad(st *FishState, uid int64) bool {
	if s == nil || s.DB == nil || st == nil {
		return false
	}
	st.mu.Lock()
	cached, on := st.overloadFlagCached, st.overloadFlagOn
	st.mu.Unlock()
	if cached {
		return on
	}
	dbCtx, cancelDB := newDBContext()
	on, err := readOverloadProtection(dbCtx, s.DB.SQL, uid)
	cancelDB()
	if err != nil {
		return true
	}
	st.mu.Lock()
	st.overloadFlagCached, st.overloadFlagOn = true, on
	st.mu.Unlock()
	return on
}

// backfillBaseSeconds 按断件类别给 100% 超载时的容忍时长：断哪一件就按哪一件
// 的材料算，硬件没有延展缓冲，统一取最短档。
func (s *Server) backfillBaseSeconds(ctx context.Context, dec *gearBreakDecision) float64 {
	switch dec.Part {
	case "line":
		return s.lineMaterialBackfillBase(ctx, dec.GUID)
	case "leader", "leadcore", "connector":
		// cat 13 成品前导与 cat 15 前导线材都没有材质枚举，先统一兜底，
		// 等实机抓到"前导先断"的样本再细分。
		return s.backfillTunableBase("server_break_base_leader", backfillBaseLeader)
	default:
		// 竿/轮/钩：硬连接件，没有延展缓冲，和编织线同档。
		return s.backfillTunableBase("server_break_base_hardware", backfillBaseHard)
	}
}

// lineMaterialBackfillBase 按主线的静态材质枚举取基准：
// 1=尼龙、2=碳线、3=编织（与 castLineMaterialFactor 同一套口径）。
// 未知或数据缺失按尼龙兜底，宁可多给一点缓冲。
func (s *Server) lineMaterialBackfillBase(ctx context.Context, lineGUID string) float64 {
	braid := s.backfillTunableBase("server_break_base_braid", backfillBaseBraid)
	fluoro := s.backfillTunableBase("server_break_base_fluoro", backfillBaseFluoro)
	nylon := s.backfillTunableBase("server_break_base_nylon", backfillBaseNylon)
	if lineGUID == "" || s.DB == nil {
		return nylon
	}
	row, err := s.DB.GetItemByGUID(ctx, lineGUID)
	if err != nil || row == nil {
		return nylon
	}
	def, derr := s.itemDefForRow(ctx, row)
	if derr != nil || def == nil {
		return nylon
	}
	switch itemDefInt(def, castAttrLineMaterial) {
	case 3:
		return braid
	case 2:
		return fluoro
	default:
		return nylon
	}
}

// backfillPartDurability 读断件实例的剩余耐久；读不到按满耐久处理，
// 不让一次读库失败把阈值压低。
func (s *Server) backfillPartDurability(ctx context.Context, guid string) float64 {
	if guid == "" || s.DB == nil {
		return 1
	}
	row, err := s.DB.GetItemByGUID(ctx, guid)
	if err != nil || row == nil {
		return 1
	}
	switch row.WireClass {
	case "cnolibojkao":
		fields, _ := FieldsFromJSON(row.FieldsJSON)
		return rodHandleDurabilityFromFields(fields)
	case "dgjinoebdop":
		_, _, durability := s.reelPartStateFromRow(ctx, row, reelPartCatBearing)
		return durability
	}
	return clampUnit(row.Durability)
}

// backfillThreshold 是本断件的容忍积分：基准秒数 × 磨损系数。
func (s *Server) backfillThreshold(ctx context.Context, dec *gearBreakDecision) float64 {
	base := s.backfillBaseSeconds(ctx, dec)
	if base <= 0 {
		return 0
	}
	wear := s.backfillPartDurability(ctx, dec.GUID)
	return base * (backfillWearFloor + backfillWearSpan*wear)
}

// tryOverloadBackfill 在一条 14/8 到达后尝试服务端补判。
// 开关关闭、鱼已换/已结算、本尾已补判过、积分未到阈值时都静默返回；
// 助手保护开启时由断件入口回 OverloadProtected，这里撤销在途标记并清账。
func (s *Server) tryOverloadBackfill(ctx *Ctx, st *FishState, fish *RolledFish, gear string) {
	if s == nil || s.DB == nil || ctx == nil || ctx.Sess == nil || st == nil || fish == nil || gear == "" {
		return
	}
	if s.tunableF("server_break_backfill", 0) == 0 {
		return
	}
	uid := ctx.Sess.Userid
	bg, cancel := ctx.Sess.newPushContext()
	defer cancel()
	dec, err := s.resolveGearBreak(bg, uid, gear, "")
	if err != nil || dec.GUID == "" {
		return
	}
	threshold := s.backfillThreshold(bg, &dec)
	if threshold <= 0 {
		return
	}
	st.mu.Lock()
	if st.Pending != fish || st.GearGuid != gear || st.Resolved ||
		st.reelWear.backfillClaim || st.reelWear.backfillDone {
		st.mu.Unlock()
		return
	}
	if st.reelWear.overloadDamage < threshold {
		st.mu.Unlock()
		return
	}
	st.reelWear.backfillClaim = true
	st.mu.Unlock()

	// 补判没有 17/9 上报，拿不到真实放线米数（14/8 帧里没有这个字段）。
	// 不能用 CastM 顶替：那是 14/2 的落点距离、整场恒定，锁轮硬顶（实际
	// 放线≈0）也会被扣掉整段抛投距离，还会让 line_break_loss_m 永不生效。
	// 传 0 走断件线损的既有口径：优先 tunable line_break_loss_m，未配置清杯。
	outcome, err := s.breakLineOrRodWithLineOut(bg, uid, gear, "", 0)
	protectedOrFailed := err != nil || outcome == nil || outcome.OverloadProtected
	st.mu.Lock()
	st.reelWear.backfillClaim = false
	if protectedOrFailed {
		// 处置失败或助手保护开启：清掉积分，让后续帧按新条件重新累计。
		st.reelWear.overloadDamage = 0
	} else if outcome.KeepFight {
		// 断轮：鱼还咬钩，搏鱼继续。本尾不能因此封账，否则"轮坏+鱼在"再也
		// 没人补判；积分清零，让剩下最弱的那一件重新计时。
		st.reelWear.overloadDamage = 0
	} else {
		// 本尾已由服务端断件收尾：迟到的 17/9 是同一个物理事件的回声。
		// 记住真实断件 GUID 与 f0 的两个来源（钩 StopFight / 主线 LineBroken），
		// 回声帧要用同一部件、同一 f0 回包（P2-2 续修）。
		st.reelWear.backfillDone = true
		st.reelWear.backfillBreakGUID = outcome.BrokenGUID
		st.reelWear.backfillStopFight = outcome.StopFight
		st.reelWear.backfillLineBroken = outcome.LineBroken
	}
	st.mu.Unlock()
	if protectedOrFailed {
		return
	}
	pending := s.applyGearBreakState(ctx, st, outcome)
	s.pushGearBreakVisuals(ctx, outcome)
	if s.log != nil {
		s.log.Info("14/8 服务端补判断件", "rod", shortGUID(gear), "part", outcome.BreakPart,
			"broken", shortGUID(outcome.BrokenGUID), "line", outcome.LineBroken,
			"comp", outcome.ComponentBroken, "reel_broken", outcome.ReelBroken,
			"line_loss_m", outcome.LineLossM, "keep_fight", outcome.KeepFight,
			"threshold_s", math.Round(threshold*100)/100)
	}
	if outcome.KeepFight {
		// 断轮：鱼还咬钩，等客户端断线或玩家剪线收尾，不推跑鱼。
		return
	}
	s.notifyFishEscape(ctx.Sess, pending, gearBreakEscapeReason(outcome))
}
