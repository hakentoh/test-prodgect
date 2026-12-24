package gameserver

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"rf4server/internal/proto"
)

type chatChannelProbe struct {
	t    *testing.T
	call atomic.Uint32
}

func (p *chatChannelProbe) request(sess *Session, sub int, args ...*proto.Value) requestExecutionResult {
	ctx := miscCtx(sess, 24, sub, proto.Args524(args...))
	ctx.CallID, ctx.ExpectResponse = p.call.Add(1), true
	return sess.Srv.dispatch.executeRequest(ctx, true)
}

func (p *chatChannelProbe) read(sess *Session, sub int, args ...*proto.Value) *proto.Value {
	p.t.Helper()
	result := p.request(sess, sub, args...)
	v, n, err := proto.DecodeValue(result.body, 0, sess.Table())
	if err != nil || n != len(result.body) || result.failed || result.nativeFailure || !result.hasResponse {
		p.t.Fatalf("24/%d failed: %+v decode=%v", sub, result, err)
	}
	return v
}

func checkChatChannel(t *testing.T, v *proto.Value, name string, kind, users uint32) uint32 {
	t.Helper()
	id, label, count, visibility, number := v.Field(0), v.Field(1), v.Field(3), v.Field(4), v.Field(7)
	if v == nil {
		t.Fatal("missing channel")
	}
	if v.TypeID != 402 || id.StrOr() != name || label.StrOr() != name || count.U32() != users || visibility.U32() != kind || number.U32() == 0 {
		t.Fatalf("want 402 %q kind=%d users=%d, got type=%d id=%q name=%q kind=%d users=%d", name, kind, users, v.TypeID, id.StrOr(), label.StrOr(), visibility.U32(), count.U32())
	}
	return number.U32()
}

func TestChatChannelListAndTravel(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	registerLocationTestPeers(s, a)
	p := chatChannelProbe{t: t}
	sess := a.session
	list := p.read(sess, 5)
	if list.ArgCodeStr() != "137" || list.ArgCount() != 1 {
		t.Fatalf("initial 24/5: code=%q len=%d", list.ArgCodeStr(), list.ArgCount())
	}
	zoneID := checkChatChannel(t, list.ArgItem(0), "nav1_03", 0, 1)
	room := proto.StrVal("夜钓组")
	roomID := checkChatChannel(t, p.read(sess, 6, room), "夜钓组", 1, 1)
	if roomID == zoneID {
		t.Fatal("channel IDs collide")
	}
	s.moveLocationMember(101, "level_001_lake", "level_002_kirzah_river")
	sess.SetState("chat.entered", "level_002_kirzah_river")
	for _, sub := range []int{2, 3} {
		checkChatChannel(t, p.read(sess, sub), "夜钓组", 1, 1)
	}
	checkChatChannel(t, p.read(sess, 5).ArgItem(0), "level_002_kirzah_river", 0, 1)
	checkChatChannel(t, p.read(sess, 1, proto.StrVal("nav2_01")), "nav2_01", 0, 1)
	checkChatChannel(t, p.read(sess, 3), "夜钓组", 1, 1)
	list = p.read(sess, 5)
	if list.ArgCodeStr() != "137" || list.ArgCount() != 2 {
		t.Fatalf("24/5 after travel: %+v", list)
	}
	checkChatChannel(t, list.ArgItem(0), "nav2_01", 0, 1)
	if checkChatChannel(t, list.ArgItem(1), "夜钓组", 1, 1) != roomID {
		t.Fatal("travel changed room ID")
	}
	old := sess.activeRoom.Load()
	checkChatChannel(t, p.read(sess, 7, proto.StrVal("nav2_01")), "nav2_01", 0, 1)
	if sess.deliverLocationPush(locationPush{room: old, channel: old.name, sub: 27, body: buildChatEchoPush("", "stale", 101, 1)}) {
		t.Fatal("queued private message reached the region")
	}
	if p.read(sess, 5).ArgCount() != 2 {
		t.Fatal("returning to the region lost the joined room")
	}
	checkChatChannel(t, p.read(sess, 7, proto.U32(roomID)), "夜钓组", 1, 1)
	replacement, _ := newTunnelProbe(t, s)
	replacement.Userid, replacement.Token, replacement.gatewaySID = 101, sess.Token, 42
	s.registerSession(replacement)
	checkChatChannel(t, p.read(replacement, 3), "夜钓组", 1, 1)
	checkChatChannel(t, p.read(replacement, 5).ArgItem(0), "nav2_01", 0, 1)
}

