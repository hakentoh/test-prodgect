package metrics

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"rf4server/internal/buildinfo"
)

func TestBuildIdentityIsScopedToTheRunningComponent(t *testing.T) {
	version, commit, ts := buildinfo.Version, buildinfo.GitCommit, buildinfo.BuildTs
	overlay, api := buildinfo.OverlayCommit, buildinfo.OverlayAPI
	t.Cleanup(func() {
		buildinfo.Version, buildinfo.GitCommit, buildinfo.BuildTs = version, commit, ts
		buildinfo.OverlayCommit, buildinfo.OverlayAPI = overlay, api
	})
	buildinfo.Version, buildinfo.GitCommit, buildinfo.BuildTs = "0.1.13", "1234567", "20261219000000"
	buildinfo.OverlayCommit, buildinfo.OverlayAPI = "", ""
	stock := NewServer(":0", "admin")
	buildinfo.OverlayCommit, buildinfo.OverlayAPI = "abc1234", "0.9.0"
	enhanced := NewServer(":0", "gateway")
	for _, tc := range []struct {
		server  *Server
		process string
		overlay bool
	}{{stock, "admin", false}, {enhanced, "gateway", true}} {
		want := map[string]any{
			"process": tc.process, "pid": float64(os.Getpid()), "version": "0.1.13",
			"commit": "1234567", "buildts": "20261219000000",
			"host_api": "1", "game_version": "4.0.25034",
			"capabilities": []any{"build-info", "request-hooks", "session-events", "server-events", "shared-tunnel-rpc", "room-invite-v1", "gateway-admission", "host-lifecycle", "item-catalog"},
		}
		if tc.overlay {
			want["overlay_commit"], want["overlay_api"] = "abc1234", "0.9.0"
		}
		for _, ready := range []bool{false, true} {
			tc.server.SetReady(ready)
			w := httptest.NewRecorder()
			tc.server.srv.Handler.ServeHTTP(w, httptest.NewRequest("GET", "/buildinfo", nil))
			var got map[string]any
			if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
				w.Header().Get("Content-Type") != "application/json" ||
				json.Unmarshal(w.Body.Bytes(), &got) != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s ready=%t: %d %v %s", tc.process, ready, w.Code, w.Header(), w.Body.String())
			}
		}
		w := httptest.NewRecorder()
		tc.server.srv.Handler.ServeHTTP(w, httptest.NewRequest("POST", "/buildinfo", nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST /buildinfo: %d", w.Code)
		}
	}
}

func BenchmarkReadBuildIdentity(b *testing.B) {
	s := NewServer(":0", "gameserver")
	for _, path := range []string{"/buildinfo", "/metrics"} {
		b.Run(path, func(b *testing.B) {
			r := httptest.NewRequest("GET", path, nil)
			b.ReportAllocs()
			var size int
			for b.Loop() {
				w := httptest.NewRecorder()
				s.srv.Handler.ServeHTTP(w, r)
				size = w.Body.Len()
			}
			b.ReportMetric(float64(size), "bytes/response")
		})
	}
}
