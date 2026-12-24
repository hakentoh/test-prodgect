// 玩家账号管理：管理员在后台创建/改密/停用/删除玩家登录账号。
//
// 产品约束（本功能的核心边界）：
//
//  1. 玩家不能自助注册，账号一律由管理员在这里创建；
//  2. 玩家账号只用于「游戏登录 + 个人中心」，不具备任何后台权限——
//     后台鉴权走独立的 admin_user 表 + JWT（见 api.go），玩家账号不在那张表里，
//     因此玩家账号的密码在后台登录接口上必然校验失败。
//
// 去掉邀请码后，邀请码表与相关逻辑不再参与注册准入。
package admin

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rf4server/internal/store"
)

// accountView 是后台列表项。绝不返回 password_sha1。
type accountView struct {
	Userid          int64   `json:"userid"`
	AccountInstance string  `json:"account_instance"`
	ProfileInstance string  `json:"profile_instance"`
	Username        string  `json:"username"`
	Status          string  `json:"status"`
	Note            string  `json:"note"`
	CreatedBy       string  `json:"created_by"`
	CreatedTS       float64 `json:"created_ts"`
	UpdatedTS       float64 `json:"updated_ts"`
	// HasProfile 表示该 UID 已有角色档案；ProfileName / ProfileLevel 用于后台联动展示。
	HasProfile   bool   `json:"has_profile"`
	ProfileName  string `json:"profile_name,omitempty"`
	ProfileLevel int64  `json:"profile_level,omitempty"`
}

func newAccountView(a store.Account) accountView {
	status := a.Status
	if status == "" {
		status = store.AccountStatusActive
	}
	return accountView{
		Userid: a.Userid, Username: a.Username, Status: status, Note: a.Note,
		CreatedBy: a.CreatedBy, CreatedTS: a.CreatedTS, UpdatedTS: a.UpdatedTS,
		AccountInstance: a.InstanceID, ProfileInstance: a.ProfileInstance,
		HasProfile: a.HasProfile, ProfileName: a.ProfileName, ProfileLevel: a.ProfileLevel,
	}
}

// handleAccountList 列出全部玩家账号。
func (s *Server) handleAccountList(w http.ResponseWriter, r *http.Request) {
	list, err := s.db.ListAccounts(r.Context())
	if err != nil {
		httpError(w, 500, "读取玩家账号失败")
		return
	}
	out := make([]accountView, 0, len(list))
	for _, a := range list {
		out = append(out, newAccountView(a))
	}
	writeJSON(w, out)
}

type accountCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// 新建档案和为已有档案设置登录凭据共用校验，用户名不能遮蔽兼容登录入口。
func (s *Server) accountInput(w http.ResponseWriter, r *http.Request, req accountCredentials) (store.AccountInput, bool) {
	username := strings.TrimSpace(req.Username)
	if !usernameValid(username) {
		httpError(w, 400, apiMessage("admin.accounts.rule_username"))
		return store.AccountInput{}, false
	}
	admin, _ := s.cfg.EffectiveCredentials()
	if strings.EqualFold(username, admin) || strings.EqualFold(username, s.cfg.ReservedLoginAccount) || strings.EqualFold(username, "return2") {
		httpError(w, 409, apiMessage("admin.accounts.reserved_username"))
		return store.AccountInput{}, false
	}
	if len(req.Password) < 6 || len(req.Password) > 64 {
		httpError(w, 400, apiMessage("admin.accounts.password_length"))
		return store.AccountInput{}, false
	}
	return store.AccountInput{Username: username, PasswordSHA1: sha1Hex(req.Password), CreatedBy: adminOf(r)}, true
}

// handleAccountBind 仅允许为没有账号的已有角色设置用户名和密码。
func (s *Server) handleAccountBind(w http.ResponseWriter, r *http.Request) {
	var req struct {
		accountCredentials
		Userid          int64  `json:"userid"`
		ProfileInstance string `json:"profile_instance"`
	}
	if err := readJSON(r, &req); err != nil || req.Userid <= 0 {
		httpError(w, 400, apiMessage("admin.api.invalid_parameters"))
		return
	}
	in, ok := s.accountInput(w, r, req.accountCredentials)
	if !ok {
		return
	}
	account, err := s.db.BindAccount(r.Context(), req.Userid, req.ProfileInstance, in)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrProfileChanged):
			httpError(w, 409, apiMessage("admin.accounts.profile_changed"))
		case errors.Is(err, store.ErrProfileDeleting):
			httpError(w, 409, apiMessage("admin.accounts.profile_deleting"))
		case errors.Is(err, store.ErrPlayerNotFound):
			httpError(w, 404, apiMessage("admin.api.player_missing"))
		case errors.Is(err, store.ErrAccountAlreadyBound):
			httpError(w, 409, apiMessage("admin.accounts.already_bound"))
		case errors.Is(err, store.ErrAccountExists):
			httpError(w, 409, apiMessage("admin.accounts.username_taken"))
		default:
			s.log.l.Error("设置玩家登录账号失败", "userid", req.Userid, "err", err)
			httpError(w, 500, apiMessage("admin.accounts.bind_failed"))
		}
		return
	}
	writeJSON(w, newAccountView(*account))
}

