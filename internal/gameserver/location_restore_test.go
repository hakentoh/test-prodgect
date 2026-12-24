package gameserver

import (
	"testing"

	"rf4server/internal/proto"
)

func TestLocationChatAfterMapRestore(t *testing.T) {
	db := openStaticTestDB(t)
	const uid int64 = 1000001
	const key = spawnLevelKey
	for _, u := range []int64{uid, uid + 1} {
		seedTravelTestPlayer(t, db, u, 3200)
	}
	if _, err := db.SQL.Exec("UPDATE profile SET level=20,xp=? WHERE uid IN (?,?)", baseXp(20), uid, uid+1); err != nil {
		t.Fatal(err)
	}
	s := newLocationTestServer(t, db)
	a := newLocationTestPeer(t, s, 11, uid, key)
	b := newLocationTestPeer(t, s, 12, uid+1, key)
	other := newLocationTestPeer(t, s, 13, uid+2, "level_002_kirzah_river")
	a.session.SetState("channel", nil)
	b.session.SetState("channel", nil)
	registerLocationTestPeers(s, a, b, other)
	// No synthetic zone, no direct visit assignment and no 24/1. Exercise the saved-map 1/13 path.
	for i, p := range []*locationTestPeer{a, b} {
		if locationKnown(p.session) {
			t.Fatal("unexpected channel before login")
		}
		if err := db.SetPlayerLocation(t.Context(), p.session.Userid, key, key, 0); err != nil {
			t.Fatal(err)
		}
		raw, ok := hEnterMap(locationTestCtx(p.session, proto.Args524()))
		if !ok || len(raw) == 0 {
			t.Fatal("1/13 returned no locator")
		}
		if level, _ := decodeLocator(t, s, raw); level != key {
			t.Fatalf("1/13 restored %q", level)
		}
		if locationKnown(p.session) {
			t.Fatal("login alone must not join a native zone")
		}
		raw, ok = hSocialCurrent(miscCtx(p.session, 24, 2+i, proto.Args524()))
		channel, _, err := proto.DecodeValue(raw, 0, s.Table())
		if !ok || err != nil || channel == nil || channel.TypeID != 402 {
			t.Fatalf("missing auto channel %v", err)
		}
		if id := channel.Field(0); id.StrOr() != key {
			t.Fatalf("auto channel %q", id.StrOr())
		}
	}
	// The native client requests member snapshots on channel refresh.
	for _, p := range []*locationTestPeer{a, b} {
		for _, env := range locationPushBatch(t, p.session, p.received) {
			if env.Main == 24 && env.Sub == 27 {
				t.Fatal("unexpected chat before send")
			}
		}
	}
	for _, pair := range [][2]*locationTestPeer{{a, b}, {b, a}} {
		from, to := pair[0], pair[1]
		uid := uint64(from.session.Userid)
		hSocialPublic(miscCtx(from.session, 24, 10, proto.Args524(proto.StrVal("水边见"))))
		for _, p := range []*locationTestPeer{to, from} {
			batch := locationPushBatch(t, p.session, p.received)
			if len(batch) != 1 {
				t.Fatalf("24/10 after 1/13, sender=%d recipient=%d: expected one 24/27, got %d", uid, p.session.Userid, len(batch))
			}
			assertLocationChat(t, s, batch[0], uid, 0, "水边见", 2)
		}
		raw, ok := hSocialMembers(miscCtx(from.session, 24, 4, proto.Args524()))
		list, _, err := proto.DecodeValue(raw, 0, s.Table())
		if !ok || err != nil || list == nil || len(list.Items) != 4 {
			t.Fatalf("24/4 missing players, err=%v list=%+v", err, list)
		}
		// Seed only the pending catch. Confirm through 14/11 twice to exercise deduplication.
		rod, err := s.CreateItem(t.Context(), from.session.Userid, "tele_10180_4", "backpack", 1)
		if err != nil {
			t.Fatal(err)
		}
		f := &RolledFish{FishGUID: newFishGUID(), GearGUID: rod.GUID, Grade: 1, Species: "perch", LengthM: .3, WeightG: 1234, LocLevel: key, LocChannel: sessChannel(from.session).Name, LuckProtected: true}
		st := s.selectFishingRod(from.session.Userid, f.GearGUID)
		st.mu.Lock()
		st.Pending, st.CastActive, st.InWater = f, true, true
		st.mu.Unlock()
		req := miscCtx(from.session, 14, 11, rigRequestTree(t, proto.Guid(f.GearGUID), proto.Guid(f.FishGUID)))
		hFishingHooked(req)
		hFishingHooked(req)
		if !f.HookConfirmed {
			t.Fatal("14/11 did not confirm the supplied fish")
		}
		// Exercise the 14/4 settlement and its receipt replay, not a second direct notification.
		progressNotificationCatch(t, from.session, f)
		progressNotificationCatch(t, from.session, f)
		batch := locationPushBatch(t, to.session, to.received)
		if len(batch) != 2 {
			t.Fatalf("expected one hook and one catch, got %d", len(batch))
		}
		assertLocationChat(t, s, batch[0], uid, 0, "中鱼了！", 2)
		assertLocationChat(t, s, batch[1], uid, 0, "钓获普通："+s.speciesChatName(t.Context(), f.Species)+" 1.23kg", 2)
		for _, env := range locationPushBatch(t, from.session, from.received) {
			if env.Main == 24 && env.Sub == 27 {
				t.Fatal("unexpected duplicate observer echo")
			}
		}
		for _, grade := range []int64{2, 3, 4} {
			f.Grade = grade
			s.notifyFishLanded(from.session, f, false)
			for _, p := range []*locationTestPeer{from, to} {
				batch = locationPushBatch(t, p.session, p.received)
				if len(batch) != 1 {
					t.Fatalf("grade %d notifications=%d", grade, len(batch))
				}
				assertLocationChat(t, s, batch[0], uid, map[int64]uint64{2: 3, 3: 26, 4: 25}[grade], "", 2)
			}
		}
		setWeatherTestTunable(t, s, "fish_hooked_chat", "1")
		if err := db.BindShortcut(t.Context(), from.session.Userid, 3, rod.GUID); err != nil {
			t.Fatal(err)
		}
		fish := &RolledFish{FishGUID: newFishGUID(), GearGUID: rod.GUID, Grade: 1, Species: "test_fish", WeightG: 2345, LocLevel: key, LocChannel: sessChannel(from.session).Name, LuckProtected: true}
		st = s.selectFishingRod(from.session.Userid, rod.GUID)
		st.mu.Lock()
		st.Pending, st.CastActive, st.InWater, st.Hooked, st.Resolved = fish, true, true, false, false
		st.mu.Unlock()
		hook := miscCtx(from.session, 14, 11, rigRequestTree(t, proto.Guid(rod.GUID), proto.Guid(fish.FishGUID)))
		hFishingHooked(hook)
		hFishingHooked(hook)
		for _, p := range []*locationTestPeer{from, to} {
			count := 0
			for _, env := range locationPushBatch(t, p.session, p.received) {
				if env.Main != 24 || env.Sub != 27 {
					continue
				}
				count++
				viewers := uint64(2)
				if p == from {
					viewers = 1
				}
				assertLocationChat(t, s, env, uid, 0, "[上钩] 快捷栏3号竿：test_fish 2.345kg", viewers)
			}
			if count != 1 {
				t.Fatalf("detailed hook from %d to %d: got %d", uid, p.session.Userid, count)
			}
		}
		setWeatherTestTunable(t, s, "fish_hooked_chat", "0")
		assertNoLocationPushes(t, other)
		t.Logf("uid=%d -> uid=%d: native chat, brief and detailed 14/11 x1 each, 14/4 with replay x1 and grades 2/3/4 delivered", uid, to.session.Userid)
	}
	// Explicit movement must supersede the entry fallback. No reset on the same map.
	hSocialMove(miscCtx(b.session, 24, 1, proto.Args524(proto.StrVal("nav1_01"))))
	assertLocationMemberBatch(t, s, a, 29, uint64(b.session.Userid), key)
	if raw, ok := hEnterMap(locationTestCtx(b.session, proto.Args524())); !ok || len(raw) == 0 || sessChannel(b.session).Name != "nav1_01" {
		t.Fatal("re-entry overwrote explicit channel")
	}
	hSocialPublic(miscCtx(a.session, 24, 10, proto.Args524(proto.StrVal("不同区"))))
	assertNoLocationPushes(t, b)
	assertNoLocationPushes(t, other)
}

