package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"rf4server/internal/tunnel"
)

// 在虚拟时钟内确认拨号者和排队者都已进入等待，再取消，无需猜测调度时序。
func TestTunnelManagerCloseCancelsBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestTunnelManager(t, nil)
		m.retryN = 5
		start := time.Now()
		result := make(chan error, 2)
		go func() {
			_, err := m.getConn()
			result <- err
		}()
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			_, err := m.getConnContext(ctx)
			result <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting caller returned %v", err)
		}
		m.Close()
		if err := <-result; err != errTunnelClosed {
			t.Fatalf("dialer returned %v after Close", err)
		}
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("cancellation waited for backoff: %v", elapsed)
		}
	})
}

// 等到对端已读到客户端握手，再模拟主服迟迟不回复。取消不能只覆盖退避。
func TestTunnelManagerCloseInterruptsHandshake(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
	m := NewTunnelManager(ln.Addr().String(), "test", slog.New(slog.DiscardHandler), nil, nil)
	defer m.Close()
	const callers = 8
	results := make(chan error, callers)
	for range callers {
		go func() {
			_, err := m.getConn()
			results <- err
		}()
	}
	peer, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(peer, make([]byte, len(tunnel.Magic)+32)); err != nil {
		t.Fatal(err)
	}
	m.Close()
	deadline := time.After(time.Second)
	for range callers {
		select {
		case err := <-results:
			if err != errTunnelClosed {
				t.Fatalf("getConn returned %v, want errTunnelClosed", err)
			}
		case <-deadline:
			t.Fatal("close left callers waiting for handshake timeout")
		}
	}
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("handshake socket did not close: %v", err)
	}
}

// 一个暂停在握手中的拨号者，不能让已取消的 RPC 一直排队，也不能被排队者取消。
func TestTunnelDialCancellationIsPerCaller(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	m := NewTunnelManager(ln.Addr().String(), "test", slog.New(slog.DiscardHandler), nil, nil)
	defer m.Close()
	start := func(ctx context.Context) <-chan error {
		result := make(chan error, 1)
		go func() {
			_, err := m.getConnContext(ctx)
			result <- err
		}()
		return result
	}
	waitCanceled := func(ch <-chan error) {
		t.Helper()
		select {
		case err := <-ch:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v, want cancellation", err)
			}
		case <-time.After(time.Second):
			t.Fatal("caller remained blocked after cancellation")
		}
	}
	owner, cancelOwner := context.WithCancel(t.Context())
	defer cancelOwner()
	first := start(owner)
	unresponsive, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer unresponsive.Close()
	waiter, cancelWaiter := context.WithCancel(t.Context())
	second := start(waiter)
	cancelWaiter()
	waitCanceled(second)
	select {
	case err := <-first:
		t.Fatalf("waiter canceled another caller's dial: %v", err)
	default:
	}
	next := start(t.Context())
	cancelOwner()
	waitCanceled(first)
	// 取消不累计为连接故障，后继请求应立即开始新的一轮握手。
	if err := ln.(*net.TCPListener).SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	nc, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	c, err := tunnel.HandshakeServer(nc, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := <-next; err != nil {
		t.Fatal(err)
	}
	if err := m.send(tunnel.TypePing, 0, nil); err != nil {
		t.Fatal(err)
	}
	_ = nc.SetReadDeadline(time.Now().Add(time.Second))
	if kind, _, _, err := c.ReadRecord(); err != nil || kind != tunnel.TypePing {
		t.Fatalf("new tunnel not usable: %v, %v", kind, err)
	}
}
