package tunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

type failingRecordConn struct {
	net.Conn
	writes int
	failAt int
	short  bool
}

func (c *failingRecordConn) Write(b []byte) (int, error) {
	c.writes++
	if c.writes == c.failAt {
		if c.short {
			return len(b) - 1, nil
		}
		return 0, io.ErrClosedPipe
	}
	return len(b), nil
}

func TestWriteRecordRetiresBrokenStream(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write int
		short bool
		want  error
	}{
		{"header", 1, false, io.ErrClosedPipe}, {"header short", 1, true, io.ErrShortWrite},
		{"body", 2, false, io.ErrClosedPipe}, {"body short", 2, true, io.ErrShortWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left, right := net.Pipe()
			defer right.Close()
			wire := &failingRecordConn{Conn: left, failAt: tc.write, short: tc.short}
			conn := newConn(wire, "test")
			defer conn.Close()
			if err := conn.WriteRecord(TypeRPCRequest, 1, []byte("body")); !errors.Is(err, tc.want) {
				t.Fatalf("write error: %v", err)
			}
			select {
			case <-conn.Done():
			default:
				t.Fatal("stream reused after incomplete record")
			}
			if err := conn.WriteRecord(TypePing, 0, nil); !errors.Is(err, ErrClosed) || wire.writes != tc.write {
				t.Fatalf("extra frame: %v, writes=%d", err, wire.writes)
			}
		})
	}
}

func TestWriteRecordDropsCanceledQueuedRequest(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	wire := &failingRecordConn{Conn: left}
	conn := newConn(wire, "test")
	defer conn.Close()
	ctx, cancel := context.WithCancel(t.Context())
	<-conn.writeGate
	done := make(chan error, 1)
	go func() { done <- conn.WriteRecordContext(ctx, TypeRPCRequest, 1, []byte("not sent")) }()
	cancel()
	conn.writeGate <- struct{}{}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled write did not finish")
	}
	if wire.writes != 0 {
		t.Fatalf("sent %d writes after cancellation", wire.writes)
	}
	if err := conn.WriteRecord(TypePing, 0, nil); err != nil {
		t.Fatalf("stream not reusable: %v", err)
	}
}

func TestWriteRecordContextCancelsWhileQueuedBehindWriter(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	conn := newConn(left, "test")
	defer conn.Close()
	<-conn.writeGate
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- conn.WriteRecordContext(ctx, TypeServerEvent, 1, []byte("queued")) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("queued cancellation: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued write did not cancel")
	}
	conn.writeGate <- struct{}{}
}

func TestWriteRecordContextCancelsBlockedServerEvent(t *testing.T) {
	left, right := net.Pipe()
	defer right.Close()
	conn := newConn(left, "test")
	defer conn.Close()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- conn.WriteRecordContext(ctx, TypeServerEvent, 7, []byte("blocked")) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, net.ErrClosed) {
			t.Fatalf("blocked write error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("canceled blocked write did not finish")
	}
	select {
	case <-conn.Done():
	default:
		t.Fatal("canceled partial record left stream reusable")
	}
}