// handleAccountCreate 创建普通玩家账号并原子创建关联玩家档案。
func (s *Server) handleAccountCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		accountCredentials
		Note     string `json:"note"`
		Nickname string `json:"nickname"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, apiMessage("admin.api.invalid_parameters"))
		return
	}
	in, ok := s.accountInput(w, r, req.accountCredentials)
	if !ok {
		return
	}
	nickname := strings.TrimSpace(req.Nickname)
	if utf8.RuneCountInString(nickname) > 24 {
		httpError(w, 400, "角色昵称不能超过 24 个字符")
		return
	}
	in.Note, in.Nickname = req.Note, nickname
	account, err := s.db.CreateAccount(r.Context(), in, s.useridStart())
	if err != nil {
		if errors.Is(err, store.ErrAccountExists) {
			httpError(w, 409, apiMessage("admin.accounts.username_taken"))
			return
		}
		httpError(w, 500, "创建账号失败")
		return
	}
	_ = s.db.AccountLog(r.Context(), account.Userid, account.Username,
		"create", adminOf(r), "由后台创建玩家账号")
	_ = s.db.AuditLogWrite(r.Context(), adminOf(r), "player_account_create",
		account.Username, mustJSON(map[string]any{"userid": account.Userid, "note": req.Note, "nickname": account.ProfileName}))
	writeJSON(w, newAccountView(*account))
}

type accountUpdateRequest struct {
	store.AccountTarget
	Userid   int64   `json:"userid"`
	Password *string `json:"password"`
	Status   *string `json:"status"`
	Note     *string `json:"note"`
}

// handleAccountUpdate 改密 / 停用启用 / 改备注。用户名不可改。
func (s *Server) handleAccountUpdate(w http.ResponseWriter, r *http.Request) {
	var req accountUpdateRequest
	if err := readJSON(r, &req); err != nil || req.Userid <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	patch := store.AccountUpdate{Target: &req.AccountTarget, Status: req.Status, Note: req.Note}
	if req.Password != nil {
		if len(*req.Password) < 6 || len(*req.Password) > 64 {
			httpError(w, 400, "密码需为 6-64 个字符")
			return
		}
		hash := sha1Hex(*req.Password)
		patch.PasswordSHA1 = &hash
	}
	if patch.PasswordSHA1 == nil && patch.Status == nil && patch.Note == nil {
		httpError(w, 400, "没有需要更新的字段")
		return
	}
	updated, err := s.db.UpdateAccount(r.Context(), req.Userid, patch, adminOf(r))
	if err != nil {
		if errors.Is(err, store.ErrAccountChanged) {
			httpError(w, 409, apiMessage("admin.accounts.account_changed"))
			return
		}
		if errors.Is(err, store.ErrAccountNotFound) {
			httpError(w, 404, "玩家账号不存在")
			return
		}
		httpError(w, 400, err.Error())
		return
	}
	action := "update"
	detail := mustJSON(map[string]any{
		"password_changed": patch.PasswordSHA1 != nil,
		"status":           deref(patch.Status),
	})
	if patch.PasswordSHA1 != nil {
		action = "password_reset"
	}
	_ = s.db.AccountLog(r.Context(), updated.Userid, updated.Username, action, adminOf(r), detail)
	_ = s.db.AuditLogWrite(r.Context(), adminOf(r), "player_account_"+action,
		updated.Username, detail)
	writeJSON(w, newAccountView(*updated))
}

type accountDeleteRequest struct {
	store.AccountTarget
	Userid int64 `json:"userid"`
}

// handleAccountDelete 删除玩家账号并连带清空对应玩家档案。
//
// 在线时将删除账号、吊销网关凭据和投递删档指令一起提交。离线时同事务清档。
func (s *Server) handleAccountDelete(w http.ResponseWriter, r *http.Request) {
	var req accountDeleteRequest
	if err := readJSON(r, &req); err != nil || req.Userid <= 0 {
		httpError(w, 400, "参数错误")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	acc, found, err := s.db.LookupAccountByUserid(ctx, req.Userid)
	if err != nil {
		s.log.l.Error("读取玩家账号失败", "userid", req.Userid, "err", err)
		httpError(w, 500, "读取玩家账号失败")
		return
	} else if !found {
		httpError(w, 409, apiMessage("admin.accounts.account_changed"))
		return
	}

	admin := adminOf(r)
	queued := acc.HasProfile && s.onlineUIDs(ctx) != nil
	aw := adminWrite{admin: admin}
	aw.exec(func(ctx context.Context, tx *sql.Tx) error {
		deleted, err := s.db.DeleteAccountTx(ctx, tx, req.Userid, &req.AccountTarget)
		if err != nil {
			return err
		}
		// 审计和指令均来自这次请求的预读快照，也要与锁内目标相同。
		if deleted.InstanceID != acc.InstanceID || deleted.ProfileInstance != acc.ProfileInstance {
			return store.ErrAccountChanged
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO gw_account_log(userid,username,action,actor,detail,ts)
            VALUES(?,?,'delete',?,'由后台删除玩家账号并清空对应档案',?)`, deleted.Userid, deleted.Username, admin, time.Now().Unix())
		return err
	})
	aw.audit("player_account_delete", acc.Username, mustJSON(req))
	if acc.HasProfile {
		stageProfileDeletion(&aw, &store.Profile{UID: acc.Userid, Name: acc.ProfileName, InstanceID: acc.ProfileInstance}, queued)
	}
	if !s.commitAdmin(ctx, w, aw) {
		return
	}
	if !acc.HasProfile {
		writeJSON(w, map[string]any{"deleted": true, "userid": req.Userid, "profile_deleted": false})
		return
	}
	targetUID := strconv.FormatInt(req.Userid, 10)
	if queued {
		waitCtx, waitCancel := context.WithTimeout(r.Context(), s.deleteWait+2*time.Second)
		defer waitCancel()
		confirmed, werr := s.waitPlayerDeleted(waitCtx, req.Userid, acc.ProfileInstance)
		if werr != nil {
			s.log.l.Warn("删除账号后清理玩家档案未确认", "uid", req.Userid, "err", werr)
			if !errors.Is(werr, errPlayerDeleteUnconfirmed) &&
				!errors.Is(werr, context.DeadlineExceeded) && !errors.Is(werr, context.Canceled) {
				httpError(w, http.StatusInternalServerError, apiMessage("admin.api.delete_confirmation_failed", map[string]any{"v0": werr.Error()}))
				return
			}
			httpError(w, http.StatusGatewayTimeout, apiMessage("admin.api.delete_pending"))
			return
		}
		if confirmed {
			if aerr := s.writePlayerDeleteDoneAudit(aw.admin, targetUID, acc.ProfileName); aerr != nil {
				s.log.l.Warn("玩家档案删除完成审计写入失败", "uid", req.Userid, "err", aerr)
			}
		}
		writeJSON(w, map[string]any{"deleted": true, "userid": req.Userid, "profile_deleted": true})
		return
	}

	if aerr := s.writePlayerDeleteDoneAudit(admin, targetUID, acc.ProfileName); aerr != nil {
		s.log.l.Warn("玩家档案删除完成审计写入失败", "uid", req.Userid, "err", aerr)
	}
	writeJSON(w, map[string]any{"deleted": true, "userid": req.Userid, "profile_deleted": true})
}

