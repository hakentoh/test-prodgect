package gameserver

// 服务端补判过载断件的验收矩阵（specs/changes/server-break-backfill/spec.md）。
//
// 算术层用手算期望值：材料基准、磨损系数、积分帧数都不调用生产函数反推结果。
// 行为层用真实 SQLite 与真实 14/8 入口，只断言"过阈值断、不过阈值不断"。

import (
	"context"
	"encoding/binary"
	"math"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// backfillTestTunables 直接把补判参数写进缓存，绕过 kv 表与 30 秒刷新。
func backfillTestTunables(srv *Server, extra map[string]float64) {
	if srv.tunCache == nil {
		srv.tunCache = map[string]float64{}
	}
	for k, v := range extra {
		srv.tunCache[k] = v
	}
	if srv.tunText == nil {
		srv.tunText = map[string]string{}
	}
	srv.tunAt = time.Now()
}

// TestLoadOverloadRatio 锁定超载倍率的口径：不过载为 0，过载按比例，
// 超过 200% 截顶，坏帧不猜。
func TestLoadOverloadRatio(t *testing.T) {
	t.Parallel()
	// 最弱环 10kg、标定拉力 20kg：体力 1.0 时正好 100% 超载。
	cases := []struct {
		name    string
		stamina float32
		limit   float32
		pull    float64
		want    float64
	}{
		{"未超载", 0.4, 10, 20, 0},
		{"刚好到上限", 0.5, 10, 20, 0},
		{"100% 超载", 1.0, 10, 20, 1.0},
		{"150% 超载", 1.0, 10, 25, 1.5},
		{"超过 200% 截顶", 1.0, 10, 40, backfillOverCap},
		{"最弱环缺失", 1.0, 0, 20, 0},
		{"体力坏值", 2.0, 10, 20, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := loadFrameBytes(c.stamina, c.limit)
			if got := loadOverloadRatio(body, c.pull, backfillOverCap); math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("over=%v，期望 %v", got, c.want)
			}
		})
	}
}

// TestBackfillBaseSecondsFollowsLineMaterial 锁定材质枚举到基准秒数的映射：
// 编织 0.7 / 碳线 1.0 / 尼龙 1.2；前导与硬件各自兜底。
func TestBackfillBaseSecondsFollowsLineMaterial(t *testing.T) {
	t.Parallel()
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	create := func(itemID string) string {
		t.Helper()
		row, err := srv.CreateItem(ctx, uid, itemID, "backpack", 1)
		if err != nil {
			t.Fatalf("创建 %s: %v", itemID, err)
		}
		return row.GUID
	}
	braid := create("braid_40898")   // 材质 3
	fluoro := create("fluoro_15324") // 材质 2
	nylon := create("mono_15249")    // 材质 1
	unknown := create("braid_40907") // 仍是编织，用来验证枚举优先于默认
	cases := []struct {
		name string
		dec  gearBreakDecision
		want float64
	}{
		{"编织主线", gearBreakDecision{Part: "line", GUID: braid}, backfillBaseBraid},
		{"碳线主线", gearBreakDecision{Part: "line", GUID: fluoro}, backfillBaseFluoro},
		{"尼龙主线", gearBreakDecision{Part: "line", GUID: nylon}, backfillBaseNylon},
		{"编织主线（枚举优先）", gearBreakDecision{Part: "line", GUID: unknown}, backfillBaseBraid},
		{"主线缺失兜底尼龙", gearBreakDecision{Part: "line"}, backfillBaseNylon},
		{"前导兜底", gearBreakDecision{Part: "leader", GUID: braid}, backfillBaseLeader},
		{"铅芯兜底", gearBreakDecision{Part: "leadcore"}, backfillBaseLeader},
		{"竿", gearBreakDecision{Part: "rod", GUID: braid}, backfillBaseHard},
		{"轮", gearBreakDecision{Part: "reel"}, backfillBaseHard},
		{"钩", gearBreakDecision{Part: "hook"}, backfillBaseHard},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dec := c.dec
			if got := srv.backfillBaseSeconds(ctx, &dec); math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("基准=%v，期望 %v", got, c.want)
			}
		})
	}
}

// TestBackfillThresholdShrinksWithWear 锁定磨损只做 -10% 的时间微调：
// 耐久 1.0 / 0.5 / 0.0 对应 1.00 / 0.95 / 0.90 倍基准。
func TestBackfillThresholdShrinksWithWear(t *testing.T) {
	t.Parallel()
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	row, err := srv.CreateItem(ctx, uid, "mono_15249", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	dec := &gearBreakDecision{Part: "line", GUID: row.GUID}
	cases := []struct {
		durability float64
		want       float64
	}{
		{1.0, backfillBaseNylon},
		{0.5, backfillBaseNylon * 0.95},
		{0.0, backfillBaseNylon * 0.90},
	}
	for _, c := range cases {
		if err := db.UpdateItemFields(ctx, row.GUID, row.FieldsJSON, row.Qty, c.durability, row.Workmanship, row.RigGUID); err != nil {
			t.Fatal(err)
		}
		if got := srv.backfillThreshold(ctx, dec); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("耐久 %.1f 阈值=%v，期望 %v", c.durability, got, c.want)
		}
	}
}

