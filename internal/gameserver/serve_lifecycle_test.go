package gameserver

import (
	"errors"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/tunnel"
)

// 用管道确保半包确实已被服务端读取，不依赖 TCP 排队时序。
type tunnelTestListener struct {
	net.Listener
	conns chan net.Conn
}

func (ln *tunnelTestListener) Accept() (net.Conn, error) {
	c, ok := <-ln.conns
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}

func TestServeDrainsTunnelConnections(t *testing.T) {
	srv := NewServer(config.Game{KeepaliveIntervalSec: 60}, logging.Discard(), nil)
	ln := &tunnelTestListener{conns: make(chan net.Conn, 2)}
	connect := func() net.Conn {
		server, peer := net.Pipe()
		t.Cleanup(func() { _ = peer.Close() })
		ln.conns <- server
		_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
		return peer
	}
	pending, peer := connect(), connect()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	closeListener := sync.OnceFunc(func() { close(ln.conns) })
	t.Cleanup(closeListener)

	if _, err := pending.Write([]byte(tunnel.Magic[:1])); err != nil {
		t.Fatal(err)
	}
	active, err := tunnel.HandshakeClient(peer, srv.cfg.Tunnel.PSK)
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
	if err := active.WriteRecord(tunnel.TypeOpen, 42, []byte(`{"token":"serve-test","userid":42,"reconnect":true}`)); err != nil {
		t.Fatal(err)
	}
	// 同一隧道按序处理。收到 PONG 时 OPEN 已完成，读循环仍在等待下一帧。
	if err := active.WriteRecord(tunnel.TypePing, 0, nil); err != nil {
		t.Fatal(err)
	}
	if kind, _, _, err := active.ReadRecord(); err != nil || kind != tunnel.TypePong {
		t.Fatalf("ping returned %v, %v", kind, err)
	}
	sess := srv.byID(42)
	if sess == nil {
		t.Fatal("missing test session")
	}
	closeListener()
	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not interrupt tunnel I/O")
	}
	if !sess.Closed() || srv.SessionCount() != 0 {
		t.Fatal("Serve returned before session cleanup")
	}
	for _, c := range []net.Conn{pending, peer} {
		if _, err := c.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
			t.Fatalf("peer still connected after Serve returned: %v", err)
		}
	}
}
