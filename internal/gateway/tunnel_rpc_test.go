package gateway

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"rf4server/internal/metrics"
	"rf4server/internal/tunnel"
)

// Mark the first record write after the handshake, without relying on sleeps.
type rpcWriteProbe struct {
	net.Conn
	peer  net.Conn
	ready chan struct{}
	once  sync.Once
}

func (p *rpcWriteProbe) Write(b []byte) (int, error) {
	if len(b) == 13 {
		p.once.Do(func() { close(p.ready) })
	}
	return p.Conn.Write(b)
}

func rpcPipe(t *testing.T) (*TunnelManager, *tunnel.Conn, *rpcWriteProbe, *metrics.Server) {
	t.Helper()
	left, right := net.Pipe()
	probe := &rpcWriteProbe{Conn: left, peer: right, ready: make(chan struct{})}
	t.Cleanup(func() { _ = left.Close(); _ = right.Close() })
	accepted := make(chan *tunnel.Conn, 1)
	go func() { srv, _ := tunnel.HandshakeServer(right, "rpc"); accepted <- srv }()
	conn, err := tunnel.HandshakeClient(probe, "rpc")
	if err != nil {
		t.Fatal(err)
	}
	server := <-accepted
	if server == nil {
		t.Fatal("handshake failed")
	}
	_ = right.SetDeadline(time.Now().Add(5 * time.Second))
	obs := metrics.NewServer("", "rpc-test")
	m := NewTunnelManager("", "", slog.New(slog.DiscardHandler), obs, nil)
	m.conn, m.gen = conn, 1
	done := make(chan struct{})
	go func() { defer close(done); m.readLoop(conn, 1) }()
	t.Cleanup(func() { m.Close(); _ = server.Close(); <-done })
	return m, server, probe, obs
}

type rpcReply struct {
	response tunnel.RPCResponse
	err      error
}

func submitRPC(m *TunnelManager, ctx context.Context) <-chan rpcReply {
	reply := make(chan rpcReply, 1)
	go func() {
		resp, err := m.RequestRPC(ctx, tunnel.RPCRequest{ID: "one", Method: "check", UserID: 1})
		reply <- rpcReply{resp, err}
	}()
	return reply
}

func awaitRPC(t *testing.T, reply <-chan rpcReply) rpcReply {
	t.Helper()
	select {
	case r := <-reply:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("RPC still blocked")
	}
	return rpcReply{}
}

func readRPC(t *testing.T, server *tunnel.Conn) uint64 {
	t.Helper()
	kind, attempt, body, err := server.ReadRecord()
	var req tunnel.RPCRequest
	if err != nil || kind != tunnel.TypeRPCRequest || attempt == 0 || json.Unmarshal(body, &req) != nil || req.ID != "one" {
		t.Fatalf("RPC frame: %v %d %s %v", kind, attempt, body, err)
	}
	return attempt
}

func replyRPC(t *testing.T, server *tunnel.Conn, attempt uint64, result string) {
	t.Helper()
	b, err := json.Marshal(tunnel.RPCResponse{ID: "one", OK: true, Result: json.RawMessage(result)})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.WriteRecord(tunnel.TypeRPCResponse, attempt, b); err != nil {
		t.Fatal(err)
	}
}

func TestTunnelRPCResponseAndMetrics(t *testing.T) {
	m, server, _, obs := rpcPipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first := submitRPC(m, ctx)
	a := readRPC(t, server)
	next := submitRPC(m, t.Context())
	b := readRPC(t, server)
	if a == b {
		t.Fatal("retries reused their attempt")
	}
	cancel()
	if r := awaitRPC(t, first); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("cancelled RPC: %+v", r)
	}
	replyRPC(t, server, a, "1")
	replyRPC(t, server, b, "2")
	if r := awaitRPC(t, next); r.err != nil || !r.response.OK || string(r.response.Result) != "2" {
		t.Fatalf("retry: %+v", r)
	}
	m.rpc.mu.Lock()
	left := len(m.rpc.calls)
	m.rpc.mu.Unlock()
	if left != 0 {
		t.Fatalf("RPC subscriptions left: %d", left)
	}
	if n := gatherGatewayMetrics(t, obs.Registry())["gateway_tunnel_sent_total/type=RPC_REQUEST"]; n != 2 {
		t.Fatalf("RPC sent metric=%v want 2", n)
	}
}

