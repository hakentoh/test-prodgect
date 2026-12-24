package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/gameserver"
	"rf4server/internal/logging"
	"rf4server/internal/store"
)

// startAccountTestServer 起一个真实的 admin HTTP 服务，返回 call 帮助函数。
func startAccountTestServer(t *testing.T) (*store.DB, func(method, path, token, body string) (int, string)) {
	t.Helper()
	db := testDB(t)
	if err := db.EnsureAdmin(context.Background(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	cfg := config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test-secret-for-accounts", Username: "admin", Password: "admin123"}
	cfg.ReservedLoginAccount = "lan_user"
	srv := NewServer(cfg, db, logging.Discard(), WebFS())
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	base := "http://" + srv.Addr()
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(method, path, token, body string) (int, string) {
		req, err := http.NewRequest(method, base+path, bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.String()
	}
	return db, call
}

// adminToken 登录后台并返回 JWT。
func adminToken(t *testing.T, call func(method, path, token, body string) (int, string)) string {
	t.Helper()
	code, body := call("POST", "/api/login", "", `{"username":"admin","password":"admin123"}`)
	if code != 200 {
		t.Fatalf("管理员登录应 200: %d %s", code, body)
	}
	var lr struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal([]byte(body), &lr)
	if lr.Token == "" {
		t.Fatal("登录未返回 token")
	}
	return lr.Token
}

func bindProfileInstance(t *testing.T, call func(string, string, string, string) (int, string), token string, uid int64) string {
	t.Helper()
	code, body := call("GET", "/api/players/detail?uid="+strconv.FormatInt(uid, 10), token, "")
	var p struct {
		Instance string `json:"profile_instance"`
	}
	if code != 200 || json.Unmarshal([]byte(body), &p) != nil || p.Instance == "" {
		t.Fatalf("玩家详情缺少档案实例 %d %s", code, body)
	}
	return p.Instance
}

func accountWriteBody(t *testing.T, db *store.DB, uid int64, patch map[string]any) string {
	t.Helper()
	a, found, err := db.LookupAccountByUserid(t.Context(), uid)
	if err != nil || !found {
		t.Fatalf("账号不存在 %d %v", uid, err)
	}
	if patch == nil {
		patch = map[string]any{}
	}
	patch["userid"], patch["account_instance"], patch["profile_instance"] = uid, a.InstanceID, a.ProfileInstance
	return mustJSON(patch)
}

func TestAdminBindRejectsRecreatedProfile(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	ctx := t.Context()
	const uid = 1000001
	if _, err := db.SQL.Exec(`INSERT INTO profile(uid,level,created_ts) VALUES(?,31,42)`, uid); err != nil {
		t.Fatal(err)
	}
	old := bindProfileInstance(t, call, token, uid)
	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureLoginProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	// 强制使用相同创建时间，排除依赖时钟精度判断的实现。
	if _, err := db.SQL.Exec(`UPDATE profile SET created_ts=42 WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	bind := func(instance string) (int, string) {
		return call("POST", "/api/accounts/bind", token, `{"userid":1000001,"username":"angler","password":"password","profile_instance":"`+instance+`"}`)
	}
	for _, instance := range []string{old, ""} {
		if code, body := bind(instance); code != 409 || !strings.Contains(body, "admin.accounts.profile_changed") {
			t.Fatalf("过期或缺失的实例标识应提示刷新 %d %s", code, body)
		}
	}
	if _, found, err := db.LookupAccountByUserid(ctx, uid); err != nil || found {
		t.Fatalf("新档被误绑，err=%v", err)
	}
	current := bindProfileInstance(t, call, token, uid)
	if _, err := db.SQL.Exec(`UPDATE profile SET xp=xp+1 WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	if code, body := bind(current); code != 200 || !strings.Contains(body, `"profile_level":1`) {
		t.Fatalf("重新确认新档后正常进度更新不影响补绑 %d %s", code, body)
	}
}

func TestAdminBindExistingProfile(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	ctx := context.Background()
	if _, err := db.SQL.Exec(`INSERT INTO profile(uid,name,level,xp,silver) VALUES
		(1000001,'旧角色',31,123456,7371), (1000002,'另一角色',12,100,1234)`); err != nil {
		t.Fatal(err)
	}
	const path = "/api/accounts/bind"
	first := bindProfileInstance(t, call, token, 1000001)
	second := bindProfileInstance(t, call, token, 1000002)
	payload := `{"userid":1000001,"profile_instance":"` + first + `","username":" OldName ","password":"password"}`
	if code, _ := call("POST", path, "", payload); code != 401 {
		t.Fatalf("未登录设置凭据应 401，实得 %d", code)
	}
	for _, tc := range []struct {
		request string
		status  int
	}{
		{`{"username":"angler","password":"password"}`, 400},
		{`{"userid":1000001,"username":"!","password":"password"}`, 400},
		{`{"userid":1000001,"username":"angler","password":"12345"}`, 400},
		{`{"userid":1000001,"username":"Admin","password":"password"}`, 409},
		{`{"userid":1000001,"username":"LAN_User","password":"password"}`, 409},
		{`{"userid":1000001,"username":"return2","password":"password"}`, 409},
		{`{"userid":999,"username":"angler","password":"password"}`, 404},
	} {
		if code, body := call("POST", path, token, tc.request); code != tc.status {
			t.Fatalf("应返回 %d，实得 %d %s", tc.status, code, body)
		}
	}
	code, body := call("POST", path, token, payload)
	var got accountView
	if code != 200 || json.Unmarshal([]byte(body), &got) != nil || got.Userid != 1000001 ||
		got.AccountInstance == "" || got.ProfileInstance != first || got.Username != "OldName" || !got.HasProfile || got.ProfileName != "旧角色" || got.ProfileLevel != 31 ||
		got.Status != "active" || got.CreatedBy != "admin" || strings.Contains(body, "password") {
		t.Fatalf("补绑回执错误 %d %s", code, body)
	}
	for _, tc := range []struct{ request, key string }{
		{`{"userid":1000001,"profile_instance":"` + first + `","username":"newname","password":"changed"}`, "already_bound"},
		{`{"userid":1000002,"profile_instance":"` + second + `","username":"oldname","password":"changed"}`, "username_taken"},
	} {
		if code, body := call("POST", path, token, tc.request); code != 409 || !strings.Contains(body, "admin.accounts."+tc.key) {
			t.Fatalf("应拒绝覆盖 %s，实得 %d %s", tc.key, code, body)
		}
	}
	acc, ok, err := db.LookupAccountByUsername(ctx, "oldname")
	if err != nil || !ok || acc.Userid != 1000001 || acc.PasswordSHA1 != "5baa61e4c9b93f3f0682250b6cf8331b7ee68fd8" {
		t.Fatalf("登录凭据没有正确保存到旧 UID，err=%v", err)
	}
	for _, url := range []string{"/api/accounts", "/api/players", "/api/players/detail?uid=1000001"} {
		code, body := call("GET", url, token, "")
		if code != 200 || !strings.Contains(body, "OldName") || !strings.Contains(body, "旧角色") || strings.Contains(body, acc.PasswordSHA1) {
			t.Fatalf("%s 未正确展示原角色及登录账号，状态码 %d", url, code)
		}
	}
}

// TestAdminCreatesPlayerAccount 断言管理员能在后台建号，且玩家账号可登录游戏
// （账号命中 gw_account、绑定固定 UID），但**不能**登录管理后台。
//
// 这是本次产品的核心边界：去掉了邀请码与玩家自助注册，账号只能由管理员创建；
// 玩家账号是「登录身份」，与后台 admin_user 完全隔离。
func TestAdminCreatesPlayerAccount(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)

	// 未登录不能建号。
	if code, _ := call("POST", "/api/accounts", "", `{"username":"angler","password":"secret123"}`); code != 401 {
		t.Fatalf("未登录建号应 401，实得 %d", code)
	}

	// 建号。
	code, body := call("POST", "/api/accounts", token, `{"username":"angler","password":"secret123","note":"首位玩家"}`)
	if code != 200 {
		t.Fatalf("建号应 200: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid, _ := created["userid"].(float64)
	if uid <= 0 {
		t.Fatalf("建号未返回 userid: %s", body)
	}
	// 首个账号 UID 必须是 userid_start+AccountUIDOffset。
	if int64(uid) != defaultUseridStart+store.AccountUIDOffset {
		t.Fatalf("首个账号 UID 应为 %d，实得 %d", defaultUseridStart+store.AccountUIDOffset, int64(uid))
	}
	if created["status"] != store.AccountStatusActive {
		t.Fatalf("新账号状态应为 active: %s", body)
	}
	// 响应里绝不能出现密码哈希。
	if strings.Contains(body, "password") {
		t.Fatalf("账号响应不应包含密码字段: %s", body)
	}

	// 账号已落库，且能按用户名（大小写不敏感）查到。
	acc, found, err := db.LookupAccountByUsername(context.Background(), "ANGLER")
	if err != nil || !found {
		t.Fatalf("账号应已入库: found=%v err=%v", found, err)
	}
	if acc.Userid != int64(uid) {
		t.Fatalf("入库 UID 不一致: %d vs %d", acc.Userid, int64(uid))
	}

	// 建号后角色档案必须已补建，且默认档案名与用户名一致。
	if created["profile_name"] != "angler" {
		t.Fatalf("建号默认档案名应为 angler，实得 %v", created["profile_name"])
	}
	if p, err := db.GetProfile(context.Background(), acc.Userid); err != nil {
		t.Fatalf("建号后应已补建角色档案: %v", err)
	} else if p.Name != "angler" {
		t.Fatalf("建号默认档案名应为 angler，实得 %q", p.Name)
	}

	// 重名（大小写不敏感）应 409。
	if code, _ := call("POST", "/api/accounts", token, `{"username":"Angler","password":"secret123"}`); code != 409 {
		t.Fatalf("重名建号应 409，实得 %d", code)
	}

	// 非法用户名/短密码应 400。
	if code, _ := call("POST", "/api/accounts", token, `{"username":"a!","password":"secret123"}`); code != 400 {
		t.Fatalf("非法用户名应 400，实得 %d", code)
	}
	if code, _ := call("POST", "/api/accounts", token, `{"username":"angler2","password":"123"}`); code != 400 {
		t.Fatalf("短密码应 400，实得 %d", code)
	}

	// 列表可见。
	code, body = call("GET", "/api/accounts", token, "")
	if code != 200 || !strings.Contains(body, `"angler"`) {
		t.Fatalf("列表应含新账号: %d %s", code, body)
	}

	// 改密。
	code, body = call("POST", "/api/accounts/update", token,
		accountWriteBody(t, db, int64(uid), map[string]any{"password": "newsecret456"}))
	if code != 200 {
		t.Fatalf("改密应 200: %d %s", code, body)
	}
	acc, _, _ = db.LookupAccountByUsername(context.Background(), "angler")
	if acc.PasswordSHA1 == "" {
		t.Fatal("改密后密码哈希不应为空")
	}

	// 停用后账号状态变 disabled。
	code, body = call("POST", "/api/accounts/update", token,
		accountWriteBody(t, db, int64(uid), map[string]any{"status": "disabled"}))
	if code != 200 {
		t.Fatalf("停用应 200: %d %s", code, body)
	}
	acc, _, _ = db.LookupAccountByUsername(context.Background(), "angler")
	if acc.Status != store.AccountStatusDisabled {
		t.Fatalf("停用后状态应为 disabled: %q", acc.Status)
	}

	// 账号日志里应有 create / password_reset / update 记录。
	logs, err := db.ListAccountLogs(context.Background(), int64(uid), 50)
	if err != nil {
		t.Fatalf("读账号日志失败: %v", err)
	}
	actions := map[string]bool{}
	for _, l := range logs {
		actions[l.Action] = true
	}
	for _, want := range []string{"create", "password_reset", "update"} {
		if !actions[want] {
			t.Fatalf("账号日志缺少 %q: %+v", want, logs)
		}
	}
}

// TestPlayerAccountCannotLoginAdmin 断言玩家账号（gw_account）无法登录管理后台。
//
// 后台鉴权只认 admin_user 表 + bcrypt；玩家账号根本不在那张表里，
// 所以即使密码完全正确，/api/login 也必须 401。
func TestPlayerAccountCannotLoginAdmin(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)

	code, body := call("POST", "/api/accounts", token, `{"username":"angler","password":"secret123"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}

	// 同名同密码登录后台必须失败。
	code, body = call("POST", "/api/login", "", `{"username":"angler","password":"secret123"}`)
	if code != 401 {
		t.Fatalf("玩家账号登录后台必须 401，实得 %d %s", code, body)
	}

	// 玩家账号不在 admin_user 表里。
	var n int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM admin_user WHERE username='angler'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("玩家账号不应出现在 admin_user 表，实得 %d 行", n)
	}

	// 管理员仍能正常登录（确认不是把所有登录都拦掉了）。
	if code, _ := call("POST", "/api/login", "", `{"username":"admin","password":"admin123"}`); code != 200 {
		t.Fatalf("管理员登录应仍为 200，实得 %d", code)
	}
}

// TestAdminDeletesPlayerAccountClearsProfile 断言删除玩家账号会连带清空对应玩家档案与物品（gameserver 离线分支）。
func TestAdminDeletesPlayerAccountClearsProfile(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)

	code, body := call("POST", "/api/accounts", token, `{"username":"angler","password":"secret123"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid := int64(created["userid"].(float64))

	if _, err := db.SQL.Exec(`INSERT INTO item(guid, uid, item_id, container, qty, fields_json) VALUES(?,?,?,?,?,?)`,
		"acc-del-item-1", uid, "worm_01", "backpack", 2, "[]"); err != nil {
		t.Fatalf("写入测试物品失败: %v", err)
	}

	if code, body := call("POST", "/api/accounts/delete", token, accountWriteBody(t, db, uid, nil)); code != 200 {
		t.Fatalf("删除账号应 200: %d %s", code, body)
	}
	if _, found, _ := db.LookupAccountByUserid(context.Background(), uid); found {
		t.Fatal("账号应已删除")
	}
	if _, err := db.GetProfile(context.Background(), uid); err == nil {
		t.Fatal("关联角色档案应已被删除")
	}
	var items int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM item WHERE uid=?`, uid).Scan(&items); err != nil {
		t.Fatal(err)
	}
	if items != 0 {
		t.Fatalf("关联物品应已清空，实得 %d", items)
	}
	// 过期请求不能重新执行。
	if code, _ := call("POST", "/api/accounts/delete", token, body); code != 409 {
		t.Fatalf("过期请求应 409，实得 %d", code)
	}
}

func TestAccountBindMalformedDeleteWithoutSubscriber(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	ctx := t.Context()
	const uid = 98001
	if _, err := db.SQL.Exec(`INSERT INTO profile(uid,name,level) VALUES(98001,'旧角色',31)`); err != nil {
		t.Fatal(err)
	}
	instance := bindProfileInstance(t, call, token, uid)
	if err := db.QueuePush(ctx, `{"op":"delete_profile","uid":98001,"qty":"bad"}`); err != nil {
		t.Fatal(err)
	}
	// 只运行后台，补绑前没有游戏服领取或清理队列。
	code, body := call("POST", "/api/accounts/bind", token, mustJSON(map[string]any{
		"userid": uid, "profile_instance": instance, "username": "returning", "password": "password",
	}))
	if code != http.StatusOK {
		t.Fatalf("异常删档指令不应阻止补绑，实得 %d %s", code, body)
	}
	if n := adminQueueCount(t, db); n != 0 {
		t.Fatalf("补绑后仍有 %d 条异常指令", n)
	}
	a, found, err := db.LookupAccountByUserid(ctx, uid)
	if err != nil || !found || a.Username != "returning" || a.ProfileInstance != instance || a.ProfileLevel != 31 {
		t.Fatalf("账号未关联原档案，found=%v err=%v", found, err)
	}
}

func TestAccountBindDuringProfileDeletion(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"account", "/api/accounts/delete"},
		{"profile", "/api/players/delete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := testDB(t)
			if err := db.EnsureAdmin(ctx, "admin", "admin123"); err != nil {
				t.Fatal(err)
			}
			srv := NewServer(config.Admin{JWTSecret: "test"}, db, logging.Discard(), WebFS())
			srv.deleteWait = 0
			ts := httptest.NewServer(srv.Handler())
			defer ts.Close()
			token := adminLoginToken(t, ts.URL, "admin", "admin123")
			const uid = 1001001
			if tc.name == "account" {
				if _, err := db.CreateAccount(ctx, store.AccountInput{Username: "original", PasswordSHA1: "test"}, 1000001); err != nil {
					t.Fatal(err)
				}
				if err := db.KVSet(ctx, "stats:online_uids", mustJSON(onlineUIDsSnapshot{UpdatedAt: time.Now().Unix(), UIDs: []int64{uid}})); err != nil {
					t.Fatal(err)
				}
			}
			p, err := db.EnsureProfile(ctx, uid)
			if err != nil {
				t.Fatal(err)
			}
			request := profileDeleteBody(t, db, uid)
			if tc.name == "account" {
				request = accountWriteBody(t, db, uid, nil)
			}
			code, body := adminCall(t, ts.URL, "POST", tc.path, token, request)
			if code != 504 {
				t.Fatalf("等待超时应为 504，实得 %d %s", code, body)
			}
			if _, found, err := db.LookupAccountByUserid(ctx, uid); err != nil || found {
				t.Fatalf("删档已受理时应无账号，err=%v", err)
			}
			check := func(stage string) {
				t.Helper()
				code, body := adminCall(t, ts.URL, "POST", "/api/accounts/bind", token, `{"userid":1001001,"profile_instance":"`+p.InstanceID+`","username":"another","password":"password"}`)
				if code != 409 || !strings.Contains(body, "admin.accounts.profile_deleting") {
					t.Fatalf("%s应拒绝补绑，实得 %d %s", stage, code, body)
				}
			}
			check("排队中")
			if code, body := adminCall(t, ts.URL, "POST", "/api/players/delete", token, profileDeleteBody(t, db, uid)); code != 409 || !strings.Contains(body, "admin.accounts.profile_deleting") {
				t.Fatalf("重复删档应返回冲突，实得 %d %s", code, body)
			}
			if _, ok, err := db.QueuePop(ctx); err != nil || !ok {
				t.Fatalf("无法领取删除指令 %v", err)
			}
			check("执行中")
			if _, ok, err := db.QueuePop(ctx); err != nil || ok {
				t.Fatalf("执行中重复领取 %v", err)
			}
		})
	}
}

func TestAccountDeleteFailureRollsBack(t *testing.T) {
	for _, tc := range []struct{ stage, fail string }{
		{"offline", "BEFORE DELETE ON profile"},
		{"queue", "BEFORE INSERT ON admin_queue"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			db, call := startAccountTestServer(t)
			token := adminToken(t, call)
			ctx := t.Context()
			acc, err := db.CreateAccount(ctx, store.AccountInput{Username: "original", PasswordSHA1: "test"}, 1000001)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stage == "queue" {
				if err := db.KVSet(ctx, "stats:online_uids", mustJSON(onlineUIDsSnapshot{UpdatedAt: time.Now().Unix()})); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := db.SQL.Exec(`CREATE TRIGGER reject_delete ` + tc.fail + ` BEGIN SELECT RAISE(ABORT,'blocked'); END`); err != nil {
				t.Fatal(err)
			}
			if code, body := call("POST", "/api/accounts/delete", token, accountWriteBody(t, db, acc.Userid, nil)); code != 500 {
				t.Fatalf("应返回 500，实得 %d %s", code, body)
			}
			if _, found, err := db.LookupAccountByUserid(ctx, acc.Userid); err != nil || !found {
				t.Fatalf("账号删除未回滚 %v", err)
			}
			if _, err := db.GetProfile(ctx, acc.Userid); err != nil {
				t.Fatal(err)
			}
			if n := adminQueueCount(t, db); n != 0 {
				t.Fatalf("队列残留 %d 条指令", n)
			}
			var logs int
			if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action IN ('player_account_delete','delete_player')`).Scan(&logs); err != nil || logs != 0 {
				t.Fatalf("审计未回滚 %v, %d", err, logs)
			}
		})
	}
}

// TestAdminDeletesPlayerAccountViaGameserverQueue 断言 gameserver 在线时，
// 删除玩家账号会投递 delete_profile 指令并等待确认，账号与档案一并清空。
func TestAdminDeletesPlayerAccountViaGameserverQueue(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	ctx := context.Background()

	code, body := call("POST", "/api/accounts", token, `{"username":"angler_gs","password":"secret123"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid := int64(created["userid"].(float64))

	snap, _ := json.Marshal(onlineUIDsSnapshot{UpdatedAt: time.Now().Unix(), UIDs: []int64{uid}})
	if err := db.KVSet(ctx, "stats:online_uids", string(snap)); err != nil {
		t.Fatal(err)
	}

	// 用独立的 SQLite 连接运行实际的 gameserver 队列消费者，覆盖跨进程可见性。
	workerDB, err := store.Open(db.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer workerDB.Close()
	gs := gameserver.NewServer(config.Game{}, logging.Discard(), nil)
	gs.SetDB(workerDB)
	stop := make(chan struct{})
	defer close(stop)
	gs.StartAdminSubscriber(workerDB, stop)

	code, body = call("POST", "/api/accounts/delete", token, accountWriteBody(t, db, uid, nil))
	if code != 200 {
		t.Fatalf("在线分支删除账号应 200: %d %s", code, body)
	}
	if n := adminQueueCount(t, db); n != 0 {
		t.Fatalf("删档成功后仍有 %d 条指令", n)
	}
	if _, found, _ := db.LookupAccountByUserid(ctx, uid); found {
		t.Fatal("账号应已删除")
	}
	if _, err := db.GetProfile(ctx, uid); err == nil {
		t.Fatal("档案应已删除")
	}
}

// TestAdminAccountProfileIntegration 覆盖「123 建号自动建 123 存档 → 仅删存档保留账号且重登新建 123 存档 → 删账号连带删存档」。
func TestAdminAccountProfileIntegration(t *testing.T) {
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	ctx := context.Background()

	// 1. 管理员添加账号为 123 的玩家（不填昵称）→ 自动创建名称为 123 的玩家存档。
	code, body := call("POST", "/api/accounts", token, `{"username":"123","password":"secret123","note":"VIP"}`)
	if code != 200 {
		t.Fatalf("建号失败: %d %s", code, body)
	}
	var created map[string]any
	_ = json.Unmarshal([]byte(body), &created)
	uid := int64(created["userid"].(float64))
	if created["has_profile"] != true || created["profile_name"] != "123" {
		t.Fatalf("创建返回应包含同名关联档案 123: %s", body)
	}

	// 玩家列表应带出关联账号字段并支持按账号名搜索。
	code, body = call("GET", "/api/players?q=123", token, "")
	if code != 200 || !strings.Contains(body, `"account_username":"123"`) || !strings.Contains(body, `"name":"123"`) {
		t.Fatalf("玩家列表应返回并可按账号名检索: %d %s", code, body)
	}

	// 玩家详情应包含 linked account。
	code, body = call("GET", "/api/players/detail?uid="+strconv.FormatInt(uid, 10), token, "")
	if code != 200 || !strings.Contains(body, `"account":{"userid":`) {
		t.Fatalf("玩家详情应返回关联账号信息: %d %s", code, body)
	}

	// 2. 管理员直接删除 123 的存档：不能删除 123 的账号，列表显示 has_profile=false。
	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatalf("仅删除档案失败: %v", err)
	}
	code, body = call("GET", "/api/accounts", token, "")
	if code != 200 || !strings.Contains(body, `"username":"123"`) || !strings.Contains(body, `"has_profile":false`) {
		t.Fatalf("删档后账号应保留且 has_profile=false: %d %s", code, body)
	}
	// 玩家 123 重新进入游戏后创建新的同名存档 123。
	fresh, err := db.EnsureLoginProfile(ctx, uid)
	if err != nil {
		t.Fatalf("删档后重登建新档失败: %v", err)
	}
	if fresh.Name != "123" {
		t.Fatalf("重登新建存档名应为 123，实得 %q", fresh.Name)
	}

	// 3. 管理员删除玩家 123 的账号：对应的 123 存档也一并删除。
	if code, body := call("POST", "/api/accounts/delete", token, accountWriteBody(t, db, uid, nil)); code != 200 {
		t.Fatalf("删除账号 123 失败: %d %s", code, body)
	}
	if _, found, _ := db.LookupAccountByUserid(ctx, uid); found {
		t.Fatal("账号 123 应已删除")
	}
	if _, err := db.GetProfile(ctx, uid); err == nil {
		t.Fatal("账号 123 对应的存档应一并删除")
	}
}

// 同秒、同名、同 UID 的账号和档案也必须区分，分别覆盖只换账号、只换档案和两者都换。
func TestAdminRejectsStaleAccountTarget(t *testing.T) {
	db, call := startAccountTestServer(t)
	ctx := t.Context()
	token := adminToken(t, call)
	const uid = 1001001
	code, body := call("POST", "/api/accounts", token, `{"username":"angler","password":"password"}`)
	var first accountView
	if code != 200 || json.Unmarshal([]byte(body), &first) != nil || first.AccountInstance == "" || first.ProfileInstance == "" {
		t.Fatalf("缺少实例 %d %s", code, body)
	}
	readList := func() accountView {
		code, body := call("GET", "/api/accounts", token, "")
		var accounts []accountView
		if code != 200 || json.Unmarshal([]byte(body), &accounts) != nil || len(accounts) != 1 {
			t.Fatalf("列表 %d %s", code, body)
		}
		return accounts[0]
	}
	checkStale := func(old accountView) {
		t.Helper()
		before, found, err := db.LookupAccountByUserid(ctx, uid)
		if err != nil || !found {
			t.Fatal("未找到重建的账号", err)
		}
		for _, field := range []string{"password", "status", "note", "delete"} {
			path := "/api/accounts/update"
			data := map[string]any{"userid": uid, "account_instance": old.AccountInstance, "profile_instance": old.ProfileInstance}
			if field == "delete" {
				path = "/api/accounts/delete"
			} else {
				data[field] = "disabled"
			}
			if code, body := call("POST", path, token, mustJSON(data)); code != 409 || !strings.Contains(body, "admin.accounts.account_changed") {
				t.Fatalf("%s 应拒绝过期页面 %d %s", field, code, body)
			}
		}
		after, found, err := db.LookupAccountByUserid(ctx, uid)
		if err != nil || !found || *before != *after || adminQueueCount(t, db) != 0 {
			t.Fatalf("过期操作影响当前账号或档案 %v", err)
		}
	}
	rebind := func() accountView {
		p, err := db.EnsureLoginProfile(ctx, uid)
		if err != nil {
			t.Fatal(err)
		}
		code, body := call("POST", "/api/accounts/bind", token, mustJSON(map[string]any{"userid": uid, "profile_instance": p.InstanceID, "username": "angler", "password": "freshpass"}))
		if code != 200 {
			t.Fatalf("重新补绑 %d %s", code, body)
		}
		if _, err := db.SQL.Exec(`UPDATE gw_account SET created_ts=? WHERE userid=?`, first.CreatedTS, uid); err != nil {
			t.Fatal(err)
		}
		return readList()
	}
	if _, err := db.DeleteAccount(ctx, uid); err != nil {
		t.Fatal(err)
	}
	second := rebind()
	if second.AccountInstance == first.AccountInstance || second.ProfileInstance != first.ProfileInstance {
		t.Fatal("单换账号未隔离实例")
	}
	checkStale(first)
	if code, body := call("POST", "/api/accounts/delete", token, mustJSON(second)); code != 200 {
		t.Fatalf("删除原账号 %d %s", code, body)
	}
	third := rebind()
	if third.AccountInstance == second.AccountInstance || third.ProfileInstance == second.ProfileInstance {
		t.Fatal("账号与档案实例未更新")
	}
	checkStale(second)
	if code, _ := call("POST", "/api/players/delete", token, mustJSON(map[string]any{"uid": uid, "profile_instance": first.ProfileInstance})); code != 409 {
		t.Fatalf("旧档案删除应 409，得到 %d", code)
	}
	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	empty := readList()
	if empty.HasProfile || empty.ProfileInstance != "" || empty.AccountInstance != third.AccountInstance {
		t.Fatal("仅删档案时应保留账号实例")
	}
	checkStale(third)
	if code, _ := call("POST", "/api/accounts/delete", token, mustJSON(map[string]any{"userid": uid, "account_instance": empty.AccountInstance})); code != 409 {
		t.Fatalf("漏传档案实例应 409，得到 %d", code)
	}
	empty.Note = "no save"
	if code, body := call("POST", "/api/accounts/update", token, mustJSON(empty)); code != 200 {
		t.Fatalf("无档案时更新失败 %d %s", code, body)
	}
	if _, err := db.EnsureLoginProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	checkStale(empty)
	checkStale(third)
	checkStale(accountView{})
	if _, err := db.DeletePlayerProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	if code, body := call("POST", "/api/accounts/delete", token, mustJSON(readList())); code != 200 || !strings.Contains(body, `"profile_deleted":false`) {
		t.Fatalf("无档案时删除账号 %d %s", code, body)
	}
}
