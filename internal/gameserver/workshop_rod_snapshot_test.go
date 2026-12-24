package gameserver

import (
	"math"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func TestWorkshopGuideRepairRestoresRodDurability(t *testing.T) {
	for _, tc := range []struct {
		name                             string
		stress, catches, instant, broken bool
	}{
		{name: "guides only", instant: true},
		{name: "stress with worn blank", stress: true},
		{name: "catch wear before and after stress", stress: true, catches: true, instant: true},
		{name: "broken rod", broken: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, db := newStaticRigTestServer(t)
			t.Cleanup(func() { _ = db.Close() })
			ctx := t.Context()
			rod, _ := seedWornWorkshopRod(t, srv, db, 1, 1)
			if _, err := db.EnsureProfile(ctx, rod.UID); err != nil {
				t.Fatal(err)
			}
			if err := db.UpdateBalance(ctx, rod.UID, 100000, 0, 0); err != nil {
				t.Fatal(err)
			}
			if tc.instant {
				if err := db.TunableSet(ctx, WorkshopInstantKey, "1", "test"); err != nil {
					t.Fatal(err)
				}
			}
			want := 1.0
			if tc.stress {
				if tc.catches {
					srv.wearRigForCatchPersisted(ctx, rod.GUID)
				}
				srv.applyRodStressWear(ctx, rod.UID, rod.GUID, reelPartCounts{StressSecs: 600})
				if tc.catches {
					srv.wearRigForCatchPersisted(ctx, rod.GUID)
					want = 1 - 2*0.0002
				}
			} else {
				fields := snapshotFields(t, rod.FieldsJSON)
				guide, _ := snapshotPart(t, srv, fields, reelPartCatGuides)
				setReelChildDurability(guide, .75)
				top := .75
				if tc.broken {
					top, want = 0, 0
				}
				setWireFloat(fields, rod.WireClass, fieldIdxByCS(rod.WireClass, csDurability), top)
				if err := db.UpdateItemFields(ctx, rod.GUID, snapshotJSON(t, fields), rod.Qty, top, rod.Workmanship, rod.RigGUID); err != nil {
					t.Fatal(err)
				}
			}
			before := mustItem(t, db, rod.GUID)
			fields := snapshotFields(t, before.FieldsJSON)
			guide, def := snapshotPart(t, srv, fields, reelPartCatGuides)
			blank, _ := snapshotPart(t, srv, fields, reelPartCatRodBlank)
			blankLife := reelChildDurability(blank)
			if tc.stress && !(reelChildDurability(guide) < blankLife && blankLife < 1) {
				t.Fatal("受力后应有导环和竿坯磨损，且导环磨损更大")
			}
			want = math.Min(want, blankLife)
			check := func(stage string, fields []proto.Field) {
				t.Helper()
				g, _ := snapshotPart(t, srv, fields, reelPartCatGuides)
				b, _ := snapshotPart(t, srv, fields, reelPartCatRodBlank)
				top := snapshotFloat(fields, rod.WireClass, csDurability)
				if reelChildDurability(g) != 1 || reelChildDurability(b) != blankLife || top != float64(float32(want)) {
					t.Errorf("%s 导环=%v 竿坯=%v 整竿=%v，期望 1 / %v / %v", stage, reelChildDurability(g), reelChildDurability(b), top, blankLife, want)
				}
			}
			c := &Ctx{Sess: newProbeSess(srv), Main: 21, Sub: 3, Log: logging.Discard(),
				Tree: snapshotWorkshopRequestPart(rod.GUID, 5, def.ItemID, 0)}
			body, ok := hWorkshopPreview(c)
			preview, _, err := proto.DecodeValue(body, 0, srv.Table())
			if !ok || err != nil {
				t.Fatalf("预览失败 %v", err)
			}
			check("预览", preview.Fields)
			if row := mustItem(t, db, rod.GUID); row.Durability != before.Durability || row.FieldsJSON != before.FieldsJSON {
				t.Fatal("预览修改了鱼竿")
			}
			c.Sub = 4
			body, ok = hWorkshopOrder(c)
			if !ok {
				t.Fatal("导环维修失败")
			}
			if tc.instant {
				reply, _, err := proto.DecodeValue(body, 0, srv.Table())
				if err != nil {
					t.Fatal(err)
				}
				check("秒修", reply.Fields)
			} else {
				if row := mustItem(t, db, rod.GUID); row.Durability != before.Durability {
					t.Fatal("计时工单提前恢复耐久")
				}
				advanceWorkshopTest(t, c)
			}
			fresh := mustItem(t, db, rod.GUID)
			if math.Abs(fresh.Durability-want) > 1e-8 {
				t.Errorf("完工耐久=%v，期望 %v", fresh.Durability, want)
			}
			check("落库", snapshotFields(t, fresh.FieldsJSON))
			tree, err := srv.ItemToTree(ctx, fresh)
			if err != nil {
				t.Fatal(err)
			}
			check("重载", tree.Fields)
		})
	}
}

