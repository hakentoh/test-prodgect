package store

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
)

// openAccountTestDB 建一个迁移完毕的临时库。
func openAccountTestDB(t *testing.T) *DB {
	t.Helper()
	return openMigratedTestDB(t)
}

func profileInstance(t *testing.T, db *DB, uid int64) string {
	t.Helper()
	p, err := db.GetProfile(t.Context(), uid)
	if err != nil || p.InstanceID == "" {
		t.Fatalf("档案 %d 缺少实例标识，err=%v", uid, err)
	}
	return p.InstanceID
}

func TestProfileInstanceUpgradeAndRollback(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 72)
	ctx := t.Context()
	mustExec(t, db, `INSERT INTO profile(uid,name,level,xp,silver) VALUES(81,'旧角色',31,34567,45678);
        INSERT INTO item(uid,guid,item_id,qty) VALUES(81,'old-item','worm_01',9);
        CREATE TRIGGER reject_instance BEFORE INSERT ON schema_migrations WHEN NEW.version=118
        BEGIN SELECT RAISE(ABORT,'migration failed'); END`)
	if err := db.Migrate(); err == nil {
		t.Fatal("迁移登记失败必须回滚")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM profile WHERE uid=81 AND level=31`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM kv WHERE k='profile-instance:81'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name LIKE 'profile_instance_%'`, 0)
	mustExec(t, db, `DROP TRIGGER reject_instance`)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	instance := profileInstance(t, db, 81)
	// 模拟已建触发器但缺失迁移登记。重跑不能让仍有效的表单失效。
	mustExec(t, db, `DELETE FROM schema_migrations WHERE version=118`)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.BindAccount(ctx, 81, instance, AccountInput{Username: "old_player", PasswordSHA1: "test"}); err != nil {
		t.Fatal(err)
	}
	path := db.Path
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.Migrate(); err != nil {
		t.Fatal(err)
	}
	p, err := reopened.EnsureLoginProfile(ctx, 81)
	if err != nil || p.InstanceID != instance || p.Name != "旧角色" || p.Level != 31 || p.XP != 34567 || p.Silver != 45678 {
		t.Fatalf("升级绑定后重开档案有误，档案=%+v err=%v", p, err)
	}
	assertCount(t, reopened, `SELECT COUNT(*) FROM gw_account WHERE userid=81 AND username='old_player'`, 1)
	assertCount(t, reopened, `SELECT COUNT(*) FROM item WHERE uid=81 AND guid='old-item' AND qty=9`, 1)
}

func TestClaimedProfileDeleteAfterUpgrade(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 117)
	ctx := t.Context()
	mustExec(t, db, `INSERT INTO profile(uid,level) VALUES(81,31);
        INSERT INTO admin_queue(payload,created_ts) VALUES('invalid',1),('{"op":"delete_profile","uid":81}',2),('{"op":"kick","uid":82}',3)`)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	old := profileInstance(t, db, 81)
	mustExec(t, db, `DELETE FROM profile WHERE uid=81; INSERT INTO profile(uid) VALUES(81)`)
	current := profileInstance(t, db, 81)
	if old == current {
		t.Fatal("重建后实例标识未变")
	}
	if raw, ok, err := db.QueuePop(ctx); err != nil || !ok || raw != "invalid" {
		t.Fatalf("异常指令影响消费 %s %v", raw, err)
	}
	raw, ok, err := db.QueuePop(ctx)
	var cmd struct {
		Claim    string `json:"delete_claim"`
		Instance string `json:"profile_instance"`
	}
	if err != nil || !ok || json.Unmarshal([]byte(raw), &cmd) != nil || cmd.Instance != old || cmd.Claim == "" {
		t.Fatalf("升级改变了旧指令目标 %s %v", raw, err)
	}
	if raw, ok, err := db.QueuePop(ctx); err != nil || !ok || raw != `{"op":"kick","uid":82}` {
		t.Fatalf("执行中删档阻塞其他指令 %s %v", raw, err)
	}
	if _, err := db.DeleteClaimedProfile(ctx, 81, cmd.Claim); !errors.Is(err, ErrProfileChanged) {
		t.Fatalf("过期指令未拒绝 %v", err)
	}
	if _, err := db.BindAccount(ctx, 81, current, AccountInput{Username: "fresh", PasswordSHA1: "test"}); err != nil {
		t.Fatalf("重建后新档案不可用 %v", err)
	}
}

