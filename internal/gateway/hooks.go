package gateway

import (
	"context"

	"rf4server/internal/tunnel"
)

// AdmissionHook 在凭据校验后、问候前决定是否接入，拒绝原因仅用于日志。
// 实现可能被并发调用，必须响应 ctx 取消，不应在回调中同步关闭网关。
// 允许时返回的元数据在返回后应保持只读。
type AdmissionHook interface {
	Admit(context.Context, int64, bool) (metadata *tunnel.SessionMetadata, reason string, ok bool)
}

// SetAdmissionHook 在 Serve 前安装准入策略。nil 表示仅使用内建认证。
func (s *RealtimeServer) SetAdmissionHook(hook AdmissionHook) {
	s.admission = hook
}

func (s *RealtimeServer) admit(info TokenInfo, reconnect bool) (*tunnel.SessionMetadata, string, bool) {
	if s.admission == nil {
		return nil, "", true
	}
	if !s.beginWork() {
		return nil, "", false
	}
	defer s.draining.Done()
	metadata, reason, ok := s.admission.Admit(s.lifecycle(), info.Userid, reconnect)
	if !ok || metadata == nil {
		return nil, reason, ok
	}
	// 策略可能复用同一份只读结果。登录批次只取自网关签发的凭据。
	snapshot := *metadata
	snapshot.LoginEpoch = info.LoginEpoch
	return &snapshot, "", true
}
