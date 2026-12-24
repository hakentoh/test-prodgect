package gateway

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

type admissionNotifyListener struct {
	net.Listener
	accepted chan struct{}
}

func (l *admissionNotifyListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		close(l.accepted)
	}
	return c, err
}

// When the connection cap is full, Serve may be waiting to acquire sem after
// Accept has already returned. Closing only the listener does not wake that
// wait. The lifecycle signal must release the admission loop as well.
func TestRealtimeServeCloseUnblocksAdmission(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	notified := &admissionNotifyListener{Listener: ln, accepted: make(chan struct{})}

	s := &RealtimeServer{
		ln:  notified,
		sem: make(chan struct{}, 1),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	s.sem <- struct{}{}
	serveDone := make(chan error, 1)
	go func() { serveDone <- s.Serve() }()

	first, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	select {
	case <-notified.accepted:
	case <-time.After(time.Second):
		t.Fatal("Serve did not accept the connection")
	}

	start := time.Now()
	_ = s.Close()
	select {
	case <-serveDone:
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("Serve stayed blocked on a full admission semaphore: %v", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not stop after RealtimeServer.Close")
	}
}

func TestRealtimeCloseClosesPendingHandshake(t *testing.T) {
	serverConn, client := net.Pipe()
	defer client.Close()
	s := &RealtimeServer{
		pending: make(map[net.Conn]struct{}),
		log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	s.trackPending(serverConn)
	if err := s.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	one := make([]byte, 1)
	if _, err := client.Read(one); err == nil {
		t.Fatal("pending handshake socket remained open")
	}
}