func TestBindAccountPreservesSave(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	const uid = 1000001
	mustExec(t, db, `INSERT INTO profile(uid,name,level,xp,silver,banned,created_ts,updated_ts) VALUES (?,'原角色',31,12345,51234,1,42,99)`, uid)
	mustExec(t, db, `INSERT INTO item(guid,uid,item_id,qty) VALUES ('old-item',?,'worm_01',9)`, uid)
	before, err := db.GetProfile(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	in := AccountInput{Username: "angler", PasswordSHA1: "test-hash", CreatedBy: "operator"}
	acc, err := db.BindAccount(ctx, uid, before.InstanceID, in)
	if err != nil || acc.Userid != uid || acc.Username != in.Username {
		t.Fatalf("绑定失败 %v", err)
	}
	if _, err := db.BindAccount(ctx, uid, before.InstanceID, in); !errors.Is(err, ErrAccountAlreadyBound) {
		t.Fatalf("重复绑定 %v", err)
	}
	after, err := db.GetProfile(ctx, uid)
	if err != nil || *before != *after {
		t.Fatalf("档案被修改 %+v -> %+v，err=%v", before, after, err)
	}
	for _, query := range []string{
		`SELECT count(*) FROM profile`,
		`SELECT count(*) FROM item WHERE uid=1000001 AND guid='old-item' AND qty=9`,
		`SELECT count(*) FROM gw_account_log WHERE userid=1000001 AND action='bind' AND actor='operator' AND detail NOT LIKE '%test-hash%'`,
		`SELECT count(*) FROM audit_log WHERE target='angler' AND action='player_account_bind' AND admin='operator' AND detail='{"userid":1000001}'`,
	} {
		if n := countRows(t, db, query); n != 1 {
			t.Fatalf("%s 记录数 %d", query, n)
		}
	}
	if n := countRows(t, db, `SELECT count(*) FROM kv WHERE k='account_uid_seq'`); n != 0 {
		t.Fatal("补绑推进了发号计数器")
	}
}

func TestBindAccountDeletedAndRollback(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	const uid = 1000001
	in := AccountInput{Username: "angler", PasswordSHA1: "test", CreatedBy: "admin"}
	mustExec(t, db, `INSERT INTO profile(uid) VALUES (1000001),(1000002)`)
	instance := profileInstance(t, db, uid)
	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.BindAccount(ctx, uid, instance, in); !errors.Is(err, ErrPlayerNotFound) {
		t.Fatalf("已删档仍能补绑 %v", err)
	}
	if countRows(t, db, `SELECT COUNT(*) FROM kv WHERE k=?`, PlayerDeletedKey(uid)) != 1 || countRows(t, db, `SELECT COUNT(*) FROM profile WHERE uid=?`, uid) != 0 {
		t.Fatal("补绑恢复了已删档案或清除了墓碑")
	}
	mustExec(t, db, `CREATE TRIGGER reject_bind BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT,'audit failed'); END`)
	if err := db.QueuePush(ctx, `{"op":"delete_profile","uid":1000002,"qty":"bad"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.BindAccount(ctx, 1000002, profileInstance(t, db, 1000002), in); err == nil {
		t.Fatal("审计失败应回滚")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM admin_queue`, 1)
	if countRows(t, db, `SELECT COUNT(*) FROM gw_account`) != 0 || countRows(t, db, `SELECT COUNT(*) FROM gw_account_log`) != 0 {
		t.Fatal("绑定或审计残留")
	}
}

func TestBindAccountConcurrentAndNewUID(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	mustExec(t, db, `INSERT INTO profile(uid) VALUES(1001001),(1001002)`)
	instance := profileInstance(t, db, 1001001)
	results := make(chan error, 2)
	for _, name := range []string{"angler1", "angler2"} {
		go func() {
			_, err := db.BindAccount(ctx, 1001001, instance, AccountInput{Username: name, PasswordSHA1: "test", CreatedBy: "admin"})
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrAccountAlreadyBound) {
		t.Fatalf("并发绑定结果 %v %v", first, second)
	}
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "fresh", PasswordSHA1: "test"}, 1000001)
	if err != nil || acc.Userid != 1001003 {
		t.Fatalf("发号必须跳过已绑及未绑旧档，err=%v", err)
	}
}