// TestBackfillFramesToBreak 是三材料 × 三档超载深度的手算矩阵。
// 期望帧数按"积分 = 超载倍率 × 秒"独立算好写死，不用生产函数反推。
func TestBackfillFramesToBreak(t *testing.T) {
	t.Parallel()
	// 每帧折算 0.5 秒：这个节拍只为把三档材料的差异拉开，实机是 1.8~2.0 秒。
	const tick = 0.5
	cases := []struct {
		material string
		base     float64
		over     float64
		want     int
	}{
		{"编织", backfillBaseBraid, 1.0, 2},  // 0.7 / 0.5 = 1.4 → 第 2 帧
		{"编织", backfillBaseBraid, 1.5, 1},  // 0.7 / 0.75 = 0.93 → 第 1 帧
		{"编织", backfillBaseBraid, 2.0, 1},  // 0.7 / 1.0 = 0.7 → 第 1 帧
		{"碳线", backfillBaseFluoro, 1.0, 2}, // 1.0 / 0.5 = 2 → 第 2 帧
		{"碳线", backfillBaseFluoro, 1.5, 2}, // 1.0 / 0.75 = 1.33 → 第 2 帧
		{"碳线", backfillBaseFluoro, 2.0, 1}, // 1.0 / 1.0 = 1 → 第 1 帧
		{"尼龙", backfillBaseNylon, 1.0, 3},  // 1.2 / 0.5 = 2.4 → 第 3 帧
		{"尼龙", backfillBaseNylon, 1.5, 2},  // 1.2 / 0.75 = 1.6 → 第 2 帧
		{"尼龙", backfillBaseNylon, 2.0, 2},  // 1.2 / 1.0 = 1.2 → 第 2 帧
	}
	for _, c := range cases {
		damage, frames := 0.0, -1
		for i := 1; i <= 100; i++ {
			damage += c.over * tick
			if damage >= c.base {
				frames = i
				break
			}
		}
		if frames != c.want {
			t.Fatalf("%s 超载 %.1f：断裂帧=%d，期望 %d", c.material, c.over, frames, c.want)
		}
	}
}

// ---- 行为层 ----

type backfillFixture struct {
	srv    *Server
	sess   *Session
	st     *FishState
	uid    int64
	rod    string
	line   string
	leader string
	fish   *RolledFish
	limit  float64
	part   string
	thresh float64
	// lineLenBefore 是断前主线剩余长度，用来断言"最弱件是主线"时真的掉了线。
	lineLenBefore int64
}

// backfillGear 是一套可替换的钓组定义，空字段表示不装配。
// lockedDrag 把摩擦档位拉到锁轮（17/14 线上 29），渔轮的锁轮承力才会进入最弱环。
type backfillGear struct {
	rod, reel, line, leader, lure string
	lockedDrag                    bool
}

// defaultBackfillGear 是默认夹具：强竿 + 纺车轮 + 编织主线 + 碳线前导。
// 这套的最弱环由真实 spec 决定（实测落在前导上）。
var defaultBackfillGear = backfillGear{
	rod: "spin_10158_M100HH", reel: "spin_5691", line: "braid_40898",
	leader: "fc_leader_40048", lure: "plug_w_2370",
}

// newBackfillFixture 起一套真实钓组并算好最弱环与补判阈值。
// 装备沿用咬断夹具（竿 + 纺车轮 + 编织主线 + 碳线前导 + 拟饵），
// 最弱件由真实 spec 决定，测试不断言具体是哪一件，只断言"该断的那一件"。
func newBackfillFixture(t *testing.T) *backfillFixture {
	return newBackfillFixtureWith(t, defaultBackfillGear)
}

