package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/metrics"
	"rf4server/internal/tunnel"
)

type admissionHookFunc func(context.Context, int64, bool) (*tunnel.SessionMetadata, string, bool)

func (f admissionHookFunc) Admit(ctx context.Context, uid int64, reconnect bool) (*tunnel.SessionMetadata, string, bool) {
	return f(ctx, uid, reconnect)
}

const admissionToken = "local|admission|1000001|test"

func startAdmissionGateway(t *testing.T, hook AdmissionHook) (*RealtimeServer, *tunnel.Conn, *metrics.Server) {
	t.Helper()
	store := NewMemStore(1)
	if err := store.SaveToken(t.Context(), admissionToken, TokenInfo{Userid: 1000001, LoginEpoch: 123}, time.Hour); err != nil {
		t.Fatal(err)
	}
	tm := newTestTunnelManager(t, nil)
	local, peer := dialTunnelPair(t, "admission-test")
	tm.conn = local
	t.Cleanup(func() {
		tm.Close()
		_ = peer.Close()
	})
	obs := metrics.NewServer("", "admission-test")
	cfg := config.Gateway{RealtimeAddr: "127.0.0.1:0", MaxConns: 2, TransportKeepaliveSec: 3600}
	rt := NewRealtimeServer(cfg, store, slog.New(slog.DiscardHandler), tm, obs)
	rt.SetAdmissionHook(hook)
	if err := rt.Listen(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = rt.Serve() }()
	t.Cleanup(func() { _ = rt.Close() })
	return rt, peer, obs
}

func TestAdmissionGatewayOpen(t *testing.T) {
	shared := &tunnel.SessionMetadata{LoginEpoch: 999, APIVersion: "0.9", ClientID: "demo", ContentHash: "content", ModIDs: []string{"a"}, Capabilities: []string{"fishing"}}
	for _, tc := range []struct {
		name                 string
		installed, reconnect bool
		metadata             *tunnel.SessionMetadata
	}{
		{"vanilla", false, false, nil},
		{"pass-through", true, false, nil},
		{"login", true, false, shared},
		{"reconnect", true, true, shared},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			var hook AdmissionHook
			if tc.installed {
				hook = admissionHookFunc(func(ctx context.Context, uid int64, reconnect bool) (*tunnel.SessionMetadata, string, bool) {
					calls.Add(1)
					if ctx.Err() != nil || uid != 1000001 || reconnect != tc.reconnect {
						t.Errorf("unexpected admission: %v, %d, %v", ctx.Err(), uid, reconnect)
					}
					return tc.metadata, "", true
				})
			}
			rt, peer, _ := startAdmissionGateway(t, hook)
			conn := dialRaw(t, rt.RealAddr(), admissionToken, tc.reconnect)
			defer conn.Close()
			timeout := time.AfterFunc(3*time.Second, func() { _ = peer.Close() })
			defer timeout.Stop()
			typ, sid, payload, err := peer.ReadRecord()
			if err != nil || typ != tunnel.TypeOpen || sid == 0 {
				t.Fatalf("expected OPEN, got %v sid=%d err=%v", typ, sid, err)
			}
			var op tunnel.OpenPayload
			if err := json.Unmarshal(payload, &op); err != nil {
				t.Fatal(err)
			}
			if op.Token != admissionToken || op.Userid != 1000001 || op.Reconnect != tc.reconnect || op.ClientIP != "127.0.0.1" {
				t.Fatalf("wrong identity in OPEN: %+v", op)
			}
			if tc.installed && calls.Load() != 1 {
				t.Fatalf("calls = %d", calls.Load())
			}
			if tc.metadata == nil {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(payload, &fields); err != nil {
					t.Fatal(err)
				}
				if _, present := fields["metadata"]; present || len(fields) != 4 {
					t.Fatalf("vanilla OPEN changed: %s", payload)
				}
			} else {
				want := *shared
				want.LoginEpoch = 123
				if !reflect.DeepEqual(op.Metadata, &want) || shared.LoginEpoch != 999 {
					t.Fatalf("metadata = %+v, original epoch = %d", op.Metadata, shared.LoginEpoch)
				}
			}
		})
	}
}

func dialForAdmission(t *testing.T, rt *RealtimeServer, token string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", rt.RealAddr(), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(buildAuthPacket(token)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestAdmissionRejectsBeforeGreetingOnlyAfterTokenCheck(t *testing.T) {
	var calls atomic.Int32
	rt, _, obs := startAdmissionGateway(t, admissionHookFunc(func(context.Context, int64, bool) (*tunnel.SessionMetadata, string, bool) {
		calls.Add(1)
		return nil, "content_mismatch", false
	}))
	for i, token := range []string{"local|unknown|1000001|test", admissionToken} {
		conn := dialForAdmission(t, rt, token)
		n, err := conn.Read(make([]byte, 36))
		var ne net.Error
		if n != 0 || err == nil || errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("expected disconnect before greeting, n=%d err=%v", n, err)
		}
		if calls.Load() != int32(i) || sessionCount(rt) != 0 || rt.sidSeq.Load() != 0 || authFailureCount(t, obs) != float64(i+1) {
			t.Fatalf("wrong admission ordering, calls=%d sid=%d failures=%v", calls.Load(), rt.sidSeq.Load(), authFailureCount(t, obs))
		}
	}
}

func TestAdmissionCloseCancelsAndDrainsHook(t *testing.T) {
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	rt, _, obs := startAdmissionGateway(t, admissionHookFunc(func(ctx context.Context, _ int64, _ bool) (*tunnel.SessionMetadata, string, bool) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return nil, "shutdown", false
	}))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	dialForAdmission(t, rt, admissionToken)
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("admission did not start")
	}
	done := make(chan error, 1)
	go func() { done <- rt.Close() }()
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not cancel blocked admission")
	}
	select {
	case <-done:
		t.Fatal("Close returned while extension was still running")
	default:
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not drain admission")
	}
	if rt.sidSeq.Load() != 0 || authFailureCount(t, obs) != 0 {
		t.Fatal("shutdown counted as admission or auth failure")
	}
}