func TestTunnelRPCCancelDuringWriteKeepsConnection(t *testing.T) {
	m, server, probe, _ := rpcPipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	call := submitRPC(m, ctx)
	select {
	case <-probe.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("RPC never reached the writer")
	}
	cancel()
	if r := awaitRPC(t, call); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("cancelled write: %+v", r)
	}
	// An admitted write finishes in the background. Cancelling a queued caller
	// cannot put an extra frame on the wire or abort the in-progress record.
	queued, stop := context.WithCancel(t.Context())
	waiter := submitRPC(m, queued)
	stop()
	if r := awaitRPC(t, waiter); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("queued call: %+v", r)
	}
	stale := readRPC(t, server)
	replyRPC(t, server, stale, "3")
	retry := submitRPC(m, t.Context())
	attempt := readRPC(t, server)
	replyRPC(t, server, attempt, "7")
	if r := awaitRPC(t, retry); r.err != nil || string(r.response.Result) != "7" {
		t.Fatalf("retry after cancelled header: %+v", r)
	}
}

func TestTunnelRPCCancelAfterHeaderCompletesFrame(t *testing.T) {
	m, server, probe, _ := rpcPipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.mu.Lock()
	conn := m.conn
	m.mu.Unlock()
	call := submitRPC(m, ctx)
	select {
	case <-probe.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("RPC never reached the writer")
	}
	// Reading the header alone leaves the body write in flight.
	var head [13]byte
	if _, err := io.ReadFull(probe.peer, head[:]); err != nil {
		t.Fatal(err)
	}
	cancel()
	if r := awaitRPC(t, call); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("interrupted body: %+v", r)
	}
	body := make([]byte, binary.LittleEndian.Uint32(head[:4])-9)
	if _, err := io.ReadFull(probe.peer, body); err != nil || !json.Valid(body) {
		t.Fatalf("incomplete body: %s (%v)", body, err)
	}
	select {
	case <-conn.Done():
		t.Fatal("cancelled caller dropped the shared tunnel")
	default:
	}
	retry := submitRPC(m, t.Context())
	attempt := readRPC(t, server)
	replyRPC(t, server, attempt, "4")
	if r := awaitRPC(t, retry); r.err != nil || string(r.response.Result) != "4" {
		t.Fatalf("next frame: %+v", r)
	}
}

func TestTunnelRPCZeroAttemptIsScopedToOneConnection(t *testing.T) {
	old, oldPeer := dialTunnelPair(t, "rpc-old")
	defer old.Close()
	defer oldPeer.Close()
	current, peer := dialTunnelPair(t, "rpc-current")
	defer current.Close()
	defer peer.Close()
	r := newTunnelRPCClient()
	key := rpcKey{current, "one"}
	a, _ := r.register(key)
	b, _ := r.register(key)
	if r.take(key, 0) != nil {
		t.Fatal("ambiguous legacy response stole a retry")
	}
	if r.take(key, a) == nil {
		t.Fatal("missing original attempt")
	}
	if r.take(rpcKey{old, "one"}, 0) != nil {
		t.Fatal("late legacy response completed a different connection")
	}
	if r.take(key, 0) == nil || r.take(key, b) != nil {
		t.Fatal("unique legacy response not delivered exactly once")
	}
}

func TestTunnelRPCCloseReleasesBlockedWriter(t *testing.T) {
	m, _, probe, _ := rpcPipe(t)
	call := submitRPC(m, t.Context())
	select {
	case <-probe.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("writer never started")
	}
	done := make(chan struct{})
	go func() { defer close(done); m.Close() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not drain blocked write")
	}
	if r := awaitRPC(t, call); r.err == nil {
		t.Fatal("blocked write succeeded on close")
	}
	if len(m.rpc.slot) != 0 {
		t.Fatal("Close returned with an active sender")
	}
}
