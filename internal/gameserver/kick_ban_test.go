package gameserver

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/tunnel"
)

// TestAdminKickDisconnectsGatewaySession 验证 kick/ban 管理指令不仅关闭主服会话，
// 还必须通过隧道发送 TypeClose（携带 admin_kick / banned 原因）通知网关发送 Hermes CLOSE 帧。
func TestAdminKickDisconnectsGatewaySession(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cmd        AdminCommand
		wantReason string
	}{
		{
			name:       "default_kick",
			cmd:        AdminCommand{Op: "kick", UID: 1000011},
			wantReason: "admin_kick",
		},
		{
			name:       "ban_kick",
			cmd:        AdminCommand{Op: "kick", UID: 1000012, Reason: "banned"},
			wantReason: "banned",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, db := newDetachTestServer(t)
			if err := srv.EnsurePlayer(t.Context(), tc.cmd.UID); err != nil {
				t.Fatal(err)
			}
			serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
			t.Cleanup(srv.CloseAll)

			gotCh := make(chan struct {
				rt      tunnel.RecordType
				sid     uint64
				payload string
			}, 4)
			go func() {
				for {
					rt, sid, payload, err := clientConn.ReadRecord()
					if err != nil {
						return
					}
					gotCh <- struct {
						rt      tunnel.RecordType
						sid     uint64
						payload string
					}{rt, sid, string(payload)}
				}
			}()

			raw, err := json.Marshal(tunnel.OpenPayload{Token: "tok-" + tc.name, Userid: tc.cmd.UID})
			if err != nil {
				t.Fatal(err)
			}
			srv.openSession(serverConn, 21001, raw)
			sess := srv.byID(21001)
			if sess == nil {
				t.Fatal("未建立在线会话")
			}
			select {
			case boot := <-gotCh:
				env, ok := proto.ParseEnvelope([]byte(boot.payload))
				if boot.rt != tunnel.TypeData || !ok || env.Main != 0 || env.Sub != 1 {
					t.Fatalf("登录首包不是 0/1: %+v", boot)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("未收到登录引导包")
			}
			if tc.wantReason == "banned" {
				if _, err := db.SQL.Exec(`UPDATE profile SET banned=1,ban_until=4070908800,ban_reason=? WHERE uid=?`, "第一段\n第二段", tc.cmd.UID); err != nil {
					t.Fatal(err)
				}
			}
			srv.execAdminCmd(&tc.cmd)

			if !sess.Closed() {
				t.Fatal("主服会话未关闭")
			}
			if srv.byID(sess.ID) != nil {
				t.Fatal("主服会话未从会话表移除")
			}
			select {
			case rec := <-gotCh:
				if tc.wantReason == "banned" {
					checkBanNotice(t, srv, rec.payload, "账户已封禁\n解封时间：2099-01-01 08:00:00 UTC+8\n封禁理由：第一段\n第二段")
				}
				if rec.rt != tunnel.TypeClose || rec.sid != sess.ID || (tc.wantReason != "banned" && rec.payload != tc.wantReason) {
					t.Fatalf("隧道记录不符: rt=%v sid=%d payload=%q, want CLOSE sid=%d %q",
						rec.rt, rec.sid, rec.payload, sess.ID, tc.wantReason)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("管理指令踢人未向网关发送 TypeClose（网关连接保持存活）")
			}
		})
	}
}

func TestDelayedBanKickAfterRelease(t *testing.T) {
	for _, tc := range []struct {
		name          string
		online, unban bool
	}{
		{name: "expired_offline"},
		{name: "expired_online", online: true},
		{name: "early_unban", online: true, unban: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const uid int64 = 1000017
			ctx := t.Context()
			srv, db := newDetachTestServer(t)
			t.Cleanup(srv.CloseAll)
			if err := srv.EnsurePlayer(ctx, uid); err != nil {
				t.Fatal(err)
			}
			open := func(sid uint64, token string) *Session {
				t.Helper()
				payload, err := json.Marshal(tunnel.OpenPayload{Userid: uid, Token: token})
				if err != nil {
					t.Fatal(err)
				}
				srv.openSession(nil, sid, payload)
				sess := srv.byID(sid)
				if sess == nil {
					t.Fatal("登录未建立会话")
				}
				return sess
			}
			var old *Session
			if tc.online {
				old = open(21006, "before-ban")
				if _, err := db.SQL.Exec(`INSERT INTO gw_token(token,info_json,expires) VALUES(?,json_object('userid',?),unixepoch()+3600)`, old.Token, uid); err != nil {
					t.Fatal(err)
				}
			}
			tx, err := db.SQL.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			revoked, err := db.SetBanTx(ctx, tx, uid, store.Ban{Active: true, Until: time.Now().Add(time.Hour).Unix()})
			if err != nil {
				t.Fatal(err)
			}
			cmd := AdminCommand{Op: "kick", UID: uid, Reason: "banned"}
			for _, token := range revoked {
				cmd.RevokedTokenHashes = append(cmd.RevokedTokenHashes, revokedTokenHashesForTest(token))
			}
			payload, err := json.Marshal(cmd)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.QueuePushTx(ctx, tx, string(payload)); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			// 用数据库当前秒模拟到期边界，不依赖 sleep 或调度时序。
			if tc.unban {
				err = db.SetBanned(ctx, uid, false)
			} else {
				_, err = db.SQL.Exec(`UPDATE profile SET ban_until=unixepoch() WHERE uid=?`, uid)
			}
			if err != nil {
				t.Fatal(err)
			}
			fresh := open(21007, "after-release")
			raw, ok, err := db.QueuePop(ctx)
			if err != nil || !ok {
				t.Fatalf("领取封禁指令: ok=%v err=%v", ok, err)
			}
			var queued AdminCommand
			if err := json.Unmarshal([]byte(raw), &queued); err != nil {
				t.Fatal(err)
			}
			srv.execAdminCmd(&queued)
			if fresh.Closed() || srv.byID(fresh.ID) != fresh {
				t.Error("已失效的封禁指令断开了新登录")
			}
			if old != nil {
				if !old.Closed() || srv.byID(old.ID) != nil {
					t.Error("已吊销凭据对应的旧会话未断开")
				}
				if reason, ok := srv.revokedGatewayTokenReason(old.Token); !ok || reason != "banned" {
					t.Error("迟到的旧凭据仍须被拒绝")
				}
			}
		})
	}
}

