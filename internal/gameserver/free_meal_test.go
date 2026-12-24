package gameserver

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

const freeMealKey = "condition_free_meal:1000001"

// 游戏日 199999 的最后一秒。固定为未来时刻，实际 2/2 补推也不会额外推进。
func freeMealTime() time.Time {
	return time.Unix(worldDayEpochUnix+200000*3600-1, 0)
}

func seedMealCondition(t *testing.T, db *store.DB) {
	t.Helper()
	if err := db.UpsertPlayerCondition(t.Context(), store.PlayerCondition{
		UID: 1000001, Primary: .5, Secondary: .30, Comfort: 1, UpdatedTS: float64(freeMealTime().Unix()),
	}); err != nil {
		t.Fatal(err)
	}
}

func kitchenRequest(s *Server, call uint32) *Ctx {
	return &Ctx{Sess: newProbeSess(s), Main: 3, Sub: 13, CallID: call, ExpectResponse: true,
		Tree: proto.Args524(proto.StrVal("kitchen")), Log: s.log, replyCapture: &ctxReplyCapture{}}
}

func mealCondition(t *testing.T, db *store.DB) store.PlayerCondition {
	t.Helper()
	row, err := db.EnsurePlayerCondition(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	return *row
}

func assertMealFailure(t *testing.T, req *Ctx, kind, message string) {
	t.Helper()
	body, handled := kitchenEat(req, freeMealTime)
	reply, present, duplicates, failure := req.replyCapture.snapshot()
	want := proto.BuildFailureEnvelope(req.CallID, kind, message)
	if !handled || body != nil || !present || !failure || duplicates != 0 || !bytes.Equal(reply, want) || len(req.afterResponse) != 0 {
		t.Fatalf("应仅回复 %s: handled=%v body=%x reply=%x pushes=%d", message, handled, body, reply, len(req.afterResponse))
	}
}

func TestKitchenEatRollback(t *testing.T) {
	const cooldown = "BEFORE INSERT ON kv WHEN NEW.k='condition_free_meal:1000001'"
	const condition = "BEFORE UPDATE ON player_condition WHEN NEW.uid=1000001"
	for _, tc := range []struct{ name, block, action string }{
		{"cooldown", cooldown, "SELECT RAISE(ABORT,'cooldown')"},
		{"condition", condition, "SELECT RAISE(ABORT,'condition')"},
		{"ensure", "BEFORE INSERT ON player_condition", "SELECT RAISE(ABORT,'ensure')"},
		{"ignoredCooldown", cooldown, "SELECT RAISE(IGNORE)"},
		{"ignoredCondition", condition, "SELECT RAISE(IGNORE)"},
		{"commit", cooldown, "INSERT INTO child VALUES(1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newRigTestServer(t)
			seedMealCondition(t, db)
			before := mealCondition(t, db)
			if tc.name == "commit" {
				// 延迟外键只在提交时失败，两个写入语句均能执行成功。
				splitExec(t, db, "PRAGMA foreign_keys=ON")
				splitExec(t, db, "CREATE TEMP TABLE parent(id INTEGER PRIMARY KEY)")
				splitExec(t, db, "CREATE TEMP TABLE child(id INTEGER REFERENCES parent(id) DEFERRABLE INITIALLY DEFERRED)")
			}
			splitExec(t, db, "CREATE TEMP TRIGGER reject "+tc.block+" BEGIN "+tc.action+"; END")
			assertMealFailure(t, kitchenRequest(s, 60), "System.InvalidOperationException", "进食未完成，请重试")
			splitExec(t, db, "DROP TRIGGER reject")
			if got := mealCondition(t, db); got != before {
				t.Errorf("拒写后状态改变: %+v -> %+v", before, got)
			}
			if day, err := db.KVGetInt64(t.Context(), freeMealKey); err != sql.ErrNoRows {
				t.Errorf("拒写后应保留机会: day=%d err=%v", day, err)
			}

			retry := kitchenRequest(s, 61)
			if body, ok := kitchenEat(retry, freeMealTime); !ok || !bytes.Equal(body, []byte{0}) || len(retry.afterResponse) != 1 {
				t.Fatalf("新调用应成功一次: body=%x pushes=%d", body, len(retry.afterResponse))
			}
			if got := mealCondition(t, db); got.Secondary != 1 {
				t.Fatalf("新调用未恢复饱食度: %+v", got)
			}
			// 刚吃饱时也应优先提示已领取（16），不能返回已饱（55）。
			assertMealFailure(t, kitchenRequest(s, 62), "RF4.API.APIError", "16")
		})
	}
}

