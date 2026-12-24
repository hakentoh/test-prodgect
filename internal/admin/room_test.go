package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/store"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRoomAuthorizationAndSingleUse(t *testing.T) {
	db := testDB(t)
	defer db.Close()
	ctx := context.Background()
	s := NewServer(config.Admin{JWTSecret: "testing"}, db, logging.Discard(), nil)
	t.Setenv("RF4_HUB_MANAGED", "1")
	t.Setenv("RF4_HUB_ROOM", strings.Repeat("a", 64))
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/api/room/invite", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	a, err := db.CreateAccount(ctx, store.AccountInput{Username: "river", PasswordSHA1: sha1Hex("private"), CreatedBy: "admin"}, 10000)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	issue := func() string {
		code, _, err := db.RoomInvite(ctx, a, false, now)
		if err != nil || len(code) != 64 {
			t.Fatal(err)
		}
		return code
	}
	reject := func(code string, when time.Time) {
		if _, ok := db.RedeemRoomInvite(ctx, "river", code, when); ok {
			t.Fatal("accepted invalid ticket")
		}
	}
	old := issue()
	code := issue()
	reject(old, now)
	reject(code, now.Add(10*time.Minute))
	t.Setenv("RF4_HUB_ROOM", strings.Repeat("b", 64))
	reject(code, now)
	t.Setenv("RF4_HUB_ROOM", strings.Repeat("a", 64))
	if _, _, err = db.RoomInvite(ctx, a, true, now); err != nil {
		t.Fatal(err)
	}
	reject(code, now)
	code = issue()
	var count atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if uid, ok := db.RedeemRoomInvite(ctx, "river", code, now); ok && uid == a.Userid {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	code = issue()
	if _, err = db.SQL.Exec("UPDATE gw_account SET status='disabled' WHERE userid=?", a.Userid); err != nil {
		t.Fatal(err)
	}
	reject(code, now)
}

func TestRoomAdminIssuesAndRevokes(t *testing.T) {
	t.Setenv("RF4_HUB_MANAGED", "1")
	t.Setenv("RF4_HUB_ROOM", "")
	db, call := startAccountTestServer(t)
	token := adminToken(t, call)
	if code, _ := call("GET", "/api/room", token, ""); code != 404 {
		t.Fatal(code)
	}
	t.Setenv("RF4_HUB_ROOM", strings.Repeat("b", 64))
	if code, _ := call("POST", "/api/accounts", token, "{\"username\":\"river\",\"password\":\"test-password\"}"); code != 200 {
		t.Fatal(code)
	}
	code, body := call("POST", "/api/room/invite", token, "{\"username\":\"river\"}")
	var out struct {
		Ticket  string
		Expires int64
	}
	if code != 200 || json.Unmarshal([]byte(body), &out) != nil || len(out.Ticket) != 64 || out.Expires <= time.Now().Unix() {
		t.Fatalf("invitation HTTP %d", code)
	}
	if code, _ := call("POST", "/api/room/invite", token, "{\"username\":\"river\",\"revoke\":true}"); code != 200 {
		t.Fatal(code)
	}
	if _, ok := db.RedeemRoomInvite(t.Context(), "river", out.Ticket, time.Now()); ok {
		t.Fatal("revoked")
	}
}
