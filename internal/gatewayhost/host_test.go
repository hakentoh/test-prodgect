package gatewayhost

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/gateway"
	"rf4server/internal/logging"
)

func testGatewayConfig(t *testing.T) *config.Config {
	t.Helper()
	root := t.TempDir()
	cfg := &config.Config{
		SQLite: config.SQLite{
			Path:       filepath.Join(root, "gateway.db"),
			StaticPath: filepath.Join("..", "..", "server_data", "static.sqlite3"),
		},
		Gateway: config.Gateway{
			LoginAddr:     "127.0.0.1:0",
			RealtimeAddr:  "127.0.0.1:0",
			ObsAddr:       "127.0.0.1:0",
			CertFile:      filepath.Join(root, "cert.pem"),
			KeyFile:       filepath.Join(root, "key.pem"),
			AdvertiseHost: "127.0.0.1",
			LoginDomain:   "localhost",
			MaxConns:      4,
			TokenTTL:      1,
			UseridStart:   1,
			Tunnel:        config.Tunnel{Addr: "127.0.0.1:0", PSK: "test-psk"},
		},
	}
	if err := gateway.EnsureCertForHost(cfg.Gateway.CertFile, cfg.Gateway.KeyFile,
		cfg.Gateway.LoginDomain, cfg.Gateway.AdvertiseHost); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestGatewayRollsBackStartup(t *testing.T) {
	for _, reason := range []string{"cancel", "configure", "bind"} {
		t.Run(reason, func(t *testing.T) {
			cfg := testGatewayConfig(t)
			occupied, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer occupied.Close()
			cfg.Gateway.PortalAddr = occupied.Addr().String()
			cfg.Gateway.LoginCompatAddr = "127.0.0.1:0"
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			injected := errors.New("failed configuration")
			cleaned := 0
			err = Run(ctx, cfg, logging.Discard(), Hooks{
				Configure: func(ext context.Context, r Runtime) (func(), error) {
					cleanup := func() {
						cleaned++
						if ext.Err() == nil || r.DB.SQL.PingContext(t.Context()) != nil {
							t.Error("expected cancelled extension and live store during cleanup")
						}
						select {
						case <-r.Ready:
							t.Error("announced a partially configured gateway")
						default:
						}
						if addr := r.Realtime.RealAddr(); reason == "bind" {
							if addr == "" {
								t.Fatal("expected realtime to have reserved its address")
							}
							ln, err := net.Listen("tcp", addr)
							if err != nil {
								t.Fatalf("realtime still accepting during cleanup: %v", err)
							}
							_ = ln.Close()
						} else if addr != "" {
							t.Errorf("unexpected realtime bind after %s", reason)
						}
					}
					switch reason {
					case "configure":
						return cleanup, injected
					case "cancel":
						cancel()
					}
					return cleanup, nil
				},
			})
			if cleaned != 1 {
				t.Fatalf("cleanup count = %d", cleaned)
			}
			if (reason == "cancel" && err != nil) ||
				(reason == "configure" && !errors.Is(err, injected)) ||
				(reason == "bind" && (err == nil || !strings.Contains(err.Error(), "个人中心监听"))) {
				t.Fatalf("unexpected %s result: %v", reason, err)
			}
		})
	}
}

func TestConfigureRunsBeforeRealtimeListen(t *testing.T) {
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	realtimeAddr := reserved.Addr().String()
	_ = reserved.Close()

	cfg := testGatewayConfig(t)
	cfg.Gateway.RealtimeAddr = realtimeAddr

	stop := errors.New("stop after configure")
	err = Run(t.Context(), cfg, logging.Discard(), Hooks{
		Configure: func(_ context.Context, _ Runtime) (func(), error) {
			probe, err := net.Listen("tcp", realtimeAddr)
			if err != nil {
				t.Fatalf("realtime listener was bound before Configure: %v", err)
			}
			_ = probe.Close()
			return nil, stop
		},
	})
	if !errors.Is(err, stop) {
		t.Fatalf("Run error = %v, want %v", err, stop)
	}
}

func TestRuntimeReadyClosesAfterGatewayStarts(t *testing.T) {
	cfg := testGatewayConfig(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, cfg, logging.Discard(), Hooks{
			Configure: func(hookCtx context.Context, runtime Runtime) (func(), error) {
				if runtime.Ready == nil {
					return nil, errors.New("Configure did not receive a ready signal")
				}
				go func() {
					select {
					case <-runtime.Ready:
						close(ready)
					case <-hookCtx.Done():
					}
				}()
				return nil, nil
			},
		})
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("gateway did not publish ready")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("gateway did not stop")
	}
}
