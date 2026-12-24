package gateway

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
	"rf4server/internal/testdb"
)

var openGatewayTestDB = testdb.New(store.Open)

// startJoinTestGateway 起一个带账号库的真实网关（随机端口 + 自签证书）。
func startJoinTestGateway(t *testing.T) (*LoginServer, *store.DB) {
	t.Helper()
	dir := t.TempDir()
	db := openGatewayTestDB(t)
	cfg := config.Gateway{
		LoginAddr:             "127.0.0.1:0",
		RealtimeAddr:          "127.0.0.1:0",
		CertFile:              filepath.Join(dir, "cert.pem"),
		KeyFile:               filepath.Join(dir, "key.pem"),
		AdvertiseHost:         "127.0.0.1",
		Region:                "CN",
		ServerName:            "RF4_566",
		LoginDomain:           "api.rf4game.ru",
		MaxConns:              32,
		AckClientFrames:       true,
		TransportKeepaliveSec: 3600,
		TokenTTL:              1,
		UseridStart:           1000001,
		JoinConfigKeyFile:     filepath.Join(dir, "certs", "join-config.key"),
	}
	if err := EnsureCert(cfg.CertFile, cfg.KeyFile, cfg.LoginDomain); err != nil {
		t.Fatal(err)
	}
	log := logging.Discard()
	storage := NewSQLiteStore(db, log)
	srv, err := NewLoginServer(cfg, storage, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	return srv, db
}

func joinTestClient() *http.Client {
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
	}
}

// TestJoinLoginWithAdminCreatedAccount 断言后台创建的玩家账号能通过
// /api/join-login 登录，拿到双令牌与可验签的配置信封。
func TestJoinLoginWithAdminCreatedAccount(t *testing.T) {
	srv, db := startJoinTestGateway(t)
	ctx := context.Background()
	// 模拟后台建号（明文密码在服务端转 SHA1）。
	acc, err := db.CreateAccount(ctx, store.AccountInput{
		Username:     "angler",
		PasswordSHA1: "5baa61e4c9b93f3f0682250b6cf8331b7ee68fd8", // sha1("password")
		CreatedBy:    "admin",
	}, 1000001)
	if err != nil {
		t.Fatal(err)
	}

	form := url.Values{}
	form.Set("login", "angler")
	form.Set("password", "5baa61e4c9b93f3f0682250b6cf8331b7ee68fd8")
	resp, err := joinTestClient().PostForm("https://"+srv.Addr()+joinLoginEndpoint, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("启动器登录应 200，实得 %d", resp.StatusCode)
	}
	var out joinLoginResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if out.Userid != acc.Userid {
		t.Fatalf("userid 应绑定账号 UID %d，实得 %d", acc.Userid, out.Userid)
	}
	if out.Token == "" || out.Logintoken == "" {
		t.Fatal("必须同时返回 token 与 logintoken（否则 Session.dat 免登录失效）")
	}
	first, found, err := srv.store.LookupToken(ctx, out.Token)
	if err != nil || !found || first.LoginEpoch <= 0 || first.LoginEpoch/int64(time.Second) != first.IssuedAt {
		t.Fatalf("invalid token epoch: %+v found=%t err=%v", first, found, err)
	}
	second, found, err := srv.store.LookupToken(ctx, out.Logintoken)
	if err != nil || !found || second != first {
		t.Fatalf("login pair has different issuance records: %+v %+v found=%t err=%v", first, second, found, err)
	}
	if out.ExpiresAt <= time.Now().Unix() {
		t.Fatalf("expires_at 必须晚于当前时间: %d", out.ExpiresAt)
	}
	// 配置字段必须能通过自身的校验（含证书有效期与哈希）。
	if err := out.Config.Validate(time.Now()); err != nil {
		t.Fatalf("下发的配置未通过校验: %v", err)
	}
}

// TestJoinLoginRejectsWrongPassword 断言错误密码得到 401。
func TestJoinLoginRejectsWrongPassword(t *testing.T) {
	srv, db := startJoinTestGateway(t)
	if _, err := db.CreateAccount(context.Background(), store.AccountInput{
		Username: "angler", PasswordSHA1: "5baa61e4c9b93f3f0682250b6cf8331b7ee68fd8",
	}, 1000001); err != nil {
		t.Fatal(err)
	}
	form := url.Values{}
	form.Set("login", "angler")
	form.Set("password", strings.Repeat("0", 40))
	resp, err := joinTestClient().PostForm("https://"+srv.Addr()+joinLoginEndpoint, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("错误密码应 401，实得 %d", resp.StatusCode)
	}
}

// TestJoinLoginRejectsDisabledAccount 断言被停用的账号即使密码正确也无法登录。
func TestJoinLoginRejectsDisabledAccount(t *testing.T) {
	srv, db := startJoinTestGateway(t)
	ctx := context.Background()
	acc, err := db.CreateAccount(ctx, store.AccountInput{
		Username: "angler", PasswordSHA1: "5baa61e4c9b93f3f0682250b6cf8331b7ee68fd8",
	}, 1000001)
	if err != nil {
		t.Fatal(err)
	}
	disabled := store.AccountStatusDisabled
	if _, err := db.UpdateAccount(ctx, acc.Userid, store.AccountUpdate{Status: &disabled}, "admin"); err != nil {
		t.Fatal(err)
	}
	form := url.Values{}
	form.Set("login", "angler")
	form.Set("password", "5baa61e4c9b93f3f0682250b6cf8331b7ee68fd8")
	resp, err := joinTestClient().PostForm("https://"+srv.Addr()+joinLoginEndpoint, form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("停用账号应 401，实得 %d", resp.StatusCode)
	}
}

// TestJoinConfigEndpointServesSignedEnvelope 断言 /:/.well-known 下发可验签的信封。
func TestJoinConfigEndpointServesSignedEnvelope(t *testing.T) {
	srv, _ := startJoinTestGateway(t)
	resp, err := joinTestClient().Get("https://" + srv.Addr() + joinconfigEndpointForTest())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("配置下发应 200，实得 %d", resp.StatusCode)
	}
	var envelope struct {
		Schema    int             `json:"schema"`
		Config    json.RawMessage `json:"config"`
		Signature string          `json:"signature"`
		KeyID     string          `json:"key_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		t.Fatalf("解析信封失败: %v", err)
	}
	if envelope.Schema != 1 || len(envelope.Config) == 0 || envelope.Signature == "" || envelope.KeyID == "" {
		t.Fatalf("信封字段不完整: %+v", envelope)
	}
	if envelope.KeyID != srv.JoinConfigKeyID() {
		t.Fatalf("key_id 与当前签名公钥指纹不一致: %q vs %q", envelope.KeyID, srv.JoinConfigKeyID())
	}
}

// joinconfigEndpointForTest 避免在测试里再引一次 joinconfig 包名。
func joinconfigEndpointForTest() string { return "/.well-known/rf4-join.json" }
