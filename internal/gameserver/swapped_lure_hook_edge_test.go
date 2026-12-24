package gameserver

import (
	"encoding/json"
	"testing"
)

// 换装钩断件归属判定的边界回归，对应 P1-1 / P2-1 / P2-2 / P2-3：
// 归属必须按钩自身 rig_guid 定位宿主、以竿 f5 全部 cat17 为真源，
// 且执行阶段在写事务内重读裁决，不能被过期投影/单一首个拟饵/事务前缓存误导。

// newDualLureRod 搭一根 rig 55 双拟饵竿，325/326 各一枚 spinnerbaits_1244，
// 分别换上独立钩，返回 rod / 两枚拟饵 GUID / 两枚钩 GUID。
func newDualLureRod(t *testing.T, s *Server) (string, string, string, string, string) {
	t.Helper()
	ctx := t.Context()
	const uid = int64(1000001)
	rod, err := s.CreateItem(ctx, uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(ctx, uid, rod.GUID, 55) {
		t.Fatal("rig 55 双拟饵钓组装配被拒")
	}
	_, lureA := baitTestMount(t, s, rod.GUID, "spinnerbaits_1244", 1, 325)
	_, lureB := baitTestMount(t, s, rod.GUID, "spinnerbaits_1244", 1, 326)
	hookA, err := s.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	hookB, err := s.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if res := s.lureHookMount(ctx, uid, lureA, hookA.GUID, 250); res == nil || res.Rejected {
		t.Fatalf("拟饵A换钩失败: %+v", res)
	}
	if res := s.lureHookMount(ctx, uid, lureB, hookB.GUID, 250); res == nil || res.Rejected {
		t.Fatalf("拟饵B换钩失败: %+v", res)
	}
	return rod.GUID, lureA, lureB, hookA.GUID, hookB.GUID
}

// P2-2：非首个拟饵（326 槽）上的换装钩也要能被断件归属校验通过。
func TestSwappedHookOnSecondLureIsAccepted(t *testing.T) {
	t.Parallel()
	s, _ := newRigTestServer(t)
	ctx := t.Context()
	const uid = int64(1000001)
	rodGUID, lureA, lureB, hookA, hookB := newDualLureRod(t, s)

	// 两枚拟饵都在竿 f5 的 cat17 里，断第二枚(B)的钩正是覆盖"非首个"。
	for _, tc := range []struct {
		name, lure, hook string
	}{
		{"first", lureA, hookA},
		{"second", lureB, hookB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.validateBreakReport(ctx, uid, rodGUID, tc.hook); err != nil {
				t.Fatalf("拟饵[%s]换装钩应通过归属校验: %v", tc.name, err)
			}
			out, err := s.breakLineOrRod(ctx, uid, rodGUID, tc.hook)
			if err != nil || out == nil || !out.ComponentBroken {
				t.Fatalf("拟饵[%s]换装钩断件失败: out=%+v err=%v", tc.name, out, err)
			}
			// 多拟饵钓组里无论断哪一枚拟饵上的钩，都必须发 f0=1 停搏鱼。
			if !out.StopFight {
				t.Fatalf("拟饵[%s]换装钩断后 StopFight 应为 true", tc.name)
			}
			obj, berr := buildGearBreakResult(out)
			if berr != nil {
				t.Fatalf("拟饵[%s]构造回包失败: %v", tc.name, berr)
			}
			f0field := obj.Field(0)
			if f0field.U32() == 0 {
				t.Fatalf("拟饵[%s]换装钩断后 11028 f0 应为非0", tc.name)
			}
		})
	}
}