// TestCreateAccountAllocatesDistinctUids 断言连续建号的 UID 互不相同，
// 且从 userid_start+AccountUIDOffset 起单调递增。
//
// 「读计数器 → 分配 → 写回」必须全在一个事务里：拆开会让两名玩家拿到同一个
// UID，进而共用一份档案与背包。
func TestCreateAccountAllocatesDistinctUids(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	const start int64 = 1000001
	seen := map[int64]bool{}
	for i := 0; i < 8; i++ {
		acc, err := db.CreateAccount(ctx, AccountInput{
			Username:     "angler" + string(rune('a'+i)),
			PasswordSHA1: "x",
		}, start)
		if err != nil {
			t.Fatalf("建号失败: %v", err)
		}
		if seen[acc.Userid] {
			t.Fatalf("UID 重复: %d", acc.Userid)
		}
		seen[acc.Userid] = true
	}
	first := start + AccountUIDOffset
	if !seen[first] {
		t.Fatalf("第一个账号 UID 应为 %d，实际分配集合 %v", first, seen)
	}
}

// TestCreateAccountRejectsDuplicateUsername 断言重名（大小写不敏感）返回 ErrAccountExists。
func TestCreateAccountRejectsDuplicateUsername(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	if _, err := db.CreateAccount(ctx, AccountInput{Username: "Angler", PasswordSHA1: "x"}, 1000001); err != nil {
		t.Fatalf("首次建号失败: %v", err)
	}
	_, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "y"}, 1000001)
	if err != ErrAccountExists {
		t.Fatalf("重名建号应返回 ErrAccountExists，实际 %v", err)
	}
}

// TestAccountLookupIsCaseInsensitive 断言账号名大小写不敏感。
func TestAccountLookupIsCaseInsensitive(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	if _, err := db.CreateAccount(ctx, AccountInput{Username: "Angler", PasswordSHA1: "abc"}, 1000001); err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	acc, found, err := db.LookupAccountByUsername(ctx, "ANGLER")
	if err != nil || !found {
		t.Fatalf("应命中账号，found=%v err=%v", found, err)
	}
	if acc.Username != "Angler" {
		t.Fatalf("用户名应保留原始大小写，实际 %q", acc.Username)
	}
}

// TestAccountDisableRoundTrip 断言停用状态可写可读，且新号默认 active。
func TestAccountDisableRoundTrip(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "abc"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	if acc.Status != AccountStatusActive {
		t.Fatalf("新账号状态应为 active，实际 %q", acc.Status)
	}
	disabled := AccountStatusDisabled
	updated, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{Status: &disabled}, "admin")
	if err != nil {
		t.Fatalf("停用失败: %v", err)
	}
	if updated.Status != AccountStatusDisabled {
		t.Fatalf("停用后状态应为 disabled，实际 %q", updated.Status)
	}
	// 非法状态必须被拒绝。
	bad := "bogus"
	if _, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{Status: &bad}, "admin"); err == nil {
		t.Fatal("非法状态应被拒绝")
	}
}

// TestUpdateAccountRejectsUnknownUserid 断言更新不存在账号返回 ErrAccountNotFound。
func TestUpdateAccountRejectsUnknownUserid(t *testing.T) {
	db := openAccountTestDB(t)
	note := "hi"
	if _, err := db.UpdateAccount(context.Background(), 999999, AccountUpdate{Note: &note}, "admin"); err != ErrAccountNotFound {
		t.Fatalf("应返回 ErrAccountNotFound，实际 %v", err)
	}
}

