package metrics

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStartReportsBindErrorsBeforeReturning(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	addr := occupied.Addr().String()
	srv := NewServer(addr, "test")
	errs, err := srv.Start()
	var op *net.OpError
	if err == nil || !errors.As(err, &op) || !strings.Contains(err.Error(), addr) || errs != nil {
		t.Fatalf("expected synchronous bind error for %s, got %v", addr, err)
	}
	_ = occupied.Close()
	errs, err = srv.Start()
	if err != nil {
		t.Fatalf("could not retry after conflict: %v", err)
	}
	defer srv.Shutdown(context.Background())
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	for _, ready := range []bool{false, true} {
		srv.SetReady(ready)
		resp, err := client.Get("http://" + addr + "/readyz")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if (ready && resp.StatusCode != http.StatusOK) || (!ready && resp.StatusCode != http.StatusServiceUnavailable) {
			t.Fatalf("ready=%v: HTTP %d", ready, resp.StatusCode)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if readyzCode(srv) != http.StatusServiceUnavailable {
		t.Error("shutdown did not withdraw readiness")
	}
	select {
	case err := <-errs:
		t.Errorf("reported normal shutdown as a failure: %v", err)
	default:
	}
}

func TestImmediateMetricsShutdownReleasesSocket(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	_ = probe.Close()
	for range 10 {
		srv := NewServer(addr, "test")
		if _, err := srv.Start(); err != nil {
			t.Fatal(err)
		}
		if err := srv.Shutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
