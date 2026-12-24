package gameserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/tunnel"
)

func TestOversizedTunnelRPCResultGetsBoundedError(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	s.SetRPCExecutor(rpcFunc(func(context.Context, tunnel.RPCRequest) (json.RawMessage, error) {
		return nil, errors.New(strings.Repeat("x", 32<<20))
	}))
	server, client := cleanupTestTunnel(t, "large-result")
	watch := time.AfterFunc(12*time.Second, func() { _ = client.Close() })
	defer watch.Stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleTunnelRPC(t.Context(), server, 42, []byte(`{"id":"order"}`))
	}()
	kind, attempt, payload, err := client.ReadRecord()
	var result tunnel.RPCResponse
	if err != nil || kind != tunnel.TypeRPCResponse || attempt != 42 || json.Unmarshal(payload, &result) != nil || result.ID != "order" || result.OK || result.Error != "rpc_result_too_large" {
		t.Fatalf("oversized response fallback: type=%v attempt=%d len=%d err=%v", kind, attempt, len(payload), err)
	}
	<-done
	select {
	case <-server.Done():
		t.Fatal("oversized result closed a healthy connection")
	default:
	}
}