// TestCreateAccountCreatesLinkedProfile 断言创建账号时同事务创建关联玩家档案（默认与用户名相同，支持自定义昵称）。
func TestCreateAccountCreatesLinkedProfile(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	accDefault, err := db.CreateAccount(ctx, AccountInput{Username: "123", PasswordSHA1: "abc"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	pDef, err := db.GetProfile(ctx, accDefault.Userid)
	if err != nil {
		t.Fatalf("应自动创建默认档案: %v", err)
	}
	if pDef.Name != "123" {
		t.Fatalf("默认昵称应与用户名一致为 123，实际 %q", pDef.Name)
	}

	accCustom, err := db.CreateAccount(ctx, AccountInput{
		Username: "angler_nick", PasswordSHA1: "abc", Nickname: " 老钓友 ",
	}, 1000001)
	if err != nil {
		t.Fatalf("带昵称建号失败: %v", err)
	}
	pCustom, err := db.GetProfile(ctx, accCustom.Userid)
	if err != nil {
		t.Fatalf("应自动创建关联档案: %v", err)
	}
	if pCustom.Name != "老钓友" {
		t.Fatalf("关联档案昵称应为 老钓友，实际 %q", pCustom.Name)
	}
}

// TestDeleteAccountAndProfileClearsAllPlayerData 断言删除账号并清档会删除 gw_account、profile、item 等全部玩家数据。
func TestDeleteAccountAndProfileClearsAllPlayerData(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "abc"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO item(guid, uid, item_id, container, qty, fields_json) VALUES(?,?,?,?,?,?)`,
		"item-del-1", acc.Userid, "worm_01", "backpack", 1, "[]"); err != nil {
		t.Fatalf("写入物品失败: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO gw_token(token, info_json, expires) VALUES(?,?,?)`,
		"tok-del-1", `{"userid":`+strconv.FormatInt(acc.Userid, 10)+`}`, 9999999999.0); err != nil {
		t.Fatalf("写入 token 失败: %v", err)
	}

	deletedAcc, profileDeleted, err := db.DeleteAccountAndProfile(ctx, acc.Userid)
	if err != nil {
		t.Fatalf("删除账号及档案失败: %v", err)
	}
	if deletedAcc.Userid != acc.Userid || !profileDeleted {
		t.Fatalf("返回值异常: acc=%+v profileDeleted=%v", deletedAcc, profileDeleted)
	}
	if _, found, err := db.LookupAccountByUserid(ctx, acc.Userid); err != nil || found {
		t.Fatalf("账号应已删除，found=%v err=%v", found, err)
	}
	if _, err := db.GetProfile(ctx, acc.Userid); err == nil {
		t.Fatal("关联角色档案应已被删除")
	}
	var itemCount int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM item WHERE uid=?`, acc.Userid).Scan(&itemCount); err != nil {
		t.Fatal(err)
	}
	if itemCount != 0 {
		t.Fatalf("关联物品应已清空，实得 %d", itemCount)
	}
	var tokCount int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM gw_token WHERE token='tok-del-1'`).Scan(&tokCount); err != nil {
		t.Fatal(err)
	}
	if tokCount != 0 {
		t.Fatalf("关联网关 token 应已吊销，实得 %d", tokCount)
	}
}

