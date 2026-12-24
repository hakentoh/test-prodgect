package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Account 玩家登录账号（gw_account 表行）。
//
// PasswordSHA1 是 SHA1(明文密码) 的十六进制小写串：4.0.25034 客户端
// 登录时只上报这个值，服务端拿不到明文，因此只能按同值比对。
//
// 账号由管理员在后台创建；玩家不能自助注册。它与后台 administator 表
// （admin_user）完全独立，玩家账号不具备任何后台权限。
type Account struct {
	Userid       int64
	Username     string
	PasswordSHA1 string
	CreatedTS    float64
	Status       string
	Note         string
	CreatedBy    string
	UpdatedTS    float64
	// 后台回执与账号同一快照，避免按 UID 二次查询时读到重建的角色。
	InstanceID      string
	ProfileInstance string
	HasProfile      bool
	ProfileName     string
	ProfileLevel    int64
}

// 账号状态取值。只有 active 的账号能登录游戏。
const (
	AccountStatusActive   = "active"
	AccountStatusDisabled = "disabled"
)

// AccountUIDOffset 账号 UID 相对 userid_start 的偏移。
// 旧逻辑按来源 IP 发的 UID 从 userid_start(+1) 起；账号 UID 从 +1000 起，
// 偏移量只决定发号起点，仍需逐个排除既有账号、档案与保留的 UID。
const AccountUIDOffset = 1000

// ErrAccountExists 用户名已被占用（大小写不敏感）。
var ErrAccountExists = errors.New("用户名已被注册")

// ErrAccountAlreadyBound 表示该档案已有登录账号，不能覆盖原凭据。
var ErrAccountAlreadyBound = errors.New("该档案已设置登录账号")

// ErrAccountNotFound 账号不存在。
var ErrAccountNotFound = errors.New("账号不存在")

const accountUIDSeqKey = "account_uid_seq"

// AccountInput 是创建玩家账号的入参。
type AccountInput struct {
	Username     string
	PasswordSHA1 string
	Note         string
	CreatedBy    string
	Nickname     string
}

// CreateAccount 创建玩家账号并在事务内分配固定 UID。
//
// 分配基数是 userid_start+AccountUIDOffset，之后由 kv.account_uid_seq 单调递增；
// 用户名唯一约束冲突时返回 ErrAccountExists。整个「读计数器→分配→写回」都在
// 同一事务内完成，否则并发建号会让两名玩家拿到同一个 UID、共用一份档案与背包。
func (d *DB) CreateAccount(ctx context.Context, in AccountInput, useridStart int64) (*Account, error) {
	username := strings.TrimSpace(in.Username)
	if username == "" || in.PasswordSHA1 == "" {
		return nil, fmt.Errorf("账号名或密码为空")
	}

	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	next, err := nextAccountUserid(ctx, tx, useridStart)
	if err != nil {
		return nil, err
	}

	now := float64(time.Now().Unix())
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO gw_account(userid, username, password_sha1, created_ts, status, note, created_by, updated_ts)
		VALUES(?,?,?,?,?,?,?,?)`,
		next, username, in.PasswordSHA1, now, AccountStatusActive,
		strings.TrimSpace(in.Note), strings.TrimSpace(in.CreatedBy), now); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrAccountExists
		}
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO kv(k, v) VALUES(?, ?) ON CONFLICT (k) DO UPDATE SET v=?`,
		accountUIDSeqKey, strconv.FormatInt(next, 10), strconv.FormatInt(next, 10)); err != nil {
		return nil, err
	}
	profileName := strings.TrimSpace(in.Nickname)
	if profileName == "" {
		profileName = username
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO profile(uid, name, created_ts, updated_ts)
		VALUES(?, ?, ?, ?)`,
		next, profileName, now, now); err != nil {
		return nil, err
	}
	account, err := readAccountTx(ctx, tx, next)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return account, nil
}

// BindAccount 为已有档案首次设置登录凭据。只写身份和审计，不分配 UID 或修改档案。
func (d *DB) BindAccount(ctx context.Context, uid int64, instance string, in AccountInput) (*Account, error) {
	username := strings.TrimSpace(in.Username)
	if uid <= 0 || username == "" || in.PasswordSHA1 == "" {
		return nil, fmt.Errorf("缺少玩家 UID、账号名或密码")
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if err := CheckProfileTargetTx(ctx, tx, uid, instance); err != nil {
		return nil, err
	}
	now := float64(time.Now().Unix())
	res, err := tx.ExecContext(ctx, `
        INSERT INTO gw_account(userid, username, password_sha1, created_ts, status, note, created_by, updated_ts)
        VALUES(?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
		uid, username, in.PasswordSHA1, now, AccountStatusActive, strings.TrimSpace(in.Note), in.CreatedBy, now)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		var bound bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM gw_account WHERE userid=?)`, uid).Scan(&bound); err != nil {
			return nil, err
		}
		if bound {
			return nil, ErrAccountAlreadyBound
		}
		return nil, ErrAccountExists
	}
	account, err := readAccountTx(ctx, tx, uid)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO gw_account_log(userid, username, action, actor, detail, ts)
		VALUES(?, ?, 'bind', ?, '为已有档案设置登录账号', ?)`, uid, username, in.CreatedBy, now); err != nil {
		return nil, err
	}
	if err := d.AuditLogWriteTx(ctx, tx, in.CreatedBy, "player_account_bind", username, fmt.Sprintf(`{"userid":%d}`, uid)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return account, nil
}

