package gameserver

import (
	"bytes"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

func workshopResultView(t *testing.T, s *Session, shop string, want int) *Ctx {
	t.Helper()
	c := &Ctx{Sess: s, Main: 21, Sub: 5, Tree: proto.Args524(proto.StrVal(shop)), Log: logging.Discard()}
	body, ok := hWorkshopRedeem(c)
	v, _, err := proto.DecodeValue(body, 0, s.Table())
	if !ok || err != nil || v.ArgCodeStr() != "145" || v.ArgCount() != want {
		t.Fatalf("21/5 期望 %d 个维修结果: %v, %v", want, v, err)
	}
	return c
}

func TestWorkshopResultsAfterReconnectAndReplay(t *testing.T) {
	c, row := timedOrderFixture(t)
	srv := c.Sess.Srv
	ctx := t.Context()
	c.Tree.Items[0] = proto.StrVal("workshop_02")
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("接单失败")
	}
	workshopResultView(t, c.Sess, "workshop_02", 0)
	advanceWorkshopTest(t, c)
	paid, _ := srv.DB.GetProfile(ctx, row.UID)
	fresh := mustItem(t, srv.DB, row.GUID)
	other := newProbeSess(srv)
	other.Userid++
	workshopResultView(t, other, "workshop_02", 0)
	workshopResultView(t, c.Sess, "workshop_01", 0)
	// 没有写出响应就离开，不清理待显示的结果。
	workshopResultView(t, c.Sess, "workshop_02", 1)

	h := newReceiptTestSession(t, srv, 71, "workshop-result")
	req, err := proto.EncodeValue(proto.Args524(proto.StrVal("workshop_02")), srv.Table())
	if err != nil {
		t.Fatal(err)
	}
	send := func(id uint32) []byte {
		h.send(21, 5, id, req, 0)
		return waitReceiptResponse(t, h).Body
	}
	body := send(42)
	list, _, err := proto.DecodeValue(body, 0, srv.Table())
	if err != nil || list.ArgCodeStr() != "145" || list.ArgCount() != 1 {
		t.Fatalf("重登缺失完工列表: %v %v", list, err)
	}
	result := list.ArgItem(0)
	if result.TypeID != 506 || result.Fields[1].U32() != 1 {
		t.Fatal("维修成功标志不正确")
	}
	item := result.Fields[0].Val
	checkWorkshopTimer(t, item, 0)
	if item.Fields[fieldIdxByCS(item.Class, csGUID)].GuidHex() != row.GUID {
		t.Fatal("完工结果不属于送修装备")
	}
	if !bytes.Equal(body, send(42)) {
		t.Fatal("重放同一请求未返回原结果")
	}
	list, _, err = proto.DecodeValue(send(43), 0, srv.Table())
	if err != nil || list.ArgCodeStr() != "145" || list.ArgCount() != 0 {
		t.Fatal("再次进店重复显示完工结果")
	}
	after, _ := srv.DB.GetProfile(ctx, row.UID)
	if paid.Silver != after.Silver || paid.Gold != after.Gold || mustItem(t, srv.DB, row.GUID).FieldsJSON != fresh.FieldsJSON {
		t.Fatal("查看结果不应改变装备或余额")
	}
}

func TestWorkshopResultAcknowledgesOnlyOldOrder(t *testing.T) {
	c, row := timedOrderFixture(t)
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("接单失败")
	}
	advanceWorkshopTest(t, c)
	first := workshopResultView(t, c.Sess, "workshop_01", 1)
	_, part := snapshotPart(t, c.Sess.Srv, snapshotFields(t, row.FieldsJSON), reelPartCatBearing)
	c.Tree = snapshotWorkshopRequestPart(row.GUID, uint32(reelPartCatBearing), part.ItemID, 0)
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("再次接单失败")
	}
	workshopResultView(t, c.Sess, "workshop_01", 0)
	advanceWorkshopTest(t, c)
	for _, fn := range first.afterResponse {
		fn()
	}
	workshopResultView(t, c.Sess, "workshop_01", 1)
}
