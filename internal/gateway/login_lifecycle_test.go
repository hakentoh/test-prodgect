package gateway

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
)

func TestLoginStartRollsBackAllPorts(t *testing.T) {
	for _, blocked := range []int{0, 1, 2} {
		label := []string{"登录服务", "登录兼容口", "个人中心"}[blocked]
		t.Run(label, func(t *testing.T) {
			var reserved [3]net.Listener
			var addresses [3]string
			for i := range reserved {
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = ln.Close() })
				reserved[i], addresses[i] = ln, ln.Addr().String()
			}
			dir := t.TempDir()
			cfg := config.Gateway{
				LoginAddr: addresses[0], LoginCompatAddr: addresses[1], PortalAddr: addresses[2],
				CertFile: filepath.Join(dir, "cert.pem"), KeyFile: filepath.Join(dir, "key.pem"),
				LoginDomain: "localhost", UseridStart: 1000001, TokenTTL: 1,
				UseridMapFile: filepath.Join(dir, "uids.json"),
			}
			if err := EnsureCert(cfg.CertFile, cfg.KeyFile, cfg.LoginDomain); err != nil {
				t.Fatal(err)
			}
			log := logging.Discard()
			srv, err := NewLoginServer(cfg, NewSQLiteStore(openGatewayTestDB(t), log), log, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
			for i, ln := range reserved {
				if i != blocked {
					_ = ln.Close()
				}
			}
			errs, err := srv.Start()
			if err == nil || !strings.Contains(err.Error(), label) || !strings.Contains(err.Error(), addresses[blocked]) || errs != nil {
				t.Fatalf("expected %s bind error, got %v", label, err)
			}
			if srv.Addr() != "" || srv.CompatAddr() != "" || srv.PortalAddr() != "" {
				t.Errorf("failed startup advertised addresses: %q %q %q", srv.Addr(), srv.CompatAddr(), srv.PortalAddr())
			}
			// Retrying without Shutdown proves that all previously bound ports were released.
			_ = reserved[blocked].Close()
			if _, err := srv.Start(); err != nil {
				t.Fatalf("retry failed: %v", err)
			}
			if got := [3]string{srv.Addr(), srv.CompatAddr(), srv.PortalAddr()}; got != addresses {
				t.Fatalf("bound addresses %v, want %v", got, addresses)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if err := srv.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}
			for _, address := range addresses {
				ln, err := net.Listen("tcp", address)
				if err != nil {
					t.Fatalf("address %s still occupied after immediate shutdown: %v", address, err)
				}
				_ = ln.Close()
			}
		})
	}
}
