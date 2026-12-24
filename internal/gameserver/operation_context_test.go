package gameserver

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"rf4server/internal/store"
)

func TestOperationContextLifetime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sess := newProbeSess(&Server{ItemCatalog: rigCatalogProbe{}})
		db, cancelDB := newDBContext()
		defer cancelDB()
		time.Sleep(time.Second)
		push, cancelPush := sess.newPushContext()
		defer cancelPush()

		if store.ItemCatalogOwner(db) != 0 || store.ItemCatalogOwner(push) != sess.Userid {
			t.Fatal("只有会话操作应绑定当前玩家的物品目录")
		}
		if deadline, ok := db.Deadline(); !ok || time.Until(deadline) != 4*time.Second {
			t.Fatal("数据库操作应保留自己的 5 秒时限")
		}
		if deadline, ok := push.Deadline(); !ok || time.Until(deadline) != 5*time.Second || push.Err() != nil {
			t.Fatal("会话操作应从创建时独立计时")
		}
		cancelPush()
		if push.Err() != context.Canceled || db.Err() != nil {
			t.Fatalf("取消会话操作后 push=%v db=%v", push.Err(), db.Err())
		}
		<-db.Done()
		if db.Err() != context.DeadlineExceeded {
			t.Fatalf("数据库操作超时错误=%v", db.Err())
		}
	})
}

func TestDispatchReleasesContextAfterResponseOrReceiptFailure(t *testing.T) {
	srv, db := newReceiptTestServer(t, filepath.Join(t.TempDir(), "receipt.db"))
	defer db.Close()
	sess := newReceiptTestSession(t, srv, 1, "context-test")
	var operation context.Context
	var notified bool
	srv.dispatch.Register(250, 7, func(c *Ctx) ([]byte, bool) {
		operation, c.cancelAfterResponse = c.Sess.newPushContext()
		c.AfterResponse(func() {
			if err := operation.Err(); err != nil {
				t.Errorf("回执完成后执行通知时上下文已失效: %v", err)
			}
			notified = true
		})
		return emptyArgsBody(), true
	})
	sess.send(250, 7, 1, emptyArgsBody(), 0)
	if !notified || operation.Err() != context.Canceled {
		t.Fatal("应在应答后执行通知并释放上下文")
	}

	// 让回执落库失败，验证未执行的通知也会被清理。
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_receipt BEFORE UPDATE ON request_receipts
		BEGIN SELECT RAISE(ABORT, 'test receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	operation, notified = nil, false
	sess.send(250, 7, 2, emptyArgsBody(), 0)
	if notified || operation == nil || operation.Err() != context.Canceled {
		t.Fatal("落库失败时应跳过通知并释放上下文")
	}
}
