// gateway —— 接入网关进程。
//
// 具体的登录、realtime、隧道和停机生命周期由 internal/gatewayhost 统一管理。
// 入口只负责读取配置、记录构建信息和转发进程信号。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"rf4server/internal/buildinfo"
	"rf4server/internal/config"
	"rf4server/internal/gatewayhost"
	"rf4server/internal/logging"
)

func main() { os.Exit(run()) }

func run() int {
	configPath := flag.String("config", "config.yaml", "配置文件路径")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		return 2
	}
	log := logging.New(cfg.Log.Level, cfg.Log.Format)
	log.Info("gateway 启动",
		"version", buildinfo.Version, "commit", buildinfo.GitCommit,
		"env", cfg.Env,
		"login", cfg.Gateway.LoginAddr, "login_compat", cfg.Gateway.LoginCompatAddr,
		"realtime", cfg.Gateway.RealtimeAddr,
		"tunnel", cfg.Gateway.Tunnel.Addr)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := gatewayhost.Run(ctx, cfg, log, gatewayhost.Hooks{}); err != nil {
		log.Error("gateway 异常退出", "err", err)
		return 1
	}
	log.Info("gateway 已退出")
	return 0
}
