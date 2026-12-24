package gameserver

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/tunnel"
)

type rpcFunc func(context.Context, tunnel.RPCRequest) (json.RawMessage, error)

func (f rpcFunc) ExecuteRPC(ctx context.Context, req tunnel.RPCRequest) (json.RawMessage, error) {
	return f(ctx, req)
}

func TestServeDrainsTunnelRPC(t *testing.T) {
	for _, mode := range []string{"disconnect", "shutdown"} {
		t.Run(mode, func(t *testing.T) {
			s := NewServer(config.Game{}, logging.Discard(), nil)
			started, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
			resume := sync.OnceFunc(func() { close(release) })
			defer resume()
			s.SetRPCExecutor(rpcFunc(func(ctx context.Context, req tunnel.RPCRequest) (json.RawMessage, error) {
				close(started)
				select {
				case <-ctx.Done():
					close(cancelled)
				case <-release:
					return nil, errors.New("test abandoned")
				}
				<-release
				return nil, ctx.Err()
			}))
			ln := &tunnelTestListener{conns: make(chan net.Conn, 1)}
			stop := sync.OnceFunc(func() { close(ln.conns) })
			defer stop()
			server, peer := net.Pipe()
			defer peer.Close()
			ln.conns <- server
			done := make(chan error, 1)
			go func() { done <- s.Serve(ln) }()
			client, err := tunnel.HandshakeClient(peer, "")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
			if err := client.WriteRecord(tunnel.TypeRPCRequest, 71, []byte(`{"id":"pending"}`)); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("executor did not start")
			}
			// RPC 在执行时保活仍应由读循环立即处理。
			if err := client.WriteRecord(tunnel.TypePing, 0, nil); err != nil {
				t.Fatal(err)
			}
			if rt, _, _, err := client.ReadRecord(); err != nil || rt != tunnel.TypePong {
				t.Fatalf("ping while RPC active: %v %v", rt, err)
			}
			if mode == "disconnect" {
				_ = client.Close()
			} else {
				stop()
			}
			select {
			case <-cancelled:
			case <-time.After(2 * time.Second):
				t.Fatal("RPC did not receive cancellation")
			}
			stop()
			select {
			case <-done:
				t.Fatal("Serve returned while executor was still cleaning up")
			default:
			}
			resume()
			select {
			case err := <-done:
				if !errors.Is(err, net.ErrClosed) {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("Serve did not drain RPC")
			}
		})
	}
}

func TestTunnelRPCFailureDoesNotStopDispatch(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	s.SetRPCExecutor(rpcFunc(func(ctx context.Context, req tunnel.RPCRequest) (json.RawMessage, error) {
		switch req.Method {
		case "panic":
			panic("extension failure")
		case "bad":
			return json.RawMessage("{"), nil
		case "rejected":
			return nil, errors.New("denied")
		default:
			return json.RawMessage("42"), nil
		}
	}))
	server, client := cleanupTestTunnel(t, "rpc-recovery")
	done := make(chan struct{})
	go func() { defer close(done); s.handleTunnel(t.Context(), server) }()
	watch := time.AfterFunc(4*time.Second, func() { _ = client.Close() })
	defer watch.Stop()
	for i, tc := range []struct{ method, problem string }{
		{"panic", "rpc_executor_failed"}, {"bad", "invalid_rpc_result"}, {"rejected", "denied"}, {"valid", ""},
	} {
		b, err := json.Marshal(tunnel.RPCRequest{ID: "repeat", Method: tc.method})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.WriteRecord(tunnel.TypeRPCRequest, uint64(i), b); err != nil {
			t.Fatal(err)
		}
		kind, attempt, payload, err := client.ReadRecord()
		var resp tunnel.RPCResponse
		if err != nil || kind != tunnel.TypeRPCResponse || attempt != uint64(i) || json.Unmarshal(payload, &resp) != nil || resp.ID != "repeat" || resp.OK != (tc.problem == "") || resp.Error != tc.problem || (resp.OK && string(resp.Result) != "42") {
			t.Fatalf("method=%s: %v %d %s %v", tc.method, kind, attempt, payload, err)
		}
	}
	_ = client.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("read loop did not exit")
	}
}

func TestTunnelRPCWithoutExecutor(t *testing.T) {
	s := NewServer(config.Game{}, logging.Discard(), nil)
	resp := s.executeTunnelRPC(t.Context(), tunnel.RPCRequest{ID: "missing"})
	if resp.OK || resp.ID != "missing" || resp.Error != "rpc_executor_unavailable" {
		t.Fatalf("response=%+v", resp)
	}
}