func newBackfillFixtureWith(t *testing.T, g backfillGear) *backfillFixture {
	t.Helper()
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	sess := newProbeSess(srv)

	create := func(itemID string) string {
		t.Helper()
		if itemID == "" {
			return ""
		}
		row, err := srv.CreateItem(ctx, uid, itemID, "backpack", 1)
		if err != nil {
			t.Fatalf("创建 %s: %v", itemID, err)
		}
		return row.GUID
	}
	rod := create(g.rod)
	reel := create(g.reel)
	line := create(g.line)
	leader := create(g.leader)
	lure := create(g.lure)
	for _, id := range []string{reel, line, lure, leader} {
		if id != "" {
			mountGearForTest(t, srv, sess, rod, id)
		}
	}

	ids := srv.rigGearIDs(ctx, uid, rod)
	if g.lockedDrag {
		if err := srv.DB.UpsertRodSetting(ctx, rod, reelDragSettingKey, "29"); err != nil {
			t.Fatalf("设置锁轮档位: %v", err)
		}
		spec := srv.loadGearSpecForRig(ctx, ids, rod)
		if spec.ReelDragKg <= 0 || spec.ReelDragKg >= spec.RodPowerKg || spec.ReelDragKg >= spec.LineStrengthKg {
			t.Fatalf("锁轮夹具的渔轮应是最弱件: reel=%f rod=%f line=%f",
				spec.ReelDragKg, spec.RodPowerKg, spec.LineStrengthKg)
		}
	}
	spec := srv.loadGearSpecForRig(ctx, ids, rod)
	if limit := gearBreakLimitKg(spec); limit <= 0 {
		t.Fatalf("测试钓组读不到最弱环: %+v", spec)
	}
	dec, err := srv.resolveGearBreak(ctx, uid, rod, "")
	if err != nil || dec.GUID == "" {
		t.Fatalf("测试钓组裁决失败: %+v err=%v", dec, err)
	}
	thresh := srv.backfillThreshold(ctx, &dec)

	st := srv.selectFishingRod(uid, rod)
	fish := &RolledFish{FishGUID: newFishGUID(), Species: "n.pike", WeightG: 12000, Grade: 2}
	st.mu.Lock()
	st.Pending = fish
	st.CastActive = true
	st.Hooked = true
	st.Resolved = false
	st.CastM = 12
	st.mu.Unlock()
	backfillTestTunables(srv, map[string]float64{"server_break_backfill": 1})

	lineLen := int64(0)
	if line != "" {
		if row, lerr := srv.DB.GetItemByGUID(ctx, line); lerr == nil && row != nil {
			lineLen = srv.itemLength(ctx, row)
		}
	}

	return &backfillFixture{
		srv: srv, sess: sess, st: st, uid: uid,
		rod: rod, line: line, leader: leader, fish: fish,
		limit: gearBreakLimitKg(spec), part: dec.Part, thresh: thresh,
		lineLenBefore: lineLen,
	}
}

// frame 合成一条 14/8：stamina 很小，保证本帧自身不贡献新的超载积分。
func (f *backfillFixture) frame() *Ctx {
	c := miscCtx(f.sess, 14, 8, nil)
	c.Body = loadFrameBytes(0.01, float32(f.limit))
	return c
}

// prime 先送一帧完成承力缓存初始化（首帧才会建账）。
func (f *backfillFixture) prime() {
	f.srv.recordFightReelLoad(f.frame())
}

// maxOver 是本夹具那尾鱼能打出的最大超载倍率（体力上限 1.0）。
func (f *backfillFixture) maxOver() float64 {
	return f.srv.fishFightPullKgfFor(f.fish)/float64(float32(f.limit)) - 1
}

// overFrame 送一条真实超载帧：体力按目标超载倍率反算，并把上一条 14/8 的
// 时间戳拨回 tick 秒前，让服务端按真实间隔折算——不是直接注入积分。
// 返回帧里实际能读出来的超载倍率（float32 体力会带来微小偏差）。
func (f *backfillFixture) overFrame(over, tick float64) float64 {
	pull := f.srv.fishFightPullKgfFor(f.fish)
	frameLimit := float64(float32(f.limit))
	stamina := float32((1 + over) * frameLimit / pull)
	f.st.mu.Lock()
	f.st.reelWear.lastLoadAt = time.Now().Add(-time.Duration(tick * float64(time.Second)))
	f.st.mu.Unlock()
	c := miscCtx(f.sess, 14, 8, nil)
	c.Body = loadFrameBytes(stamina, float32(f.limit))
	f.srv.recordFightReelLoad(c)
	return math.Min(pull*float64(stamina)/frameLimit-1, backfillOverCap)
}

// forceDamage 把本尾鱼的积分设到指定值，再送一帧触发判定。
func (f *backfillFixture) forceDamage(damage float64) {
	f.st.mu.Lock()
	f.st.reelWear.overloadDamage = damage
	f.st.reelWear.overloadFish = f.fish.FishGUID
	f.st.reelWear.lastLoadAt = time.Now().Add(-2 * time.Second)
	f.st.mu.Unlock()
	f.srv.recordFightReelLoad(f.frame())
}

// itemLen 读指定物品的剩余主线长度。
func (f *backfillFixture) itemLen(t *testing.T, guid string) int64 {
	t.Helper()
	row, err := f.srv.DB.GetItemByGUID(context.Background(), guid)
	if err != nil || row == nil {
		t.Fatalf("读物品 %s: %v", guid, err)
	}
	return f.srv.itemLength(context.Background(), row)
}

// durability 读指定物品的耐久。
func (f *backfillFixture) durability(t *testing.T, guid string) float64 {
	t.Helper()
	row, err := f.srv.DB.GetItemByGUID(context.Background(), guid)
	if err != nil || row == nil {
		t.Fatalf("读物品 %s: %v", guid, err)
	}
	return row.Durability
}

func (f *backfillFixture) pendingCleared() bool {
	f.st.mu.Lock()
	defer f.st.mu.Unlock()
	return f.st.Pending == nil && f.st.Resolved
}