// TestAdminKickRejectsLateOpenByRevokedToken 验证 admin_queue 被先消费、
// 网关 OPEN 稍后才到主服时，旧 token 仍会收到 TypeClose，不会重新建立会话。
func TestAdminKickRejectsLateOpenByRevokedToken(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	const uid int64 = 1000016
	if err := srv.EnsurePlayer(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	token := "late-open-revoked-token"
	hash := revokedTokenHashesForTest(token)
	srv.execAdminCmd(&AdminCommand{
		Op: "kick", UID: uid, Reason: "admin_kick",
		RevokedTokenHashes: []string{hash},
	})

	serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
	type rec struct {
		rt      tunnel.RecordType
		sid     uint64
		payload string
	}
	gotCh := make(chan rec, 4)
	go func() {
		for {
			rt, sid, payload, err := clientConn.ReadRecord()
			if err != nil {
				return
			}
			gotCh <- rec{rt, sid, string(payload)}
		}
	}()

	const sid uint64 = 21005
	raw, err := json.Marshal(tunnel.OpenPayload{
		Token: token, Userid: uid, ClientIP: "127.0.0.1",
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.openSession(serverConn, sid, raw)
	if srv.byID(sid) != nil {
		t.Fatal("迟到 OPEN 不应重新建立会话")
	}
	select {
	case rec := <-gotCh:
		if rec.rt != tunnel.TypeClose || rec.sid != sid || rec.payload != "admin_kick" {
			t.Fatalf("迟到 OPEN 应收到 CLOSE(admin_kick)，实得 rt=%v sid=%d payload=%q", rec.rt, rec.sid, rec.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("迟到 OPEN 未收到强制关闭")
	}
}

func revokedTokenHashesForTest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// 在注册后、首次封禁检查前暂停接入，让管理队列先处理封禁。
func TestAdminBanDuringOpen(t *testing.T) {
	srv, db := newDetachTestServer(t)
	const uid = 1000018
	const sid = 21008
	if err := srv.EnsurePlayer(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	registered, resume := make(chan struct{}), make(chan struct{})
	srv.log = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.MessageKey && a.Value.String() == "会话开启" {
				close(registered)
				<-resume
			}
			return a
		},
	}))
	serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.openSession(serverConn, sid, []byte(`{"userid":1000018,"token":"opening-ban"}`))
	}()
	defer func() {
		close(resume)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("接入流程未退出")
		}
	}()
	select {
	case <-registered:
	case <-time.After(3 * time.Second):
		t.Fatal("会话未注册")
	}
	if srv.byID(sid) == nil {
		t.Fatal("测试应停在会话注册之后")
	}
	if err := db.SetBanned(t.Context(), uid, true); err != nil {
		t.Fatal(err)
	}
	timeout := time.AfterFunc(3*time.Second, func() { _ = clientConn.Close() })
	defer timeout.Stop()
	kicked := make(chan struct{})
	go func() {
		defer close(kicked)
		srv.execAdminCmd(&AdminCommand{Op: "kick", UID: uid, Reason: "banned"})
	}()
	rt, gotID, payload, err := clientConn.ReadRecord()
	<-kicked
	if err != nil || rt != tunnel.TypeClose || gotID != sid || string(payload) != "banned" {
		t.Fatalf("接入期应直接关闭，不应发送通知或引导包: type=%v sid=%d payload=%q err=%v", rt, gotID, payload, err)
	}
	if srv.byID(sid) != nil {
		t.Fatal("被封禁的接入中会话仍然存在")
	}
}