// isUniqueViolation 判断错误是否为唯一约束冲突（modernc.org/sqlite 的报错文案）。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique") || strings.Contains(msg, "constraint failed")
}

// nextAccountUserid 在事务内分配账号 UID：
// 基数为 userid_start+AccountUIDOffset，之后由 kv.account_uid_seq 单调递增。
func nextAccountUserid(ctx context.Context, tx *sql.Tx, useridStart int64) (int64, error) {
	next := useridStart + AccountUIDOffset
	if useridStart <= 0 {
		next = 1 + AccountUIDOffset
	}
	if next <= 0 {
		next = AccountUIDOffset
	}
	// 先取得写锁，再读计数器与占用状态，避免跨进程并发发号时升级快照。
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO kv(k,v) VALUES(?, '0')`, accountUIDSeqKey); err != nil {
		return 0, err
	}
	var seq string
	if err := tx.QueryRowContext(ctx, `SELECT v FROM kv WHERE k=?`, accountUIDSeqKey).Scan(&seq); err == nil {
		if n, convErr := strconv.ParseInt(seq, 10, 64); convErr == nil && n+1 > next {
			next = n + 1
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	return nextFreeUserid(ctx, tx, next)
}

const accountQuery = `SELECT a.userid, a.username, a.password_sha1, a.created_ts,
    a.status, a.note, a.created_by, a.updated_ts, COALESCE(ai.v,''), COALESCE(pi.v,''),
    p.uid IS NOT NULL, COALESCE(p.name,''), COALESCE(p.level,0)
    FROM gw_account a LEFT JOIN profile p ON p.uid=a.userid
    LEFT JOIN kv ai ON ai.k='account-instance/' || a.userid
    LEFT JOIN kv pi ON pi.k='profile-instance:' || p.uid`

func scanAccount(row interface{ Scan(...any) error }) (*Account, error) {
	var a Account
	if err := row.Scan(&a.Userid, &a.Username, &a.PasswordSHA1, &a.CreatedTS,
		&a.Status, &a.Note, &a.CreatedBy, &a.UpdatedTS, &a.InstanceID, &a.ProfileInstance,
		&a.HasProfile, &a.ProfileName, &a.ProfileLevel); err != nil {
		return nil, err
	}
	return &a, nil
}

func readAccountTx(ctx context.Context, tx *sql.Tx, uid int64) (*Account, error) {
	return scanAccount(tx.QueryRowContext(ctx, accountQuery+" WHERE a.userid=?", uid))
}

// LookupAccountByUsername 按用户名查账号（列带 COLLATE NOCASE，大小写不敏感）。
func (d *DB) LookupAccountByUsername(ctx context.Context, username string) (*Account, bool, error) {
	row := d.SQL.QueryRowContext(ctx,
		accountQuery+" WHERE a.username=?", strings.TrimSpace(username))
	a, err := scanAccount(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return a, true, nil
}

// LookupAccountByUserid 按 UID 查账号；用于后台/个人中心展示账号名。
func (d *DB) LookupAccountByUserid(ctx context.Context, uid int64) (*Account, bool, error) {
	row := d.SQL.QueryRowContext(ctx,
		accountQuery+" WHERE a.userid=?", uid)
	a, err := scanAccount(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return a, true, nil
}

// ListAccounts 列出全部玩家账号（按 UID 升序），供后台账号管理页使用。
func (d *DB) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := d.SQL.QueryContext(ctx,
		accountQuery+" ORDER BY a.userid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Account, 0, 16)
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// AccountTarget 固定页面读取的两个实例。空字符串明确表示当时无档案，缺字段则拒绝。
type AccountTarget struct {
	AccountInstance string  `json:"account_instance"`
	ProfileInstance *string `json:"profile_instance"`
}

var ErrAccountChanged = errors.New("账号或档案已变化，请刷新后重新确认")

// lockAccountTx 先取写锁再核对页面快照，直至更新或删除及其副作用一并提交。
func lockAccountTx(ctx context.Context, tx *sql.Tx, uid int64, target *AccountTarget) (*Account, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE kv SET v=v WHERE k='account-instance/' || ?`, uid); err != nil {
		return nil, err
	}
	a, err := readAccountTx(ctx, tx, uid)
	if errors.Is(err, sql.ErrNoRows) {
		if target != nil {
			return nil, ErrAccountChanged
		}
		return nil, ErrAccountNotFound
	}
	if err != nil {
		return nil, err
	}
	if target != nil && (a.InstanceID == "" || a.InstanceID != target.AccountInstance || target.ProfileInstance == nil ||
		a.ProfileInstance != *target.ProfileInstance || a.HasProfile != (a.ProfileInstance != "")) {
		return nil, ErrAccountChanged
	}
	return a, nil
}