// assertWeakestBroken 断言"断的确实是最弱那一件"，而不是随便清个状态。
func (f *backfillFixture) assertWeakestBroken(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	switch f.part {
	case "line":
		row, err := f.srv.DB.GetItemByGUID(ctx, f.line)
		if err != nil || row == nil {
			return // 清杯口径把整条线销毁，也是断
		}
		if now := f.srv.itemLength(ctx, row); now < f.lineLenBefore {
			return
		}
		t.Fatalf("最弱件是主线，但剩余长度没变：%d -> %d", f.lineLenBefore, f.srv.itemLength(ctx, row))
	case "rod":
		row, err := f.srv.DB.GetItemByGUID(ctx, f.rod)
		if err != nil || row == nil || row.Durability > 0 {
			t.Fatalf("最弱件是竿，但耐久未归零: %+v", row)
		}
	case "leader", "leadcore", "connector":
		if row, err := f.srv.DB.GetItemByGUID(ctx, f.leader); err == nil && row != nil {
			t.Fatal("最弱件是前导，但前导实例仍在")
		}
	default:
		t.Logf("最弱件 %s 不在断件断言覆盖内，只验证终态", f.part)
	}
}

// TestBackfillBreaksWhenDamageCrossesThreshold 是主链路：积分过了阈值，
// 14/8 到达后服务端自己按最弱环断件并清掉在途鱼。
func TestBackfillBreaksWhenDamageCrossesThreshold(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	t.Logf("最弱件=%s 阈值=%.3f", f.part, f.thresh)
	if !f.pendingCleared() {
		t.Fatalf("补判未触发：最弱件=%s 阈值=%.3f", f.part, f.thresh)
	}
	f.assertWeakestBroken(t)
}

// TestBackfillKeepsFightBelowThreshold 锁定阈值下沿：差一点就不能断。
func TestBackfillKeepsFightBelowThreshold(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh - 0.05)
	if f.pendingCleared() {
		t.Fatalf("积分未到阈值就断件了：最弱件=%s 阈值=%.3f", f.part, f.thresh)
	}
}

// TestBackfillAccumulatesFromRealLoadFrames 是真实累积链路（评审 P1）：
// 不注入积分，只送「体力 × 标定拉力 > 最弱环」的 14/8 帧，帧数按手算的
// 超载倍率 × 真实 tick 推出来。loadOverloadRatio 恒 0 或 tick 系数写错时，
// 这里会红，而注入积分的用例不会。
func TestBackfillAccumulatesFromRealLoadFrames(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	if f.maxOver() <= 0 {
		t.Skipf("夹具的鱼打不过最弱环，构造不出超载帧")
	}
	const tick = 2.0 // 14/8 实测节拍 1.8~2.0 秒
	// 目标 3 帧断：每帧超载 ≈ 阈值/3/2。超过鱼的体力上限就退到最大档。
	over := f.thresh / (3 * tick)
	if over > f.maxOver() {
		over = f.maxOver()
	}
	applied := math.Max(0, over)
	// 期望帧数由公式独立算：积分 = 超载倍率 × 秒。
	frameLimit := float64(float32(f.limit))
	pull := f.srv.fishFightPullKgfFor(f.fish)
	stamina := float32((1 + applied) * frameLimit / pull)
	perFrame := math.Min(pull*float64(stamina)/frameLimit-1, backfillOverCap) * tick
	if perFrame <= 0 {
		t.Fatalf("用例前提不成立：单帧积分 %.3f", perFrame)
	}
	frames := 0
	for dmg := 0.0; dmg < f.thresh; dmg += perFrame {
		frames++
		if frames > 100 {
			t.Fatalf("%.3f 的阈值按 %.3f/帧 超过 100 帧仍未到", f.thresh, perFrame)
		}
	}
	if frames < 2 {
		t.Fatalf("用例前提不成立：单帧就够阈值（%d 帧）", frames)
	}
	f.prime()
	for i := 0; i < frames-1; i++ {
		if got := f.overFrame(applied, tick); math.Abs(got-applied) > 0.02 {
			t.Fatalf("帧内超载倍率 %.3f 与期望 %.3f 不符", got, applied)
		}
		if f.pendingCleared() {
			t.Fatalf("第 %d/%d 帧就断件了，期望积满 %d 帧", i+1, frames-1, frames)
		}
	}
	f.overFrame(applied, tick)
	if !f.pendingCleared() {
		t.Fatalf("第 %d 帧积分应到阈值 %.3f 并断件", frames, f.thresh)
	}
	f.assertWeakestBroken(t)
}

// TestBackfillDisabledByTunable 锁定灰度开关：默认关闭时行为完全不变。
func TestBackfillDisabledByTunable(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	backfillTestTunables(f.srv, map[string]float64{"server_break_backfill": 0})
	f.prime()
	f.forceDamage(f.thresh + 1)
	if f.pendingCleared() {
		t.Fatal("补判开关为 0 时不应断件")
	}
}

