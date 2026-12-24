package admin

import (
	"net/http"
	"rf4server/internal/store"
	"time"
)

func (s *Server) handleRoom(w http.ResponseWriter, r *http.Request) {
	if store.RoomSession() == "" {
		http.NotFound(w, r)
		return
	}
	online := s.onlineUIDs(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"known": online != nil, "online": len(online)})
}

func (s *Server) handleRoomInvite(w http.ResponseWriter, r *http.Request) {
	if store.RoomSession() == "" {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Username string
		Revoke   bool
	}
	if readJSON(r, &req) != nil || !usernameValid(req.Username) {
		httpError(w, 400, "请选择玩家账号")
		return
	}
	ctx := r.Context()
	acc, found, err := s.db.LookupAccountByUsername(ctx, req.Username)
	if err != nil || !found || acc.Status != store.AccountStatusActive {
		httpError(w, 409, "请先创建或启用玩家账号")
		return
	}
	action := "room_invite"
	if req.Revoke {
		action = "room_revoke"
	}
	if err = s.db.AuditLogWrite(ctx, adminOf(r), action, acc.Username, ""); err != nil {
		httpError(w, 500, "审计暂不可用")
		return
	}
	code, until, err := s.db.RoomInvite(ctx, acc, req.Revoke, time.Now())
	if err != nil {
		httpError(w, 409, "无法签发邀请")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"account": acc.Username, "ticket": code, "expires": until})
}
