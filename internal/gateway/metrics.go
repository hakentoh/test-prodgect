package gateway

import (
	"github.com/prometheus/client_golang/prometheus"

	"rf4server/internal/metrics"
)

// obsRegistry 观测端口缺省时用本地一次性注册表（测试场景），保证指标永不 nil。
func obsRegistry(obs *metrics.Server) *prometheus.Registry {
	if obs != nil {
		return obs.Registry()
	}
	return prometheus.NewRegistry()
}

type loginMetrics struct {
	requests prometheus.Counter
	issued   prometheus.Counter
	errors   prometheus.Counter
}

func newLoginMetrics(reg *prometheus.Registry) loginMetrics {
	return loginMetrics{
		requests: metrics.NewCounter(reg, "gateway_login_requests_total", "登录请求数"),
		issued:   metrics.NewCounter(reg, "gateway_tokens_issued_total", "签发 token 数"),
		errors:   metrics.NewCounter(reg, "gateway_login_errors_total", "登录处理错误数"),
	}
}

type realtimeMetrics struct {
	connsActive    prometheus.Gauge
	framesIn       *prometheus.CounterVec
	framesOut      prometheus.Counter
	acksSent       prometheus.Counter
	authFailures   prometheus.Counter
	handoffSaved   prometheus.Counter
	handoffUsed    prometheus.Counter
	handoffMissing prometheus.Counter
}

func newRealtimeMetrics(reg *prometheus.Registry) realtimeMetrics {
	return realtimeMetrics{
		connsActive:    metrics.NewGauge(reg, "gateway_realtime_active", "当前 realtime 连接数"),
		framesIn:       metrics.NewLabeledCounter(reg, "gateway_realtime_frames_in_total", "客户端入帧数", "kind"),
		framesOut:      metrics.NewCounter(reg, "gateway_realtime_frames_out_total", "服务端出帧数"),
		acksSent:       metrics.NewCounter(reg, "gateway_realtime_acks_total", "ACK 帧数"),
		authFailures:   metrics.NewCounter(reg, "gateway_realtime_auth_failures_total", "认证失败数"),
		handoffSaved:   metrics.NewCounter(reg, "gateway_realtime_handoff_saved_total", "重连状态保存数"),
		handoffUsed:    metrics.NewCounter(reg, "gateway_realtime_handoff_used_total", "重连状态恢复数"),
		handoffMissing: metrics.NewCounter(reg, "gateway_realtime_handoff_missing_total", "重连请求但无状态可承接数"),
	}
}