// TestBackfillGateOffDoesNotBankDamage 锁定评审 P1：总闸关闭期间不累积超载积分，
// 管理员在搏鱼中途把开关打开时，下一条负载帧不能拿关闭期间攒的账立刻断件。
func TestBackfillGateOffDoesNotBankDamage(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	if f.maxOver() <= 0 {
		t.Skipf("夹具的鱼打不过最弱环，构造不出超载帧")
	}
	backfillTestTunables(f.srv, map[string]float64{"server_break_backfill": 0})
	f.prime()
	// 关闭期间连续送真实超载帧：账本一帧都不该记。
	for i := 0; i < 6; i++ {
		if f.pendingCleared() {
			t.Fatal("总闸关闭时补判不应断件")
		}
		f.overFrame(f.maxOver(), 2)
	}
	f.st.mu.Lock()
	banked := f.st.reelWear.overloadDamage
	f.st.mu.Unlock()
	if banked != 0 {
		t.Fatalf("总闸关闭期间不应累积超载积分，实得 %.3f", banked)
	}

	// 打开总闸：只按新帧累计，单帧远不到阈值，不能立刻断件。
	backfillTestTunables(f.srv, map[string]float64{"server_break_backfill": 1})
	over := f.thresh / (4 * 2.0)
	if over > f.maxOver() {
		over = f.maxOver()
	}
	applied := f.overFrame(over, 2)
	if applied*2 >= f.thresh {
		t.Fatalf("用例前提不成立：单帧积分 %.3f 已够阈值 %.3f", applied*2, f.thresh)
	}
	if f.pendingCleared() {
		t.Fatal("打开总闸后不能拿关闭期间的账立刻断件")
	}
}

// TestBackfillProtectionDoesNotBankDamage 锁定评审 P1：满红不爆开启期间不累积
// 超载积分，关掉保护的下一帧不能拿保护期攒的账立刻断件。
// 开关走真实菜单路径（19/1 聊天），与玩家操作一致。
func TestBackfillProtectionDoesNotBankDamage(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	if f.maxOver() <= 0 {
		t.Skipf("夹具的鱼打不过最弱环，构造不出超载帧")
	}
	sendGearAssistantForTest(t, f.srv, f.sess, "1 开")
	f.prime()
	// 保护期连续送真实超载帧：一帧都不该记账。
	for i := 0; i < 5; i++ {
		if f.pendingCleared() {
			t.Fatal("助手保护开启时补判不应断件")
		}
		f.overFrame(f.maxOver()/2, 2)
	}
	f.st.mu.Lock()
	banked := f.st.reelWear.overloadDamage
	f.st.mu.Unlock()
	if banked != 0 {
		t.Fatalf("保护期不应累积超载积分，实得 %.3f", banked)
	}

	// 关闭保护：切换时清零账本，之后只按新帧累计。
	sendGearAssistantForTest(t, f.srv, f.sess, "1 关")
	f.st.mu.Lock()
	afterToggle := f.st.reelWear.overloadDamage
	f.st.mu.Unlock()
	if afterToggle != 0 {
		t.Fatalf("切换开关后超载积分应清零，实得 %.3f", afterToggle)
	}
	// 新一帧的超载量远不到阈值：不能立刻断件。
	over := f.thresh / (4 * 2.0)
	if over > f.maxOver() {
		over = f.maxOver()
	}
	applied := f.overFrame(over, 2)
	if applied*2 >= f.thresh {
		t.Fatalf("用例前提不成立：单帧积分 %.3f 已够阈值 %.3f", applied*2, f.thresh)
	}
	if f.pendingCleared() {
		t.Fatal("关闭保护后不能拿保护期的账立刻断件")
	}
}

// TestBackfillProtectionFailClosedOnReadError 锁定评审 P2：开关读库失败时按
// 「保护中」处理——宁可少记一帧，也不在保护期攒出一次断件。
func TestBackfillProtectionFailClosedOnReadError(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	if err := f.srv.DB.SQL.Close(); err != nil {
		t.Fatal(err)
	}
	if !f.srv.overloadProtectionForLoad(f.st, f.uid) {
		t.Fatal("开关读库失败应按保护中处理")
	}
}

// TestBackfillSkipsSettledCatch 锁定边界：已结算等待入护/放生的鱼不再补判，
// 且装备一个字节都不动（评审指出旧断言只看 Pending，过弱）。
// 直接打 tryOverloadBackfill：14/8 入口对 Resolved 也会提前返回，只送帧测不到
// 这里那道复核。
func TestBackfillSkipsSettledCatch(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	beforeLen := f.itemLen(t, f.line)
	beforeRodDur := f.durability(t, f.rod)
	f.st.mu.Lock()
	f.st.Resolved = true
	f.st.reelWear.overloadDamage = f.thresh + 1
	f.st.reelWear.overloadFish = f.fish.FishGUID
	f.st.mu.Unlock()
	f.srv.tryOverloadBackfill(f.frame(), f.st, f.fish, f.rod)
	f.st.mu.Lock()
	still := f.st.Pending == f.fish
	f.st.mu.Unlock()
	if !still {
		t.Fatal("已结算的渔获不应被补判清掉")
	}
	if got := f.itemLen(t, f.line); got != beforeLen {
		t.Fatalf("已结算后补判改了主线：%d -> %d", beforeLen, got)
	}
	if got := f.durability(t, f.rod); got != beforeRodDur {
		t.Fatalf("已结算后补判改了竿耐久：%.4f -> %.4f", beforeRodDur, got)
	}
}

