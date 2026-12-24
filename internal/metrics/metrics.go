// Package metrics 提供每个进程的内观测听 HTTP 端口：
//
//	/healthz         存活探针（进程活着即 200）
//	/readyz          就绪探针（依赖就绪后 200，可通过 SetReady 控制）
//	/buildinfo       当前进程的构建身份
//	/metrics         Prometheus 指标
//	/debug/pprof     Go 性能剖析
//
// gateway / gameserver / admin 各自可起一个（默认用独立端口）。RF4 Hub launcher
// 负责启动这些进程，并通过本机代理聚合它们的控制入口。
package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"rf4server/internal/buildinfo"
)

type Server struct {
	srv     *http.Server
	reg     *prometheus.Registry
	serveWG sync.WaitGroup

	// ready 由主 goroutine 写、/readyz handler goroutine 读，必须原子访问。
	ready   atomic.Bool
	started time.Time
}

// NewServer 构建观测端口。name 用于进程标签（gateway/gameserver/admin）。
func NewServer(addr, name string) *Server {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	// 版本号必须出现在指标标签里：只有 process 标签时，/metrics 无法回答
	// 「现在跑的到底是哪个构建」——bin/ 被别的构建覆盖后进程仍是旧代码，
	// 从外部看不出任何异常。
	buildInfo := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "rf4_build_info",
		Help: "构建信息",
		ConstLabels: prometheus.Labels{
			"process": name,
			"version": buildinfo.Version,
			"buildts": buildinfo.BuildTs,
			"commit":  buildinfo.GitCommit,
			"source":  buildinfo.SourceDir,
		},
	})
	buildInfo.Set(1)
	reg.MustRegister(buildInfo)

	s := &Server{reg: reg, started: time.Now()}

	mux := http.NewServeMux()
	// 监督器高频查询不必采集整个 Prometheus 注册表。只给进程身份，
	// 不返回构建机器的路径，也不把身份查询当作就绪探针。
	host := buildinfo.Host()
	identity := struct {
		Process       string   `json:"process"`
		PID           int      `json:"pid"`
		Version       string   `json:"version"`
		Commit        string   `json:"commit"`
		BuildTS       string   `json:"buildts"`
		HostAPI       string   `json:"host_api"`
		GameVersion   string   `json:"game_version"`
		Capabilities  []string `json:"capabilities"`
		OverlayCommit string   `json:"overlay_commit,omitempty"`
		OverlayAPI    string   `json:"overlay_api,omitempty"`
	}{name, os.Getpid(), buildinfo.Version, buildinfo.GitCommit, buildinfo.BuildTs,
		host.HostAPI, host.GameVersion, host.Capabilities,
		buildinfo.OverlayCommit, buildinfo.OverlayAPI}
	mux.HandleFunc("GET /buildinfo", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(identity)
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !s.ready.Load() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ready\n"))
	})
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg}))
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	s.srv = &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	return s
}

// Registry 返回本进程指标注册表（业务包把自定义指标注册进来）。
func (s *Server) Registry() *prometheus.Registry { return s.reg }

// SetReady 控制就绪探针。
func (s *Server) SetReady(v bool) { s.ready.Store(v) }

// Start 同步绑定观测端口。返回的 channel 只报告运行期错误。
func (s *Server) Start() (<-chan error, error) {
	addr := s.srv.Addr
	if addr == "" {
		addr = ":http" // 与 http.Server.ListenAndServe 的默认地址一致。
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("观测端口监听 %s: %w", addr, err)
	}
	errCh := make(chan error, 1)
	s.serveWG.Go(func() {
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("观测端口 %s: %w", addr, err)
		}
	})
	return errCh, nil
}

// Shutdown 优雅停机。
func (s *Server) Shutdown(ctx context.Context) error {
	s.SetReady(false)
	err := s.srv.Shutdown(ctx)
	// 若启动后立即停机，Serve 可能还没向 http.Server 登记监听器。
	s.serveWG.Wait()
	return err
}