// TestOpenSessionRejectsBannedSynchronouslyWithoutBootPush 验证封禁玩家接入主服时：
// 必须同步拦截并下发 TypeClose("banned")，绝不能先发 0/1 boot 包导致客户端卡在「载入个人资料」。
func TestOpenSessionRejectsBannedSynchronouslyWithoutBootPush(t *testing.T) {
	srv, db := newDetachTestServer(t)
	const uid int64 = 1000013
	if err := srv.EnsurePlayer(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	if err := db.SetBanned(t.Context(), uid, true); err != nil {
		t.Fatal(err)
	}

	serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
	type rec struct {
		rt      tunnel.RecordType
		sid     uint64
		payload string
	}
	gotCh := make(chan rec, 8)
	go func() {
		for {
			rt, sid, payload, err := clientConn.ReadRecord()
			if err != nil {
				return
			}
			gotCh <- rec{rt, sid, string(payload)}
		}
	}()

	const sid uint64 = 21002
	raw, _ := json.Marshal(tunnel.OpenPayload{
		Token:     "banned-player-token",
		Userid:    uid,
		Reconnect: false,
		ClientIP:  "127.0.0.1",
	})
	srv.openSession(serverConn, sid, raw)

	if srv.byID(sid) != nil {
		t.Fatal("封禁会话不应留在活跃会话表里")
	}

	select {
	case r := <-gotCh:
		if r.rt != tunnel.TypeClose || r.sid != sid || r.payload != "banned" {
			t.Fatalf("封禁接入首条隧道记录应为 CLOSE(\"banned\")，实得 rt=%v sid=%d payload=%q（若为 DATA 0/1 客户端将卡在载入个人资料）",
				r.rt, r.sid, r.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("封禁接入未向网关发送 TypeClose(\"banned\")")
	}

	// 再观察一小段时间，确认不会延迟下发 0/1 或 2/2 保活数据。
	select {
	case extra := <-gotCh:
		t.Fatalf("封禁会话断开后仍收到多余隧道记录: rt=%v sid=%d", extra.rt, extra.sid)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestKeepaliveDisconnectsBannedPlayer 验证即使管理队列通知丢失，保活兜底也会检测封禁并主动下发 TypeClose("banned")。
func TestKeepaliveDisconnectsBannedPlayer(t *testing.T) {
	srv, db := newDetachTestServer(t)
	const uid int64 = 1000014
	if err := srv.EnsurePlayer(t.Context(), uid); err != nil {
		t.Fatal(err)
	}
	serverConn, clientConn := cleanupTestTunnel(t, srv.cfg.Tunnel.PSK)
	// 重连不发 0/1，完成接入后同样应收到在线封禁提示。
	srv.openSession(serverConn, 21003, []byte(`{"userid":1000014,"token":"tok-keepalive-ban","reconnect":true}`))
	t.Cleanup(srv.CloseAll)
	sess := srv.byID(21003)
	if sess == nil {
		t.Fatal("重连未建立会话")
	}

	type rec struct {
		rt      tunnel.RecordType
		sid     uint64
		payload string
	}
	gotCh := make(chan rec, 8)
	go func() {
		for {
			rt, sid, payload, err := clientConn.ReadRecord()
			if err != nil {
				return
			}
			gotCh <- rec{rt, sid, string(payload)}
		}
	}()

	// 直接改库封禁，不发 admin_queue，验证保活首拍（500ms）就能把在线会话踢下线。
	if err := db.SetBanned(t.Context(), uid, true); err != nil {
		t.Fatal(err)
	}

	select {
	case r := <-gotCh:
		checkBanNotice(t, srv, r.payload, "账户已封禁\n永久封禁\n封禁理由：未提供")
		if r.rt != tunnel.TypeClose || r.sid != sess.ID {
			t.Fatalf("保活检测封禁应发送 CLOSE(\"banned\")，实得 rt=%v sid=%d payload=%q", r.rt, r.sid, r.payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("保活兜底未在预期时间内踢下线已封禁玩家")
	}
	if !sess.Closed() {
		t.Fatal("保活踢出后会话应已关闭")
	}
}

func checkBanNotice(t *testing.T, srv *Server, payload, want string) {
	t.Helper()
	raw, ok := strings.CutPrefix(payload, tunnel.BanNoticePrefix)
	if !ok {
		t.Fatal("缺少在线封禁通知")
	}
	env, ok := proto.ParseEnvelope([]byte(raw))
	if !ok || env.Main != 24 || env.Sub != 27 || env.Expect == nil || *env.Expect != 1 {
		t.Fatalf("推送信封错误: %+v", env)
	}
	v, _, err := proto.DecodeValue(env.Body, 0, srv.table)
	if err != nil {
		t.Fatal(err)
	}
	field := v.ArgItem(0).Field(1)
	if field.StrOr() != want {
		t.Fatalf("通知文本 %q，期望 %q", field.StrOr(), want)
	}
}