// TestDeleteProfileAloneKeepsAccountForFreshRelogin 断言仅删档案会保留登录账号，且重登可用 EnsureLoginProfile 重建新档。
func TestDeleteProfileAloneKeepsAccountForFreshRelogin(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "abc", Nickname: "旧角色"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO item(guid, uid, item_id, container, qty, fields_json) VALUES(?,?,?,?,?,?)`,
		"item-reset-1", acc.Userid, "worm_01", "backpack", 1, "[]"); err != nil {
		t.Fatalf("写入物品失败: %v", err)
	}
	if _, err := db.DeletePlayerProfile(ctx, acc.Userid); err != nil {
		t.Fatalf("仅删除档案失败: %v", err)
	}
	if _, found, err := db.LookupAccountByUserid(ctx, acc.Userid); err != nil || !found {
		t.Fatalf("仅删档案不应删除登录账号: found=%v err=%v", found, err)
	}
	if _, err := db.GetProfile(ctx, acc.Userid); err == nil {
		t.Fatal("旧档案应已清空")
	}
	fresh, err := db.EnsureLoginProfile(ctx, acc.Userid)
	if err != nil {
		t.Fatalf("重登建新档失败: %v", err)
	}
	if fresh.Name != "angler" || fresh.Level != 1 {
		t.Fatalf("重登应创建与账号同名的全新档案，实际 %+v", fresh)
	}
}

// TestUpdateAccountPasswordRevokesGatewayTokens 断言后台改密或停用账号会吊销该账号全部网关 token 与 handoff。
func TestUpdateAccountPasswordRevokesGatewayTokens(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, AccountInput{Username: "angler", PasswordSHA1: "old-sha1"}, 1000001)
	if err != nil {
		t.Fatalf("建号失败: %v", err)
	}
	other, err := db.CreateAccount(ctx, AccountInput{Username: "other", PasswordSHA1: "other-sha1"}, 1000001)
	if err != nil {
		t.Fatalf("建对照号失败: %v", err)
	}

	insertTok := func(token string, uid int64) {
		if _, err := db.SQL.ExecContext(ctx, `INSERT INTO gw_token(token, info_json, expires) VALUES(?,?,?)`,
			token, `{"userid":`+strconv.FormatInt(uid, 10)+`}`, 9999999999.0); err != nil {
			t.Fatalf("写入 gw_token 失败: %v", err)
		}
		if _, err := db.SQL.ExecContext(ctx, `INSERT INTO gw_handoff(token, state_json, saved_at) VALUES(?,?,?)`,
			token, `{}`, 1.0); err != nil {
			t.Fatalf("写入 gw_handoff 失败: %v", err)
		}
	}
	countTok := func(table, token string) int {
		var n int
		if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE token=?`, token).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	insertTok("tok-pwd-1", acc.Userid)
	insertTok("tok-other-1", other.Userid)

	note := "仅改备注"
	if _, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{Note: &note}, "admin"); err != nil {
		t.Fatalf("修改备注失败: %v", err)
	}
	if countTok("gw_token", "tok-pwd-1") != 1 || countTok("gw_handoff", "tok-pwd-1") != 1 {
		t.Fatalf("仅修改备注不应吊销既有会话令牌")
	}

	newSHA1 := "new-sha1"
	if _, err := db.UpdateAccount(ctx, acc.Userid, AccountUpdate{PasswordSHA1: &newSHA1}, "admin"); err != nil {
		t.Fatalf("改密失败: %v", err)
	}
	if countTok("gw_token", "tok-pwd-1") != 0 || countTok("gw_handoff", "tok-pwd-1") != 0 {
		t.Fatalf("后台改密后旧 gw_token / gw_handoff 应已吊销")
	}
	if countTok("gw_token", "tok-other-1") != 1 || countTok("gw_handoff", "tok-other-1") != 1 {
		t.Fatalf("不应误删其他账号的会话令牌")
	}

	disabled := AccountStatusDisabled
	if _, err := db.UpdateAccount(ctx, other.Userid, AccountUpdate{Status: &disabled}, "admin"); err != nil {
		t.Fatalf("停用账号失败: %v", err)
	}
	if countTok("gw_token", "tok-other-1") != 0 || countTok("gw_handoff", "tok-other-1") != 0 {
		t.Fatalf("停用账号后旧 gw_token / gw_handoff 应已吊销")
	}
}