func TestChatChannelIsolation(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_002_kirzah_river")
	c := newLocationTestPeer(t, s, 3, 103, "level_001_lake")
	registerLocationTestPeers(s, a, b, c)
	p := chatChannelProbe{t: t}
	name, pass := proto.StrVal("friends"), proto.StrVal("room-key")
	checkChatChannel(t, p.read(a.session, 6, name, pass), "friends", 1, 1)
	for _, bad := range []requestExecutionResult{
		p.request(b.session, 7, name, proto.StrVal("wrong")),
		p.request(b.session, 7, proto.StrVal("missing")),
		p.request(b.session, 6, name),
		p.request(b.session, 6, proto.StrVal("  ")),
		p.request(b.session, 6, proto.Null(), pass),
	} {
		if !bad.nativeFailure {
			t.Fatalf("unexpected success %+v", bad)
		}
	}
	checkChatChannel(t, p.read(b.session, 3), "nav1_03", 0, 1)
	checkChatChannel(t, p.read(b.session, 7, name, pass), "friends", 1, 2)
	assertLocationMemberBatch(t, s, a, 28, 102, "friends")
	members := p.read(a.session, 4)
	if members.Kind != proto.KindU32Arr || len(members.Items) != 2 || members.Items[0].Num != 101 || members.Items[1].Num != 102 {
		t.Fatalf("members=%+v", members)
	}
	if list := p.read(c.session, 5); list.ArgCount() != 1 {
		t.Fatal("exposed another player's channel")
	}
	hSocialPublic(miscCtx(c.session, 24, 10, proto.Args524(proto.StrVal("zone"))))
	hSocialPublic(miscCtx(a.session, 24, 10, proto.Args524(proto.StrVal("room"))))
	for _, peer := range []*locationTestPeer{a, b, c} {
		var chats int
		for _, env := range locationPushBatch(t, peer.session, peer.received) {
			if env.Sub != 27 {
				continue
			}
			chats++
			if peer == c {
				assertLocationChat(t, s, env, 103, 0, "zone", 2)
			} else {
				assertLocationChat(t, s, env, 101, 0, "room", 2)
			}
		}
		if chats != 1 {
			t.Fatalf("uid %d received %d chats", peer.session.Userid, chats)
		}
	}
	b.session.Close("leave")
	assertLocationMemberBatch(t, s, a, 29, 102, "friends")
	checkChatChannel(t, p.read(a.session, 3), "friends", 1, 1)
	a.session.Close("leave")
	if !p.request(c.session, 7, name, pass).nativeFailure {
		t.Fatal("empty room survived")
	}
}

func TestChatChannelCreateReplay(t *testing.T) {
	s, db := newReceiptTestServer(t, filepath.Join(t.TempDir(), "chat.db"))
	defer db.Close()
	h := newReceiptTestSession(t, s, 1, "1|2|1000001|chat-test")
	s.registerSession(h.sess)
	defer h.sess.Close("test_finished")
	h.sess.SetState("channel", map[string]any{"name": "nav1_03"})
	request := func(sub uint8, call uint32, args ...*proto.Value) *proto.Value {
		t.Helper()
		raw, err := proto.EncodeValue(proto.Args524(args...), s.Table())
		if err != nil {
			t.Fatal(err)
		}
		h.send(24, sub, call, raw, 0)
		resp := waitReceiptResponse(t, h)
		v, n, err := proto.DecodeValue(resp.Body, 0, s.Table())
		if err != nil || resp.Marker != -2 || n != len(resp.Body) {
			t.Fatalf("24/%d invalid response: %v", sub, err)
		}
		return v
	}
	name := proto.StrVal("夜钓")
	id := checkChatChannel(t, request(6, 11, name), "夜钓", 1, 1)
	checkChatChannel(t, request(7, 12, proto.U32(1)), "nav1_03", 0, 1)
	if checkChatChannel(t, request(6, 11, name), "夜钓", 1, 1) != id {
		t.Fatal("changed ID on replay")
	}
	checkChatChannel(t, request(3, 13), "nav1_03", 0, 1)
	list := request(5, 14)
	if list.ArgCodeStr() != "137" || list.ArgCount() != 2 {
		t.Fatalf("24/5 after replay: %+v", list)
	}
}

func TestChatChannelConcurrentCreate(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	a := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	b := newLocationTestPeer(t, s, 2, 102, "level_002_kirzah_river")
	registerLocationTestPeers(s, a, b)
	p := chatChannelProbe{t: t}
	var wg sync.WaitGroup
	var wins atomic.Int32
	for _, peer := range []*locationTestPeer{a, b} {
		wg.Go(func() {
			result := p.request(peer.session, 6, proto.StrVal("one"))
			if result.hasResponse && !result.nativeFailure {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("successful creates=%d", wins.Load())
	}
}
