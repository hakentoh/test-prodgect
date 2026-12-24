package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
)

const DefaultIPUIDFile = "gateway_ip_uids.json"

// ImportIPUIDs 在网关和后台开始受理请求前导入旧映射。文件只读，避免多个进程
// 各自覆写旧快照。重复导入须与现有映射一致，冲突时保留原库和原文件供核对。
func (d *DB) ImportIPUIDs(ctx context.Context, path string, base int64) error {
	if path == "" {
		path = DefaultIPUIDFile
	}
	if base <= 0 {
		base = 1000001
	}
	data, err := os.ReadFile(path)
	var old map[string]int64
	if err == nil {
		if err := json.Unmarshal(data, &old); err != nil {
			return fmt.Errorf("解析 IP 映射 %s: %w", path, err)
		}
		if old == nil {
			return fmt.Errorf("IP 映射 %s 必须为 JSON 对象", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO kv(k,v) VALUES('userid_start',?)
        ON CONFLICT(k) DO UPDATE SET v=excluded.v`, strconv.FormatInt(base, 10)); err != nil {
		return err
	}
	// 本机固定 UID 也不能指向已经发给其他 IP 或独立账号的存档。
	var occupied bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM gw_ip_uid WHERE userid=?1) OR `+independentAccountExists, base).Scan(&occupied); err != nil {
		return err
	}
	if occupied {
		return fmt.Errorf("本机 userid_start=%d 已被其他 IP 或独立账号占用，请核对网关配置", base)
	}
	for host, uid := range old {
		if host == "" || uid <= 0 || uid == base {
			return fmt.Errorf("非法旧 IP 映射 %q → %d", host, uid)
		}
		// 已有账号只允许通过旧档补绑与 IP 共享 UID。历史撞号无法自动判定归属。
		var saved int64
		err := tx.QueryRowContext(ctx, `INSERT INTO gw_ip_uid(host,userid)
            SELECT ?2,?1 WHERE NOT `+independentAccountExists+`
            ON CONFLICT(host) DO UPDATE SET userid=excluded.userid WHERE userid=excluded.userid
            RETURNING userid`, uid, host).Scan(&saved)
		if err != nil {
			return fmt.Errorf("旧 IP 映射 %q → %d 存在冲突或导入失败，请核对 %s: %w", host, uid, path, err)
		}
	}
	return tx.Commit()
}

// 补绑时账号与 bind 日志在同一事务写入。没有对应记录时，按独立账号保护。
const independentAccountExists = `EXISTS(SELECT 1 FROM gw_account a WHERE a.userid=?1
    AND NOT EXISTS(SELECT 1 FROM gw_account_log l WHERE l.userid=a.userid
        AND l.username=a.username AND l.action='bind' AND l.ts=a.created_ts))`

// nextFreeUserid 仅在持有写锁时调用。账号和设备从各自的起点查找，共享占用集合。
func nextFreeUserid(ctx context.Context, tx *sql.Tx, next int64) (int64, error) {
	for next > 0 {
		var occupied bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM profile WHERE uid=?1)
            OR EXISTS(SELECT 1 FROM gw_account WHERE userid=?1)
            OR EXISTS(SELECT 1 FROM gw_ip_uid WHERE userid=?1)
            OR EXISTS(SELECT 1 FROM kv WHERE k=?2 OR (k='userid_start' AND CAST(v AS INTEGER)=?1))`,
			next, PlayerDeletedKey(next)).Scan(&occupied); err != nil {
			return 0, err
		}
		if !occupied {
			return next, nil
		}
		next++
	}
	return 0, errors.New("没有可用的玩家 UID")
}

// UseridForIP 在首次签发登录凭据之前即持久保留 UID，不能等到游戏服创建 profile。
func (d *DB) UseridForIP(ctx context.Context, host string, base int64) (int64, error) {
	var uid int64
	err := d.SQL.QueryRowContext(ctx, `SELECT userid FROM gw_ip_uid WHERE host=?`, host).Scan(&uid)
	if !errors.Is(err, sql.ErrNoRows) {
		return uid, err
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// 另一进程可能已在第一次查询后登记同一 IP。用写语句重新检查，避免快照升级。
	err = tx.QueryRowContext(ctx, `UPDATE gw_ip_uid SET userid=userid WHERE host=? RETURNING userid`, host).Scan(&uid)
	if err == nil {
		return uid, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(userid),0) FROM gw_ip_uid`).Scan(&last); err != nil {
		return 0, err
	}
	uid, err = nextFreeUserid(ctx, tx, max(base, last)+1)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO gw_ip_uid(host,userid) VALUES(?,?)`, host, uid); err != nil {
		return 0, err
	}
	return uid, tx.Commit()
}
