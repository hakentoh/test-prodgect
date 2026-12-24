package gameserver

import (
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 同一文件的另一个连接正在写入时，扣料和按槽补挂都必须等它提交后再读快照。
func TestBaitWaitsForConcurrentWriter(t *testing.T) {
	s, rod, _, source, child := refillFixture(t, false, 4)
	ctx := t.Context()
	other, err := store.Open(s.DB.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	withWriter := func(action func() error) {
		t.Helper()
		tx, err := other.SQL.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `INSERT INTO rod_setting(guid,key,value,updated_ts)
			VALUES(?, 'other_writer','1',1) ON CONFLICT(guid,key) DO UPDATE SET updated_ts=updated_ts+1`, rod); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- action() }()
		select {
		case err := <-done:
			t.Fatalf("另一连接仍持有写锁时事务提前结束: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("释放写锁后事务未完成")
		}
	}
	_, bait := baitTestMount(t, s, rod, "worm_01", 2, 350)
	withWriter(func() error {
		_, err := s.consumeBaitEvent(ctx, 1000001, rod, "bite", []string{bait}, false)
		return err
	})
	withWriter(func() error {
		_, err := s.consumeBaitEvent(ctx, 1000001, rod, "cast", []string{child}, true)
		return err
	})
	withWriter(func() error {
		_, err := s.reloadSlotBait(ctx, 1000001, rod)
		return err
	})
	if row, err := s.DB.GetItemByGUID(ctx, source); err != nil || row == nil || baitQuantity(row) != 2 {
		t.Fatalf("初次挂载和补挂各预留一份，应剩 2 份: %+v %v", row, err)
	}
}

func TestBaitReloadAfterReelInFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sub        int
		failRefill bool
	}{
		{"keep", 5, false},
		{"release", 6, false},
		{"keepAfterRefillFailure", 5, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const uid = 1000001
			ctx := t.Context()
			s, db := newRigTestServer(t)
			t.Cleanup(func() { stopFishingRecoveryTimers(s) })
			rod := baitTestRod(t, s)
			mountHookForBaitTest(t, s, rod, 0)
			source, child := baitTestMount(t, s, rod, "worm_01", 5, 350)
			addFishingRecoverySession(s, uid, 962)
			sess := s.liveSessionByUID(uid)
			fish := &RolledFish{FishGUID: newFishGUID(), Species: "c.roach", Grade: 2,
				WeightG: 300, LengthM: 0.24, BaitsKnown: true, BaitGUIDs: child}
			st := s.fishingStateForRod(uid, rod)
			st.mu.Lock()
			st.GearGuid, st.Loc, st.Bait = rod, "unknown-map", "worm_01"
			st.Pending, st.Hooked, st.CastActive, st.InWater = fish, true, true, true
			st.mu.Unlock()

			// 只让 14/4 的扣饵或补挂回滚，渔获照常结算。
			trigger := "BEFORE INSERT ON txn WHEN NEW.kind='bait_bite'"
			wantMounted := 1
			if tc.failRefill {
				trigger = "BEFORE UPDATE OF qty ON item WHEN OLD.container='backpack' AND NEW.qty < OLD.qty"
				wantMounted = 0
			}
			if _, err := db.SQL.Exec("CREATE TEMP TRIGGER fail_bait " + trigger + " BEGIN SELECT RAISE(ABORT,'bait failed'); END"); err != nil {
				t.Fatal(err)
			}
			request := func(sub int) {
				t.Helper()
				c := &Ctx{Sess: sess, Main: 14, Sub: sub, ExpectResponse: true, Log: logging.Discard(),
					Tree: proto.Args(proto.S("524"), proto.Guid(rod), proto.Guid(fish.FishGUID))}
				handler := s.fishingEndSettle
				switch sub {
				case 5:
					handler = s.fishingKeep
				case 6:
					handler = s.fishingRelease
				}
				if body, ok := handler(c); !ok || len(body) == 0 {
					t.Fatalf("14/%d 未正常响应", sub)
				}
				for _, fn := range c.afterResponse {
					fn()
				}
			}
			request(4)
			if _, err := db.SQL.Exec("DROP TRIGGER fail_bait"); err != nil {
				t.Fatal(err)
			}
			if got := len(s.currentBaits(ctx, rod)); got != wantMounted {
				t.Fatalf("收竿后钩上饵数 = %d，期望 %d", got, wantMounted)
			}
			if row, err := db.GetItemByGUID(ctx, source); err != nil || row == nil || baitQuantity(row) != 4 {
				t.Fatalf("失败时不应预留新饵: %+v %v", row, err)
			}

			request(tc.sub)
			if got := s.currentBaits(ctx, rod); len(got) != 1 || got[0] != "worm_01" {
				t.Fatalf("14/%d 后应已补挂同种饵，实际 %v", tc.sub, got)
			}
			replacement, ok := s.biteBaitSnapshot(ctx, rod)
			if !ok || replacement == "" || replacement == child {
				t.Fatalf("应挂新饵，原饵=%s 当前=%s", child, replacement)
			}
			request(tc.sub)
			if got, ok := s.biteBaitSnapshot(ctx, rod); !ok || got != replacement {
				t.Fatalf("重放后挂饵变动: %s -> %s", replacement, got)
			}
			if row, err := db.GetItemByGUID(ctx, source); err != nil || row == nil || baitQuantity(row) != 3 {
				t.Fatalf("补挂和重放后应剩 3 份: %+v %v", row, err)
			}
			var receipts, pending int
			err := db.SQL.QueryRow(`SELECT (SELECT COUNT(*) FROM txn WHERE uid=? AND kind='bait_bite' AND guid=?),
				(SELECT COUNT(*) FROM rod_setting WHERE guid=? AND key LIKE 'rebait:%')`, uid, fish.FishGUID, rod).Scan(&receipts, &pending)
			if err != nil || receipts != 1 || pending != 0 {
				t.Fatalf("回执=%d 待补挂=%d err=%v", receipts, pending, err)
			}
		})
	}
}