func TestWorkshopGuideRepairRestoresRodWithoutBlankPart(t *testing.T) {
	srv, db := newStaticRigTestServer(t)
	t.Cleanup(func() { _ = db.Close() })
	ctx := t.Context()
	const uid = int64(1000001)
	rod, err := srv.CreateItem(ctx, uid, "pilkr_10209_88065", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(ctx, uid, 100000, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := db.TunableSet(ctx, WorkshopInstantKey, "1", "test"); err != nil {
		t.Fatal(err)
	}
	srv.applyRodStressWear(ctx, uid, rod.GUID, reelPartCounts{StressSecs: 600})
	before := mustItem(t, db, rod.GUID)
	fields := snapshotFields(t, before.FieldsJSON)
	guide, def := snapshotPart(t, srv, fields, reelPartCatGuides)
	if def == nil || reelChildDurability(guide) >= 1 || before.Durability >= 1 {
		t.Fatal("受力后应同时存在导环磨损和整竿损耗")
	}
	if _, _, _, ok := srv.selectedReelPart(ctx, fields, reelPartCatRodBlank); ok {
		t.Fatal("该用例鱼竿应只带导环、没有竿坯部件")
	}

	c := &Ctx{Sess: newProbeSess(srv), Main: 21, Sub: 4, Log: logging.Discard(),
		Tree: snapshotWorkshopRequestPart(rod.GUID, uint32(reelPartCatGuides), def.ItemID, 0)}
	if body, ok := hWorkshopOrder(c); !ok || len(body) == 0 {
		t.Fatal("导环维修失败")
	}
	fresh := mustItem(t, db, rod.GUID)
	if math.Abs(fresh.Durability-1) > 1e-8 {
		t.Fatalf("修复唯一磨损件导环后整竿耐久=%v，期望 1", fresh.Durability)
	}
}

func TestWorkshopRodReplacementSurvivesSnapshot(t *testing.T) {
	srv, db := newStaticRigTestServer(t)
	ctx := t.Context()
	rod, err := srv.CreateItem(ctx, 1000001, "carp_10140_13_4_50", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	// 竿身有磨损，新买的手柄仍应保持完整耐久。
	if err := db.UpdateItemFields(ctx, rod.GUID, rod.FieldsJSON, rod.Qty, .5, rod.Workmanship, rod.RigGUID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureProfile(ctx, 1000001); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(ctx, 1000001, 100000, 0, 0); err != nil {
		t.Fatal(err)
	}
	c := &Ctx{Sess: newProbeSess(srv), Main: 21, Sub: 3,
		Tree: snapshotWorkshopRequestPart(rod.GUID, 4, "hand_kgf_sage_pick", 0), Log: logging.Discard()}
	body, ok := orderAndFinishWorkshop(t, c)
	if !ok {
		t.Fatal("换手柄失败")
	}
	fresh := mustItem(t, db, rod.GUID)
	persisted := snapshotFields(t, fresh.FieldsJSON)
	installed := persisted[1].Val
	wantGUID := installed.Fields[fieldIdxByCS(installed.Class, csGUID)].Hex
	if got := srv.childSystemID(ctx, installed); got != "hand_kgf_sage_pick" {
		t.Fatalf("落库手柄=%s", got)
	}
	reply, _, err := proto.DecodeValue(body, 0, srv.Table())
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := srv.ItemToTree(ctx, fresh)
	if err != nil {
		t.Fatal(err)
	}
	for name, tree := range map[string]*proto.Value{"reply": reply, "reload": reloaded} {
		child := tree.Fields[1].Val
		if got := reelChildDurability(child); got != 1 {
			t.Fatalf("%s 新手柄耐久=%v，期望 1", name, got)
		}
		if got := srv.childSystemID(ctx, child); got != "hand_kgf_sage_pick" {
			t.Fatalf("%s 恢复了出厂手柄: %s", name, got)
		}
		if got := child.Fields[fieldIdxByCS(child.Class, csGUID)].Hex; got != wantGUID {
			t.Fatalf("%s 部件 GUID 与诊断不一致", name)
		}
		ci := fieldIdxByCS(child.Class, csCreated)
		if child.Fields[ci].U64() == 0 || child.Fields[ci].U64() != installed.Fields[ci].U64() {
			t.Fatalf("%s 手柄版本未保留", name)
		}
	}
	for name, rig := range map[string]*proto.Value{"persisted": persisted[5].Val, "reply": reply.Fields[5].Val, "reload": reloaded.Fields[5].Val} {
		count := 0
		for _, comp := range rigCompsOf(rig) {
			if comp.Category == 4 {
				count++
				if comp.GUID != wantGUID {
					t.Fatalf("%s 手柄索引仍指向旧件", name)
				}
			}
		}
		if count != 1 {
			t.Fatalf("%s 手柄索引数=%d", name, count)
		}
	}
}
