package gameserver

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func checkWorkshopTimer(t *testing.T, tree *proto.Value, minutes uint32) {
	t.Helper()
	timer := tree.Fields[fieldIdxByCS(tree.Class, "bkmnbppciao")].Val
	if minutes == 0 {
		if timer != nil && timer.Kind != proto.KindNull {
			t.Fatalf("非在修装备带有计时对象: %v", timer)
		}
		return
	}
	if timer == nil || timer.Class != "lcjcffibmbi" || len(timer.Fields) != 4 ||
		timer.Fields[0].Str == nil || timer.Fields[1].Byte() != 1 || timer.Fields[3].U32() != minutes {
		t.Fatalf("期望在修 %d 游戏分钟，收到 %v", minutes, timer)
	}
	if tree.Fields[fieldIdxByCS(tree.Class, csStateEnum)].U64()&brokenItemFlagBit != 0 {
		t.Fatal("在修装备仍标记为损坏")
	}
}

// 旧的价格、配件、物理参数测试检查完工后的树。付款响应本身由确认测试独立验证。
func orderAndFinishWorkshop(t *testing.T, c *Ctx) ([]byte, bool) {
	t.Helper()
	c.afterResponse = nil // 重用请求时不重复执行上一笔的付款回调。
	body, ok := hWorkshopOrder(c)
	if !ok || len(c.afterResponse) == 0 {
		return body, ok
	}
	started, _, err := proto.DecodeValue(body, 0, c.Sess.Table())
	if err != nil {
		t.Fatal(err)
	}
	checkWorkshopTimer(t, started, uint32(len(c.Tree.Items[1].Fields[1].Val.Items))*120)
	if c.Sess.tunnel != nil {
		for _, fn := range c.afterResponse {
			fn()
		}
	}
	advanceWorkshopTest(t, c)
	guid := c.Tree.Items[1].Fields[0].GuidHex()
	row := mustItem(t, c.Sess.Srv.DB, guid)
	tree, err := c.Sess.Srv.ItemToTree(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}
	body, err = proto.EncodeValue(tree, c.Sess.Table())
	if err != nil {
		t.Fatal(err)
	}
	return body, true
}

func checkWorkshopPushes(t *testing.T, h *mailTestSession, done []byte) {
	t.Helper()
	nextMailTestPush(t, h, 2, 1)
	nextMailTestPush(t, h, 4, 22)
	nextMailTestPush(t, h, 24, 27)
	push := nextMailTestPush(t, h, 4, 22).ArgItem(0)
	encoded, err := proto.EncodeValue(push, h.sess.Table())
	if err != nil || !bytes.Equal(encoded, done) {
		t.Fatalf("完工推送与持久化装备不一致: %v", err)
	}
	nextMailTestPush(t, h, 24, 27)
}

func advanceWorkshopTest(t *testing.T, c *Ctx) {
	t.Helper()
	s := c.Sess
	secs := int64(len(c.Tree.Items[1].Fields[1].Val.Items)) * 300
	if err := s.Srv.DB.AddPlaySecondsKV(t.Context(), s.Userid, secs); err != nil {
		t.Fatal(err)
	}
	s.tickWorkshop(time.Now())
}

func timedOrderFixture(t *testing.T) (*Ctx, *store.Item) {
	t.Helper()
	srv, db := newStaticRigTestServer(t)
	reel, gear := seedWornWorkshopReel(t, srv, db, .8, .2, .5, .5)
	s := newProbeSess(srv)
	if _, err := db.EnsureProfile(t.Context(), s.Userid); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateBalance(t.Context(), s.Userid, 1000000, 0, 0); err != nil {
		t.Fatal(err)
	}
	return &Ctx{Sess: s, Main: 21, Sub: 4, Tree: snapshotWorkshopRequestPart(reel.GUID, 52, gear, 0), Log: logging.Discard()}, reel
}

