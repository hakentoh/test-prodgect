package gameserver

import (
	"fmt"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestRodSwapRefreshesReturnedStack(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	for _, tc := range []struct {
		old, next            string
		slot, stock, mounted int64
	}{
		{"crn_cb_bfc", "worm_01", 350, 288, 2},
		{"dip_op_s", "dip_op_c", 450, 288, 1},
		{"crn_cb_bfc", "crn_cb_bfc", 350, 288, 1},
		{"crn_cb_bfc", "crn_cb_bfc", 350, 2, 1},
		{"dip_op_s", "dip_op_s", 450, 2, 1},
		{"crn_cb_bfc", "crn_cb_bfc", 350, 3, 2},
		{"crn_cb_bfc", "crn_cb_bfc", 350, 4, 2},
	} {
		t.Run(fmt.Sprintf("%s-%s-%d", tc.old, tc.next, tc.stock), func(t *testing.T) {
			rod := baitTestRod(t, s)
			if tc.mounted == 2 {
				if !s.rigSetType(ctx, 1000001, rod, 26) {
					t.Fatal("切换浮饵钓组失败")
				}
				saveMountTypeForTest(t, s, rod, 1024) // 双颗人造玉米
			}
			mountHookForBaitTest(t, s, rod, 0)
			src, child := baitTestMount(t, s, rod, tc.old, tc.stock, tc.slot)
			if tc.mounted == 2 {
				if mounted, err := db.GetItemByGUID(ctx, child); err != nil || mounted == nil || mounted.Qty != 2 {
					t.Fatal("应拆出两颗人造玉米")
				}
			}
			next := src
			want := tc.stock
			if tc.old != tc.next {
				item, err := s.CreateItem(ctx, 1000001, tc.next, "backpack", 100)
				if err != nil {
					t.Fatal(err)
				}
				s.mustSetStackCount(t, item, 100)
				next = item.GUID
			} else {
				want -= tc.mounted
			}
			sess, gc := newTunnelProbe(t, s)
			sess.Userid = 1000001
			req := proto.Args524(proto.U32(0), proto.Guid(rod), proto.U32(0), proto.Guid(next), proto.U32(uint32(tc.slot)))
			c := &Ctx{Sess: sess, Main: 17, Sub: 2, Tree: rigRequestTree(t, req), ExpectResponse: true, Log: logging.Discard()}
			body, ok := hRodSetComp(c)
			if !ok {
				t.Fatal("换饵失败")
			}
			snap, _, err := proto.DecodeValue(body, 0, s.Table())
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, tree := range snap.Fields[1].Val.Items {
				if treeRootGUID(tree) == src {
					count++
					if tree.Fields[fieldIdxByCS(tree.Class, csParent)].Hex != "" {
						t.Fatal("快照中的来源堆仍指向竿")
					}
					if qty := int64(u64Of(tree.Fields[stackQtyFieldIdx(tree.Class)].Num)); qty != want {
						t.Fatalf("换饵快照数量 = %d，期望 %d", qty, want)
					}
				}
			}
			if count != 1 {
				t.Fatalf("换饵快照中来源堆出现 %d 次", count)
			}
			row, err := db.GetItemByGUID(ctx, src)
			if err != nil || row == nil || row.Qty != want || row.Container != "backpack" || row.RigGUID != "" || rigStoredGUID(t, row, csParent) != "" {
				t.Fatalf("来源堆应剩 %d，实得 %+v，err=%v", want, row, err)
			}
			if old, _ := db.GetItemByGUID(ctx, child); old != nil {
				t.Fatal("旧挂载仍存在")
			}
			if next == src {
				added, removed := snap.Fields[0].Val.Items, snap.Fields[2].Val.Items
				if len(added) != 1 || len(removed) != 1 || removed[0].Hex != child {
					t.Fatal("重挂应只新增一个子实例并移除旧子实例")
				}
				tree := added[0]
				guid := treeRootGUID(tree)
				if guid == src || guid == child || tree.Fields[fieldIdxByCS(tree.Class, csParent)].Hex != rod ||
					tree.Fields[fieldIdxByCS(tree.Class, csSplitSource)].Hex != src ||
					int64(u64Of(tree.Fields[stackQtyFieldIdx(tree.Class)].Num)) != tc.mounted {
					t.Fatal("新挂载快照的 GUID、归属或数量错误")
				}
				mounted, err := db.GetItemByGUID(ctx, guid)
				if err != nil || mounted == nil || mounted.Container != "rig" || mounted.RigGUID != rod ||
					mounted.Qty != tc.mounted || splitSourceGUID(mounted) != src {
					t.Fatalf("新挂载归属或数量错误，got=%+v err=%v", mounted, err)
				}
				if _, _, ok := rigCompKeyForGUID(s.storedRigComponents(ctx, rod), guid); !ok {
					t.Fatal("竿实例 f5 缺少新挂载")
				}
				if len(c.afterResponse) != 1 {
					t.Fatalf("同堆重挂应只刷新一次，实际 %d 次", len(c.afterResponse))
				}
			}
			seen := false
			for _, send := range c.afterResponse {
				send()
				remove := awaitPushEnvelope(t, gc)
				add := awaitPushEnvelope(t, gc)
				if remove.Main != 4 || remove.Sub != 21 || add.Main != 4 || add.Sub != 22 {
					t.Fatal("预期 4/21、4/22 刷新来源堆")
				}
				trees, _, err := proto.DecodeValue(add.Body, 0, s.Table())
				if err != nil {
					t.Fatal(err)
				}
				if next == src {
					drop, _, err := proto.DecodeValue(remove.Body, 0, s.Table())
					if err != nil || len(drop.Items) != 1 || len(drop.Items[0].Items) != 1 || drop.Items[0].Items[0].Hex != src ||
						len(trees.Items) != 1 || treeRootGUID(trees.Items[0]) != src {
						t.Fatal("4/21、4/22 应仅刷新背包来源堆")
					}
				}
				for _, tree := range trees.Items {
					if treeRootGUID(tree) != src {
						continue
					}
					qty := int64(u64Of(tree.Fields[stackQtyFieldIdx(tree.Class)].Num))
					if seen || qty != want || tree.Fields[fieldIdxByCS(tree.Class, csParent)].Hex != "" {
						t.Fatalf("来源堆重复刷新或数量错误，got=%d want=%d", qty, want)
					}
					seen = true
				}
			}
			if !seen {
				t.Fatal("未刷新旧饵来源堆")
			}
		})
	}
}

// 重发已挂载的子实例 GUID 时，不应再从它拆出一份新的挂载。
func TestRodSwapKeepsMountedChildOnRetry(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	rod := baitTestRod(t, s)
	if !s.rigSetType(ctx, 1000001, rod, 26) {
		t.Fatal("切换浮饵钓组失败")
	}
	saveMountTypeForTest(t, s, rod, 1024)
	mountHookForBaitTest(t, s, rod, 0)
	src, child := baitTestMount(t, s, rod, "crn_cb_bfc", 3, 350)
	res := s.rigSetComponent(ctx, 1000001, rod, 0, child, 350, rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true})
	if res.Rejected || res.MountedGUID != child || res.SourceGUID != "" || len(res.RemovedGUIDs) != 0 {
		t.Fatal("重发已挂载的 GUID 不应拆分或移除物品")
	}
	mounted, err := db.GetItemByGUID(ctx, child)
	if err != nil || mounted == nil || mounted.Qty != 2 || mounted.RigGUID != rod || splitSourceGUID(mounted) != src {
		t.Fatalf("重发后双颗玉米挂载异常，got=%+v err=%v", mounted, err)
	}
}