// handleAccountLogs 读取账号生命周期日志（userid<=0 时读全部）。
func (s *Server) handleAccountLogs(w http.ResponseWriter, r *http.Request) {
	uid, _ := strconv.ParseInt(r.URL.Query().Get("userid"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	logs, err := s.db.ListAccountLogs(r.Context(), uid, limit)
	if err != nil {
		httpError(w, 500, "读取账号日志失败")
		return
	}
	writeJSON(w, logs)
}

// useridStart 返回账号 UID 分配基数（gateway.userid_start）。
// admin 进程不直接持有 gateway 配置，这里读共享 kv；读不到时用默认值。
func (s *Server) useridStart() int64 {
	// 后台和网关均在导入旧 IP 映射时登记配置的本机 UID。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if v, ok, err := s.db.KVGet(ctx, "userid_start"); err == nil && ok {
		if n, convErr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); convErr == nil && n > 0 {
			return n
		}
	}
	return defaultUseridStart
}

// defaultUseridStart 与 config 的 gateway.userid_start 默认值保持一致。
const defaultUseridStart = 1000001

// usernameValid 复用注册接口的用户名格式约束。
func usernameValid(name string) bool {
	if len(name) < 3 || len(name) > 20 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return true
}

// sha1Hex 是 SHA1(明文密码) 的小写十六进制。
//
// 与游戏登录保持一致：4.0.25034 客户端只上报 SHA1，服务端无法用 bcrypt。
// 后台建号时把明文转成同一个值落库，玩家才能用这组密码登录游戏。
func sha1Hex(value string) string {
	sum := sha1.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
