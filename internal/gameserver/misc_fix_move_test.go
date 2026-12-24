package gameserver

import (
	"testing"

	"rf4server/internal/proto"
)

func TestSocialMoveAcknowledgesRequestedLocation(t *testing.T) {
	s, _, _ := newEscapeProbeServer(t)
	peer := newLocationTestPeer(t, s, 1, 101, "level_001_lake")
	registerLocationTestPeers(s, peer)
	for _, target := range []string{"nav12_02", "nav12_02", ""} {
		raw, ok := hSocialMove(miscCtx(peer.session, 24, 1, proto.Args524(proto.StrVal(target))))
		if !ok {
			t.Fatal("move did not reply")
		}
		channel, _, err := proto.DecodeValue(raw, 0, s.Table())
		if err != nil {
			t.Fatal(err)
		}
		// The native move callback dereferences the DTO and compares
		// kdihicjpggi (wire f1) to the requested location before installing
		// it. A mismatching name retries; null cannot acknowledge it.
		id, name := channel.Field(0), channel.Field(1)
		if channel.Kind != proto.KindObj || channel.TypeID != 402 || id.StrOr() != "nav12_02" || name.StrOr() != "nav12_02" {
			t.Fatalf("move cannot install the requested channel: %+v", channel)
		}
		if channel.Field(3).Num == nil || *channel.Field(3).Num != 1 {
			t.Fatalf("channel count=%+v", channel.Field(3))
		}
		if sessChannel(peer.session).Name != id.StrOr() {
			t.Fatal("server and acknowledged client channel IDs differ")
		}
	}
	assertNoLocationPushes(t, peer)
}
