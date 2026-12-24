package gameserver

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func checkWorkshopHours(t *testing.T, c *Ctx, guid string, want uint32) {
	t.Helper()
	view := &Ctx{Sess: c.Sess, Tree: proto.Args524(proto.Guid(guid)), Log: c.Log}
	body, ok := hWorkshopDiag(view)
	diag, _, err := proto.DecodeValue(body, 0, c.Sess.Table())
	if !ok || err != nil || diag.Fields[1].Val.ArgCount() == 0 {
		t.Fatalf("工坊诊断失败 %v", err)
	}
	for _, part := range diag.Fields[1].Val.Items {
		for _, offer := range part.Fields[5].Val.Items {
			if got := offer.Fields[3].U32(); got != want {
				t.Fatalf("工期 %d，期望 %d", got, want)
			}
		}
	}
}

func TestWorkshopInstantPayment(t *testing.T) {
	t.Parallel()
	c, row := timedOrderFixture(t)
	ctx := t.Context()
	s := c.Sess
	db := s.Srv.DB
	// 预热普通玩法缓存，模拟后台保存后 reload_tunables 还没到达。
	if s.Srv.tunableF(WorkshopInstantKey, 0) != 0 {
		t.Fatal("工坊秒修应默认关闭")
	}
	checkWorkshopHours(t, c, row.GUID, 2)
	if err := db.TunableSet(ctx, "workshop_instant_repair", "1", "test"); err != nil {
		t.Fatal(err)
	}
	checkWorkshopHours(t, c, row.GUID, 0)
	if _, ok := workshopOrder(c, true); !ok {
		t.Fatal("预览失败")
	}
	before, _ := db.GetProfile(ctx, s.Userid)
	if before.Silver != 1000000 || mustItem(t, db, row.GUID).FieldsJSON != row.FieldsJSON {
		t.Fatal("预览提前结算")
	}
	h := newReceiptTestSession(t, s.Srv, 71, "instant-workshop")
	req, err := proto.EncodeValue(c.Tree, s.Table())
	if err != nil {
		t.Fatal(err)
	}
	send := func() []byte { h.send(21, 4, 42, req, 0); return waitReceiptResponse(t, h).Body }
	body := send()
	tree, _, err := proto.DecodeValue(body, 0, s.Table())
	if err != nil || tree == nil || tree.Class != row.WireClass {
		t.Fatalf("确认响应无装备 %v", err)
	}
	checkWorkshopTimer(t, tree, 0)
	if reelChildDurability(reelMechanism(tree.Fields)) != 1 {
		t.Fatal("确认仍显示旧磨损")
	}
	if _, _, err = db.KVGet(ctx, workshopKey(row.UID, row.GUID)); err != sql.ErrNoRows {
		t.Fatal("秒修仍保留工单")
	}
	fresh := mustItem(t, db, row.GUID)
	paid, _ := db.GetProfile(ctx, s.Userid)
	if paid.Silver >= before.Silver || fresh.FieldsJSON == row.FieldsJSON || reelChildDurability(reelMechanism(snapshotFields(t, fresh.FieldsJSON))) != 1 {
		t.Fatal("未即时扣费修好")
	}
	if !bytes.Equal(body, send()) {
		t.Fatal("重放回执变化")
	}
	after, _ := db.GetProfile(ctx, s.Userid)
	if after.Silver != paid.Silver || mustItem(t, db, row.GUID).FieldsJSON != fresh.FieldsJSON {
		t.Fatal("重放重复结算")
	}
	workshopResultView(t, s, "workshop_01", 1)
	s.Srv.execAdminCmd(&AdminCommand{Op: "reload_tunables"})
	if s.Srv.tunableF(WorkshopInstantKey, 0) != 1 {
		t.Fatal("未缓存开启状态")
	}
	if err := db.TunableSet(ctx, "workshop_instant_repair", "0", "test"); err != nil {
		t.Fatal(err)
	}
	checkWorkshopHours(t, c, row.GUID, 2)
	_, bearing := snapshotPart(t, s.Srv, snapshotFields(t, fresh.FieldsJSON), reelPartCatBearing)
	c.Tree = snapshotWorkshopRequestPart(row.GUID, uint32(reelPartCatBearing), bearing.ItemID, 0)
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("恢复计时后接单失败")
	}
	if job, err := s.Srv.workshopJob(ctx, row.UID, row.GUID); err != nil || job == nil || job.Due-db.PlaySeconds(ctx, row.UID) != 300 {
		t.Fatal("关闭后未恢复原工期")
	}
}

