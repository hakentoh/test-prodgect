package gateway

import (
	"encoding/json"
	"log/slog"
	"testing"

	"rf4server/internal/tunnel"
)

func TestDispatchServerEventValidatesAndRecoversSink(t *testing.T) {
	m := &TunnelManager{log: slog.New(slog.DiscardHandler)}
	called := 0
	m.SetServerEventSink(func(event tunnel.ServerEvent) {
		called++
		if event.UserID == 1 {
			panic("sink failure")
		}
	})
	valid, _ := json.Marshal(tunnel.ServerEvent{UserID: 1, Event: "first"})
	m.dispatchServerEvent(valid)
	valid, _ = json.Marshal(tunnel.ServerEvent{UserID: 2, Event: "second"})
	m.dispatchServerEvent(valid)
	if called != 2 {
		t.Fatalf("sink calls=%d, want 2", called)
	}
	m.dispatchServerEvent([]byte(`{"event":"missing-user"}`))
	if called != 2 {
		t.Fatal("invalid event reached sink")
	}
}