func TestAccountInstanceUpgradeAndRollback(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 118)
	mustExec(t, db, `INSERT INTO gw_account(userid,username,password_sha1) VALUES(81,'legacy','test');
        INSERT INTO profile(uid,name,level) VALUES(81,'old',31);
        CREATE TRIGGER reject_identity BEFORE INSERT ON schema_migrations WHEN NEW.version=119
        BEGIN SELECT RAISE(ABORT,'migration failed'); END`)
	if err := db.Migrate(); err == nil {
		t.Fatal("必须回滚失败的迁移")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM gw_account WHERE userid=81 AND username='legacy'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM kv WHERE k='account-instance/81'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name LIKE 'account_instance_%' OR name='gw_ip_uid'`, 0)
	mustExec(t, db, `DROP TRIGGER reject_identity`)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	a, found, err := db.LookupAccountByUserid(t.Context(), 81)
	if err != nil || !found || a.InstanceID == "" || a.ProfileInstance == "" || a.ProfileLevel != 31 {
		t.Fatalf("存量账号未迁移 %v", err)
	}
	mustExec(t, db, `DELETE FROM schema_migrations WHERE version=119`)
	path := db.Path
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.Migrate(); err != nil {
		t.Fatal(err)
	}
	b, found, err := reopened.LookupAccountByUserid(t.Context(), 81)
	if err != nil || !found || *a != *b {
		t.Fatalf("重开并重跑迁移意外修改存量账号 %v", err)
	}
}

func TestMalformedProfileDeletesDoNotBlockBind(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := t.Context()
	p, err := db.EnsureLoginProfile(ctx, 81)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{`"uid":"81"`, `"uid":81.5`, `"uid":null`, `"uid":0`, `"uid":81,"admin":42`,
		`"uid":81,"attempt":"0"`, `"uid":81,"profile_instance":[]`, `"uid":81,"delete_claim":true`,
		`"uid":81,"delete_until":"later","delete_claim":"old"`,
		`"uid":81,"qty":"bad"`, `"uid":81,"guids":["item",5]`, `"uid":81,"items":[{"qty":"bad"}]`,
		`"uid":81,"keepnet":{"weight_g":false}`, `"uid":81,"channel":9223372036854775808`,
		`"uid":81,"delete_claim":"old","delete_until":4102444800,"mail_ids":[42]`} {
		if err := db.QueuePush(ctx, `{"op":"delete_profile",`+fields+`}`); err != nil {
			t.Fatal(err)
		}
	}
	const next = `{"op":"kick","uid":81}`
	const other = `{"op":"delete_profile","uid":82,"qty":"bad"}`
	for _, raw := range []string{next, other} {
		if err := db.QueuePush(ctx, raw); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.BindAccount(ctx, 81, p.InstanceID, AccountInput{Username: "valid", PasswordSHA1: "test"}); err != nil {
		t.Fatalf("异常指令阻塞补绑 %v", err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM admin_queue WHERE json_extract(payload,'$.uid')=81 AND json_extract(payload,'$.op')='delete_profile'`, 0)
	if countRows(t, db, `SELECT COUNT(*) FROM admin_queue WHERE payload IN (?,?)`, next, other) != 2 {
		t.Fatal("补绑误清理了普通指令或其他玩家的队列记录")
	}
	if raw, ok, err := db.QueuePop(ctx); err != nil || !ok || raw != next {
		t.Fatalf("正常指令应继续执行 %s %v", raw, err)
	}
	for range 2 {
		if raw, ok, err := db.QueuePop(ctx); err != nil || ok {
			t.Fatalf("异常指令被重新领取 %s %v", raw, err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM admin_queue`, 0)
	if profileInstance(t, db, 81) != p.InstanceID {
		t.Fatal("原档案被修改")
	}
}

func TestMixedProfileDeletesStillBlockBind(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := t.Context()
	p, err := db.EnsureLoginProfile(ctx, 81)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"op":"delete_profile","uid":81,"qty":"bad"}`,
		`{"op":"delete_profile","uid":81,"delete_claim":"old","delete_until":4102444800,"items":[{"qty":false}]}`,
		`{"op":"delete_profile","uid":81,"qty":2,"items":[{"qty":1}],"guids":["ok"],"future":{"key":42}}`,
	} {
		if err := db.QueuePush(ctx, raw); err != nil {
			t.Fatal(err)
		}
	}
	bind := func() error {
		_, err := db.BindAccount(ctx, 81, p.InstanceID, AccountInput{Username: "valid", PasswordSHA1: "test"})
		return err
	}
	if err := bind(); !errors.Is(err, ErrProfileDeleting) {
		t.Fatalf("异常指令之后的有效删档应阻止补绑，err=%v", err)
	}
	raw, ok, err := db.QueuePop(ctx)
	var cmd AdminCommand
	if err != nil || !ok || json.Unmarshal([]byte(raw), &cmd) != nil || cmd.DeleteClaim == "" || cmd.Qty != 2 {
		t.Fatalf("应跳过异常记录，只领取有效指令，raw=%s err=%v", raw, err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM admin_queue`, 1)
	if err := bind(); !errors.Is(err, ErrProfileDeleting) {
		t.Fatalf("已领取的有效删档应阻止补绑，err=%v", err)
	}
	if err := db.FinishFailedProfileDelete(ctx, 81, cmd.DeleteClaim, false); err != nil {
		t.Fatal(err)
	}
	if err := bind(); err != nil {
		t.Fatalf("有效指令退出后应可补绑，err=%v", err)
	}
}