func TestWorkshopOrderMixedLinesKeepSlotOrder(t *testing.T) {
	c, row := timedOrderFixture(t)
	srv := c.Sess.Srv
	c.Tree = workshopOrderRequest(row.GUID,
		workshopOrderLine(reelPartCatOil, "tama_reel_oil"),
		workshopOrderLine(reelPartCatOil, ""),
		workshopOrderLine(9999, "missing_slot"),
		workshopOrderLine(reelPartCatOil, "blg_reel_oil"),
	)
	lines := c.Tree.Items[1].Fields[1].Val
	lines.Items = append(lines.Items, nil, proto.U32(1), proto.Obj("gcllbdkgkna", 0))

	body, ok := hWorkshopOrder(c)
	tree, _, err := proto.DecodeValue(body, 0, c.Sess.Table())
	if !ok || err != nil {
		t.Fatalf("换件确认失败: %v", err)
	}
	// 缺槽位的行仍计入工期，空型号和格式错误的行在解析时跳过。
	checkWorkshopTimer(t, tree, 360)
	raw, found, err := srv.DB.KVGet(t.Context(), workshopKey(row.UID, row.GUID))
	var job workshopJob
	if err != nil || !found || json.Unmarshal([]byte(raw), &job) != nil {
		t.Fatalf("读取工单失败: %v", err)
	}
	_, oil := snapshotPart(t, srv, snapshotFields(t, job.Fields), reelPartCatOil)
	rates := testWorkshopRates(t, srv, row.ItemID)
	first, _ := rates.base("tama_reel_oil", reelPartCatOil)
	last, _ := rates.base("blg_reel_oil", reelPartCatOil)
	if oil.ItemID != "blg_reel_oil" || job.Silver != first+last || job.Gold != 0 {
		t.Fatalf("同槽位应依次计费并保留最后型号: %s, 银币 %d, 金币 %d", oil.ItemID, job.Silver, job.Gold)
	}
}

func TestWorkshopOrderReplacementBalanceBoundary(t *testing.T) {
	for _, currency := range []string{"银币", "金币"} {
		t.Run(currency, func(t *testing.T) {
			c, row := timedOrderFixture(t)
			db := c.Sess.Srv.DB
			ctx := t.Context()
			const oil = "tama_reel_oil"
			silver, gold := testWorkshopRates(t, c.Sess.Srv, row.ItemID).base(oil, reelPartCatOil)
			useGold := currency == "金币"
			c.Tree = snapshotWorkshopRequestPartPayment(row.GUID, uint32(reelPartCatOil), oil, 999999, useGold)
			var logs bytes.Buffer
			c.Log = slog.New(slog.NewTextHandler(&logs, nil))
			shortSilver, shortGold := silver, gold
			if useGold {
				shortGold--
			} else {
				shortSilver--
			}
			if err := db.UpdateBalance(ctx, row.UID, shortSilver, shortGold, 0); err != nil {
				t.Fatal(err)
			}
			if body, ok := hWorkshopOrder(c); ok || body != nil || len(c.afterResponse) != 0 {
				t.Fatal("余额不足仍返回响应或安排推送")
			}
			quote := strings.Index(logs.String(), "工坊换件：客户端报价与服务端不一致，按服务端价格结算")
			if quote < 0 || strings.Index(logs.String(), "工坊换件："+currency+"不足") <= quote {
				t.Fatalf("应先诊断报价，再报告余额不足: %s", logs.String())
			}
			p, err := db.GetProfile(ctx, row.UID)
			if err != nil || p.Silver != shortSilver || p.Gold != shortGold {
				t.Fatalf("余额不足时钱包变化: %v", err)
			}
			if fresh := mustItem(t, db, row.GUID); fresh.FieldsJSON != row.FieldsJSON || fresh.Durability != row.Durability {
				t.Fatal("余额不足时装备变化")
			}
			if _, _, err := db.KVGet(ctx, workshopKey(row.UID, row.GUID)); err != sql.ErrNoRows {
				t.Fatalf("余额不足时工单查询应返回 ErrNoRows: %v", err)
			}

			if err := db.UpdateBalance(ctx, row.UID, silver, gold, 0); err != nil {
				t.Fatal(err)
			}
			if _, ok := hWorkshopOrder(c); !ok || len(c.afterResponse) != 1 {
				t.Fatal("余额恰好足够时应接单并安排推送")
			}
			if useGold {
				gold = 0
			} else {
				silver = 0
			}
			p, err = db.GetProfile(ctx, row.UID)
			if err != nil || p.Silver != silver || p.Gold != gold {
				t.Fatalf("应仅扣完所选货币: 期望银币 %d 金币 %d, err=%v", silver, gold, err)
			}
		})
	}
}

