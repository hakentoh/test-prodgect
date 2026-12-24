package gameserver

import (
	"context"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// P2-1：断钩终止搏鱼后，多钩队列里尚未结算的额外鱼必须一并作废，
// 迟到的 14/12 f0=6 不能再认领 Extra 鱼、把 HookConfirmed 改成 true。
func TestGearBreakClearsExtraFishSoLateStateFrameIgnored(t *testing.T) {
	t.Parallel()
	srv, _ := newRigTestServer(t)
	sess := newProbeSess(srv)
	ctx := &Ctx{Sess: sess, Main: 17, Sub: 9, Log: logging.Discard()}

	extraFish := &RolledFish{FishGUID: "extra-fish-guid", HookGUID: "hook-extra"}
	st := &FishState{
		Pending:    &RolledFish{FishGUID: "main-fish-guid", HookGUID: "hook-main"},
		CastActive: true,
		Hooked:     true,
		Extra:      []*RolledFish{extraFish},
		HoldMulti:  true,
	}

	// 断钩（f0=1 停搏鱼）走非 KeepFight 分支：同一把锁内清 Pending/Extra/HoldMulti。
	srv.applyGearBreakState(ctx, st, &gearBreakOutcome{
		ComponentBroken: true, BreakPart: "component", StopFight: true,
	})
	if len(st.Extra) != 0 || st.HoldMulti {
		t.Fatalf("断钩应清空 Extra 并复位 HoldMulti: extra=%d hold=%v", len(st.Extra), st.HoldMulti)
	}

	// 迟到的 14/12 f0=6（额外鱼实体就位）：Extra 已清，不能认领这条鱼。
	rod := "866274d1e8efd085818fde88258efa5d"
	st.mu.Lock()
	st.GearGuid = rod
	st.mu.Unlock()
	frame := &Ctx{Sess: sess, Main: 14, Sub: 12, Tree: leftTree(rod, extraFish.FishGUID, 6),
		Log: logging.Discard()}
	if _, ok := hFishingLeft(frame); !ok {
		t.Fatal("14/12 f0=6 帧应被处理")
	}
	if extraFish.HookConfirmed {
		t.Fatal("断钩后迟到的 14/12 f0=6 不应把额外鱼 HookConfirmed 改成 true")
	}
}

// P2-2：补判先断钩、鱼已清、backfillDone=true 后，迟到的 17/9 是同一物理
// 事件的回声，必须带回补判时保存的 StopFight（f0=1），客户端才会停搏鱼。
func TestBackfillEchoCarriesStopFight(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	// 模拟补判断的是换装钩：f0 来源与真实断件 GUID 都由补判时保存。
	f.st.mu.Lock()
	f.st.reelWear.backfillDone = true
	f.st.reelWear.backfillStopFight = true
	f.st.reelWear.backfillBreakGUID = f.line
	f.st.mu.Unlock()

	// 客户端迟到的 17/9 故意报另一个部件：回声 f1 必须以补判记录为准。
	const reported = "99999999999999999999999999999999"
	body, ok := hDynamicRodBreak(f.breakCtx(t, reported, 12))
	if !ok || len(body) == 0 {
		t.Fatal("迟到的 17/9 应回成功信封")
	}
	obj, _, err := proto.DecodeValue(body, 0, f.sess.Table())
	if err != nil {
		t.Fatal(err)
	}
	if obj.FieldCount() == 0 || obj.Field(0).Num == nil || u64Of(obj.Field(0).Num) == 0 {
		t.Fatalf("补判断钩后的迟到 17/9 回包 f0 应为非0（停搏鱼），实得 %+v", obj.Field(0))
	}
	f1 := obj.Field(1)
	if got := f1.GuidHex(); got != f.line {
		t.Fatalf("回声 f1 应回补判记录的真实断件 %s，实得 %s（上报 %s）",
			shortGUID(f.line), shortGUID(got), shortGUID(reported))
	}
}

// P2-2 反例：补判断件本身不带 f0（如断竿）时，迟到 17/9 的回声仍保持 f0=0。
// 这里验证回声分支在 StopFight 与 LineBroken 都为 false 时不误置 1。
func TestBackfillEchoWithoutStopKeepsF0Zero(t *testing.T) {
	t.Parallel()
	f := newBackfillFixture(t)
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.st.mu.Lock()
	f.st.reelWear.backfillDone = true
	f.st.reelWear.backfillStopFight = false
	f.st.reelWear.backfillLineBroken = false // 断竿等本身不带 f0 的断件
	f.st.mu.Unlock()

	body, ok := hDynamicRodBreak(f.breakCtx(t, f.line, 12))
	if !ok || len(body) == 0 {
		t.Fatal("迟到的 17/9 应回成功信封")
	}
	obj, _, err := proto.DecodeValue(body, 0, f.sess.Table())
	if err != nil {
		t.Fatal(err)
	}
	if obj.FieldCount() > 0 && obj.Field(0).Num != nil && u64Of(obj.Field(0).Num) != 0 {
		t.Fatalf("无 StopFight / LineBroken 的回声帧 f0 应保持 0，实得 %d", u64Of(obj.Field(0).Num))
	}
}

// P2-2 续修：补判断主线时 f0=1 来自 LineBroken（StopFight=false）。
// 迟到的 17/9 必须把 LineBroken 一起回声，否则 f0 被打回 0。
func TestBackfillLineBreakEchoCarriesLineBrokenF0(t *testing.T) {
	t.Parallel()
	f := newBackfillFixtureWith(t, backfillGear{
		rod: "spin_10003_S60UL", reel: "spin_5820", line: "mono_15061",
	})
	if f.part != "line" {
		t.Fatalf("细线夹具的最弱件应为主线，实得 %s", f.part)
	}
	f.prime()
	f.forceDamage(f.thresh + 0.01)
	if !f.pendingCleared() {
		t.Fatal("补判未触发")
	}
	f.st.mu.Lock()
	stop, lineBroken, recorded := f.st.reelWear.backfillStopFight,
		f.st.reelWear.backfillLineBroken, f.st.reelWear.backfillBreakGUID
	f.st.mu.Unlock()
	if stop || !lineBroken {
		t.Fatalf("补判断线应 LineBroken=true / StopFight=false，实得 %v/%v", lineBroken, stop)
	}
	if recorded != f.line {
		t.Fatalf("补判记录 GUID=%s，期望主线 %s", shortGUID(recorded), shortGUID(f.line))
	}

	body, ok := hDynamicRodBreak(f.breakCtx(t, f.line, 12))
	if !ok || len(body) == 0 {
		t.Fatal("迟到的 17/9 应回成功信封")
	}
	obj, _, err := proto.DecodeValue(body, 0, f.sess.Table())
	if err != nil {
		t.Fatal(err)
	}
	if obj.FieldCount() == 0 || obj.Field(0).Num == nil || u64Of(obj.Field(0).Num) == 0 {
		t.Fatalf("补判断线后的迟到 17/9 回包 f0 应为非0，实得 %+v", obj.Field(0))
	}
	f1 := obj.Field(1)
	if got := f1.GuidHex(); got != f.line {
		t.Fatalf("回声 f1 应回补判主线 %s，实得 %s", shortGUID(f.line), shortGUID(got))
	}
}

// P2-3 续修：宿主拟饵 f0 里找不到断钩（陈旧投影/并发卸钩）时，早退路径
// 也必须把 bait_hook 从断钩 GUID 收敛回当前活动钩，不能留下幽灵映射。
func TestDetachBrokenLureHookSyncsMappingWhenHookMissingFromF0(t *testing.T) {
	t.Parallel()
	s, db := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	lure, err := s.CreateItem(ctx, uid, "topwater_1928", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	hooks := lureTestHooks(t, s, lure.GUID)
	if len(hooks) == 0 {
		t.Fatal("测试拟饵应有出厂钩")
	}
	active := hooks[0]
	const rodGUID = "00112233445566778899aabbccddeeff"
	const staleHook = "88888888888888888888888888888888"
	key := "bait_hook:" + lure.GUID
	if err := db.UpsertRodSetting(ctx, rodGUID, key, staleHook); err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.detachBrokenLureHookTx(ctx, tx, uid, lure.GUID, staleHook); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var mapped string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT value FROM rod_setting WHERE guid=? AND key=?`, rodGUID, key).Scan(&mapped); err != nil {
		t.Fatal(err)
	}
	if mapped != active {
		t.Fatalf("钩不在 f0 的早退路径也应同步 bait_hook 到活动钩 %s，实得 %s",
			shortGUID(active), shortGUID(mapped))
	}
}

// P2-3：断多钩拟饵的【活动钩】后，活动钩切到下一颗，竿侧 bait_hook 映射
// 也必须同步到新活动钩；只有断最后一钩时映射才消失。
func TestBreakingActiveSwappedHookUpdatesHostBaitMapping(t *testing.T) {
	t.Parallel()
	s, db := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rod, err := s.CreateItem(ctx, uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	rodGUID := rod.GUID
	if !s.rigSetType(ctx, uid, rodGUID, 55) {
		t.Fatal("rig 55 双拟饵钓组装配被拒")
	}
	_, lureA := baitTestMount(t, s, rodGUID, "topwater_1928", 1, 325)
	for _, g := range lureTestHooks(t, s, lureA) {
		s.lureHookRemove(ctx, uid, lureA, g, 0)
	}
	hookA1, _ := s.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	hookA2, _ := s.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	if res := s.lureHookMount(ctx, uid, lureA, hookA1.GUID, 0); res == nil || res.Rejected {
		t.Fatalf("装第一颗钩失败: %+v", res)
	}
	if res := s.lureHookMount(ctx, uid, lureA, hookA2.GUID, 1); res == nil || res.Rejected {
		t.Fatalf("装第二颗钩失败: %+v", res)
	}
	// 活动钩 = A1，竿侧映射指向 A1。
	if err := db.UpsertRodSetting(ctx, rodGUID, "bait_hook:"+lureA, hookA1.GUID); err != nil {
		t.Fatal(err)
	}

	// 断活动钩 A1。
	out, err := s.breakLineOrRod(ctx, uid, rodGUID, hookA1.GUID)
	if err != nil || out == nil || !out.ComponentBroken {
		t.Fatalf("断活动钩失败: out=%+v err=%v", out, err)
	}
	active := s.lureActiveHookGUID(ctx, lureA)
	if active != hookA2.GUID {
		t.Fatalf("断活动钩后活动钩应切到 A2(%s)，实得 %s", shortGUID(hookA2.GUID), shortGUID(active))
	}
	var mapped string
	_ = db.SQL.QueryRowContext(ctx, `SELECT value FROM rod_setting WHERE guid=? AND key=?`,
		rodGUID, "bait_hook:"+lureA).Scan(&mapped)
	if mapped != hookA2.GUID {
		t.Fatalf("断活动钩后 bait_hook 映射应同步到 A2(%s)，实得 %s", shortGUID(hookA2.GUID), shortGUID(mapped))
	}

	// 断最后一钩 A2：拟饵钩数组空，映射应消失。
	out2, err := s.breakLineOrRod(ctx, uid, rodGUID, hookA2.GUID)
	if err != nil {
		t.Fatal(err)
	}
	if out2.HostLureGUID == "" {
		t.Fatalf("断最后一钩未命中宿主拟饵复核（HostLureGUID 为空），映射不会被清理: out=%+v", out2)
	}
	// 注意先清零：Scan 遇到 ErrNoRows 不会改变量，残留的旧值会伪装成"映射还在"。
	mapped = ""
	_ = db.SQL.QueryRowContext(ctx, `SELECT value FROM rod_setting WHERE guid=? AND key=?`,
		rodGUID, "bait_hook:"+lureA).Scan(&mapped)
	if mapped != "" {
		t.Fatalf("断最后一钩后 bait_hook 映射应消失，实得 %s", shortGUID(mapped))
	}
}
