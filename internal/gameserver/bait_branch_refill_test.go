package gameserver

import (
	"fmt"
	"testing"
)

func TestBaitRefillPrefersFullBundle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind        string
		mount, size int64
	}{
		{"crn_cb_bfc", 2048, 4},
		{"bloodworm", 65536, 5},
		{"maggot", 131072, 10},
		{"maggot", 262144, 15},
	} {
		t.Run(fmt.Sprintf("%s-%d", tc.kind, tc.size), func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			rod := baitTestRod(t, s)
			if !s.rigSetType(ctx, 1000001, rod, 29) {
				t.Fatal("切换底蛆钓组失败")
			}
			mountHookForBaitTest(t, s, rod, 0)
			saveMountTypeForTest(t, s, rod, tc.mount)
			small, child := baitTestMount(t, s, rod, tc.kind, tc.size+1, 350)
			large, err := s.CreateItem(ctx, 1000001, tc.kind, "backpack", tc.size+2)
			if err != nil {
				t.Fatal(err)
			}
			s.mustSetStackCount(t, large, tc.size+2)
			if _, err := db.SQL.ExecContext(ctx, "UPDATE item SET created_ts=1 WHERE guid=?", small); err != nil {
				t.Fatal(err)
			}
			for i := range tc.size {
				if _, err := s.consumeBaitEvent(ctx, 1000001, rod, fmt.Sprintf("bite-%d", i), []string{child}, false); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
				t.Fatal(err)
			}
			guid, _ := s.biteBaitSnapshot(ctx, rod)
			if got := baitQuantity(mustItem(t, db, guid)); got != tc.size {
				t.Fatalf("有足量库存时应补挂 %d 份，得到 %d", tc.size, got)
			}
			if baitQuantity(mustItem(t, db, small)) != 1 || baitQuantity(mustItem(t, db, large.GUID)) != 2 {
				t.Fatal("只应从足量的库存堆中预留一组")
			}
		})
	}
}

func TestMarineBaitRefillKeepsBranch(t *testing.T) {
	t.Parallel()
	for _, rt := range []int64{55, 56, 57} {
		t.Run(rigNameForType(rt), func(t *testing.T) {
			s, db := newStaticRigTestServer(t)
			ctx := t.Context()
			rod := paternosterTestRod(t, s)
			if !s.rigSetType(ctx, 1000001, rod, rt) {
				t.Fatal("切换钓组失败")
			}
			base, n := int64(350), 2
			if rt == 57 {
				base, n = 300, 3
			}
			ids := []string{"fb_squid", "fb_bf_saida", "bait_dreissena"}
			hooks, baits := make([]string, n), make([]string, n)
			// 从末支线开始装，第一支线暂时留空。
			for i := n - 1; i >= 0; i-- {
				hooks[i] = mountArmHook(t, s, rod, 250+int64(i))
				_, baits[i] = baitTestMount(t, s, rod, ids[i], 4, base+int64(i))
				groups := s.baitedHookSets(ctx, rod)
				if len(groups) != n-i || groups[0].hookGUID != hooks[i] || len(groups[0].baitGUIDs) != 1 || groups[0].baitGUIDs[0] != baits[i] {
					t.Fatalf("支线 %d 钩饵对应错误：%+v", i, groups)
				}
			}
			for i := range n {
				before := baits[i]
				event := fmt.Sprintf("bite-%d", i)
				if _, err := s.consumeBaitEvent(ctx, 1000001, rod, event, []string{before}, false); err != nil {
					t.Fatal(err)
				}
				s = newFishingRecoveryServer(t, db)
				if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
					t.Fatal(err)
				}
				groups := s.baitedHookSets(ctx, rod)
				if len(groups) != n {
					t.Fatalf("支线 %d 未补齐：%+v", i, groups)
				}
				for j, group := range groups {
					if group.hookGUID != hooks[j] || len(group.baits) != 1 || group.baits[0] != ids[j] {
						t.Fatalf("支线 %d 补挂后错位：%+v", j, group)
					}
					guid := group.baitGUIDs[0]
					replaced := guid != baits[j]
					if replaced != (i == j) {
						t.Fatalf("消耗支线 %d，仅该支线应换饵，支线 %d 原饵 %s，现饵 %s", i, j, baits[j], guid)
					}
					baits[j] = guid
				}
			}
		})
	}
}

