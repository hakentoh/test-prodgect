package gameserver

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

func timerTestServer(t *testing.T) (*Server, *Session, *FishState) {
	t.Helper()
	db := connectTestDB(t)
	srv := newFishingRecoveryServer(t, db)
	sess := registerBiteTestSession(t, srv, 501, nil)
	srv.tunCache = map[string]float64{"bite_delay_fixed": 20}
	srv.tunAt = time.Now()
	st := srv.stateFor(sess.Userid)
	srv.scheduleBite(sess, st)
	return srv, sess, st
}

// 旧回调已排队时实际重抛，旧回调不能把新杆20秒改为落水保护的6秒。
func TestQueuedOldBiteTimerCannotReplaceNewCastTimer(t *testing.T) {
	srv, sess, st := timerTestServer(t)
	st.mu.Lock()
	old := fishingTimerTicket{st.castGeneration, st.biteTicket}
	st.mu.Unlock()
	srv.mu.Lock()
	started, done := make(chan struct{}), make(chan struct{})
	go func() { close(started); srv.onBiteTimerTicket(sess.Userid, old); close(done) }()
	<-started
	srv.scheduleBite(sess, st)
	st.mu.Lock()
	timer, due, generation := st.biteTimer, st.BiteAt, st.castGeneration
	st.mu.Unlock()
	srv.mu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("旧回调未退出")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.castGeneration == old.generation || generation != st.castGeneration || st.biteTimer != timer || !st.BiteAt.Equal(due) || time.Until(st.BiteAt) < 19*time.Second {
		t.Fatalf("旧回调覆盖新杆timer: generation=%d/%d timerSame=%v due=%v want=%v", st.castGeneration, old.generation, st.biteTimer == timer, st.BiteAt, due)
	}
}

// 同一杆内重新排期也必须拒绝已经启动的旧ticket。
func TestOldBiteTicketCannotReplaceNewDeadline(t *testing.T) {
	srv, sess, st := timerTestServer(t)
	st.mu.Lock()
	old := fishingTimerTicket{st.castGeneration, st.biteTicket}
	due := time.Now().Add(30 * time.Second)
	srv.armBiteTimerLocked(sess.Userid, st, due)
	timer := st.biteTimer
	st.mu.Unlock()
	srv.onBiteTimerTicket(sess.Userid, old)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.biteTimer != timer || !st.BiteAt.Equal(due) {
		t.Fatal("同杆旧ticket清掉了新timer")
	}
}

// 14/12重推必须可取消，且已排队的旧鱼回调不能推送新一杆的鱼。
func TestQueuedOldPendingTimerCannotPushNewCastFish(t *testing.T) {
	srv, sess, st := timerTestServer(t)
	oldFish := &RolledFish{FishGUID: "11111111111111111111111111111111", Species: "perch", WeightG: 100}
	st.mu.Lock()
	st.Pending = oldFish
	st.PushSent = true
	st.mu.Unlock()
	args := proto.Args524(wiregen.MustMakeObj("lhicjpmglbo", map[int]*proto.Value{0: proto.U32(3)}))
	if _, ok := hFishingLeft(&Ctx{Sess: sess, Tree: args, Log: logging.Discard()}); !ok {
		t.Fatal("14/12未处理")
	}
	st.mu.Lock()
	old := fishingTimerTicket{st.castGeneration, st.pendingTicket}
	oldTimer := st.pendingTimer
	st.mu.Unlock()
	if oldTimer == nil {
		t.Fatal("重推timer未保存，无法取消")
	}
	srv.mu.Lock()
	started, done := make(chan struct{}), make(chan struct{})
	go func() { close(started); srv.repushPendingTicket(sess.Userid, old, oldFish); close(done) }()
	<-started
	srv.scheduleBite(sess, st)
	newFish := &RolledFish{FishGUID: "22222222222222222222222222222222", Species: "perch", WeightG: 200}
	st.mu.Lock()
	st.Pending = newFish
	st.PushSent = true
	timer := st.biteTimer
	st.mu.Unlock()
	stoppedByRecast := !oldTimer.Stop()
	srv.mu.Unlock()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("旧重推回调未退出")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if !stoppedByRecast || st.Pending != newFish || !st.PushSent || st.biteTimer != timer || st.pendingTimer != nil {
		t.Fatalf("旧重推干扰新杆: oldStopped=%v sameFish=%v sent=%v timerSame=%v retry=%v", stoppedByRecast, st.Pending == newFish, st.PushSent, st.biteTimer == timer, st.pendingTimer != nil)
	}
	srv.callMu.Lock()
	defer srv.callMu.Unlock()
	if srv.callSeq[sess.Token] != 0 {
		t.Fatal("旧回调又推了新一杆的鱼")
	}
}

