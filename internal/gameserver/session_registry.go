package gameserver

import (
	"sort"

	"rf4server/internal/tunnel"
)

// 网关独立从 1 分配会话号。只有隧道连接和网关编号一起才能确定入站会话。
type sessionRoute struct {
	conn *tunnel.Conn
	sid  uint64
}

// 所有索引在同一次 Server.mu 临界区中更新。游戏逻辑和扩展使用主服编号，
// 收发隧道记录始终使用网关编号。同一 token 的重连仍然跨隧道接管。
type sessionRegistry struct {
	sessions map[uint64]*Session
	byToken  map[string]*Session
	routes   map[sessionRoute]*Session
	nextID   uint64
}

func newSessionRegistry() sessionRegistry {
	return sessionRegistry{
		sessions: make(map[uint64]*Session),
		byToken:  make(map[string]*Session),
		routes:   make(map[sessionRoute]*Session),
	}
}

func (s *Server) sessionOnTunnel(conn *tunnel.Conn, sid uint64) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.routes[sessionRoute{conn, sid}]
	if sess == nil || sess.Closed() {
		return nil
	}
	return sess
}

// 普通单网关保留原编号。遇到其他网关已占用的编号时，只为主服分配替代编号。
func (r *sessionRegistry) runtimeID(sid uint64) uint64 {
	if r.sessions[sid] == nil {
		return sid
	}
	for {
		r.nextID++
		if r.sessions[r.nextID] == nil {
			return r.nextID
		}
	}
}

func (r *sessionRegistry) unregisterLocked(sess *Session) {
	if r.sessions[sess.ID] == sess {
		delete(r.sessions, sess.ID)
	}
	if r.byToken[sess.Token] == sess {
		delete(r.byToken, sess.Token)
	}
	route := sessionRoute{sess.tunnel, sess.gatewaySID}
	if r.routes[route] == sess {
		delete(r.routes, route)
	}
}

func (s *Server) registerSession(sess *Session) {
	s.locationMu.Lock()
	s.mu.Lock()
	route := sessionRoute{sess.tunnel, sess.gatewaySID}
	sess.ID = s.runtimeID(sess.gatewaySID)
	if sess.ID != sess.gatewaySID {
		sess.log = sess.log.With("session_id", sess.ID)
	}
	// 同一条线路被重复 OPEN 或同一 token 换线，两种情况可能同时发生。
	// 先摘掉旧索引，再在锁外关闭，避免 Close 回调时删除替代会话或发生死锁。
	previous := s.routes[route]
	old := s.byToken[sess.Token]
	if old != nil {
		sess.joinedRoom = old.joinedRoom
		sess.activeRoom.Store(old.activeRoom.Load())
		if locationKnown(old) {
			ch := sessChannel(old)
			sess.SetState("channel", map[string]any{"name": ch.Name, "region": ch.Region, "users": ch.Users, "private": ch.Private})
		}
		if entered, ok := old.GetState("chat.entered"); ok {
			if level, _ := entered.(string); level != "" {
				sess.SetState("chat.entered", level)
			}
		}
		s.unregisterLocked(old)
	}
	if previous != nil && previous != old {
		s.unregisterLocked(previous)
	}
	s.sessions[sess.ID] = sess
	s.routes[route] = sess
	if sess.Token != "" {
		s.byToken[sess.Token] = sess
	}
	s.mu.Unlock()
	s.locationMu.Unlock()

	if old != nil {
		s.log.Info("同 token 旧会话被接管", "old_sid", old.ID, "new_sid", sess.ID)
		old.Close("superseded")
	}
	if previous != nil && previous != old {
		previous.Close("route_replaced")
	}
}

// byID 按主服运行时编号取会话。来自网关的记录必须通过 sessionOnTunnel 查询。
func (s *Server) byID(sid uint64) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[sid]
}

// removeSession 移除会话注册。
func (s *Server) removeSession(sess *Session) {
	s.gearMenuClear(sess.Userid) // 二级菜单状态只在会话内有效，断线即回一级
	s.locationMu.Lock()
	defer s.locationMu.Unlock()
	level := s.currentLevel(sess.Userid)
	s.mu.Lock()
	s.unregisterLocked(sess)
	s.mu.Unlock()
	s.notifyRoomMember(sess.joinedRoom, sess.Userid, false)
	if locationKnown(sess) {
		s.notifyLocationMember(sess.Userid, level, sessChannel(sess).Name, false)
	}
}

// closeTunnelSessions 停止断开隧道所属会话的保活，保留其他隧道会话。
func (s *Server) closeTunnelSessions(c *tunnel.Conn) {
	s.mu.Lock()
	var owned []*Session
	for _, sess := range s.sessions {
		if sess.tunnel == c {
			owned = append(owned, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range owned {
		sess.Close("tunnel_closed")
	}
}

// CloseAll 关闭全部会话。
// 先快照并清空映射，再在锁外关闭，避免 Close 回调 removeSession 造成死锁。
func (s *Server) CloseAll() {
	s.mu.Lock()
	all := make([]*Session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		all = append(all, sess)
	}
	s.sessionRegistry = newSessionRegistry()
	s.mu.Unlock()
	for _, sess := range all {
		sess.Close("server_shutdown")
	}
}

// SessionCount 在线会话数（观测/管理后台用）。
func (s *Server) SessionCount() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int64(len(s.sessions))
}

// OnlineUIDs 在线玩家 UID（去重升序，同一玩家的重连会话只算一个；管理后台在线灯用）。
func (s *Server) OnlineUIDs() []int64 {
	_, uids := s.OnlineSnapshot()
	return uids
}

// OnlineSnapshot 在同一次锁定中读取会话数和去重名单。一个玩家可以有多个会话。
func (s *Server) OnlineSnapshot() (int64, []int64) {
	s.mu.Lock()
	count := int64(len(s.sessions))
	out := make([]int64, 0, len(s.sessions))
	seen := make(map[int64]bool, len(s.sessions))
	for _, sess := range s.sessions {
		if sess == nil || sess.Closed() || sess.Userid <= 0 || seen[sess.Userid] {
			continue
		}
		seen[sess.Userid] = true
		out = append(out, sess.Userid)
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return count, out
}
