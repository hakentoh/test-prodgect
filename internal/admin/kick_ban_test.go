package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestHandleKickAndBanRevokeTokensAndQueueReason 验证管理后台踢人/封号接口：
// 1) 踢人：吊销目标玩家的 gw_token 与 gw_handoff（不影响其他玩家），入队 reason=admin_kick；
// 2) 封禁：同事务写 profile.banned=1、吊销 gw_token 与 gw_handoff，入队 reason=banned；
// 3) 解封：写 profile.banned=0，不入队 kick；
// 4) 审计失败时整笔回滚，不留半提交状态。
func TestHandleKickAndBanRevokeTokensAndQueueReason(t *testing.T) {
	db := testDB(t)
	uid := seedAdmin(t, db)
	const otherUID int64 = 1000002
	ctx := context.Background()
	if _, err := db.EnsureProfile(ctx, otherUID); err != nil {
		t.Fatal(err)
	}

	seedSessions := func() {
		exp := float64(time.Now().Add(time.Hour).Unix())
		now := float64(time.Now().Unix())
		stmts := []struct {
			q    string
			args []any
		}{
			{`INSERT OR REPLACE INTO gw_token(token,info_json,expires) VALUES(?,?,?)`,
				[]any{"tok-target-main", `{"userid":1000001,"issued_at":1,"region":"CN"}`, exp}},
			{`INSERT OR REPLACE INTO gw_token(token,info_json,expires) VALUES(?,?,?)`,
				[]any{"tok-other-main", `{"userid":1000002,"issued_at":1,"region":"CN"}`, exp}},
			{`INSERT OR REPLACE INTO gw_handoff(token,state_json,saved_at) VALUES(?,?,?)`,
				[]any{"tok-target-main", `{"userid":1000001,"next_wire_id":5}`, now}},
			{`INSERT OR REPLACE INTO gw_handoff(token,state_json,saved_at) VALUES(?,?,?)`,
				[]any{"local|orphan|1000001|abcd", `{"next_wire_id":3}`, now}},
			{`INSERT OR REPLACE INTO gw_handoff(token,state_json,saved_at) VALUES(?,?,?)`,
				[]any{"tok-other-main", `{"userid":1000002,"next_wire_id":5}`, now}},
		}
		for _, s := range stmts {
			if _, err := db.SQL.Exec(s.q, s.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	countRow := func(q string) int {
		t.Helper()
		var n int
		if err := db.SQL.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	base, token := startQueueTestServer(t, db)

	// 1. 踢人：清目标 gw_token / gw_handoff（含孤儿 handoff），保留其他玩家，队列带 reason=admin_kick。
	seedSessions()
	code, body := adminPost(t, base, token, "/api/players/kick", `{"uid":1000001}`)
	if code != 200 {
		t.Fatalf("kick 失败: code=%d body=%s", code, body)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-target-main'`); n != 0 {
		t.Fatalf("踢人未清理目标 gw_token: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_handoff WHERE token IN ('tok-target-main','local|orphan|1000001|abcd')`); n != 0 {
		t.Fatalf("踢人未清理目标 gw_handoff: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-other-main'`); n != 1 {
		t.Fatalf("踢人误伤其他玩家 gw_token: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_handoff WHERE token='tok-other-main'`); n != 1 {
		t.Fatalf("踢人误伤其他玩家 gw_handoff: %d", n)
	}
	raw, ok, err := db.QueuePop(ctx)
	if err != nil || !ok {
		t.Fatalf("kick 指令未入队: ok=%v err=%v", ok, err)
	}
	var cmd map[string]any
	if err := json.Unmarshal([]byte(raw), &cmd); err != nil || cmd["op"] != "kick" || cmd["reason"] != "admin_kick" {
		t.Fatalf("kick 指令载荷不符: %s", raw)
	}
	wantHash := revokedTokenHashes([]string{"tok-target-main"})[0]
	if hashes, ok := cmd["revoked_token_hashes"].([]any); !ok || !slices.Contains(hashes, any(wantHash)) {
		t.Fatalf("kick 指令未携带被吊销 token 的哈希: %s", raw)
	}

	// 2. 封禁：置 banned=1，吊销凭据与重连状态，并入队 reason=banned。
	seedSessions()
	code, body = adminPost(t, base, token, "/api/players/ban", `{"uid":1000001,"banned":true}`)
	if code != 200 {
		t.Fatalf("ban 失败: code=%d body=%s", code, body)
	}
	if banned, err := db.IsBanned(ctx, uid); err != nil || !banned {
		t.Fatalf("封禁未写入 profile.banned: banned=%v err=%v", banned, err)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-target-main'`); n != 0 {
		t.Fatalf("封禁未清理 gw_token: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_handoff WHERE token IN ('tok-target-main','local|orphan|1000001|abcd')`); n != 0 {
		t.Fatalf("封禁未清理 gw_handoff: %d", n)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-other-main'`); n != 1 {
		t.Fatalf("封禁误伤其他玩家 gw_token: %d", n)
	}
	raw, ok, err = db.QueuePop(ctx)
	if err != nil || !ok {
		t.Fatalf("封禁未入队强制下线指令: ok=%v err=%v", ok, err)
	}
	cmd = nil
	if err := json.Unmarshal([]byte(raw), &cmd); err != nil || cmd["op"] != "kick" || cmd["reason"] != "banned" {
		t.Fatalf("封禁指令载荷不符: %s", raw)
	}
	if hashes, ok := cmd["revoked_token_hashes"].([]any); !ok || !slices.Contains(hashes, any(wantHash)) {
		t.Fatalf("封禁指令未携带被吊销 token 的哈希: %s", raw)
	}

	if n := countRow(`SELECT count(*) FROM ban_login_notice WHERE uid=1000001 AND length(digest)=32`); n != 1 {
		t.Fatalf("仅记录签发过的凭据，不能记录孤立快照: %d", n)
	}
	// 3. 解封：置 banned=0，不入队 kick。
	code, body = adminPost(t, base, token, "/api/players/ban", `{"uid":1000001,"banned":false}`)
	if code != 200 {
		t.Fatalf("unban 失败: code=%d body=%s", code, body)
	}
	if banned, err := db.IsBanned(ctx, uid); err != nil || banned {
		t.Fatalf("解封未清除 profile.banned: banned=%v err=%v", banned, err)
	}
	if raw, ok, err := db.QueuePop(ctx); err != nil || ok {
		t.Fatalf("解封不应入队 kick: ok=%v raw=%q err=%v", ok, raw, err)
	}

	if n := countRow(`SELECT count(*) FROM ban_login_notice`); n != 0 {
		t.Fatalf("解封后仍保留提示: %d", n)
	}
	// 4. 审计失败时，封禁与凭据清理应随同一事务回滚，不留半提交状态。
	seedSessions()
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_ban_audit BEFORE INSERT ON audit_log
		WHEN NEW.action='ban'
		BEGIN SELECT RAISE(ABORT,'ban audit rejected'); END`); err != nil {
		t.Fatal(err)
	}
	code, body = adminPost(t, base, token, "/api/players/ban", `{"uid":1000001,"banned":true}`)
	if code < 500 || code > 599 || !strings.Contains(body, "操作未生效") {
		t.Fatalf("封禁审计失败应 5xx 且提示未生效: code=%d body=%s", code, body)
	}
	if banned, err := db.IsBanned(ctx, uid); err != nil || banned {
		t.Fatalf("封禁事务未回滚 profile.banned: banned=%v err=%v", banned, err)
	}
	if n := countRow(`SELECT COUNT(*) FROM gw_token WHERE token='tok-target-main'`); n != 1 {
		t.Fatalf("封禁事务回滚后目标 gw_token 应保留: %d", n)
	}
	if n := countRow(`SELECT count(*) FROM ban_login_notice`); n != 0 {
		t.Fatalf("回滚后不应保留封禁提示: %d", n)
	}
	if raw, ok, err := db.QueuePop(ctx); err != nil || ok {
		t.Fatalf("封禁事务回滚后不应残留队列指令: ok=%v raw=%q err=%v", ok, raw, err)
	}
}

func TestAdminBanMissingPlayer(t *testing.T) {
	db := testDB(t)
	seedAdmin(t, db)
	base, token := startQueueTestServer(t, db)
	for _, body := range []string{`{"uid":99999999,"banned":true}`, `{"uid":99999999,"banned":false}`} {
		code, response := adminPost(t, base, token, "/api/players/ban", body)
		if code != http.StatusNotFound {
			t.Errorf("%s: HTTP %d, %s", body, code, response)
			continue
		}
		assertValidationMessage(t, []byte(response), "admin.api.player_missing")
	}
	if countQueue(t, db, "99999999") != 0 || countAudit(t, db, "ban") != 0 || countAudit(t, db, "unban") != 0 {
		t.Fatal("不存在的档案不应产生踢人指令或封禁审计")
	}
}

func TestAdminTimedBan(t *testing.T) {
	db := testDB(t)
	uid := seedAdmin(t, db)
	base, token := startQueueTestServer(t, db)
	post := func(payload string, want int) {
		t.Helper()
		code, body := adminPost(t, base, token, "/api/players/ban", payload)
		if code != want {
			t.Fatalf("status=%d want=%d body=%s", code, want, body)
		}
	}
	post(`{"uid":1000001,"banned":true,"ban_until":4070908800,"ban_reason":"  测试  理由 "}`, 200)
	if p, err := db.GetProfile(t.Context(), uid); err != nil || !p.Banned || p.BanUntil != 4070908800 || p.BanReason != "测试  理由" {
		t.Fatalf("stored ban: %+v %v", p, err)
	}
	checkDetail := func(active bool, until int64, reason string) {
		t.Helper()
		for _, suffix := range []string{"", "&ban_only=1"} {
			req, err := http.NewRequest("GET", base+"/api/players/detail?uid=1000001"+suffix, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			var detail struct {
				UID      int64           `json:"uid"`
				Instance string          `json:"profile_instance"`
				Items    json.RawMessage `json:"items"`
				Banned   bool            `json:"banned"`
				Until    int64           `json:"ban_until"`
				Reason   string          `json:"ban_reason"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil || resp.StatusCode != 200 || detail.Banned != active || detail.Until != until || detail.Reason != reason {
				t.Fatalf("player detail %q: %+v %v", suffix, detail, err)
			}
			if detail.UID != uid || detail.Instance == "" || (detail.Items == nil) != (suffix != "") {
				t.Fatalf("玩家详情 %q 返回的档案身份或背包字段不符", suffix)
			}
		}
	}
	checkDetail(true, 4070908800, "测试  理由")
	if _, err := db.SQL.Exec(`UPDATE profile SET ban_until=unixepoch() WHERE uid=?`, uid); err != nil {
		t.Fatal(err)
	}
	checkDetail(false, 0, "")
	post(`{"uid":1000001,"banned":true,"ban_until":1}`, 400)
	post(`{"uid":1000001,"banned":true,"ban_reason":"`+strings.Repeat("字", 601)+`"}`, 400)
	post(`{"uid":1000001}`, 400)
	long := strings.Repeat("鱼", 593) + "🐟"
	post(`{"uid":1000001,"banned":true,"ban_reason":"`+long+`\r\n\r\n  结束"}`, 200)
	checkDetail(true, 0, long+"\n\n  结束")
	post(`{"uid":1000001,"banned":true,"ban_reason":"a\u0000b"}`, 400)
	post(`{"uid":1000001,"banned":true,"ban_reason":"永久"}`, 200)
	if b, err := db.PlayerBan(t.Context(), uid); err != nil || !b.Active || b.Until != 0 || b.Reason != "永久" {
		t.Fatalf("edited ban: %+v %v", b, err)
	}
	post(`{"uid":1000001,"banned":false}`, 200)
	var n int
	if err := db.SQL.QueryRow(`SELECT count(*) FROM profile WHERE uid=? AND banned=0 AND ban_until=0 AND ban_reason=''`, uid).Scan(&n); err != nil || n != 1 {
		t.Fatalf("unban: %d %v", n, err)
	}
}