func TestPaternosterRebaitWaitsForMissingStock(t *testing.T) {
	t.Parallel()
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	rod := paternosterTestRod(t, s)
	for i := range int64(3) {
		mountArmHook(t, s, rod, 250+i)
	}
	_, first := baitTestMount(t, s, rod, "fb_squid", 1, 300)
	_, last := baitTestMount(t, s, rod, "fb_bf_saida", 4, 302)
	if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "first", []string{first}, false); err != nil {
		t.Fatal(err)
	}
	if change, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil || !change.unfilledHook {
		t.Fatalf("缺货时应保留第一支线的请求：%+v，%v", change, err)
	}
	// 其他支线装饵不能冲掉缺货位置的待补记录。
	_, middle := baitTestMount(t, s, rod, "bait_dreissena", 3, 301)
	stock, err := s.CreateItem(ctx, 1000001, "fb_squid", "backpack", 3)
	if err != nil {
		t.Fatal(err)
	}
	s.mustSetStackCount(t, stock, 3)
	s = newFishingRecoveryServer(t, db)
	if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
		t.Fatal(err)
	}
	comps := s.storedRigComponents(ctx, rod)
	refilled := comps[rigCompKey(catBait, 0)]
	if refilled.Extra != 300 || mustItem(t, db, refilled.GUID).ItemID != "fb_squid" ||
		comps[rigCompKey(catBait, 1)].GUID != middle || comps[rigCompKey(catBait, 2)].GUID != last {
		t.Fatalf("补货后没有恢复原支线：%+v", comps)
	}
}

func TestPaternosterRebaitDoesNotReplaceNewLure(t *testing.T) {
	t.Parallel()
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	rod := paternosterTestRod(t, s)
	mountArmHook(t, s, rod, 250)
	mountArmHook(t, s, rod, 251)
	source, bait := baitTestMount(t, s, rod, "fb_squid", 4, 301)
	if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "bite", []string{bait}, false); err != nil {
		t.Fatal(err)
	}
	lure := paternosterMountRet(t, s, rod, catLure, "shr_21108_1", 301)
	if _, err := s.reloadBaitForCast(ctx, 1000001, rod); err != nil {
		t.Fatal(err)
	}
	comps := s.storedRigComponents(ctx, rod)
	if _, c, ok := rigCompKeyForGUID(comps, lure); !ok || c.Extra != 301 || len(rigCompKeysOfCategory(comps, catBait)) != 0 {
		t.Fatalf("过期的补饵请求不应挤掉拟饵或补到其他支线：%+v", comps)
	}
	if got := baitQuantity(mustItem(t, db, source)); got != 3 {
		t.Fatalf("换拟饵后背包应剩 3 份，得到 %d", got)
	}
}

func TestMarineLureBranchFollowsSlotIndex(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		rig      int64
		hookBase int64
		lureBase int64
		count    int
	}{
		{55, 250, 325, 2},
		{56, 250, 325, 2},
		{57, 250, 300, 3},
	} {
		t.Run(rigNameForType(tc.rig), func(t *testing.T) {
			s, _ := newStaticRigTestServer(t)
			ctx := t.Context()
			rod, err := s.CreateItem(ctx, 1000001, "boatr_10222_SBH80_100", "backpack", 1)
			if err != nil {
				t.Fatal(err)
			}
			if !s.rigSetType(ctx, 1000001, rod.GUID, tc.rig) {
				t.Fatalf("切换钓组 %d 失败", tc.rig)
			}
			hooks := make(map[int64]string, tc.count)
			for i := 0; i < tc.count; i++ {
				extra := tc.hookBase + int64(i)
				hooks[extra] = mountArmHook(t, s, rod.GUID, extra)
			}
			lures := make(map[int64]string, tc.count)
			// 逆序安装，数组序号会与支线序号相反。
			for i := tc.count - 1; i >= 0; i-- {
				extra := tc.lureBase + int64(i)
				lures[extra] = paternosterMountRet(t, s, rod.GUID, catLure, "color_bead_009", extra)
				if active := s.lureActiveHookGUID(ctx, lures[extra]); active != "" {
					t.Fatalf("测试吸引成分不应自带钩，槽位 %d 得到 %s", extra, active)
				}
			}
			assignments, err := s.baitHookAssignments(ctx, rod.GUID, s.storedRigComponents(ctx, rod.GUID), false)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < tc.count; i++ {
				extra := tc.lureBase + int64(i)
				if got, want := assignments[lures[extra]], hooks[tc.hookBase+int64(i)]; got != want {
					t.Fatalf("拟饵槽 %d 绑定钩 %s，期望 %s；assignments=%v", extra, got, want, assignments)
				}
			}
		})
	}
}