// TestBackfillResetsDamageOnNewFish 锁定换鱼清零：上一尾的积分不能算到下一尾头上。
func TestBackfillResetsDamageOnNewFish(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.st.mu.Lock()
	f.st.reelWear.overloadDamage = f.thresh + 1
	f.st.reelWear.overloadFish = f.fish.FishGUID
	f.st.Pending = &RolledFish{FishGUID: newFishGUID(), Species: "n.pike", WeightG: 12000, Grade: 2}
	f.st.mu.Unlock()
	f.srv.recordFightReelLoad(f.frame())
	f.st.mu.Lock()
	damage := f.st.reelWear.overloadDamage
	f.st.mu.Unlock()
	if damage >= f.thresh {
		t.Fatalf("换鱼后积分应清零，实得 %.3f（阈值 %.3f）", damage, f.thresh)
	}
}

// breakCtx 构造真实 17/9 请求：竿 GUID + 断件 GUID + 放线米数（body 偏移 0x3f）。
func (f *backfillFixture) breakCtx(t *testing.T, broken string, lineOut float32) *Ctx {
	t.Helper()
	tree := rigRequestTree(t, proto.Guid(f.rod), proto.Guid(broken), proto.U32(2), proto.Null())
	body := make([]byte, 0x43)
	binary.LittleEndian.PutUint32(body[0x3f:], math.Float32bits(lineOut))
	return &Ctx{Sess: f.sess, Main: 17, Sub: 9, CallID: 1, Tree: tree, Body: body,
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}
}

// TestBackfillThenSeventeenNineDoesNotBreakTwice 锁定幂等：补判先断件后，
// 客户端迟到的 17/9 走真实 handler 也不能再扣线或改装备（PR #729 评审 P1）。
func TestBackfillThenSeventeenNineDoesNotBreakTwice(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	ctx := context.Background()
	beforeLine, err := f.srv.DB.GetItemByGUID(ctx, f.line)
	if err != nil || beforeLine == nil {
		t.Fatalf("补判断前导后主线应仍在: %v", err)
	}
	beforeLen := f.srv.itemLength(ctx, beforeLine)
	beforeRod, err := f.srv.DB.GetItemByGUID(ctx, f.rod)
	if err != nil || beforeRod == nil {
		t.Fatal(err)
	}
	beforeRodDur := beforeRod.Durability

	body, ok := hDynamicRodBreak(f.breakCtx(t, f.line, 12))
	if !ok || len(body) == 0 {
		t.Fatal("迟到的 17/9 应回成功信封")
	}

	afterLine, err := f.srv.DB.GetItemByGUID(ctx, f.line)
	if err != nil || afterLine == nil {
		t.Fatalf("迟到的 17/9 把主线删了: %v", err)
	}
	if got := f.srv.itemLength(ctx, afterLine); got != beforeLen {
		t.Fatalf("迟到的 17/9 再次扣线：%d -> %d", beforeLen, got)
	}
	afterRod, err := f.srv.DB.GetItemByGUID(ctx, f.rod)
	if err != nil || afterRod == nil {
		t.Fatal(err)
	}
	if afterRod.Durability != beforeRodDur {
		t.Fatalf("迟到的 17/9 改了竿耐久：%.4f -> %.4f", beforeRodDur, afterRod.Durability)
	}
}

// TestSeventeenNineStillBreaksDuringFight 是修复的反例：搏鱼中的正常 17/9
// 不能被"本轮已结束"拦掉，主线必须照常按上报米数扣减。
func TestSeventeenNineStillBreaksDuringFight(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime() // 只初始化账本，不补判：Resolved=false、CastActive=true
	ctx := context.Background()
	beforeLine, err := f.srv.DB.GetItemByGUID(ctx, f.line)
	if err != nil || beforeLine == nil {
		t.Fatal(err)
	}
	beforeLen := f.srv.itemLength(ctx, beforeLine)
	if beforeLen <= 12 {
		t.Fatalf("测试主线长度不足: %d", beforeLen)
	}

	body, ok := hDynamicRodBreak(f.breakCtx(t, f.line, 12))
	if !ok || len(body) == 0 {
		t.Fatal("搏鱼中的 17/9 应被处理")
	}
	afterLine, err := f.srv.DB.GetItemByGUID(ctx, f.line)
	if err != nil || afterLine == nil {
		t.Fatalf("断线后主线应保留剩余段: %v", err)
	}
	if got := f.srv.itemLength(ctx, afterLine); got >= beforeLen {
		t.Fatalf("搏鱼中的 17/9 没有扣线：%d -> %d", beforeLen, got)
	}
}

