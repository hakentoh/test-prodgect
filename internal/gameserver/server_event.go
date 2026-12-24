package gameserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"rf4server/internal/tunnel"
)

// ErrEventTargetOffline 表示目标玩家没有已准入且带隧道的会话。
var ErrEventTargetOffline = errors.New("server event target is offline")

// PublishServerEvent 将事件发往玩家所在的网关。网关按 UserID 分发，
// 同一玩家在同一隧道上有多个会话时只发一次。失败可能发生在部分送达之后。
func (s *Server) PublishServerEvent(event tunnel.ServerEvent) error {
	return s.PublishServerEventContext(context.Background(), event)
}

// PublishServerEventContext 是可取消的服务事件发送入口。取消会停止本次
// 发送；若已经开始写入的记录被中断，会关闭损坏的隧道，以免后续记录被半帧污染。
func (s *Server) PublishServerEventContext(ctx context.Context, event tunnel.ServerEvent) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if event.UserID <= 0 || strings.TrimSpace(event.Event) == "" {
		return errors.New("invalid server event target or name")
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	// 只在锁内取得快照。事件不使用游戏推送的 call_id，记录由隧道串行写入。
	s.mu.Lock()
	targets := make(map[*tunnel.Conn]uint64)
	for _, sess := range s.sessions {
		if sess == nil || sess.Userid != event.UserID || sess.tunnel == nil || !sess.admitted.Load() || sess.Closed() {
			continue
		}
		targets[sess.tunnel] = sess.gatewaySID
	}
	s.mu.Unlock()
	if len(targets) == 0 {
		return ErrEventTargetOffline
	}
	var failures []error
	for conn, sid := range targets {
		if err := conn.WriteRecordContext(ctx, tunnel.TypeServerEvent, sid, payload); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
