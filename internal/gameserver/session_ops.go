package gameserver

import (
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func (s *Server) pushItemUpdate(uid int64, row *store.Item) {
	if row == nil {
		return
	}
	dbCtx, cancelDB := newDBContext()
	tree, err := s.ItemToTree(dbCtx, row)
	cancelDB()
	if err != nil {
		return
	}
	for _, sess := range s.sessionsForUID(uid) {
		sess.Push(4, 22, proto.Args(proto.S("61"), tree))
	}
}

// sessionsForUID 取 uid 全部存活会话。
func (s *Server) sessionsForUID(uid int64) []*Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Session
	for _, sess := range s.sessions {
		if sess.Userid == uid && !sess.Closed() {
			out = append(out, sess)
		}
	}
	return out
}

// CheckBanned 会话开启时同步校验封禁；已封禁时立即通知网关强制断开并返回 true。
func (s *Server) CheckBanned(sess *Session) bool {
	if s.DB == nil {
		return false
	}
	dbCtx, cancelDB := newDBContext()
	banned, err := s.DB.IsBanned(dbCtx, sess.Userid)
	cancelDB()
	if err == nil && banned {
		sess.log.Info("封禁玩家拒绝接入")
		sess.disconnect("banned")
		return true
	}
	return false
}
