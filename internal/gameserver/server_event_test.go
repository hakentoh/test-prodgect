package gameserver

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/tunnel"
)

func addEventSession(s *Server, sid uint64, uid int64, conn *tunnel.Conn) *Session {
	sess := newSession(s, sid, "", uid, conn)
	sess.admitted.Store(true)
	s.sessions[sid] = sess
	return sess
}

func TestPublishServerEventOncePerGateway(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	first, peer1 := cleanupTestTunnel(t, "events")
	second, peer2 := cleanupTestTunnel(t, "events")
	other, _ := cleanupTestTunnel(t, "events")
	addEventSession(s, 1, 7, first)
	addEventSession(s, 2, 7, first)
	addEventSession(s, 3, 7, second)
	addEventSession(s, 4, 8, other)
	addEventSession(s, 5, 7, other).admitted.Store(false)
	addEventSession(s, 6, 7, other).closed.Store(true)
	event := tunnel.ServerEvent{UserID: 7, ModID: "maps", EventID: "tick-42", Event: "notice", ServerTime: 123, Payload: json.RawMessage(`{"value":42}`)}
	done := make(chan error, 1)
	go func() { done <- s.PublishServerEvent(event) }()
	// Each net.Pipe write blocks until read. If a second event is sent to
	// the same gateway, or one is sent to an unrelated gateway, the call
	// cannot complete after these two reads.
	type read struct {
		kind  tunnel.RecordType
		sid   uint64
		data  []byte
		err   error
		first bool
	}
	got := make(chan read, 2)
	for i, peer := range []*tunnel.Conn{peer1, peer2} {
		go func() {
			kind, sid, data, err := peer.ReadRecord()
			got <- read{kind, sid, data, err, i == 0}
		}()
	}
	deadline := time.After(3 * time.Second)
	for range 2 {
		select {
		case rec := <-got:
			if rec.err != nil || rec.kind != tunnel.TypeServerEvent || (rec.first && rec.sid != 1 && rec.sid != 2) || (!rec.first && rec.sid != 3) {
				t.Fatalf("bad record %+v", rec)
			}
			want, _ := json.Marshal(event)
			if string(rec.data) != string(want) {
				t.Fatalf("event=%s want=%s", rec.data, want)
			}
		case <-deadline:
			t.Fatal("missing event or extra delivery blocked a gateway")
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-deadline:
		t.Fatal("unexpected additional delivery")
	}
}

func TestPublishServerEventValidatesTargetAndPayload(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	for _, event := range []tunnel.ServerEvent{
		{Event: "notice"}, {UserID: 7, Event: "   "}, {UserID: 7, Event: "notice", Payload: json.RawMessage("{")},
	} {
		if err := s.PublishServerEvent(event); err == nil || errors.Is(err, ErrEventTargetOffline) {
			t.Fatalf("invalid event %+v: %v", event, err)
		}
	}
	addEventSession(s, 1, 7, nil)
	first, peer := cleanupTestTunnel(t, "offline")
	watch := time.AfterFunc(3*time.Second, func() { _ = peer.Close() })
	defer watch.Stop()
	addEventSession(s, 2, 7, first).admitted.Store(false)
	addEventSession(s, 3, 7, first).closed.Store(true)
	if err := s.PublishServerEvent(tunnel.ServerEvent{UserID: 7, Event: "notice"}); !errors.Is(err, ErrEventTargetOffline) {
		t.Fatalf("offline: %v", err)
	}
}

func TestPublishServerEventContinuesAfterWriteFailure(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	broken, _ := cleanupTestTunnel(t, "events")
	healthy, peer := cleanupTestTunnel(t, "events")
	_ = broken.Close()
	addEventSession(s, 1, 7, broken)
	addEventSession(s, 2, 7, healthy)
	done := make(chan error, 1)
	go func() { done <- s.PublishServerEvent(tunnel.ServerEvent{UserID: 7, Event: "notice"}) }()
	watch := time.AfterFunc(3*time.Second, func() { _ = peer.Close() })
	defer watch.Stop()
	if kind, sid, _, err := peer.ReadRecord(); err != nil || kind != tunnel.TypeServerEvent || sid != 2 {
		t.Fatalf("healthy gateway: %v %d %v", kind, sid, err)
	}
	if err := <-done; !errors.Is(err, tunnel.ErrClosed) {
		t.Fatalf("missing partial failure: %v", err)
	}
}

func TestPublishServerEventContextCancelsBlockedGateway(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	conn, peer := cleanupTestTunnel(t, "events-context")
	addEventSession(s, 1, 7, conn)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.PublishServerEventContext(ctx, tunnel.ServerEvent{UserID: 7, Event: "notice"}) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, tunnel.ErrClosed) {
			t.Fatalf("event cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("event cancellation did not finish")
	}
	_ = peer.Close()
}