func TestLocationRestoreEntrySurvivesSessionTakeover(t *testing.T) {
	db := openStaticTestDB(t)
	const uid int64 = 1000001
	const key = spawnLevelKey
	seedTravelTestPlayer(t, db, uid, 0)
	if err := db.SetPlayerLocation(t.Context(), uid, key, key, 0); err != nil {
		t.Fatal(err)
	}
	s := newLocationTestServer(t, db)
	old := newLocationTestPeer(t, s, 11, uid, key)
	old.session.SetState("channel", nil)
	registerLocationTestPeers(s, old)
	if raw, ok := hEnterMap(locationTestCtx(old.session, proto.Args524())); !ok || len(raw) == 0 {
		t.Fatal("1/13 returned no locator")
	}
	if level, _ := old.session.GetState("chat.entered"); level != key {
		t.Fatalf("entry marker=%v, want %q", level, key)
	}

	replacement, _ := newTunnelProbe(t, s)
	replacement.Userid = uid
	replacement.Token = old.session.Token
	replacement.gatewaySID = 12
	s.registerSession(replacement)
	if level, _ := replacement.GetState("chat.entered"); level != key {
		t.Fatalf("replacement lost entry marker: %v", level)
	}

	raw, ok := hSocialCurrent(miscCtx(replacement, 24, 3, proto.Args524()))
	channel, _, err := proto.DecodeValue(raw, 0, s.Table())
	if !ok || err != nil || channel == nil || channel.TypeID != 402 {
		t.Fatalf("replacement did not restore default channel: %v %+v", err, channel)
	}
	id := channel.Field(0)
	if id.StrOr() != key {
		t.Fatalf("replacement default channel=%q, want %q", id.StrOr(), key)
	}
}