func TestWorkshopOnlineTime(t *testing.T) {
	t.Parallel()
	c, row := timedOrderFixture(t)
	s := c.Sess
	db := s.Srv.DB
	ctx := t.Context()
	key := workshopKey(s.Userid, row.GUID)
	s.startedAt = time.Now().Add(-time.Hour)
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("下单失败")
	}
	raw, found, err := db.KVGet(ctx, key)
	var job workshopJob
	if err != nil || !found || json.Unmarshal([]byte(raw), &job) != nil || job.Due-db.PlaySeconds(ctx, s.Userid) != 300 {
		t.Fatalf("单项工期应为 300 在线秒: %d %v", job.Due, err)
	}
	paid, _ := db.GetProfile(ctx, s.Userid)
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("重复提交应返回当前装备")
	}
	after, _ := db.GetProfile(ctx, s.Userid)
	if paid.Silver >= 1000000 || paid.Silver != after.Silver {
		t.Fatal("重复扣费或未扣费")
	}
	// 模拟在线两分钟后下线，重登距上一次下线已过三天。
	s.flushPlaytime(s.playFlushedAt.Add(120 * time.Second))
	s.Close("gateway_close")
	later := time.Now().Add(72 * time.Hour)
	s.tickWorkshop(later)
	resumed := newProbeSess(s.Srv)
	resumed.startedAt = later
	tree, err := resumed.Srv.ItemToTree(ctx, mustItem(t, db, row.GUID))
	if err != nil {
		t.Fatal(err)
	}
	checkWorkshopTimer(t, tree, 72)
	timer := tree.Fields[fieldIdxByCS(tree.Class, "bkmnbppciao")].Val
	if timer.Fields[2].U32() != 1440 || *timer.Fields[0].Str != "workshop_01" {
		t.Fatal("重登未使用档案基准和下单工坊")
	}
	resumed.tickWorkshop(later.Add(179 * time.Second))
	if mustItem(t, db, row.GUID).FieldsJSON != row.FieldsJSON {
		t.Fatal("离线期间或到期前提前修复")
	}
	resumed.tickWorkshop(later.Add(180 * time.Second))
	fresh := mustItem(t, db, row.GUID)
	if fresh.FieldsJSON == row.FieldsJSON {
		t.Fatal("在线时间达到 2 游戏小时后未修复")
	}
	if _, found, err := db.KVGet(ctx, key); found || err != sql.ErrNoRows {
		t.Fatalf("工单未清理 %v", err)
	}
	resumed.tickWorkshop(later.Add(181 * time.Second))
	if mustItem(t, db, row.GUID).FieldsJSON != fresh.FieldsJSON {
		t.Fatal("重复完工")
	}
}

func TestWorkshopTitanProfileClock(t *testing.T) {
	t.Parallel()
	// 14:16:08 下单后约 10 秒，截图显示 2391656:23。
	// 旧值 = 世界分钟 + 120 - (档案 2880 + 4)，正确值为 1:56。
	paidAt := time.Date(2026, 12, 13, 6, 16, 8, 0, time.UTC)
	s := &Session{}
	s.workshopClock.Store(&workshopClockAnchor{base: 2880, at: paidAt})
	now := s.workshopMinute(8369, paidAt.Add(10*time.Second))
	if worldTotalGameMin(paidAt)+120-now != 2391656*60+23 || 2880+120-now != 116 {
		t.Fatal("未复现档案时钟与世界时钟的差值")
	}

	c, row := timedOrderFixture(t)
	srv := c.Sess.Srv
	srv.setLevel(row.UID, "level_002_kirzah_river")
	if err := srv.DB.AddPlaySecondsKV(t.Context(), row.UID, 8581); err != nil {
		t.Fatal(err)
	}
	// 停服时旧工单没有 WorkshopID，剩 78 在线秒，向上取整为 32 游戏分钟。
	raw, _ := json.Marshal(workshopJob{GUID: row.GUID, ItemID: row.ItemID, Due: 8659})
	if err := srv.DB.KVSet(t.Context(), workshopKey(row.UID, row.GUID), string(raw)); err != nil {
		t.Fatal(err)
	}
	tree, err := srv.ItemToTree(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}
	checkWorkshopTimer(t, tree, 32)
	timer := tree.Fields[fieldIdxByCS(tree.Class, "bkmnbppciao")].Val
	if timer.Fields[2].U32() != 2880 || *timer.Fields[0].Str != "workshop_02" {
		t.Fatal("旧工单的起点或工坊 ID 不正确")
	}
}

