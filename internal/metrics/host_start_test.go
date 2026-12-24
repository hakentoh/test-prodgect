package metrics_test

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/gamehost"
	"rf4server/internal/gatewayhost"
	"rf4server/internal/logging"
)

func TestHostRejectsObservationConflictBeforeOpeningStore(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	addr := occupied.Addr().String()
	for _, name := range []string{"gameserver", "gateway"} {
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{
				SQLite: config.SQLite{Path: filepath.Join(t.TempDir(), "players.db"),
					StaticPath: filepath.Join("..", "..", "server_data", "static.sqlite3")},
				Game:    config.Game{ObsAddr: addr},
				Gateway: config.Gateway{ObsAddr: addr},
			}
			var err error
			if name == "gameserver" {
				err = gamehost.Run(t.Context(), cfg, logging.Discard(), gamehost.Hooks{})
			} else {
				err = gatewayhost.Run(t.Context(), cfg, logging.Discard(), gatewayhost.Hooks{})
			}
			var op *net.OpError
			if !errors.As(err, &op) || !strings.Contains(err.Error(), addr) {
				t.Fatalf("expected address-specific bind failure, got %v", err)
			}
			if _, err := os.Stat(cfg.SQLite.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected player database access on startup failure: %v", err)
			}
		})
	}
}