// P2-1：55 号钓组不装直挂钩，325 装多钩拟饵、326 装单钩拟饵，各自换装钩。
// 断 325 的非活动换装钩后，两枚拟饵都必须仍挂竿上、各自活动钩完好、bait_hook
// 映射正确；RemovedGUIDs 只含断钩，不得含任何拟饵。
func TestBreakingSwappedHookKeepsAllLuresMounted(t *testing.T) {
	t.Parallel()
	s, db := newRigTestServer(t)
	ctx := t.Context()
	const uid = int64(1000001)
	rod, err := s.CreateItem(ctx, uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	rodGUID := rod.GUID
	if !s.rigSetType(ctx, uid, rodGUID, 55) {
		t.Fatal("rig 55 双拟饵钓组装配被拒")
	}
	// 325 用多钩拟饵（topwater_1928，2 槽），先卸空再装两颗独立钩。
	_, lureA := baitTestMount(t, s, rodGUID, "topwater_1928", 1, 325)
	_, lureB := baitTestMount(t, s, rodGUID, "spinnerbaits_1244", 1, 326)
	for _, g := range lureTestHooks(t, s, lureA) {
		if s.lureHookRemove(ctx, uid, lureA, g, 0) == nil {
			// 拆除成功即可，忽略返回值的具体语义
			_ = g
		}
	}
	hookA1, _ := s.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	hookA2, _ := s.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	hookB, _ := s.CreateItem(ctx, uid, "triple_20569", "backpack", 1)
	if res := s.lureHookMount(ctx, uid, lureA, hookA1.GUID, 0); res == nil || res.Rejected {
		t.Fatalf("拟饵A装第一颗钩失败: %+v", res)
	}
	if res := s.lureHookMount(ctx, uid, lureA, hookA2.GUID, 1); res == nil || res.Rejected {
		t.Fatalf("拟饵A装第二颗钩失败: %+v", res)
	}
	if res := s.lureHookMount(ctx, uid, lureB, hookB.GUID, 250); res == nil || res.Rejected {
		t.Fatalf("拟饵B换钩失败: %+v", res)
	}
	// 建立竿侧 bait_hook 映射（实际游戏中由补饵流程创建）：各拟饵 → 活动钩。
	if err := db.UpsertRodSetting(ctx, rodGUID, "bait_hook:"+lureA, hookA1.GUID); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRodSetting(ctx, rodGUID, "bait_hook:"+lureB, hookB.GUID); err != nil {
		t.Fatal(err)
	}
	// 活动钩默认第一颗（A1），断非活动钩 A2。
	out, err := s.breakLineOrRod(ctx, uid, rodGUID, hookA2.GUID)
	if err != nil || out == nil || !out.ComponentBroken {
		t.Fatalf("断换装钩失败: out=%+v err=%v", out, err)
	}
	for _, g := range out.RemovedGUIDs {
		if g == lureA || g == lureB {
			t.Fatalf("RemovedGUIDs 含被误摘的拟饵 %s: %v", g, out.RemovedGUIDs)
		}
	}
	// 两枚拟饵仍挂竿上，活动钩映射仍在（完好钩不能被清空）。
	for _, lure := range []string{lureA, lureB} {
		row := mustItem(t, db, lure)
		if row.Container != "rig" || row.RigGUID != rodGUID {
			t.Fatalf("拟饵 %s 被误摘回背包: container=%q rig=%q", lure, row.Container, row.RigGUID)
		}
		if active := s.lureActiveHookGUID(ctx, lure); active == "" {
			t.Fatalf("拟饵 %s 的活动钩映射丢失", lure)
		}
		var mapped string
		_ = db.SQL.QueryRowContext(ctx, `SELECT value FROM rod_setting WHERE guid=? AND key=?`,
			rodGUID, "bait_hook:"+lure).Scan(&mapped)
		if mapped == "" {
			t.Fatalf("拟饵 %s 的 bait_hook 记录消失", lure)
		}
	}
}

// P1-1：过期投影把宿主拟饵的 rig_component.rig_guid 改指 B 竿，但拟饵 item 行
// 与竿 f5 仍属 A。用 B 竿断钩必须被拒，不能删掉 A 上的钩。
func TestStaleProjectionCannotBreakHookOnWrongRod(t *testing.T) {
	t.Parallel()
	s, db := newRigTestServer(t)
	ctx := t.Context()
	const uid = int64(1000001)
	rodA, _, _, hookA, _ := newDualLureRod(t, s)
	rodBItem, err := s.CreateItem(ctx, uid, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	rodB := rodBItem.GUID
	// 模拟过期投影：把 A 的钓组组件投影改挂到 B（item 行的 RigGUID 仍指向 A）。
	if _, err := db.SQL.ExecContext(ctx, `UPDATE rig_component SET rig_guid=? WHERE rig_guid=?`, rodB, rodA); err != nil {
		t.Fatal(err)
	}
	if _, err := s.validateBreakReport(ctx, uid, rodB, hookA); err == nil {
		t.Fatal("过期投影不得让 B 竿通过 A 竿钩的归属校验")
	}
	if _, err := s.breakLineOrRod(ctx, uid, rodB, hookA); err == nil {
		t.Fatal("过期投影不得让 B 竿断掉 A 竿上的钩")
	}
	if row, _ := db.GetItemByGUID(ctx, hookA); row == nil {
		t.Fatal("跨竿误断删除了 A 竿上的钩实例")
	}
}

// P2-3：无关拟饵的钩位容量异常不得阻断直挂钩断件。直挂优先判定，
// 只有直挂未命中才复核拟饵子钩归属。
func TestBadLurePositionsDoNotBlockDirectHookBreak(t *testing.T) {
	t.Parallel()
	s, db := newRigTestServer(t)
	ctx := t.Context()
	const uid = int64(1000001)
	rodGUID, lureA, _, _, _ := newDualLureRod(t, s)
	direct := mountArmHook(t, s, rodGUID, 250)
	// 把拟饵A的钩位 KV 写成容量不符（[]），模拟无关拟饵投影数据坏掉。
	bad, _ := json.Marshal([]string{})
	if err := db.KVSet(ctx, lureHookPositionsKey+lureA, string(bad)); err != nil {
		t.Fatal(err)
	}
	out, err := s.breakLineOrRod(ctx, uid, rodGUID, direct)
	if err != nil || out == nil || !out.ComponentBroken {
		t.Fatalf("无关拟饵钩位异常不得阻断直挂钩断件: out=%+v err=%v", out, err)
	}
	if row, _ := db.GetItemByGUID(ctx, direct); row != nil {
		t.Fatal("直挂钩应被销毁")
	}
}
