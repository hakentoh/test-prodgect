package gameserver

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/tunnel"
)

type testRPCExecutor struct{}

func (testRPCExecutor) ExecuteRPC(_ context.Context, request tunnel.RPCRequest) (json.RawMessage, error) {
	return json.RawMessage(`{"method":"` + request.Method + `"}`), nil
}

func TestHandleTunnelRPCUsesOptionalExecutor(t *testing.T) {
	s := NewServer(config.Game{Tunnel: config.Tunnel{PSK: "extension-test"}}, slog.New(slog.DiscardHandler), nil)
	s.SetRPCExecutor(testRPCExecutor{})
	server, client := cleanupTestTunnel(t, s.cfg.Tunnel.PSK)
	request, err := json.Marshal(tunnel.RPCRequest{ID: "r1", UserID: 7, Method: "extension.ping"})
	if err != nil {
		t.Fatal(err)
	}
	resultCh := make(chan struct {
		typ     tunnel.RecordType
		attempt uint64
		payload []byte
		err     error
	}, 1)
	go func() {
		typ, attempt, payload, err := client.ReadRecord()
		resultCh <- struct {
			typ     tunnel.RecordType
			attempt uint64
			payload []byte
			err     error
		}{typ, attempt, payload, err}
	}()
	s.handleTunnelRPC(t.Context(), server, 4, request)
	type result struct {
		ID string `json:"id"`
		OK bool   `json:"ok"`
	}
	record := <-resultCh
	attempt, payload, err := record.attempt, record.payload, record.err
	if err != nil {
		t.Fatal(err)
	}
	if record.typ != tunnel.TypeRPCResponse {
		t.Fatalf("record type = %v", record.typ)
	}
	if attempt != 4 {
		t.Fatalf("attempt=%d, want 4", attempt)
	}
	var response result
	if err := json.Unmarshal(payload, &response); err != nil {
		t.Fatal(err)
	}
	if response.ID != "r1" || !response.OK {
		t.Fatalf("response=%s", payload)
	}
}
