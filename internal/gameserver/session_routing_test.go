package gameserver

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/tunnel"
)

func startRoutingTunnel(t *testing.T, s *Server) *tunnel.Conn {
	t.Helper()
	server, peer := cleanupTestTunnel(t, "routing")
	done := make(chan struct{})
	go func() { defer close(done); s.handleTunnel(t.Context(), server) }()
	watch := time.AfterFunc(6*time.Second, func() { _ = peer.Close() })
	t.Cleanup(func() { watch.Stop(); _ = peer.Close(); <-done })
	return peer
}

func routeRecord(t *testing.T, peer *tunnel.Conn, kind tunnel.RecordType, sid uint64, payload []byte) {
	t.Helper()
	if err := peer.WriteRecord(kind, sid, payload); err != nil {
		t.Fatal(err)
	}
	// PONG confirms that all previous records on this connection have been handled.
	if err := peer.WriteRecord(tunnel.TypePing, 0, nil); err != nil {
		t.Fatal(err)
	}
	for {
		got, _, _, err := peer.ReadRecord()
		if err != nil {
			t.Fatal(err)
		}
		if got == tunnel.TypeData {
			continue
		}
		if got != tunnel.TypePong {
			t.Fatalf("barrier: %v", got)
		}
		return
	}
}

func routeOpen(t *testing.T, peer *tunnel.Conn, sid uint64, uid int64, token string) {
	t.Helper()
	body, err := json.Marshal(tunnel.OpenPayload{Token: token, Userid: uid, Reconnect: true})
	if err != nil {
		t.Fatal(err)
	}
	routeRecord(t, peer, tunnel.TypeOpen, sid, body)
}

func routeData(t *testing.T, peer *tunnel.Conn, sid uint64) {
	t.Helper()
	routeRecord(t, peer, tunnel.TypeData, sid, proto.BuildRequestEnvelope(9, 250, 7, append(emptyArgsBody(), 1)))
}

func TestGatewaySessionNumbersAreLocalToEachTunnel(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	first, second := startRoutingTunnel(t, s), startRoutingTunnel(t, s)
	seen := make(chan *Session, 4)
	s.dispatch.Register(250, 7, func(c *Ctx) ([]byte, bool) { seen <- c.Sess; return emptyArgsBody(), true })
	for i, peer := range []*tunnel.Conn{first, second} {
		routeOpen(t, peer, 1, int64(i+11), fmt.Sprintf("t%d", i))
	}
	if count, uids := s.OnlineSnapshot(); count != 2 || !slices.Equal(uids, []int64{11, 12}) {
		t.Fatalf("second OPEN displaced the first player: %d %v", count, uids)
	}
	routeData(t, first, 1)
	routeData(t, second, 1)
	next := func() *Session {
		t.Helper()
		select {
		case sess := <-seen:
			return sess
		case <-time.After(time.Second):
			t.Fatal("missing routed request")
		}
		return nil
	}
	a, b := next(), next()
	if a == b || a.Userid != 11 || b.Userid != 12 || a.ID == b.ID {
		t.Fatalf("session identities: %d/%d, %d/%d", a.Userid, a.ID, b.Userid, b.ID)
	}
	// Even if its server-side ID was remapped, the gateway still expects wire SID 1.
	done := make(chan error, 1)
	go func() { done <- s.PublishServerEvent(tunnel.ServerEvent{UserID: 12, Event: "notice"}) }()
	read := func(want tunnel.RecordType, match string) {
		t.Helper()
		for {
			kind, sid, data, err := second.ReadRecord()
			if err != nil || sid != 1 {
				t.Fatalf("gateway route %v %d %v", kind, sid, err)
			}
			if kind == tunnel.TypeData && (want != kind || string(data) != match) {
				continue
			}
			if kind != want || (match != "" && string(data) != match) {
				t.Fatalf("outbound %v %q, want %v %q", kind, data, want, match)
			}
			return
		}
	}
	read(tunnel.TypeServerEvent, "")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	routeRecord(t, first, tunnel.TypeClose, 1, nil)
	if !a.Closed() || b.Closed() || s.byID(b.ID) != b || s.SessionCount() != 1 {
		t.Fatal("CLOSE crossed tunnels")
	}
	routeData(t, second, 1)
	if next() != b {
		t.Fatal("wrong survivor")
	}
	go func() { b.SendEnvelope([]byte("response")); done <- nil }()
	read(tunnel.TypeData, "response")
	<-done
	go func() { b.disconnect("test-close"); done <- nil }()
	read(tunnel.TypeClose, "test-close")
	<-done
	if s.SessionCount() != 0 {
		t.Fatal("disconnect retained the remapped session")
	}
}

func TestOldTunnelCannotActOnReconnectedSession(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	first, second := startRoutingTunnel(t, s), startRoutingTunnel(t, s)
	seen := make(chan *Session, 2)
	s.dispatch.Register(250, 7, func(c *Ctx) ([]byte, bool) { seen <- c.Sess; return emptyArgsBody(), true })
	routeOpen(t, first, 7, 42, "rejoin")
	old := s.byID(7)
	routeOpen(t, second, 7, 42, "rejoin")
	if !old.Closed() {
		t.Fatal("old session did not close on takeover")
	}
	routeData(t, first, 7)
	routeRecord(t, first, tunnel.TypeClose, 7, nil)
	if len(seen) != 0 || s.SessionCount() != 1 {
		t.Fatalf("late DATA or CLOSE reached replacement: requests=%d sessions=%d", len(seen), s.SessionCount())
	}
	routeData(t, second, 7)
	select {
	case sess := <-seen:
		if sess == old || sess.Userid != 42 || sess.Closed() {
			t.Fatal("invalid replacement")
		}
	default:
		t.Fatal("replacement no longer receives requests")
	}
}

func TestRepeatedOpenDoesNotOrphanPreviousSession(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	peer := startRoutingTunnel(t, s)
	routeOpen(t, peer, 1, 41, "first")
	old := s.byID(1)
	routeOpen(t, peer, 1, 42, "replacement")
	if !old.Closed() {
		t.Cleanup(func() { old.Close("test") })
		t.Fatal("duplicate route left old keepalive running")
	}
	if count, uids := s.OnlineSnapshot(); count != 1 || !slices.Equal(uids, []int64{42}) {
		t.Fatalf("replacement: %d %v", count, uids)
	}
	s.CloseAll()
	routeRecord(t, peer, tunnel.TypeClose, 1, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.routes) != 0 || len(s.byToken) != 0 || len(s.sessions) != 0 {
		t.Fatal("CloseAll retained session indexes")
	}
}

func TestOpenReplacesBothPriorRouteAndPriorToken(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	first, second := startRoutingTunnel(t, s), startRoutingTunnel(t, s)
	routeOpen(t, first, 1, 11, "first")
	routeOpen(t, second, 2, 12, "second")
	a, b := s.byID(1), s.byID(2)
	routeOpen(t, second, 2, 11, "first")
	if !a.Closed() || !b.Closed() || s.SessionCount() != 1 {
		t.Fatal("both superseded sessions must close")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	replacement := s.byToken["first"]
	if replacement == nil || replacement.Closed() || len(s.routes) != 1 || len(s.byToken) != 1 ||
		s.sessions[replacement.ID] != replacement || s.routes[sessionRoute{replacement.tunnel, 2}] != replacement {
		t.Fatal("session indexes disagree after simultaneous replacement")
	}
}
