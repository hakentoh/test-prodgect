package gameserver

import (
	"context"
	"strings"
	"testing"

	"rf4server/internal/proto"
)

// 换装到拟饵子钩位上的独立钩（cat12，有独立 item 行）断件上报必须能通过
// 竿归属校验。它的 rig_guid 指向宿主拟饵而不是竿，竿的 f5 快照和
// rig_component 表都没有这条 cat12 记录，所以 breakReportMounted 的直挂
// 校验三处都会落空；修复后由整棵竿树深扫确认钩 GUID 确实在钓组里。
//
// 这是 “换钩后满红持续不炸” 的回归：客户端反复发 17/9，服务端若把上报
// 判成“断件不在该钓组中”丢弃，钩就永远不断。
func TestSwappedLureHookBreakIsAccepted(t *testing.T) {
	t.Parallel()
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rod, err := srv.CreateItem(ctx, uid, "spin_10001_S60MH", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	// 拟饵挂到竿上（cat17，rig_guid=rod，直挂校验能过）。
	baitTestMount(t, srv, rod.GUID, "spinnerbaits_1244", 1, 300)
	lureGUID := srv.mountedLureGUID(ctx, rod.GUID)
	if lureGUID == "" {
		t.Fatal("拟饵未挂到竿上")
	}

	// 独立钩换装到拟饵子钩位：钩 item 行 rig_guid 指向拟饵，不在竿快照里。
	hook, err := srv.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if res := srv.lureHookMount(ctx, uid, lureGUID, hook.GUID, 250); res == nil || res.Rejected {
		t.Fatalf("拟饵换钩失败: %+v", res)
	}

	// 前置条件：钩确实是独立 item 行（cat12），且直挂校验落空——否则本用例
	// 没有覆盖到目标 bug。
	hookRow, err := srv.DB.GetItemByGUID(ctx, hook.GUID)
	if err != nil || hookRow == nil {
		t.Fatalf("钩实例不存在: %v", err)
	}
	if hookRow.RigGUID != lureGUID {
		t.Fatalf("钩 rig_guid=%q，期望指向拟饵 %q", hookRow.RigGUID, lureGUID)
	}
	directlyMounted, err := breakReportMounted(ctx, srv.DB.SQL,
		mustItem(t, srv.DB, rod.GUID), nil, hookRow, catHook)
	if err != nil {
		t.Fatal(err)
	}
	if directlyMounted {
		t.Fatal("前置条件不成立：直挂校验竟然通过了，未覆盖换装钩路径")
	}

	report, err := srv.validateBreakReport(ctx, uid, rod.GUID, hook.GUID)
	if err != nil {
		t.Fatalf("换装钩应通过断件归属校验: %v", err)
	}
	if report.category != catHook {
		t.Fatalf("换装钩应按 cat12 断件裁决: %+v", report)
	}
	if report.embedded {
		t.Fatalf("独立钩有 item 行，不应标记 embedded: %+v", report)
	}

	// 断件真正落地：钩实例被销毁，拟饵与竿不受影响。
	outcome, err := srv.breakLineOrRod(ctx, uid, rod.GUID, hook.GUID)
	if err != nil {
		t.Fatalf("换装钩断件处理失败: %v", err)
	}
	if outcome == nil || !outcome.ComponentBroken || outcome.BreakPart != "component" {
		t.Fatalf("换装钩应断开终端件: %+v", outcome)
	}
	if row, _ := srv.DB.GetItemByGUID(ctx, hook.GUID); row != nil {
		t.Fatal("换装钩断裂后钩实例仍存在")
	}
	lureAfter := mustItem(t, db, lureGUID)
	if lureAfter.Container != "rig" || lureAfter.RigGUID != rod.GUID {
		t.Fatalf("断换装钩不应把宿主拟饵摘回背包: container=%q rig_guid=%q", lureAfter.Container, lureAfter.RigGUID)
	}
	if row, _ := srv.DB.GetItemByGUID(ctx, rod.GUID); row == nil || row.Durability <= 0 {
		t.Fatalf("断换装钩不应损坏鱼竿: %+v", row)
	}
	// 宿主拟饵仍在竿 f5 的 catLure 组件里；RemovedGUIDs 只含断钩本身。
	if _, hasLure := rigCompsOf(rigStoredF5(t, mustItem(t, db, rod.GUID)))[catLure]; !hasLure || rigCompsOf(rigStoredF5(t, mustItem(t, db, rod.GUID)))[catLure].GUID != lureGUID {
		t.Fatalf("断换装钩后竿 f5 的 cat17 拟饵组件丢失: %+v", rigCompsOf(rigStoredF5(t, mustItem(t, db, rod.GUID))))
	}
	if len(outcome.RemovedGUIDs) != 1 || outcome.RemovedGUIDs[0] != hook.GUID {
		t.Fatalf("RemovedGUIDs 应只含断钩 GUID，实得 %v（宿主拟饵被误摘）", outcome.RemovedGUIDs)
	}

	// 幽灵钩回归：断钩后任何重新 ItemToTree(lure) 的场景（重登/4/5/14/2）
	// 都不能把已删钩重新投影出来，lureActiveHookGUID 也不得指向它。
	lureRow := mustItem(t, db, lureGUID)
	tree, err := srv.ItemToTree(ctx, lureRow)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range deepGUIDs(tree) {
		if g == hook.GUID {
			t.Fatal("断钩后重扫拟饵树仍投影出已删钩 GUID（幽灵钩）")
		}
	}
	if active := srv.lureActiveHookGUID(ctx, lureGUID); active == hook.GUID {
		t.Fatalf("lureActiveHookGUID 仍指向已删钩: %q", active)
	}
	// 钩位 KV 不再残留该钩 GUID。
	raw, _, _ := db.KVGet(ctx, lureHookPositionsKey+lureGUID)
	if raw != "" && strings.Contains(raw, hook.GUID) {
		t.Fatalf("lure_hook_positions KV 仍残留已删钩 GUID: %s", raw)
	}

	// 回包树同步回归：断换装钩时竿树内容不变（钩在拟饵 f0 里，不在竿 f5），
	// 必须把宿主拟饵的新树带进 11028/4-22，客户端才会结束本地搏鱼状态。
	// 少了这一步的现象是：钩已断但仍能拉鱼、拉上来鱼消失、钓组页要换饵才刷新。
	if outcome.HostLureGUID != lureGUID {
		t.Fatalf("HostLureGUID=%q，期望宿主拟饵 %q", outcome.HostLureGUID, lureGUID)
	}
	var lureTreeInOutcome *proto.Value
	for _, t := range outcome.UpdatedTrees {
		if treeRootGUID(t) == lureGUID {
			lureTreeInOutcome = t
			break
		}
	}
	if lureTreeInOutcome == nil {
		t.Fatalf("UpdatedTrees 未带宿主拟饵新树，客户端会以为钩还在: roots=%v",
			func() []string {
				var rs []string
				for _, t := range outcome.UpdatedTrees {
					rs = append(rs, treeRootGUID(t))
				}
				return rs
			}())
	}
	for _, g := range deepGUIDs(lureTreeInOutcome) {
		if g == hook.GUID {
			t.Fatal("回包里的宿主拟饵树仍投影出已断钩 GUID")
		}
	}

	// 停搏鱼信号：单钩钓组断掉唯一钩后必须置位，客户端才会复位渔具停搏鱼。
	// 断后无剩余钩 → StopFight=true → 11028 f0=1。
	if !outcome.StopFight {
		t.Fatal("断掉唯一换装钩后 StopFight 应为 true（否则客户端搏鱼停不下来）")
	}
	obj, berr := buildGearBreakResult(outcome)
	if berr != nil {
		t.Fatal(berr)
	}
	f0field := obj.Field(0)
	if f0field.U32() == 0 {
		t.Fatalf("11028 f0 应为非0（停搏鱼），实得 %+v", f0field)
	}
}
