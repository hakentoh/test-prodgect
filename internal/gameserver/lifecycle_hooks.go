package gameserver

import (
	"log/slog"
	"runtime/debug"
	"slices"

	"rf4server/internal/proto"
	"rf4server/internal/tunnel"
)

// RequestInfo 仅包含本次请求的快照。扩展不持有凭据、会话、回包方法或回执状态。
type RequestInfo struct {
	UserID         int64
	SessionID      uint64
	CallID         uint32
	Command        string
	Body           []byte
	ExpectResponse bool
}

// RequestDecision 零值放行。拒绝优先，否则可用一个完整的协议值替换请求体。
type RequestDecision struct {
	Reject bool
	Reason string
	Body   []byte
}

// RequestHook 的预检应无副作用，客户端重试时会再次执行。
// AfterRequest 仅观察已正常执行的新请求，不会随回执重放再次触发。
type RequestHook interface {
	BeforeRequest(RequestInfo) RequestDecision
	AfterRequest(RequestInfo)
}

// SessionInfo 是本次 OPEN 的快照。切片也独立复制，观察器可以保留它。
type SessionInfo struct {
	UserID    int64
	SessionID uint64
	Metadata  *tunnel.SessionMetadata
}

// SessionObserver 按会话成对接收已准入的开启和关闭通知。
type SessionObserver interface {
	OnSessionOpened(SessionInfo)
	OnSessionClosed(SessionInfo)
}

// SetRequestHook 在 Serve 前安装。回调同步执行，须快速返回，可被不同隧道并发调用。
func (s *Server) SetRequestHook(hook RequestHook) { s.requestHook = hook }

// SetSessionObserver 在 Serve 前安装。不同会话的回调可以并发执行。
func (s *Server) SetSessionObserver(observer SessionObserver) { s.sessionObserver = observer }

func requestInfo(c *Ctx) RequestInfo {
	return RequestInfo{UserID: c.Sess.Userid, SessionID: c.Sess.ID, CallID: c.CallID,
		Command: c.Key(), Body: slices.Clone(c.Body), ExpectResponse: c.ExpectResponse}
}

func (s *Server) preflightRequest(c *Ctx) (allowed bool) {
	defer func() {
		if r := recover(); r != nil {
			logExtensionPanic(c.Log, "BeforeRequest", r)
			c.ReplyFailure("System.InvalidOperationException", "扩展请求准入异常")
		}
	}()
	decision := s.requestHook.BeforeRequest(requestInfo(c))
	if decision.Reject {
		if decision.Reason == "" {
			decision.Reason = "请求被扩展拒绝"
		}
		c.ReplyFailure("System.InvalidOperationException", decision.Reason)
		return false
	}
	if len(decision.Body) == 0 {
		return true
	}
	body := slices.Clone(decision.Body)
	tree, end, err := proto.DecodeValue(body, 0, s.table)
	if err != nil || end != len(body) {
		c.ReplyFailure("System.InvalidOperationException", "扩展请求体无效")
		return false
	}
	c.Body, c.Tree, c.DecodeOK = body, tree, true
	return true
}

func logExtensionPanic(log *slog.Logger, stage string, recovered any) {
	if log != nil {
		log.Error("扩展回调异常，已隔离", "stage", stage, "panic", recovered, "stack", string(debug.Stack()))
	}
}

func recoverObserver(log *slog.Logger, stage string) {
	if r := recover(); r != nil {
		logExtensionPanic(log, stage, r)
	}
}

func sessionInfo(sess *Session) SessionInfo {
	info := SessionInfo{UserID: sess.Userid, SessionID: sess.ID}
	if m := sess.Metadata; m != nil {
		metadata := *m
		metadata.ModIDs = slices.Clone(m.ModIDs)
		metadata.Capabilities = slices.Clone(m.Capabilities)
		info.Metadata = &metadata
	}
	return info
}

func (s *Server) notifySessionOpened(sess *Session) {
	if s.sessionObserver == nil || !sess.admitted.Load() || sess.Closed() {
		return
	}
	func() {
		defer recoverObserver(s.log, "OnSessionOpened")
		s.sessionObserver.OnSessionOpened(sessionInfo(sess))
	}()
	// 观察器可以在开启回调中触发关闭。回调返回前不发送关闭通知，
	// 关闭已完成时在这里补发，两条路径通过 Swap 只取走一次。
	sess.openNotified.Store(true)
	select {
	case <-sess.Done():
		s.notifySessionClosed(sess)
	default:
	}
}

func (s *Server) notifySessionClosed(sess *Session) {
	if s.sessionObserver == nil || !sess.openNotified.Swap(false) {
		return
	}
	defer recoverObserver(s.log, "OnSessionClosed")
	s.sessionObserver.OnSessionClosed(sessionInfo(sess))
}