func TestMarineEmbeddedLureHookWinsOverBranchOrdinal(t *testing.T) {
	t.Parallel()
	s, _ := newStaticRigTestServer(t)
	ctx := t.Context()
	rod, err := s.CreateItem(ctx, 1000001, "boatr_10222_SBH80_100", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !s.rigSetType(ctx, 1000001, rod.GUID, 55) {
		t.Fatal("切换双路由钓组失败")
	}
	external := []string{
		mountArmHook(t, s, rod.GUID, 250),
		mountArmHook(t, s, rod.GUID, 251),
	}
	lures := make(map[int64]string, 2)
	for _, extra := range []int64{326, 325} {
		lures[extra] = paternosterMountRet(t, s, rod.GUID, catLure, "spinnerbaits_1244", extra)
		if active := s.lureActiveHookGUID(ctx, lures[extra]); active == "" || active == external[0] || active == external[1] {
			t.Fatalf("槽位 %d 的拟饵需要独立出厂钩，得到 %s", extra, active)
		}
	}
	assignments, err := s.baitHookAssignments(ctx, rod.GUID, s.storedRigComponents(ctx, rod.GUID), false)
	if err != nil {
		t.Fatal(err)
	}
	for extra, lure := range lures {
		if got, want := assignments[lure], s.lureActiveHookGUID(ctx, lure); got != want {
			t.Fatalf("拟饵槽 %d 应保留出厂钩 %s，实际绑定 %s", extra, want, got)
		}
	}
}

func TestMarineBottomBaitAndLureShareBranch(t *testing.T) {
	t.Parallel()
	for _, rig := range []int64{55, 56} {
		t.Run(rigNameForType(rig), func(t *testing.T) {
			s, _ := newStaticRigTestServer(t)
			ctx := t.Context()
			rod, err := s.CreateItem(ctx, 1000001, "boatr_10222_SBH80_100", "backpack", 1)
			if err != nil {
				t.Fatal(err)
			}
			if !s.rigSetType(ctx, 1000001, rod.GUID, rig) {
				t.Fatalf("切换钓组 %d 失败", rig)
			}
			hooks := []string{
				mountArmHook(t, s, rod.GUID, 250),
				mountArmHook(t, s, rod.GUID, 251),
			}
			_, secondBait := baitTestMount(t, s, rod.GUID, "fb_squid", 4, 351)
			secondLure := paternosterMountRet(t, s, rod.GUID, catLure, "color_bead_009", 326)
			assignments, err := s.baitHookAssignments(ctx, rod.GUID, s.storedRigComponents(ctx, rod.GUID), false)
			if err != nil {
				t.Fatal(err)
			}
			if assignments[secondBait] != hooks[1] || assignments[secondLure] != hooks[1] {
				t.Fatalf("第二支线饵/拟饵应共同绑定 %s，assignments=%v", hooks[1], assignments)
			}
		})
	}
}

func TestPaternosterHookSlotGummiUsesEmbeddedHook(t *testing.T) {
	t.Parallel()
	s, _ := newStaticRigTestServer(t)
	ctx := t.Context()
	rod := paternosterTestRod(t, s)
	mountArmHook(t, s, rod, 250)
	mountArmHook(t, s, rod, 252)
	gummi := paternosterMountRet(t, s, rod, catLure, "gmh_20952_1", 251)
	active := s.lureActiveHookGUID(ctx, gummi)
	if active == "" {
		t.Fatal("Gummi 没有有效的自带钩")
	}
	assignments, err := s.baitHookAssignments(ctx, rod, s.storedRigComponents(ctx, rod), false)
	if err != nil {
		t.Fatal(err)
	}
	if got := assignments[gummi]; got != active {
		t.Fatalf("钩位 251 的 Gummi 绑定 %s，期望自带有效钩 %s", got, active)
	}
}