func TestRodBiteTimerWaitsBeforeUsingArmedFish(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rig     int64
		inWater bool
		wait    time.Duration
	}{
		{"未入水", rigTypeFloatTest, false, 0},
		{"钓组未就位", rigTypeMethodTest, true, time.Second},
		{"路亚未操竿", rigTypeLureTest, true, 500 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newRigTestServer(t)
			sess := registerBiteTestSession(t, s, 502, nil)
			s.tunCache = map[string]float64{"bite_delay_fixed": 1, tunableLureCastHitPercent: 100}
			s.tunAt = time.Now()
			fish := &RolledFish{Species: "perch"}
			st := &FishState{CastActive: true, InWater: tc.inWater, RigType: tc.rig,
				CastTs: time.Now().Add(-4 * time.Second), TickSeen: true, Armed: fish, PushSent: true}
			st.mu.Lock()
			due := time.Now().Add(time.Hour)
			s.armBiteTimerLocked(sess.Userid, st, due)
			ticket := fishingTimerTicket{st.castGeneration, st.biteTicket}
			st.mu.Unlock()

			before := time.Now()
			s.onRodBiteTimerTicket(sess.Userid, st, ticket)
			st.mu.Lock()
			defer st.mu.Unlock()
			defer st.cancelBiteTimerLocked()
			if st.Armed != fish || st.Pending != nil || st.Resolved || st.castGeneration != ticket.generation {
				t.Fatal("等待期间不应消费指定鱼或结束本杆")
			}
			if !tc.inWater {
				if !st.NeedBite || st.biteTimer != nil || !st.BiteAt.Equal(due) || st.biteTicket != ticket.sequence+1 {
					t.Fatal("未入水应保留原时刻，撤销定时器并挂起咬钩")
				}
				return
			}
			if st.NeedBite || st.biteTimer == nil || st.biteTicket != ticket.sequence+2 ||
				st.BiteAt.Before(before.Add(tc.wait)) || st.BiteAt.After(time.Now().Add(tc.wait)) {
				t.Fatalf("应顺延 %v，实际到期时刻 %v", tc.wait, st.BiteAt)
			}
		})
	}
}

func TestRodBiteTimerBaitAndMarineGateOrder(t *testing.T) {
	s, _ := newRigTestServer(t)
	sess := registerBiteTestSession(t, s, 503, nil)
	rod, err := s.CreateItem(t.Context(), sess.Userid, "tele_10180_4", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	s.tunCache = map[string]float64{"marine_layer_enabled": 1, "marine_layer_bite_min_layer": .6, "bite_delay_fixed": 20}
	s.tunAt = time.Now()
	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	for _, tc := range []struct {
		name, gear, message string
		retry               bool
	}{
		{"无饵优先结束", rod.GUID, "咬钩到点但竿上无饵，按空竿处理", false},
		{"水层过浅重排", "", "海钓水层未达接口阈值，本轮不开口", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			st := &FishState{CastActive: true, InWater: true, GearGuid: tc.gear, RigType: rigTypeMarineTest,
				CastTs: time.Now().Add(-time.Minute), MarineLayerSeen: true, MarineLayer: .5, EmptyStreak: 3}
			s.onRodBiteTimerTicket(sess.Userid, st, fishingTimerTicket{})
			st.mu.Lock()
			defer st.mu.Unlock()
			defer st.cancelBiteTimerLocked()
			if !strings.Contains(logs.String(), tc.message) || st.Resolved == tc.retry || (st.biteTimer != nil) != tc.retry ||
				st.Pending != nil || st.EmptyStreak != 3 || !st.CastActive {
				t.Fatalf("咬钩门控结果异常: resolved=%v retry=%v empty=%d log=%s", st.Resolved, st.biteTimer != nil, st.EmptyStreak, logs.String())
			}
		})
	}
}

func TestRodBiteTimerPromisedLurePush(t *testing.T) {
	s, _ := newRigTestServer(t)
	conn, peer := cleanupTestTunnel(t, "bite-timer-lure")
	sess := registerBiteTestSession(t, s, 504, conn)
	s.tunCache = map[string]float64{tunableLureCastHitPercent: 100, "bite_probability": 0}
	s.tunAt = time.Now()
	received := receiveTestPush(peer, 14, 14)
	st := &FishState{CastActive: true, InWater: true, RigType: rigTypeLureTest, Loc: "unknown-map",
		GearGuid: "11111111111111111111111111111111", CastTs: time.Now().Add(-time.Minute),
		LureMotionMask: lureWorkingBitTest, LureTickAt: time.Now(), CastM: 23, EmptyStreak: 4,
		HoldMulti: true, PendingRepush: 2, Bonus: neutralFishingSkillBonus()}
	s.onRodBiteTimerTicket(sess.Userid, st, fishingTimerTicket{})
	st.mu.Lock()
	defer st.mu.Unlock()
	defer st.cancelBiteTimerLocked()
	defer st.cancelPendingTimerLocked()
	f := st.Pending
	if f == nil || !st.PushSent || !st.LureVoid || st.HoldMulti || st.EmptyStreak != 0 || st.PendingRepush != 0 ||
		f.CastM != 23 || !f.HappyHourKnown || f.BiteUnix == 0 || f.GearGUID != st.GearGuid {
		t.Fatalf("路亚承诺杆应绕过零开口率，命中后只派一口: pending=%v sent=%v void=%v", f, st.PushSent, st.LureVoid)
	}
	select {
	case env := <-received:
		if env == nil {
			t.Fatal("缺少 14/14")
		}
		v, _, err := proto.DecodeValue(env.Body, 0, s.Table())
		if err != nil || v.ArgCount() != 2 {
			t.Fatalf("14/14 解码失败: %v", err)
		}
		guid, weight := v.ArgItem(1).Field(0), v.ArgItem(1).Field(4)
		if guid.Hex != f.FishGUID || weight.U32() != uint32(f.WeightG) {
			t.Fatalf("14/14 与本杆待推鱼不一致: %s, %d", guid.Hex, weight.U32())
		}
	case <-time.After(time.Second):
		t.Fatal("等待 14/14 超时")
	}
}
