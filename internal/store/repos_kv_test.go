package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestKVGetSetContract(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := t.Context()
	const key = "test:kv"
	if v, ok, err := db.KVGet(ctx, key); v != "" || ok || err != sql.ErrNoRows {
		t.Fatalf("missing = %q, %v, %v", v, ok, err)
	}
	for _, want := range []string{"", "first", "second"} {
		if err := db.KVSet(ctx, key, want); err != nil {
			t.Fatal(err)
		}
		if v, ok, err := db.KVGet(ctx, key); v != want || !ok || err != nil {
			t.Fatalf("KVGet = %q, %v, %v, want %q", v, ok, err, want)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if v, ok, err := db.KVGet(canceled, key); v != "" || ok || err != context.Canceled {
		t.Fatalf("canceled = %q, %v, %v", v, ok, err)
	}
}

func TestKVReceiptLockAndRollback(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const key = "test:receipt"
	if err := db.KVSet(ctx, key, "old"); err != nil {
		t.Fatal(err)
	}
	// 用触发器确认空更新确实执行，且随后读取的仍是同一事务。
	if _, err := db.SQL.Exec(`CREATE TRIGGER kv_locked AFTER UPDATE OF v ON kv
		WHEN OLD.k='test:receipt' AND NEW.v=OLD.v
		BEGIN INSERT INTO kv(k,v) VALUES('test:lock','seen'); END`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := KVLockTx(ctx, tx, "test:missing"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := KVGetTx(ctx, tx, "test:missing"); v != "" || ok || err != sql.ErrNoRows {
		t.Fatalf("missing = %q, %v, %v", v, ok, err)
	}
	if err := KVLockTx(ctx, tx, key); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := KVGetTx(ctx, tx, "test:lock"); v != "seen" || !ok || err != nil {
		t.Fatalf("lock = %q, %v, %v", v, ok, err)
	}
	if err := KVInsertTx(ctx, tx, key, "duplicate"); err == nil {
		t.Fatal("duplicate receipt accepted")
	}
	if v, ok, err := KVGetTx(ctx, tx, key); v != "old" || !ok || err != nil {
		t.Fatalf("receipt = %q, %v, %v", v, ok, err)
	}
	if err := KVSetTx(ctx, tx, key, "new"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := KVGetTx(ctx, tx, key); v != "new" || !ok || err != nil {
		t.Fatalf("updated = %q, %v, %v", v, ok, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := db.KVGet(ctx, key); v != "old" || !ok || err != nil {
		t.Fatalf("after rollback = %q, %v, %v", v, ok, err)
	}
	if _, _, err := db.KVGet(ctx, "test:lock"); err != sql.ErrNoRows {
		t.Fatalf("lock trigger after rollback = %v", err)
	}
	if _, _, err := KVGetTx(ctx, tx, key); err != sql.ErrTxDone {
		t.Fatalf("closed transaction = %v", err)
	}
}

func TestKVConflictAndConditionalDelete(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := t.Context()
	expectRows := func(want int64) func(sql.Result, error) {
		return func(res sql.Result, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			if n, err := res.RowsAffected(); err != nil || n != want {
				t.Fatalf("RowsAffected = %d, %v, want %d", n, err, want)
			}
		}
	}
	oneRow, noRows := expectRows(1), expectRows(0)
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	oneRow(KVInsertMarkerTx(ctx, tx, "test:marker"))
	noRows(KVInsertMarkerTx(ctx, tx, "test:marker"))
	oneRow(KVInsertIgnoreTx(ctx, tx, "test:gift", "granted"))
	noRows(KVInsertIgnoreTx(ctx, tx, "test:gift", "duplicate"))
	noRows(KVDeleteIfValueTx(ctx, tx, "test:gift", "duplicate"))
	oneRow(KVDeleteIfValueTx(ctx, tx, "test:gift", "granted"))
	if err := KVInsertTx(ctx, tx, "test:job", "pending"); err != nil {
		t.Fatal(err)
	}
	if err := KVDeleteTx(ctx, tx, "test:job"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.KVGet(ctx, "test:job"); err != sql.ErrNoRows {
		t.Fatalf("deleted job = %v", err)
	}
	noRows(db.KVDeleteIfValue(ctx, "test:marker", "0"))
	oneRow(db.KVDeleteIfValue(ctx, "test:marker", "1"))
}

func TestKVGlobAndCooldowns(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := t.Context()
	if err := db.SetFreeMealDay(ctx, "test:day", "10"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTackleAidTime(ctx, "test:aid", "invalid"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.KVGetInt64(ctx, "test:aid"); err == nil {
		t.Fatal("invalid time accepted")
	}
	if err := db.SetTackleAidTime(ctx, "test:aid", "42"); err != nil {
		t.Fatal(err)
	}
	if v, err := db.KVGetInt64(ctx, "test:aid"); v != 42 || err != nil {
		t.Fatalf("time = %d, %v", v, err)
	}
	rows, err := db.KVEntriesGlob(ctx, "test:[ad]*")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for _, want := range [][2]string{{"test:aid", "42"}, {"test:day", "10"}} {
		var k, v string
		if !rows.Next() {
			t.Fatalf("missing %v, err = %v", want, rows.Err())
		}
		if err := rows.Scan(&k, &v); err != nil || k != want[0] || v != want[1] {
			t.Fatalf("entry = %q, %q, %v", k, v, err)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("unexpected extra row or error = %v", rows.Err())
	}
}
