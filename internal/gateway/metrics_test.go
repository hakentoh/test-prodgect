package gateway

import (
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/metrics"
	"rf4server/internal/proto"
)

func TestGatewayMetricsStayWithOriginatingServer(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Gateway{
		MaxConns: 2, LoginDomain: "localhost",
		CertFile: filepath.Join(dir, "cert.pem"), KeyFile: filepath.Join(dir, "key.pem"),
	}
	if err := EnsureCert(cfg.CertFile, cfg.KeyFile, cfg.LoginDomain); err != nil {
		t.Fatal(err)
	}
	newPair := func(obs *metrics.Server) (*LoginServer, *RealtimeServer) {
		log := slog.New(slog.DiscardHandler)
		store := NewMemStore(1)
		login, err := NewLoginServer(cfg, store, log, obs)
		if err != nil {
			t.Fatal(err)
		}
		return login, NewRealtimeServer(cfg, store, log, nil, obs)
	}
	first := metrics.NewServer("", "first")
	login, rt := newPair(first)
	second := metrics.NewServer("", "second")
	newPair(second)
	login.rejectLogin(httptest.NewRecorder(), httptest.NewRequest("GET", "/login.php", nil), "test")
	sess := &clientSession{srv: rt}
	sess.handleFrame(&proto.Frame{})
	a, b := gatherGatewayMetrics(t, first.Registry()), gatherGatewayMetrics(t, second.Registry())
	for _, key := range []string{"gateway_login_errors_total", "gateway_realtime_frames_in_total/kind=zero"} {
		if a[key] != 1 || b[key] != 0 {
			t.Errorf("%s first/second = %v/%v, want 1/0", key, a[key], b[key])
		}
	}
}

func TestTunnelMetricsRetainStateOnSharedRegistry(t *testing.T) {
	obs := metrics.NewServer("", "shared")
	log := slog.New(slog.DiscardHandler)
	a := NewTunnelManager("", "", log, obs, nil)
	defer a.Close()
	a.tl.up.Set(1)
	b := NewTunnelManager("", "", log, obs, nil)
	defer b.Close()
	if a.tl != b.tl {
		t.Fatal("collectors on the same registry were not reused")
	}
	if got := gatherGatewayMetrics(t, obs.Registry())["gateway_tunnel_up"]; got != 1 {
		t.Fatalf("constructing a manager changed tunnel_up to %v", got)
	}
}
