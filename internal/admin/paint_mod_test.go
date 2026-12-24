package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"rf4server/internal/config"
	"rf4server/internal/ecology/paint"
	"rf4server/internal/logging"
)

// 解耦回归：生态编辑器前端由 rf4server/internal/ecology/paint 提供，原生 web/ 里只剩一行 shim；
// API handler 同样来自 mod，原生只负责认证包装与路由注册。
func TestPaintModWiring(t *testing.T) {
	db := testDB(t)
	if err := db.EnsureAdmin(context.Background(), "admin", "admin123"); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}, db, logging.Discard(), WebFS())
	if _, err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
	base := "http://" + srv.Addr()
	client := &http.Client{Timeout: 5 * time.Second}
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := client.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	code, body := get("/paint-assets/paint.js")
	if code != 200 || !strings.Contains(body, "export async function paintEditor") {
		t.Fatalf("mod paint asset: %d %s", code, body[:min(len(body), 200)])
	}
	code, body = get("/app/pages/paint.js")
	if code != 200 || !strings.Contains(body, "../../paint-assets/paint.js") {
		t.Fatalf("native shim: %d %s", code, body[:min(len(body), 200)])
	}

	r, _ := http.NewRequest("POST", base+"/api/login", strings.NewReader(`{"username":"admin","password":"admin123"}`))
	r.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(b, &login); err != nil || login.Token == "" {
		t.Fatalf("login: %s %v", string(b), err)
	}
	r2, _ := http.NewRequest("GET", base+"/api/fish/paint?loc=test", nil)
	r2.Header.Set("Authorization", "Bearer "+login.Token)
	resp2, err := client.Do(r2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != 200 {
		t.Fatalf("mod paint API: %d", resp2.StatusCode)
	}
	authedGet := func(path string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", base+path, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	for _, path := range []string{
		"/api/fish/water?loc=test",
		"/api/fish/paint/boost?loc=test&fish_key=carp",
		"/api/fish/paint/boosts?loc=test",
		"/api/fish/hotspots?loc=test",
	} {
		resp := authedGet(path)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
	for _, path := range []string{
		"/api/fish/fish-bait-ranks?loc=test",
		"/api/fish/hotspot-catch-expect?loc=test",
		"/api/fish/paint/export",
		"/api/fish/water/export",
	} {
		resp := authedGet(path)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 400 || !strings.Contains(string(body), "error") {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, body)
		}
	}
	authedPost := func(path, payload string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("POST", base+path, strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+login.Token)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	// 复审 B2：5 条新路由逐端点验证未授权 401（仓库惯例，见 accounts/cafe_bounties/player_delete/api_test）。
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/fish/paint/boost-base"},
		{"POST", "/api/fish/paint/rarity"},
		{"POST", "/api/fish/paint/group"},
		{"POST", "/api/fish/paint/fixed-points"},
		{"GET", "/api/fish/paint/fixed-points?loc=test"},
	} {
		req, _ := http.NewRequest(tc.method, base+tc.path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("未授权 %s %s 应 401，实得 %d %s", tc.method, tc.path, resp.StatusCode, body)
		}
	}
	for _, tc := range []struct{ path, payload string }{
		{"/api/fish/paint/boost", `{}`},
		{"/api/fish/water", `{}`},
		{"/api/fish/water/import", `{}`},
		// 复审 P2-3：PR-2 新增的写路由必须已注册（空 body → 400 而非 404）。
		{"/api/fish/paint/boost-base", `{}`},
		{"/api/fish/paint/rarity", `{}`},
		{"/api/fish/paint/group", `{}`},
		{"/api/fish/paint/fixed-points", `{}`},
	} {
		resp := authedPost(tc.path, tc.payload)
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != 400 || !strings.Contains(string(body), "error") {
			t.Fatalf("%s: %d %s", tc.path, resp.StatusCode, body)
		}
	}
	// N2：handler 与服务层同判固定点上限——超长 points 在逐点解析前就 400，不进库。
	pts := make([]string, 0, paint.MaxHotspots+1)
	for i := 0; i <= paint.MaxHotspots; i++ {
		pts = append(pts, `[0,0]`)
	}
	respMany := authedPost("/api/fish/paint/fixed-points",
		`{"loc":"test","fish_key":"fish","points":[`+strings.Join(pts, ",")+`]}`)
	bodyMany, _ := io.ReadAll(respMany.Body)
	_ = respMany.Body.Close()
	if respMany.StatusCode != 400 || !strings.Contains(string(bodyMany), "上限") {
		t.Fatalf("超上限固定点应 400：%d %s", respMany.StatusCode, bodyMany)
	}
	// GET fixed-points 是新读路由：带 loc 必须可达（200 空列表或 400，绝不为 404）。
	respFP := authedGet("/api/fish/paint/fixed-points?loc=test")
	bodyFP, _ := io.ReadAll(respFP.Body)
	_ = respFP.Body.Close()
	if respFP.StatusCode == 404 {
		t.Fatalf("fixed-points GET 路由未注册: %d %s", respFP.StatusCode, bodyFP)
	}
	rImport, _ := http.NewRequest("POST", base+"/api/fish/paint/import", strings.NewReader(`{"loc":"test","bundle":{"format":"wrong","version":1}}`))
	rImport.Header.Set("Content-Type", "application/json")
	rImport.Header.Set("Authorization", "Bearer "+login.Token)
	respImport, err := client.Do(rImport)
	if err != nil {
		t.Fatal(err)
	}
	bodyImport, _ := io.ReadAll(respImport.Body)
	_ = respImport.Body.Close()
	if respImport.StatusCode != 400 || !strings.Contains(string(bodyImport), "format") {
		t.Fatalf("paint import API: %d %s", respImport.StatusCode, bodyImport)
	}

	// 热点开关接口由 mod handler 注册；缺字段应走业务校验返回 400，而不是路由 404。
	r5, _ := http.NewRequest("POST", base+"/api/fish/paint/zone-enabled", strings.NewReader(`{"loc":"test"}`))
	r5.Header.Set("Content-Type", "application/json")
	r5.Header.Set("Authorization", "Bearer "+login.Token)
	resp5, err := client.Do(r5)
	if err != nil {
		t.Fatal(err)
	}
	defer resp5.Body.Close()
	b5, _ := io.ReadAll(resp5.Body)
	if resp5.StatusCode != 400 || !strings.Contains(string(b5), "error") {
		t.Fatalf("zone-enabled API: %d %s", resp5.StatusCode, string(b5))
	}

	// 饵落点查看是只读诊断接口；缺参数必须走 400，不能被 SPA 兜底成 200。
	r6, _ := http.NewRequest("GET", base+"/api/fish/bait-drop-weights?loc=test", nil)
	r6.Header.Set("Authorization", "Bearer "+login.Token)
	resp6, err := client.Do(r6)
	if err != nil {
		t.Fatal(err)
	}
	defer resp6.Body.Close()
	b6, _ := io.ReadAll(resp6.Body)
	if resp6.StatusCode != 400 || !strings.Contains(string(b6), "error") {
		t.Fatalf("bait-drop-weights API: %d %s", resp6.StatusCode, string(b6))
	}
}
