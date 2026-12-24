// Package portal 提供玩家个人中心页面（含登录与账号注册入口）。
//
// 身份模型有两种：
//
//   - 账号身份：用户名+密码命中 gw_account，绑定该账号的固定 UID；
//   - 设备身份：用户名密码都留空时按来源 IP 解析 UID（单机旧行为）。
//
// 账号由管理员在后台创建；玩家自助注册默认关闭（Options.AllowPublicRegister）。
// 玩家账号只用于游戏登录与个人中心，不具备任何后台管理权限。
package portal

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"rf4server/internal/store"
)

//go:embed web
var assets embed.FS

type session struct {
	uid     int64
	host    string
	expires time.Time
}

// Options 是个人中心的可选行为开关。
type Options struct {
	// AllowPublicRegister 允许玩家自助注册。默认关闭：
	// 账号由管理员在后台创建，玩家不能自己注册。
	AllowPublicRegister bool
	// UIDStart 是账号 UID 分配基数（config 的 gateway.userid_start）。
	UIDStart int64
	// ReservedAccount 是配置单账号名（gateway.login_account），注册时禁止占用。
	ReservedAccount string
	// ReservedPassword 是配置单账号密码（gateway.login_password）。
	ReservedPassword string
}

type Server struct {
	db               *store.DB
	resolve          func(string) int64
	uidStart         int64
	reserved         string // config.yaml 的 gateway.login_account（注册保留名）
	reservedPassword string
	opts             Options
	mu               sync.Mutex
	sessions         map[string]session
	mux              *http.ServeMux
}

// New 构建个人中心（只启用设备身份，不开放自助注册）。
//
// resolve 是来源 IP→UID 的解析函数；调用方不能自选 UID。
func New(db *store.DB, resolve func(string) int64) *Server {
	return NewWithOptions(db, resolve, Options{})
}