// TestSeventeenNineAfterSettlementStillApplies 是评审 P1 要求的反例：正式结算、
// 收竿或 14/12 脱钩之后本竿没有补判标记，迟到的合法 17/9 必须照客户端走，
// 不能被"本轮已结束"这类泛化状态吞掉（spec User Story 7）。
func TestSeventeenNineAfterSettlementStillApplies(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	if f.itemLen(t, f.line) <= 12 {
		t.Fatalf("测试主线长度不足: %d", f.itemLen(t, f.line))
	}
	f.st.mu.Lock()
	f.st.Pending = nil
	f.st.CastActive = false
	f.st.Hooked = false
	f.st.Resolved = true
	f.st.mu.Unlock()
	beforeLen := f.itemLen(t, f.line)

	body, ok := hDynamicRodBreak(f.breakCtx(t, f.line, 12))
	if !ok || len(body) == 0 {
		t.Fatal("结算后的 17/9 应被处理")
	}
	if got := f.itemLen(t, f.line); got >= beforeLen {
		t.Fatalf("结算后的合法 17/9 被吞掉了：主线 %d -> %d", beforeLen, got)
	}
}

// TestSeventeenNineNotSwallowedByOtherRodBackfill 覆盖多竿误伤：补判标记只属于
// 被断的那根竿。另一根竿的合法 17/9 不能被手持竿的标记吞掉（评审 P1-3）。
func TestSeventeenNineNotSwallowedByOtherRodBackfill(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}

	// 第二根竿：自己的主线 + 在途鱼。
	ctx := context.Background()
	rodB, err := f.srv.CreateItem(ctx, f.uid, "spin_10158_M100HH", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	lineB, err := f.srv.CreateItem(ctx, f.uid, "braid_40898", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	mountGearForTest(t, f.srv, f.sess, rodB.GUID, lineB.GUID)
	stB := f.srv.selectFishingRod(f.uid, rodB.GUID)
	stB.mu.Lock()
	stB.Pending = &RolledFish{FishGUID: newFishGUID(), Species: "n.pike", WeightG: 12000, Grade: 2}
	stB.CastActive, stB.Hooked, stB.Resolved = true, true, false
	stB.mu.Unlock()
	beforeB := f.itemLen(t, lineB.GUID)
	if beforeB <= 12 {
		t.Fatalf("第二根竿的主线长度不足: %d", beforeB)
	}

	// 状态标记按竿隔离：补判过的第一根竿不该替第二根竿挡刀。
	f.st.mu.Lock()
	guardHitsOther := rodBreakMatchesStateLocked(f.st, rodB.GUID)
	f.st.mu.Unlock()
	if guardHitsOther {
		t.Fatal("补判标记匹配到了另一根竿的 GUID")
	}

	tree := rigRequestTree(t, proto.Guid(rodB.GUID), proto.Guid(lineB.GUID), proto.U32(2), proto.Null())
	body := make([]byte, 0x43)
	binary.LittleEndian.PutUint32(body[0x3f:], math.Float32bits(12))
	got, ok := hDynamicRodBreak(&Ctx{Sess: f.sess, Main: 17, Sub: 9, CallID: 1, Tree: tree, Body: body,
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard()})
	if !ok || len(got) == 0 {
		t.Fatal("另一根竿的 17/9 应被正常处理")
	}
	if now := f.itemLen(t, lineB.GUID); now >= beforeB {
		t.Fatalf("另一根竿的合法 17/9 被补判标记吞了：%d -> %d", beforeB, now)
	}
}

// TestSeventeenNineAfterNewFishNotSwallowed 锁定评审 P2：补判标记只覆盖"本轮
// 已结束"。同一根竿已经挂上新鱼、但还没走到下一次抛竿重置账本时，新一尾的
// 合法 17/9 不能被上一尾的回声标记吞掉。
func TestSeventeenNineAfterNewFishNotSwallowed(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	before := f.itemLen(t, f.line)
	if before <= 12 {
		t.Fatalf("测试主线长度不足: %d", before)
	}
	// 同竿新咬钩：Pending 换了新鱼，账本尚未被 rollFightWearLedgerLocked 重置。
	f.st.mu.Lock()
	f.st.Pending = &RolledFish{FishGUID: newFishGUID(), Species: "n.pike", WeightG: 12000, Grade: 2}
	f.st.CastActive, f.st.Hooked, f.st.Resolved = true, true, false
	stale := f.st.reelWear.backfillDone
	f.st.mu.Unlock()
	if !stale {
		t.Fatal("用例前提不成立：补判标记应仍留在账本上")
	}

	body, ok := hDynamicRodBreak(f.breakCtx(t, f.line, 12))
	if !ok || len(body) == 0 {
		t.Fatal("新鱼期间的 17/9 应被处理")
	}
	if got := f.itemLen(t, f.line); got >= before {
		t.Fatalf("同竿新鱼的合法 17/9 被上一尾的标记吞了：%d -> %d", before, got)
	}
}

// TestBackfillBreaksLeaderWhenLeaderWeakest 覆盖默认夹具：碳线前导最弱时断前导，
// 主线原样保留。
func TestBackfillBreaksLeaderWhenLeaderWeakest(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	if f.part != "leader" {
		t.Fatalf("默认夹具的最弱件应为前导，实得 %s", f.part)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.assertWeakestBroken(t)
	if row, err := f.srv.DB.GetItemByGUID(context.Background(), f.line); err != nil || row == nil {
		t.Fatal("断前导不应删除主线")
	}
}

// TestBackfillBreaksRodWhenRodWeakest 覆盖轻竿：竿身 3.08kg 比锁轮承力 3.89kg 与
// 主线 6.8kg 都低，断的就该是竿，基准按硬件的 0.7 秒。
func TestBackfillBreaksRodWhenRodWeakest(t *testing.T) {
	t.Parallel()
	f := newBackfillFixtureWith(t, backfillGear{
		rod: "spin_10003_S60UL", reel: "spin_5820", line: "mono_15249",
	})
	if f.part != "rod" {
		t.Fatalf("轻竿夹具的最弱件应为竿，实得 %s", f.part)
	}
	if math.Abs(f.thresh-backfillBaseHard) > 1e-9 {
		t.Fatalf("竿的阈值应为 %.2f（满耐久），实得 %.3f", backfillBaseHard, f.thresh)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.assertWeakestBroken(t)
}

// TestBackfillLineBreakDoesNotUseCastDistance 锁定评审 P1：补判没有 17/9 的放线
// 米数，不能用 CastM（14/2 落点距离、整场恒定）顶替，否则锁轮硬顶也会扣掉整段
// 抛投距离，还让 line_break_loss_m 兜底永远不生效。
func TestBackfillLineBreakDoesNotUseCastDistance(t *testing.T) {
	t.Parallel()
	f := newBackfillFixtureWith(t, backfillGear{
		rod: "spin_10003_S60UL", reel: "spin_5820", line: "mono_15061",
	})
	if f.part != "line" {
		t.Fatalf("细线夹具的最弱件应为主线，实得 %s", f.part)
	}
	before := f.itemLen(t, f.line)
	const loss = 20
	if before <= loss+5 {
		t.Skipf("主线长度 %d 不够验证固定线损 %d", before, loss)
	}
	backfillTestTunables(f.srv, map[string]float64{
		"server_break_backfill": 1,
		"line_break_loss_m":     loss,
	})
	// CastM 给一个明显不同的值：任何按它扣线都会被断言抓到。
	f.st.mu.Lock()
	f.st.CastM = loss * 3
	f.st.mu.Unlock()
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	got := before - f.itemLen(t, f.line)
	if got != loss {
		t.Fatalf("补判断主线应扣 line_break_loss_m=%d，实扣 %d（CastM=%d 不应参与）", loss, got, loss*3)
	}
}

// TestBackfillBreaksLineWhenLineWeakest 覆盖细主线：0.7kg 比竿身弱，按尼龙基准
// 1.2 秒判定，断的是主线。
func TestBackfillBreaksLineWhenLineWeakest(t *testing.T) {
	t.Parallel()
	f := newBackfillFixtureWith(t, backfillGear{
		rod: "spin_10003_S60UL", reel: "spin_5820", line: "mono_15061",
	})
	if f.part != "line" {
		t.Fatalf("细线夹具的最弱件应为主线，实得 %s", f.part)
	}
	if math.Abs(f.thresh-backfillBaseNylon) > 1e-9 {
		t.Fatalf("尼龙主线的阈值应为 %.2f（满耐久），实得 %.3f", backfillBaseNylon, f.thresh)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.assertWeakestBroken(t)
}

// TestBackfillReelBreakKeepsFightAndContinues 覆盖断轮（KeepFight）这一态：
// 官方口径是鱼还咬着钩、搏鱼继续。补判不能把本尾封账，否则"轮坏+鱼在"之后
// 再也没有人判断件（评审 P2），积分也要清零，免得下一件立刻被断。
func TestBackfillReelBreakKeepsFightAndContinues(t *testing.T) {
	t.Parallel()
	f := newBackfillFixtureWith(t, backfillGear{
		rod: "spin_10158_M100HH", reel: "spin_5820", line: "braid_40898", lockedDrag: true,
	})
	if f.part != "reel" {
		t.Fatalf("锁轮夹具的最弱件应为渔轮，实得 %s", f.part)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	f.st.mu.Lock()
	hooked := f.st.Pending == f.fish && f.st.Hooked && f.st.CastActive && !f.st.Resolved
	claim, done, damage := f.st.reelWear.backfillClaim, f.st.reelWear.backfillDone, f.st.reelWear.overloadDamage
	f.st.mu.Unlock()
	if !hooked {
		t.Fatal("断轮后鱼应仍在钩上（KeepFight）")
	}
	if claim || done {
		t.Fatalf("断轮后本尾不应封账：claim=%v done=%v", claim, done)
	}
	if damage != 0 {
		t.Fatalf("断轮后超载积分应清零，实得 %.3f", damage)
	}
	if row, err := f.srv.DB.GetItemByGUID(context.Background(), f.st.GearGuid); err != nil || row == nil {
		t.Fatalf("断轮不应把竿从钓组上摘掉: %v", err)
	}
}