func TestKitchenEatCooldownReadFailure(t *testing.T) {
	s, db := newRigTestServer(t)
	seedMealCondition(t, db)
	before := mealCondition(t, db)
	// 临时表允许 NULL，使取锁成功、读取到 string 时 Scan 失败，区别于缺行。
	splitExec(t, db, "CREATE TEMP TABLE kv(k TEXT PRIMARY KEY, v TEXT)")
	splitExec(t, db, "INSERT INTO kv VALUES(?, NULL)", freeMealKey)
	assertMealFailure(t, kitchenRequest(s, 63), "System.InvalidOperationException", "进食未完成，请重试")
	splitExec(t, db, "UPDATE kv SET v='bad-day' WHERE k=?", freeMealKey)
	assertMealFailure(t, kitchenRequest(s, 64), "System.InvalidOperationException", "进食未完成，请重试")
	if v, _, err := db.KVGet(t.Context(), freeMealKey); err != nil || v != "bad-day" || mealCondition(t, db) != before {
		t.Fatalf("读取失败后不应覆盖状态或冷却: v=%q err=%v", v, err)
	}
}

func TestKitchenEatReadsAfterLock(t *testing.T) {
	s, db := newRigTestServer(t)
	seedMealCondition(t, db)
	splitExec(t, db, "INSERT INTO kv VALUES(?, '199998')", freeMealKey)
	// 在取锁的空更新中改变日号，确定性地验证先锁再读。拒绝时触发器也应回滚。
	splitExec(t, db, `CREATE TEMP TRIGGER refresh AFTER UPDATE ON kv WHEN NEW.k='condition_free_meal:1000001' AND OLD.v=NEW.v
		BEGIN UPDATE kv SET v='199999' WHERE k=OLD.k; END`)
	assertMealFailure(t, kitchenRequest(s, 65), "RF4.API.APIError", "16")
	splitExec(t, db, "DROP TRIGGER refresh")
	// 锁后状态已变为半小时前满饱，推进后可吃。垂钓中精力不回，舒适度回升 0.25。
	st := s.stateFor(1000001)
	st.mu.Lock()
	st.CastActive, st.InWater = true, true
	st.mu.Unlock()
	splitExec(t, db, `CREATE TEMP TRIGGER refresh AFTER UPDATE ON kv WHEN NEW.k='condition_free_meal:1000001' AND OLD.v=NEW.v
		BEGIN UPDATE player_condition SET primary_value=.2, secondary_value=1, comfort_value=.25,
			updated_ts=updated_ts-1800 WHERE uid=1000001; END`)
	if body, ok := kitchenEat(kitchenRequest(s, 66), freeMealTime); !ok || !bytes.Equal(body, []byte{0}) {
		t.Fatalf("锁后推进再判断饱食度应允许进食: %x", body)
	}
	if got := mealCondition(t, db); got.Primary != .2 || got.Secondary != 1 || got.Comfort != .5 || got.UpdatedTS != float64(freeMealTime().Unix()) {
		t.Fatalf("未按锁后状态和垂钓环境推进: %+v", got)
	}
}

func TestKitchenEatDisabled(t *testing.T) {
	s, db := newRigTestServer(t)
	splitExec(t, db, "INSERT INTO tunables(key,value) VALUES('player_condition_enabled','0')")
	seedMealCondition(t, db)
	before := mealCondition(t, db)
	req := kitchenRequest(s, 67)
	if body, ok := hKitchenEat(req); !ok || !bytes.Equal(body, []byte{0}) || len(req.afterResponse) != 0 {
		t.Fatalf("关闭时应只回 null: body=%x pushes=%d", body, len(req.afterResponse))
	}
	if _, err := db.KVGetInt64(t.Context(), freeMealKey); err != sql.ErrNoRows || mealCondition(t, db) != before {
		t.Fatalf("关闭时不应改变状态或冷却: %v", err)
	}
}