func TestWorkshopPendingListAndDiag(t *testing.T) {
	t.Parallel()
	c, row := timedOrderFixture(t)
	if err := c.Sess.Srv.DB.SetItemDurability(t.Context(), row.GUID, 0); err != nil {
		t.Fatal(err)
	}
	body, ok := hWorkshopOrder(c)
	started, _, err := proto.DecodeValue(body, 0, c.Sess.Table())
	if !ok || err != nil {
		t.Fatalf("全损轮接单失败: %v", err)
	}
	checkWorkshopTimer(t, started, 120)
	view := &Ctx{Sess: c.Sess, Tree: proto.Args524(proto.Guid(row.GUID)), Log: logging.Discard()}
	body, ok = hWorkshopList(view)
	list, _, err := proto.DecodeValue(body, 0, c.Sess.Table())
	if !ok || err != nil {
		t.Fatalf("工坊列表失败: %v", err)
	}
	found := false
	for _, item := range list.Items {
		if item.Fields[0].GuidHex() == row.GUID {
			found = true
			if slots := item.Fields[3].Val; slots == nil || len(slots.Items) != 0 || item.Fields[1].U32() != 0 {
				t.Fatal("在修轮仍标出待修品类或虚报满耐久")
			}
		}
	}
	if !found {
		t.Fatal("列表缺少在修装备")
	}
	body, ok = hWorkshopDiag(view)
	diag, _, err := proto.DecodeValue(body, 0, c.Sess.Table())
	if !ok || err != nil || diag.Fields[1].Val.ArgCount() == 0 {
		t.Fatalf("在修轮诊断为空: %v", err)
	}
	if fresh := mustItem(t, c.Sess.Srv.DB, row.GUID); fresh.FieldsJSON != row.FieldsJSON || fresh.Durability != 0 {
		t.Fatal("维修期间投影改变了装备")
	}
}

func TestWorkshopMultiLineTime(t *testing.T) {
	t.Parallel()
	if workshopSeconds(12) != 3600 || workshopSeconds(13) != 3900 {
		t.Fatal("工期不能在跨越一个游戏日时截断")
	}
	c, row := timedOrderFixture(t)
	s := c.Sess
	_, bearing := snapshotPart(t, s.Srv, snapshotFields(t, row.FieldsJSON), reelPartCatBearing)
	c.Tree.Items[1].Fields[1].Val.Items = append(c.Tree.Items[1].Fields[1].Val.Items, workshopOrderLine(reelPartCatBearing, bearing.ItemID))
	if _, ok := hWorkshopOrder(c); !ok {
		t.Fatal("多项工单提交失败")
	}
	start := s.playFlushedAt
	s.tickWorkshop(start.Add(599 * time.Second))
	if mustItem(t, s.Srv.DB, row.GUID).FieldsJSON != row.FieldsJSON {
		t.Fatal("两项工单不应提前完成")
	}
	s.tickWorkshop(start.Add(600 * time.Second))
	if mustItem(t, s.Srv.DB, row.GUID).FieldsJSON == row.FieldsJSON {
		t.Fatal("四游戏小时后未完成")
	}
}

func TestWorkshopFinishRetryAndConflict(t *testing.T) {
	t.Parallel()
	for _, conflict := range []bool{false, true} {
		c, row := timedOrderFixture(t)
		s := c.Sess
		db := s.Srv.DB
		ctx := t.Context()
		if _, ok := hWorkshopOrder(c); !ok {
			t.Fatal("下单失败")
		}
		paid, _ := db.GetProfile(ctx, s.Userid)
		if conflict {
			if err := db.SetItemDurability(ctx, row.GUID, .17); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := db.SQL.Exec("CREATE TRIGGER block_finish BEFORE UPDATE OF fields_json ON item BEGIN SELECT RAISE(ABORT,'blocked'); END"); err != nil {
				t.Fatal(err)
			}
		}
		advanceWorkshopTest(t, c)
		if !conflict {
			if _, found, err := db.KVGet(ctx, workshopKey(s.Userid, row.GUID)); err != nil || !found {
				t.Fatal("写入失败丢工单")
			}
			if _, err := db.SQL.Exec("DROP TRIGGER block_finish"); err != nil {
				t.Fatal(err)
			}
		}
		s.tickWorkshop(time.Now())
		after, _ := db.GetProfile(ctx, s.Userid)
		fresh := mustItem(t, db, row.GUID)
		if conflict {
			workshopResultView(t, s, "workshop_01", 0)
			if after.Silver != 1000000 || fresh.Durability != .17 {
				t.Fatal("状态冲突时未退款或覆盖新磨损")
			}
		} else if after.Silver != paid.Silver || fresh.FieldsJSON == row.FieldsJSON {
			t.Fatal("重试时重复扣费或未完工")
		}
	}
}
