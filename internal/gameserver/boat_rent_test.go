package gameserver

import (
	"context"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// 船票租期只能取票定义里的 gloegohmand：运行参数 boat_rent_minutes 一旦覆盖，
// 时效对象的 f3 就与物品定义不一致，客户端 BoatWatchDog 判定激活失败并以约
// 16ms 间隔重发 3/7（买完票按 E 上船黑屏）。
func TestStartTicketRentIgnoresRentMinutesTunable(t *testing.T) {
	srv, sess, ctx := newMiscProbe(t)
	if err := srv.DB.TunableSet(context.Background(), "boat_rent_minutes", "14400", "test"); err != nil {
		t.Fatal(err)
	}
	mctx := miscCtx(sess, 3, 7, nil)
	it, err := srv.CreateItem(ctx, 1000001, "ticket_boat_komar_24", "backpack", 1)
	if err != nil || it == nil {
		t.Fatalf("创建船票失败: %v", err)
	}
	def, err := srv.DB.GetItemDef(ctx, it.NumericID)
	if err != nil || def == nil {
		t.Fatalf("读取船票定义失败: %v", err)
	}
	want, ok := defAttrU64(def, boatTicketDurationAttr)
	if !ok || want == 0 {
		t.Fatal("船票定义缺少租期属性")
	}
	if !srv.startTicketRent(mctx, it, def) {
		t.Fatal("3/7 租用状态未写入")
	}
	row, err := srv.DB.GetItemByGUID(ctx, it.GUID)
	if err != nil || row == nil {
		t.Fatalf("回读船票失败: %v", err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	ri := fieldIdxByCS(row.WireClass, "bkmnbppciao")
	if ri < 0 || ri >= len(fields) || fields[ri].Val == nil || fields[ri].Val.Kind != proto.KindObj || len(fields[ri].Val.Fields) < 4 {
		t.Fatalf("船票缺少时效对象: %#v", fields)
	}
	if got := u64Of(fields[ri].Val.Fields[3].Num); got != want {
		t.Fatalf("时效对象时长=%d，期望使用定义值 %d（boat_rent_minutes 不应生效）", got, want)
	}
}

// 第一张船票的回调结束前，后续候选可能已被移动或转交。不能按旧快照继续操作。
func TestBackpackTicketRechecksOwnershipAndContainer(t *testing.T) {
	srv, db := newRigTestServer(t)
	sess, _ := newTunnelProbe(t, srv)
	ctx := t.Context()
	const class = "bplepbfgpmk"
	rent := wiregen.MustMakeObj("lcjcffibmbi", map[int]*proto.Value{2: proto.U32(1), 3: proto.U32(1440)})
	ticket := wiregen.MustMakeObj(class, map[int]*proto.Value{
		fieldIdxByCS(class, "knpoijanngk"): proto.U32(1),
		fieldIdxByCS(class, "bkmnbppciao"): rent,
	})
	fj, err := FieldsToJSON(ticket.Fields)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for slot := range 4 {
		row := &store.Item{GUID: NewItemGUID(), UID: sess.Userid, WireClass: class, TypeID: boatTicketTypeID, Container: "backpack", Slot: int64(slot), Qty: 1, FieldsJSON: fj}
		if err := db.InsertItem(ctx, row); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, row.GUID)
	}
	var visited []string
	sess.forEachBackpackTicket(1, func(c context.Context, ticket rentalTicket) {
		visited = append(visited, ticket.guid)
		if ticket.guid == ids[0] {
			if _, err := db.SQL.ExecContext(c, "UPDATE item SET container='house' WHERE guid=?", ids[1]); err != nil {
				t.Fatal(err)
			}
			if _, err := db.SQL.ExecContext(c, "UPDATE item SET uid=uid+1 WHERE guid=?", ids[2]); err != nil {
				t.Fatal(err)
			}
		}
	})
	if len(visited) != 2 || visited[0] != ids[0] || visited[1] != ids[3] {
		t.Fatalf("访问了已转移的票或漏掉有效票: %v", visited)
	}
}

// 同一背包依次经历验票清理、剩余时间刷新、到期取消和再次验票。
func TestBackpackRentalTickets(t *testing.T) {
	srv, db := newRigTestServer(t)
	sess, peer := newTunnelProbe(t, srv)
	ctx := t.Context()
	const class = "bplepbfgpmk"
	ki := fieldIdxByCS(class, "knpoijanngk")
	ai := fieldIdxByCS(class, "oieepfcgjgn")
	ri := fieldIdxByCS(class, "bkmnbppciao")
	now := uint32(time.Now().Unix() / 60)
	rent := func(dur uint32) *proto.Value {
		return wiregen.MustMakeObj("lcjcffibmbi", map[int]*proto.Value{
			2: proto.U32(now - 2), 3: proto.U32(dur),
		})
	}
	var slot int64
	add := func(typeID int64, usage uint32, period *proto.Value) *store.Item {
		t.Helper()
		slot++
		row := &store.Item{GUID: NewItemGUID(), UID: sess.Userid, WireClass: class,
			TypeID: typeID, Container: "backpack", Slot: slot, Qty: 1}
		obj := wiregen.MustMakeObj(class, map[int]*proto.Value{
			ki: proto.U32(usage), ai: proto.U32(123), ri: period,
			fieldIdxByCS(class, csGUID): proto.Guid(row.GUID),
		})
		fj, err := FieldsToJSON(obj.Fields)
		if err != nil {
			t.Fatal(err)
		}
		row.FieldsJSON = fj
		if err := db.InsertItem(ctx, row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	// 25 游戏分钟向上取整为 2 现实分钟，恰好到期。
	used := add(boatTicketTypeID, 0, rent(25))
	live := add(boatTicketTypeID, 1, rent(1440))
	idle := add(boatTicketTypeID, 0, rent(1440))
	short := rent(25)
	short.Fields = short.Fields[:3]
	broken := add(boatTicketTypeID, 1, short)
	missing := add(boatTicketTypeID, 0, nil)
	other := add(boatTicketTypeID+1, 1, rent(25))
	expired := add(boatTicketTypeID, 1, rent(25))

	// 整批船票共用一次查询预算，回调全部完成后立即释放。
	var batch context.Context
	var visited int
	sess.forEachBackpackTicket(1, func(c context.Context, _ rentalTicket) {
		if c.Err() != nil || (batch != nil && c != batch) {
			t.Fatal("同一批船票必须共享有效的上下文")
		}
		batch = c
		visited++
	})
	if visited != 2 || batch.Err() != context.Canceled {
		t.Fatalf("船票遍历结束后应取消上下文，实际访问 %d 张", visited)
	}

	checkBag := func(want ...*store.Item) {
		t.Helper()
		got, err := db.ListItemsByContainer(ctx, sess.Userid, "backpack")
		if err != nil || len(got) != len(want) {
			t.Fatalf("背包有 %d 件，期望 %d 件: %v", len(got), len(want), err)
		}
		for i, row := range got {
			if *row != *want[i] {
				t.Fatalf("背包第 %d 件不符: got %+v, want %+v", i, row, want[i])
			}
		}
	}
	checkPush := func(sub uint8, row *store.Item, anchor uint64) {
		t.Helper()
		env := awaitPushEnvelope(t, peer)
		body, _, err := proto.DecodeValue(env.Body, 0, srv.Table())
		if err != nil {
			t.Fatal(err)
		}
		guids := deepGUIDs(body)
		if env.Main != 4 || env.Sub != sub || len(guids) != 1 || guids[0] != row.GUID {
			t.Fatalf("收到 %d/%d %v，期望 4/%d 推送 %s", env.Main, env.Sub, guids, sub, row.GUID)
		}
		if sub == 22 {
			ticket := findObj(body, class)
			if ticket == nil || u64Of(ticket.Fields[ki].Num) != 1 || u64Of(ticket.Fields[ai].Num) != anchor {
				t.Fatalf("4/22 应保留原使用标记，锚点应为 %d: %+v", anchor, ticket)
			}
		}
	}

	cleanupConsumedTickets(miscCtx(sess, 3, 7, nil))
	checkPush(21, used, 0)
	checkBag(live, idle, broken, missing, other, expired)

	sess.pushTicketRemaining()
	for _, row := range []*store.Item{live, expired} {
		checkPush(21, row, 0)
		checkPush(22, row, 123)
	}
	checkBag(live, idle, broken, missing, other, expired)

	sess.expireRentalTickets()
	checkPush(21, expired, 0)
	checkPush(22, expired, 0)
	fields, err := FieldsFromJSON(expired.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	fields[ki].Num = ptrU64(0)
	expired.FieldsJSON, err = FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	checkBag(live, idle, broken, missing, other, expired)

	cleanupConsumedTickets(miscCtx(sess, 3, 7, nil))
	checkPush(21, expired, 0)
	checkBag(live, idle, broken, missing, other)
	assertNoPush(t, peer, 100*time.Millisecond, "清理后不应有额外推送")
}