func newMealSession(t *testing.T, path string) *mailTestSession {
	t.Helper()
	s, db := newReceiptTestServer(t, path)
	t.Cleanup(func() { _ = db.Close() })
	// 只固定领取时钟，信封、请求回执和推送均走真实入口。
	s.dispatch.Register(3, 13, func(ctx *Ctx) ([]byte, bool) { return kitchenEat(ctx, freeMealTime) })
	h := newMailTestSession(t, s, 1, 1000001)
	h.sess.Token = "1|2|1000001|free-meal"
	return h
}

func mealEnvelope(t *testing.T, h *mailTestSession, id uint32) []byte {
	t.Helper()
	body, err := proto.EncodeValue(proto.Args524(proto.StrVal("kitchen")), h.sess.Table())
	if err != nil {
		t.Fatal(err)
	}
	return proto.BuildRequestEnvelope(id, 3, 13, append(body, 0))
}

func TestKitchenEatConcurrentCalls(t *testing.T) {
	// 两个独立服务共享同一玩家库，绕开单连接和进程内回执锁的串行化。
	path := filepath.Join(t.TempDir(), "meal.db")
	a, b := newMealSession(t, path), newMealSession(t, path)
	seedMealCondition(t, a.sess.Srv.DB)
	requests := map[uint32]*mailTestSession{71: a, 72: b}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for id, h := range requests {
		payload := mealEnvelope(t, h, id)
		wg.Go(func() {
			<-start
			h.sess.Srv.handleEnvelopePayload(h.sess, payload)
		})
	}
	close(start)
	wg.Wait()
	successes := 0
	for id, h := range requests {
		reply := nextPush(t, h.envelopes)
		if bytes.Equal(reply.Raw, proto.BuildResponseEnvelope(id, []byte{0})) {
			successes++
			nextMailTestPush(t, h, 2, 2)
		} else if !bytes.Equal(reply.Raw, proto.BuildFailureEnvelope(id, "RF4.API.APIError", "16")) {
			t.Fatalf("call=%d 意外响应 %x", id, reply.Raw)
		}
	}
	day, err := b.sess.Srv.DB.KVGetInt64(t.Context(), freeMealKey)
	if successes != 1 || mealCondition(t, a.sess.Srv.DB).Secondary != 1 || day != 199999 || err != nil {
		t.Fatalf("并发只能成功一次: successes=%d day=%d err=%v", successes, day, err)
	}
}

func TestKitchenEatReplayAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meal.db")
	h := newMealSession(t, path)
	db := h.sess.Srv.DB
	seedMealCondition(t, db)
	call := func(id uint32, want []byte) {
		t.Helper()
		h.sess.Srv.handleEnvelopePayload(h.sess, mealEnvelope(t, h, id))
		if got := nextPush(t, h.envelopes); !bytes.Equal(got.Raw, want) {
			t.Fatalf("call=%d 响应不符: got=%x want=%x", id, got.Raw, want)
		}
	}
	splitExec(t, db, `CREATE TEMP TRIGGER reject BEFORE INSERT ON kv WHEN NEW.k='condition_free_meal:1000001'
		BEGIN SELECT RAISE(ABORT,'cooldown'); END`)
	failure := proto.BuildFailureEnvelope(80, "System.InvalidOperationException", "进食未完成，请重试")
	call(80, failure)
	splitExec(t, db, "DROP TRIGGER reject")
	call(80, failure) // 故障解除后同一调用仍重放失败。
	success := proto.BuildResponseEnvelope(81, []byte{0})
	call(81, success)
	nextMailTestPush(t, h, 2, 2)
	setSatiety(t, h.sess.Srv, .50)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	h = newMealSession(t, path)
	call(81, success) // 重放只回应，若多推一次 2/2，下一条信封断言就会失败。
	call(82, proto.BuildFailureEnvelope(82, "RF4.API.APIError", "16"))
	if got := mealCondition(t, h.sess.Srv.DB); got.Secondary != .50 {
		t.Fatalf("重启后同日重放或新调用不应恢复饱食度: %+v", got)
	}
}