// NewWithOptions 构建个人中心，可配置账号登录与自助注册开关。
//
// UIDStart 是账号 UID 分配基数（config 的 gateway.userid_start）；
// ReservedAccount/ReservedPassword 是配置单账号——它不能被注册占用，
// 但可以用配置密码登录个人中心查看该设备存档。
func NewWithOptions(db *store.DB, resolve func(string) int64, opts Options) *Server {
	s := &Server{
		db: db, resolve: resolve,
		uidStart:         opts.UIDStart,
		reserved:         opts.ReservedAccount,
		reservedPassword: opts.ReservedPassword,
		opts:             opts,
		sessions:         map[string]session{}, mux: http.NewServeMux(),
	}
	s.mux.HandleFunc("POST /portal/api/session", s.login)
	s.mux.HandleFunc("DELETE /portal/api/session", s.logout)
	s.mux.HandleFunc("GET /portal/api/profile", s.profile)
	s.mux.HandleFunc("GET /portal/api/membership", s.membership)
	s.mux.HandleFunc("POST /portal/api/membership/purchase", s.purchase)
	s.mux.HandleFunc("POST /api/register", s.HandleRegister)
	s.mux.HandleFunc("POST /portal/api/register", s.HandleRegister)
	s.mux.HandleFunc("/portal/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, 404, "接口不存在") })
	files, _ := fs.Sub(assets, "web")
	s.mux.Handle("/portal/", http.StripPrefix("/portal/", http.FileServer(http.FS(files))))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host != r.Host || (u.Scheme != "https" && u.Scheme != "http") {
			fail(w, 403, "请求来源无效")
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
func write(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(value)
}
func fail(w http.ResponseWriter, code int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// sha1Hex 是 SHA1(明文密码) 的小写十六进制。
//
// 这是产品约束，不是疏忽：4.0.25034 客户端登录时只上报这个值，服务端
// 拿不到明文，因此无法加盐或换 bcrypt。改算法必须同时改客户端。
func sha1Hex(value string) string {
	sum := sha1.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

// usernamePattern 是玩家账号名的格式约束。
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,20}$`)

// loginIdentity 解析本次个人中心登录使用的身份。
//
//	用户名密码都留空 → 设备身份（来源 IP）
//	用户名 == 配置单账号 → 设备身份 + 配置密码校验
//	其他用户名 → 账号身份（gw_account 的固定 UID）
func (s *Server) loginIdentity(r *http.Request, username, password string) (int64, error) {
	username = strings.TrimSpace(username)
	if username == "" && password == "" {
		return s.resolve(r.RemoteAddr), nil
	}
	if s.reserved != "" && strings.EqualFold(username, s.reserved) {
		if s.reservedPassword == "" || subtle.ConstantTimeCompare(
			[]byte(sha1Hex(password)), []byte(sha1Hex(s.reservedPassword))) != 1 {
			return 0, errors.New("账号或密码错误")
		}
		return s.resolve(r.RemoteAddr), nil
	}
	if username == "" || password == "" {
		return 0, errors.New("账号或密码错误")
	}
	account, found, err := s.db.LookupAccountByUsername(r.Context(), username)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, errors.New("账号或密码错误")
	}
	if account.Status == store.AccountStatusDisabled {
		return 0, errors.New("该账号已被停用")
	}
	if subtle.ConstantTimeCompare([]byte(sha1Hex(password)), []byte(account.PasswordSHA1)) != 1 {
		return 0, errors.New("账号或密码错误")
	}
	return account.Userid, nil
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	// 兼容旧前端的空 body：不传账号密码就按设备身份登录。
	if r.ContentLength > 0 {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		if err := d.Decode(&req); err != nil {
			fail(w, 400, "登录参数无效")
			return
		}
	}
	uid, err := s.loginIdentity(r, req.Username, req.Password)
	if err != nil {
		fail(w, 401, err.Error())
		return
	}
	if uid <= 0 {
		fail(w, 401, "账号或密码错误")
		return
	}
	// 账号身份首次登录时补建档案；若后台刚删过档（带墓碑），引导玩家先进入游戏创建新存档。
	if strings.TrimSpace(req.Username) != "" {
		if _, err := s.db.EnsureProfile(r.Context(), uid); err != nil {
			if errors.Is(err, store.ErrPlayerDeleted) {
				fail(w, 404, "角色存档已重置，请先进入游戏创建新存档")
				return
			}
			fail(w, 500, "角色资料未能创建，请重试")
			return
		}
	}
	if _, err := s.db.GetProfile(r.Context(), uid); err != nil {
		fail(w, 404, "请先从当前设备进入游戏，创建角色后再打开个人中心")
		return
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		fail(w, 500, "会话创建失败")
		return
	}
	token := hex.EncodeToString(b[:])
	s.mu.Lock()
	for key, value := range s.sessions {
		if !time.Now().Before(value.expires) {
			delete(s.sessions, key)
		}
	}
	if len(s.sessions) >= 1024 {
		s.mu.Unlock()
		fail(w, 503, "会话较多，请稍后重试")
		return
	}
	s.sessions[token] = session{uid: uid, host: remoteHost(r), expires: time.Now().Add(time.Hour)}
	s.mu.Unlock()
	write(w, map[string]any{"token": token, "userId": uid})
}

// registerRequest 是注册接口的请求体。
//
// 本次产品去掉了邀请码：注册只在管理员建号场景下有意义。
// 对外入口默认关闭（403）；管理员在后台建号走 /api/players/account。
type registerRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// HandleRegister 处理注册入口。
//
// 产品要求：玩家不能自助注册，账号由管理员在后台创建。
// 因此默认直接 403 明确拒绝，而不是落进登录流程（否则 {} 会被当成登录请求）。
func (s *Server) HandleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(w, 405, "注册接口只接受 POST")
		return
	}
	if !s.opts.AllowPublicRegister {
		fail(w, 403, "注册接口未开放，请联系管理员创建账号")
		return
	}
	// 允许自助注册时的完整实现（保留给需要开放注册的部署）。
	var req registerRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "注册参数无效")
		return
	}
	username := strings.TrimSpace(req.Username)
	if !usernamePattern.MatchString(username) {
		fail(w, 400, "用户名需为 3-20 位字母、数字或下划线")
		return
	}
	if s.reserved != "" && strings.EqualFold(username, s.reserved) {
		fail(w, 409, "该用户名已被占用，请换一个")
		return
	}
	if len(req.Password) < 6 || len(req.Password) > 64 {
		fail(w, 400, "密码需为 6-64 个字符")
		return
	}
	account, err := s.db.CreateAccount(r.Context(), store.AccountInput{
		Username: username, PasswordSHA1: sha1Hex(req.Password), CreatedBy: "self-register",
	}, s.uidStart)
	if err != nil {
		if errors.Is(err, store.ErrAccountExists) {
			fail(w, 409, "该用户名已被注册")
			return
		}
		fail(w, 500, "注册未能保存，请重试")
		return
	}
	if _, err := s.db.EnsureProfile(r.Context(), account.Userid); err != nil {
		fail(w, 500, "角色资料未能创建，请重试")
		return
	}
	write(w, map[string]any{"userid": account.Userid, "username": account.Username})
}

func (s *Server) identity(w http.ResponseWriter, r *http.Request) (int64, bool) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	s.mu.Lock()
	value, ok := s.sessions[token]
	if ok && !time.Now().Before(value.expires) {
		delete(s.sessions, token)
		ok = false
	}
	s.mu.Unlock()
	if !ok || value.host != remoteHost(r) {
		fail(w, 401, "请重新进入当前设备的个人中心")
		return 0, false
	}
	return value.uid, true
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.identity(w, r); !ok {
		return
	}
	s.mu.Lock()
	delete(s.sessions, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	s.mu.Unlock()
	write(w, map[string]bool{"ok": true})
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	p, err := s.db.GetProfile(r.Context(), uid)
	if err != nil {
		fail(w, 500, "角色资料未能读取，请重试")
		return
	}
	m := store.MembershipAt(p.Membership, p.MembershipExp, time.Now().Unix())
	var until any
	if m.ExpiresAt > 0 {
		until = m.ExpiresAt * 1000
	}
	write(w, map[string]any{"userId": uid, "username": p.Name, "nickname": p.Name, "level": p.Level, "stars": p.Stars, "region": p.Region, "premium": m.Active, "premiumUntil": until, "goldMinor": p.Gold, "silverMinor": p.Silver})
}

func (s *Server) membership(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	state, err := s.db.GetMembershipStatus(r.Context(), uid, time.Now().Unix())
	if err != nil {
		fail(w, 500, "会员状态未能读取，请重试")
		return
	}
	write(w, state)
}

func (s *Server) purchase(w http.ResponseWriter, r *http.Request) {
	uid, ok := s.identity(w, r)
	if !ok {
		return
	}
	var req struct {
		PlanID    string `json:"planID"`
		RequestID string `json:"requestID"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil {
		fail(w, 400, "购买参数无效")
		return
	}
	purchase, err := s.db.PurchaseMembership(r.Context(), uid, req.PlanID, req.RequestID, time.Now().Unix())
	if err != nil {
		var business *store.MembershipError
		if errors.As(err, &business) {
			fail(w, 400, business.Message)
		} else {
			fail(w, 500, "购买未能确认，请重试本次订单")
		}
		return
	}
	state, err := s.db.GetMembershipStatus(r.Context(), uid, time.Now().Unix())
	if err != nil {
		fail(w, 500, "购买已保存，请重试本次订单查询结果")
		return
	}
	write(w, map[string]any{"membership": state.Membership, "balance": state.Balance, "plans": state.Plans, "purchase": purchase})
}