// AccountUpdate 是后台对玩家账号的部分更新；nil 表示该字段不变。
type AccountUpdate struct {
	Target       *AccountTarget // 后台请求必须提供页面快照。
	PasswordSHA1 *string
	Status       *string
	Note         *string
}

// UpdateAccount 更新玩家账号的密码/状态/备注，返回更新后的行。
// 用户名不可改（它是登录标识，改了等于换号）；不存在时返回 ErrAccountNotFound。
func (d *DB) UpdateAccount(ctx context.Context, userid int64, patch AccountUpdate, actor string) (*Account, error) {
	if userid <= 0 {
		return nil, ErrAccountNotFound
	}
	if patch.Status != nil {
		s := strings.TrimSpace(*patch.Status)
		if s != AccountStatusActive && s != AccountStatusDisabled {
			return nil, fmt.Errorf("账号状态只能是 active 或 disabled")
		}
		patch.Status = &s
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if patch.Target != nil {
		if _, err := lockAccountTx(ctx, tx, userid, patch.Target); err != nil {
			return nil, err
		}
	}
	now := float64(time.Now().Unix())
	sets := []string{"updated_ts=?"}
	args := []any{now}
	if patch.PasswordSHA1 != nil {
		if strings.TrimSpace(*patch.PasswordSHA1) == "" {
			return nil, fmt.Errorf("新密码为空")
		}
		sets = append(sets, "password_sha1=?")
		args = append(args, *patch.PasswordSHA1)
	}
	if patch.Status != nil {
		sets = append(sets, "status=?")
		args = append(args, *patch.Status)
	}
	if patch.Note != nil {
		sets = append(sets, "note=?")
		args = append(args, strings.TrimSpace(*patch.Note))
	}
	args = append(args, userid)
	res, err := tx.ExecContext(ctx,
		`UPDATE gw_account SET `+strings.Join(sets, ", ")+` WHERE userid=?`, args...)
	if err != nil {
		return nil, err
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, ErrAccountNotFound
	}
	// 后台改密或停用账号时吊销该账号所有网关令牌，防止旧登录会话或本地缓存继续生效。
	if patch.PasswordSHA1 != nil || (patch.Status != nil && *patch.Status == AccountStatusDisabled) {
		tokens, err := playerTokens(ctx, tx, userid)
		if err != nil {
			return nil, err
		}
		for _, token := range tokens {
			if _, err := tx.ExecContext(ctx, `DELETE FROM gw_token WHERE token=?`, token); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM gw_handoff WHERE token=?`, token); err != nil {
				return nil, err
			}
		}
	}
	updated, err := readAccountTx(ctx, tx, userid)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

// DeleteAccount 删除玩家登录账号并吊销其网关登录凭据。
//
// 仅删登录身份与网关 token；如需连带清空角色档案与存档数据，
// 请调用 DeleteAccountAndProfile 或由后台联动玩家删除流程。
func (d *DB) DeleteAccount(ctx context.Context, userid int64) (*Account, error) {
	if userid <= 0 {
		return nil, ErrAccountNotFound
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := d.DeleteAccountTx(ctx, tx, userid, nil)
	if err != nil {
		return nil, err
	}
	return existing, tx.Commit()
}

// DeleteAccountTx 必须与连带删档或投递删除指令在同一事务中完成。
func (d *DB) DeleteAccountTx(ctx context.Context, tx *sql.Tx, userid int64, target *AccountTarget) (*Account, error) {
	existing, err := lockAccountTx(ctx, tx, userid, target)
	if err != nil {
		return nil, err
	}
	// 游戏地区偏好跟随账号生命周期，但键不能使用 :uid 形式，否则删档会误删它。
	if _, err := tx.ExecContext(ctx, `DELETE FROM kv WHERE k=?`, "game-locale/"+strconv.FormatInt(userid, 10)); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM gw_account WHERE userid=?`, userid); err != nil {
		return nil, err
	}
	tokens, err := playerTokens(ctx, tx, userid)
	if err != nil {
		return nil, err
	}
	for _, token := range tokens {
		if _, err := tx.ExecContext(ctx, `DELETE FROM gw_token WHERE token=?`, token); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM gw_handoff WHERE token=?`, token); err != nil {
			return nil, err
		}
	}
	return existing, nil
}

// DeleteAccountAndProfile 离线时同事务删除账号与角色档案，删除失败时一并回滚。
func (d *DB) DeleteAccountAndProfile(ctx context.Context, userid int64) (*Account, bool, error) {
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	acc, err := d.DeleteAccountTx(ctx, tx, userid, nil)
	if err != nil {
		return nil, false, err
	}
	_, err = DeletePlayerProfileTx(ctx, tx, userid)
	if err != nil && !errors.Is(err, ErrPlayerNotFound) {
		return nil, false, err
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return nil, false, commitErr
	}
	return acc, err == nil, nil
}

// AccountLog 写一条账号生命周期日志；失败不影响业务。
func (d *DB) AccountLog(ctx context.Context, userid int64, username, action, actor, detail string) error {
	_, err := d.SQL.ExecContext(ctx, `
		INSERT INTO gw_account_log(userid, username, action, actor, detail, ts) VALUES(?,?,?,?,?,?)`,
		userid, username, action, actor, detail, float64(time.Now().Unix()))
	return err
}

// AccountLogRow 是账号生命周期日志的一行。
type AccountLogRow struct {
	ID       int64   `json:"id"`
	Userid   int64   `json:"userid"`
	Username string  `json:"username"`
	Action   string  `json:"action"`
	Actor    string  `json:"actor"`
	Detail   string  `json:"detail"`
	TS       float64 `json:"ts"`
}

// ListAccountLogs 读取账号生命周期日志（新→旧），userid<=0 时读全部。
func (d *DB) ListAccountLogs(ctx context.Context, userid int64, limit int) ([]AccountLogRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	query := `SELECT id, userid, username, action, actor, detail, ts FROM gw_account_log`
	args := []any{}
	if userid > 0 {
		query += ` WHERE userid=?`
		args = append(args, userid)
	}
	query += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.SQL.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AccountLogRow, 0, 32)
	for rows.Next() {
		var r AccountLogRow
		if err := rows.Scan(&r.ID, &r.Userid, &r.Username, &r.Action, &r.Actor, &r.Detail, &r.TS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
