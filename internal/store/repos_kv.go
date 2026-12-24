package store

import (
	"context"
	"database/sql"
)

// KVReader 允许同时从连接池和已有事务读开关。
type KVReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

const kvGetSQL = `SELECT v FROM kv WHERE k=?`

// KVGet 保留缺行错误，已存在的空串仍返回 true。
func (d *DB) KVGet(ctx context.Context, key string) (string, bool, error) {
	return KVGetFrom(ctx, d.SQL, key)
}

// KVGetTx 只在调用方的事务内读取，不主动取写锁。
func KVGetTx(ctx context.Context, tx *sql.Tx, key string) (string, bool, error) {
	return KVGetFrom(ctx, tx, key)
}

// KVGetFrom 使用调用方提供的查询连接，缺行返回 "", false, sql.ErrNoRows。
func KVGetFrom(ctx context.Context, q KVReader, key string) (string, bool, error) {
	var v string
	err := q.QueryRowContext(ctx, kvGetSQL, key).Scan(&v)
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// KVGetInt64 直接由 database/sql 将值扫描到 int64。
func (d *DB) KVGetInt64(ctx context.Context, key string) (int64, error) {
	var v int64
	err := d.SQL.QueryRowContext(ctx, kvGetSQL, key).Scan(&v)
	return v, err
}

// KVLockTx 先用空更新取得 SQLite 写锁。回执必须在同一事务中随后读取。
func KVLockTx(ctx context.Context, tx *sql.Tx, key string) error {
	_, err := tx.ExecContext(ctx, `UPDATE kv SET v=v WHERE k=?`, key)
	return err
}

// KVInsertTx 写入新值，重复键由数据库返回冲突错误。
func KVInsertTx(ctx context.Context, tx *sql.Tx, key, value string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?,?)`, key, value)
	return err
}

// KVInsertIgnoreTx 保留 INSERT OR IGNORE，由调用方检查 RowsAffected。
func KVInsertIgnoreTx(ctx context.Context, tx *sql.Tx, key, value string) (sql.Result, error) {
	return tx.ExecContext(ctx, `INSERT OR IGNORE INTO kv(k,v) VALUES(?,?)`, key, value)
}

// KVInsertMarkerTx 固定写入 '1'，只忽略键冲突。
func KVInsertMarkerTx(ctx context.Context, tx *sql.Tx, key string) (sql.Result, error) {
	return tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?,'1') ON CONFLICT(k) DO NOTHING`, key)
}

// KVSet 写共享键值。
func (d *DB) KVSet(ctx context.Context, key, value string) error {
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO kv(k, v) VALUES(?,?) ON CONFLICT (k) DO UPDATE SET v=?`,
		key, value, value)
	return err
}

// KVSetTx 在已有事务中使用插入值更新重复键。
func KVSetTx(ctx context.Context, tx *sql.Tx, key, value string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, key, value)
	return err
}

// SetFreeMealDay 写入免费餐领取日。
func (d *DB) SetFreeMealDay(ctx context.Context, key, day string) error {
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, key, day)
	return err
}

// SetTackleAidTime 写入备用渔具领取时间。
func (d *DB) SetTackleAidTime(ctx context.Context, key, timestamp string) error {
	_, err := d.SQL.ExecContext(ctx, `INSERT INTO kv(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, key, timestamp)
	return err
}

// KVDeleteTx 删除指定键，缺行仍成功。
func KVDeleteTx(ctx context.Context, tx *sql.Tx, key string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE k=?`, key)
	return err
}

// KVDeleteIfValueTx 仅在值未变化时删除，由调用方检查受影响行数。
func KVDeleteIfValueTx(ctx context.Context, tx *sql.Tx, key, value string) (sql.Result, error) {
	return kvDeleteIfValue(ctx, tx, key, value)
}

// KVDeleteIfValue 在事务外清理仍与已读快照一致的记录。
func (d *DB) KVDeleteIfValue(ctx context.Context, key, value string) (sql.Result, error) {
	return kvDeleteIfValue(ctx, d.SQL, key, value)
}

func kvDeleteIfValue(ctx context.Context, q dbtx, key, value string) (sql.Result, error) {
	return q.ExecContext(ctx, "DELETE FROM kv WHERE k=? AND v=?", key, value)
}

// KVKeysGlob 只查询匹配的键。调用方传入完整 GLOB 模式并负责关闭结果集。
func (d *DB) KVKeysGlob(ctx context.Context, pattern string) (*sql.Rows, error) {
	return d.SQL.QueryContext(ctx, "SELECT k FROM kv WHERE k GLOB ?", pattern)
}

// KVValuesGlob 只查询匹配的值，调用方负责关闭结果集。
func (d *DB) KVValuesGlob(ctx context.Context, pattern string) (*sql.Rows, error) {
	return d.SQL.QueryContext(ctx, "SELECT v FROM kv WHERE k GLOB ?", pattern)
}

// KVEntriesGlob 按键升序查询键值对，调用方负责关闭结果集。
func (d *DB) KVEntriesGlob(ctx context.Context, pattern string) (*sql.Rows, error) {
	return d.SQL.QueryContext(ctx, "SELECT k,v FROM kv WHERE k GLOB ? ORDER BY k", pattern)
}