func TestWorkshopInstantReplayRefreshesCurrentState(t *testing.T) {
	t.Parallel()
	for _, instant := range []bool{false, true} {
		name := "计时订单切换秒修"
		if instant {
			name = "秒修订单"
		}
		t.Run(name, func(t *testing.T) {
			c, row := timedOrderFixture(t)
			ctx, srv := t.Context(), c.Sess.Srv
			db := srv.DB
			h := newMailTestSession(t, srv, 71, row.UID)
			h.sess.Token = "workshop-replay"
			if instant {
				if err := db.TunableSet(ctx, WorkshopInstantKey, "1", "test"); err != nil {
					t.Fatal(err)
				}
			}
			req, err := proto.EncodeValue(c.Tree, srv.Table())
			if err != nil {
				t.Fatal(err)
			}
			payload := proto.BuildRequestEnvelope(42, 21, 4, append(req, 0))
			send := func() []byte {
				t.Helper()
				srv.handleEnvelopePayload(h.sess, payload)
				env := waitExpectTailEnvelope(t, h)
				if env.Marker != -2 || env.CallID != 42 {
					t.Fatalf("付款回执错误: %+v", env)
				}
				return env.Body
			}
			checkItem := func(minutes uint32) {
				t.Helper()
				items := nextMailTestPush(t, h, 4, 22)
				item := items.ArgItem(0)
				if items.ArgCount() != 1 || item.Field(fieldIdxByCS(item.Class, csGUID)).Hex != row.GUID {
					t.Fatalf("装备刷新错误: %+v", items)
				}
				checkWorkshopTimer(t, item, minutes)
				if minutes == 0 && reelChildDurability(reelMechanism(item.Fields)) != 1 {
					t.Fatal("完工后仍推送旧磨损")
				}
			}
			body := send()
			nextMailTestPush(t, h, 2, 1)
			if instant {
				checkItem(0)
			} else {
				checkItem(120)
			}
			chat := nextMailTestPush(t, h, 24, 27)
			if instant {
				// 秒修通知在应答后查库。提前取消会让物品名退化为编号。
				var name string
				if err := db.SQL.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(name_zh,''), name) FROM item_catalog WHERE item_id=?`, row.ItemID).Scan(&name); err != nil || name == row.ItemID {
					t.Fatalf("测试装备缺少显示名: %q, %v", name, err)
				}
				assertChatContains(t, chat.Items[0].Fields[1].StrOr(), name)
			}
			paid, err := db.GetProfile(ctx, row.UID)
			if err != nil || paid.Silver >= 1000000 {
				t.Fatal("未扣费", err)
			}
			replay := func(minutes uint32, silver int64) {
				t.Helper()
				if !bytes.Equal(body, send()) {
					t.Fatal("重放改变了原始回执")
				}
				if got := nextMailTestPush(t, h, 2, 1).ArgItem(0).Fields[7].U64(); got != uint64(silver) {
					t.Fatalf("重放余额 %d，期望 %d", got, silver)
				}
				checkItem(minutes)
				assertNoMailTestPush(t, h)
			}
			if !instant {
				replay(120, paid.Silver)
				tx, err := db.SQL.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if err := db.TunableSetTx(ctx, tx, WorkshopInstantKey, "1", "test"); err != nil {
					t.Fatal(err)
				}
				if err := CompletePendingWorkshopTx(ctx, db, tx); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
				raw, ok, err := db.QueuePop(ctx)
				var cmd AdminCommand
				if err != nil || !ok || json.Unmarshal([]byte(raw), &cmd) != nil || cmd.Op != "workshop_complete" {
					t.Fatalf("缺少完工通知 %s %v", raw, err)
				}
				srv.execAdminCmd(&cmd)
				checkItem(0)
				nextMailTestPush(t, h, 24, 27)
			}
			if err := db.UpdateBalance(ctx, row.UID, paid.Silver+123, 0, 0); err != nil {
				t.Fatal(err)
			}
			replay(0, paid.Silver+123)
			workshopResultView(t, h.sess, "workshop_01", 1)
		})
	}
}

func TestWorkshopInstantPending(t *testing.T) {
	t.Parallel()
	c, row := timedOrderFixture(t)
	s := c.Sess
	db := s.Srv.DB
	ctx := t.Context()
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("下单失败")
	}
	raw, _, err := db.KVGet(ctx, workshopKey(row.UID, row.GUID))
	var old workshopJob
	if err != nil || json.Unmarshal([]byte(raw), &old) != nil {
		t.Fatal("缺少原计时工单")
	}
	// 模拟旧库保留了已下线的店名，结果应出现在玩家所在地图的通用工坊。
	if _, err := db.SQL.Exec(`UPDATE profile SET last_level_key='level_006_ladoga' WHERE uid=?`, row.UID); err != nil {
		t.Fatal(err)
	}
	old.WorkshopID = "retired_store"
	legacy, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	raw = string(legacy)
	if _, err := db.SQL.Exec(`UPDATE kv SET v=? WHERE k=?`, raw, workshopKey(row.UID, row.GUID)); err != nil {
		t.Fatal(err)
	}
	paid, _ := db.GetProfile(ctx, row.UID)
	// 另一玩家的装备在维修期间又发生了磨损，应按原币种退款。
	other := newProbeSess(s.Srv)
	other.Userid++
	if _, err := db.EnsureProfile(ctx, other.Userid); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(ctx, other.Userid, 1000000, 0, 0); err != nil {
		t.Fatal(err)
	}
	second := *row
	second.UID = other.Userid
	second.GUID = "12345678123456781234567812345678"
	fields := snapshotFields(t, row.FieldsJSON)
	fields[fieldIdxByCS(second.WireClass, csGUID)].Hex = second.GUID
	second.FieldsJSON, err = FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertItem(ctx, &second); err != nil {
		t.Fatal(err)
	}
	_, gear := snapshotPart(t, s.Srv, snapshotFields(t, row.FieldsJSON), reelPartCatGear)
	order := &Ctx{Sess: other, Main: 21, Sub: 4, Tree: snapshotWorkshopRequestPart(second.GUID, 52, gear.ItemID, 0), Log: c.Log}
	if _, ok := hWorkshopOrder(order); !ok {
		t.Fatal("第二位玩家下单失败")
	}
	if err := db.SetItemDurability(ctx, second.GUID, .17); err != nil {
		t.Fatal(err)
	}
	s.Close("gateway_close")
	enable := func() error {
		tx, err := db.SQL.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := db.TunableSetTx(ctx, tx, WorkshopInstantKey, "1", "test"); err != nil {
			return err
		}
		if err := CompletePendingWorkshopTx(ctx, db, tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	if _, err := db.SQL.Exec("CREATE TRIGGER block_notify BEFORE INSERT ON admin_queue BEGIN SELECT RAISE(ABORT,'blocked'); END"); err != nil {
		t.Fatal(err)
	}
	if enable() == nil {
		t.Fatal("通知失败仍然提交")
	}
	if on, err := workshopInstant(ctx, db.SQL); err != nil || on || mustItem(t, db, row.GUID).FieldsJSON != row.FieldsJSON {
		t.Fatal("开关与装备没有一起回滚")
	}
	if _, err := db.SQL.Exec("DROP TRIGGER block_notify"); err != nil {
		t.Fatal(err)
	}
	if err := enable(); err != nil {
		t.Fatal(err)
	}
	if err := enable(); err != nil {
		t.Fatal(err)
	}
	if err := s.finishWorkshop(ctx, old, raw); err != nil {
		t.Fatal(err)
	}
	fresh := mustItem(t, db, row.GUID)
	after, _ := db.GetProfile(ctx, row.UID)
	if after.Silver != paid.Silver || reelChildDurability(reelMechanism(snapshotFields(t, fresh.FieldsJSON))) != 1 {
		t.Fatal("离线工单未修复或被重复扣费")
	}
	refund, _ := db.GetProfile(ctx, other.Userid)
	if refund.Silver != 1000000 || mustItem(t, db, second.GUID).Durability != .17 {
		t.Fatal("冲突退款错误")
	}
	var pending int
	if err := db.SQL.QueryRow("SELECT COUNT(*) FROM kv WHERE k GLOB 'workshop:*'").Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("遗留工单 %d，%v", pending, err)
	}
	want := map[string]string{row.GUID: "workshop_complete", second.GUID: "workshop_refund"}
	online := newMailTestSession(t, s.Srv, 72, other.Userid)
	for {
		payload, ok, err := db.QueuePop(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		var cmd store.AdminCommand
		if err := json.Unmarshal([]byte(payload), &cmd); err != nil || len(cmd.GUIDs) != 1 || want[cmd.GUIDs[0]] != cmd.Op {
			t.Fatalf("通知不符 %s", payload)
		}
		delete(want, cmd.GUIDs[0])
		s.Srv.execAdminCmd(&cmd)
	}
	if len(want) > 0 {
		t.Fatal("缺少通知", want)
	}
	item := nextMailTestPush(t, online, 4, 22).ArgItem(0)
	checkWorkshopTimer(t, item, 0)
	if item.Field(fieldIdxByCS(item.Class, csGUID)).Hex != second.GUID {
		t.Fatal("冲突退款刷新了错误的装备")
	}
	if balance := nextMailTestPush(t, online, 2, 1).ArgItem(0).Fields[7].U64(); balance != 1000000 {
		t.Fatalf("冲突退款后推送余额 %d", balance)
	}
	nextMailTestPush(t, online, 24, 27)
	assertNoMailTestPush(t, online)
	if got, _, err := db.KVGet(ctx, workshopResultKey(row.UID, row.GUID)); err != nil || !strings.HasPrefix(got, "workshop_006:") {
		t.Fatalf("旧店名未回退到拉多加工坊: %s %v", got, err)
	}
	workshopResultView(t, newProbeSess(s.Srv), "workshop_006", 1)
}
