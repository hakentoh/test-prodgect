package gameserver

import (
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

// Exercise the registered commands: 21/3 previews the selection; 21/4 pays.
func TestWorkshopPreviewThenConfirm(t *testing.T) {
	srv, db := newStaticRigTestServer(t)
	reel, _ := seedWornWorkshopReel(t, srv, db, .8, .2, .5, .35)
	ctx := t.Context()
	if _, err := db.EnsureProfile(ctx, 1000001); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(ctx, 1000001, 100000, 0, 0); err != nil {
		t.Fatal(err)
	}
	d := NewDispatch(srv)
	registerEconMarket(d)
	h := newMailTestSession(t, srv, 71, 1000001)
	const replacement = "tama_reel_oil"
	price, _ := testWorkshopRates(t, srv, reel.ItemID).base(replacement, 10)
	original, _ := snapshotPart(t, srv, snapshotFields(t, reel.FieldsJSON), reelPartCatOil)
	slotGUID := original.Fields[fieldIdxByCS(original.Class, csGUID)].Hex
	var preview *proto.Value
	for range 2 {
		c := &Ctx{Sess: h.sess, Main: 21, Sub: 3, Tree: snapshotWorkshopRequestPart(reel.GUID, 10, replacement, 0), Log: logging.Discard()}
		body, ok := d.lookup(21, 3)(c)
		if !ok {
			t.Fatal("preview failed")
		}
		var err error
		preview, _, err = proto.DecodeValue(body, 0, srv.Table())
		if err != nil {
			t.Fatal(err)
		}
		oil, def := snapshotPart(t, srv, preview.Fields, 10)
		if oil.Fields[fieldIdxByCS(oil.Class, csGUID)].Hex != slotGUID {
			t.Fatal("换油预览改变了槽位标识")
		}
		if def.ItemID != replacement {
			t.Fatal("preview does not show selected oil")
		}
		fresh := mustItem(t, db, reel.GUID)
		p, _ := db.GetProfile(ctx, 1000001)
		if fresh.FieldsJSON != reel.FieldsJSON || fresh.Durability != reel.Durability || p.Silver != 100000 || len(c.afterResponse) != 0 {
			t.Fatal("preview changed persisted equipment, wallet, or scheduled pushes")
		}
	}
	if err := db.AddPlaySecondsKV(ctx, h.sess.Userid, 8360); err != nil {
		t.Fatal(err)
	}
	h.sess.workshopClock.Store(&workshopClockAnchor{base: 2880, at: time.Now().Add(-100 * time.Second)})
	c := &Ctx{Sess: h.sess, Main: 21, Sub: 4, Tree: snapshotWorkshopRequestPart(reel.GUID, 10, replacement, uint64(price)), Log: logging.Discard()}
	body, ok := d.lookup(21, 4)(c)
	if !ok {
		t.Fatal("confirmation failed")
	}
	confirmed, _, err := proto.DecodeValue(body, 0, srv.Table())
	if err != nil {
		t.Fatal(err)
	}
	version := fieldIdxByCS(confirmed.Class, csCreated)
	checkWorkshopTimer(t, preview, 0)
	checkWorkshopTimer(t, confirmed, 120)
	idx := fieldIdxByCS(confirmed.Class, "bkmnbppciao")
	timer := confirmed.Fields[idx].Val
	if *timer.Fields[0].Str != "workshop_01" || timer.Fields[2].U32() != 2920 {
		t.Fatal("付款面板未使用当前工坊及档案到达后推进的游戏分钟")
	}
	if confirmed.Fields[version].U64() <= preview.Fields[version].U64() {
		t.Fatal("confirmation is not newer than preview")
	}
	fresh := mustItem(t, db, reel.GUID)
	_, def := snapshotPart(t, srv, confirmed.Fields, 10)
	if fresh.FieldsJSON != reel.FieldsJSON || def.ItemID == replacement {
		t.Fatal("付款时已经换油")
	}
	for _, fn := range c.afterResponse {
		fn()
	}
	profile := nextMailTestPush(t, h, 2, 1).ArgItem(0)
	pending := nextMailTestPush(t, h, 4, 22).ArgItem(0)
	checkWorkshopTimer(t, pending, 120)
	if base := profile.Fields[13].Val.Fields[0].U32(); base != 2880 || pending.Fields[idx].Val.Fields[2].U32() != base {
		t.Fatal("工坊列表未与 2/1 新档案时钟对齐")
	}
	if profile.Fields[7].U64() != uint64(100000-price) {
		t.Fatal("profile push contains stale balance")
	}
	nextMailTestPush(t, h, 24, 27)
	advanceWorkshopTest(t, c)
	done := nextMailTestPush(t, h, 4, 22).ArgItem(0)
	checkWorkshopTimer(t, done, 0)
	nextMailTestPush(t, h, 24, 27)
	_, def = snapshotPart(t, srv, done.Fields, 10)
	if def.ItemID != replacement || done.Fields[version].U64() <= confirmed.Fields[version].U64() {
		t.Fatal("完工后未推送更新的装备")
	}
	// Switching the same slot again reuses its GUID, so its version must advance.
	oldChild, _ := snapshotPart(t, srv, done.Fields, 10)
	c.Tree = snapshotWorkshopRequestPart(reel.GUID, 10, "blg_reel_oil", 0)
	c.afterResponse = nil
	body, ok = orderAndFinishWorkshop(t, c)
	if !ok {
		t.Fatal("second replacement failed")
	}
	second, _, err := proto.DecodeValue(body, 0, srv.Table())
	if err != nil {
		t.Fatal(err)
	}
	child, childDef := snapshotPart(t, srv, second.Fields, 10)
	if child.Fields[fieldIdxByCS(child.Class, csGUID)].Hex != slotGUID {
		t.Fatal("换油确认改变了槽位标识")
	}
	ci := fieldIdxByCS(child.Class, csCreated)
	if childDef.ItemID != "blg_reel_oil" || child.Fields[ci].U64() <= oldChild.Fields[ci].U64() {
		t.Fatal("second replacement did not refresh child model and version")
	}
}

func TestWorkshopTinyWearRepairAndQuote(t *testing.T) {
	srv, db := newStaticRigTestServer(t)
	reel, partID := seedWornWorkshopReel(t, srv, db, .99995, .2, .5, .35)
	ctx := t.Context()
	if _, err := db.EnsureProfile(ctx, 1000001); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(ctx, 1000001, 10000, 0, 0); err != nil {
		t.Fatal(err)
	}
	for _, part := range srv.repairPartsOf(ctx, reel) {
		if part.Cat != uint32(reelPartCatGear) {
			continue
		}
		jobs := srv.partAlternatives(ctx, reel.ItemID, part, testWorkshopRates(t, srv, reel.ItemID))
		for _, job := range jobs {
			if *job.Fields[0].Str == partID && job.Fields[2].Val.Fields[0].U64() != 100 {
				t.Error("same-model order quote must respect the client's one-silver minimum")
			}
		}
	}
	// Actual client 21/4 sends 100 even when the server quotes one cent.
	c := &Ctx{Sess: newProbeSess(srv), Main: 21, Sub: 4, Tree: snapshotWorkshopRequestPart(reel.GUID, uint32(reelPartCatGear), partID, 100), Log: logging.Discard()}
	if _, ok := orderAndFinishWorkshop(t, c); !ok {
		t.Fatal("tiny wear repair failed")
	}
	fresh := mustItem(t, db, reel.GUID)
	part, _ := snapshotPart(t, srv, snapshotFields(t, fresh.FieldsJSON), reelPartCatGear)
	if reelChildDurability(part) != 1 {
		t.Error("tiny wear was left unrepaired")
	}
	if part.Fields[fieldIdxByCS(part.Class, csCreated)].U64() == 0 {
		t.Error("repaired part version was not refreshed")
	}
	p, _ := db.GetProfile(ctx, 1000001)
	if p.Silver != 9900 {
		t.Errorf("balance=%d want 9900", p.Silver)
	}
	if _, ok := orderAndFinishWorkshop(t, c); !ok {
		t.Fatal("repeat failed")
	}
	p, _ = db.GetProfile(ctx, 1000001)
	if p.Silver != 9900 {
		t.Fatal("repeat charged again")
	}
}
