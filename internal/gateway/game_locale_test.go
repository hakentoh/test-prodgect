package gateway

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"rf4server/internal/store"
)

func TestClientGameLocale(t *testing.T) {
	for _, tc := range []struct{ tag, region, wantTag, wantRegion string }{
		{"ru_RU", "", "ru-RU", "RU"}, {"en", "", "en", "EN"}, {"EN-us", "", "en-US", "US"},
		{"zh-TW", "cn", "zh-TW", "CN"}, {"zh", "", "zh-CN", "CN"}, {"ja-JP", "", "ja-JP", "JP"},
		{"ko", "", "ko-KR", "KR"}, {"en-US", "EN", "en-US", "EN"}, {"fr", " CN ", "fr-FR", "CN"},
		{"pt-BR", "PT", "", ""}, {"", "<region>", "", ""}, {"", "GL", "en", "GL"},
	} {
		if got := clientLocale(tc.tag, tc.region); got != (gameLocale{tc.wantTag, tc.wantRegion}) {
			t.Errorf("clientLocale(%q,%q)=%+v", tc.tag, tc.region, got)
		}
	}
}

func TestGameLocaleSurvivesDatabaseRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.db")
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err = db.Migrate(); err != nil {
			t.Fatal(err)
		}
		st := NewSQLiteStore(db, nil)
		want := gameLocale{"zh-TW", "CN"}
		if i == 0 {
			if err = st.SetGameLocale(ctx, 123, want); err != nil {
				t.Fatal(err)
			}
		} else if got, err := st.GameLocale(ctx, 123); err != nil || got != want {
			t.Fatalf("reopened preference=%+v, err=%v", got, err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAccountGameLocaleLaunchAndReconnect(t *testing.T) {
	srv, db := startJoinTestGateway(t)
	ctx := context.Background()
	post := func(path string, form url.Values, status int, out any) {
		t.Helper()
		resp, err := joinTestClient().PostForm("https://"+srv.Addr()+path, form)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != status {
			t.Fatalf("%s: HTTP %d, want %d", path, resp.StatusCode, status)
		}
		if out != nil {
			if err = json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	join := func(name string) joinLoginResponse {
		t.Helper()
		var j joinLoginResponse
		post(joinLoginEndpoint, url.Values{"login": {name}, "password": {sha1Hex("test-password")}}, 200, &j)
		return j
	}
	launch := func(j joinLoginResponse, name, tag string, status int) gameLocale {
		t.Helper()
		form := url.Values{"login": {name}, "token": {j.Token}, "logintoken": {j.Logintoken}}
		if tag != "" {
			form.Set("game_locale", tag)
		}
		var out struct {
			OK bool `json:"ok"`
			gameLocale
		}
		post(joinSessionEndpoint, form, status, &out)
		if out.OK != (status == http.StatusOK) {
			t.Fatal("unexpected launch result")
		}
		return out.gameLocale
	}
	game := func(path, name, want string) {
		t.Helper()
		uid, raw := postLoginXML(t, srv.Addr(), path, nil, url.Values{
			"login": {name}, "password": {sha1Hex("test-password")}, "region": {"CN"}, "locale": {"zh-CN"},
		})
		var reply struct {
			Region string `xml:"region"`
			Token  string `xml:"token"`
		}
		if xml.Unmarshal([]byte(raw), &reply) != nil || uid <= 0 || reply.Region != want {
			t.Fatalf("%s login region=%q want %q", name, reply.Region, want)
		}
		next, raw := postLoginXML(t, srv.Addr(), "/login_token.php", url.Values{"token": {reply.Token}, "locale": {"zh-CN"}}, nil)
		if next != uid || !strings.Contains(raw, "<region>"+want+"</region>") {
			t.Fatalf("%s reconnect should retain %s", name, want)
		}
	}
	for _, name := range []string{"anglerA", "anglerB"} {
		if _, err := db.CreateAccount(ctx, store.AccountInput{Username: name, PasswordSHA1: sha1Hex("test-password"), CreatedBy: "admin"}, 1000001); err != nil {
			t.Fatal(err)
		}
	}
	a, b := join("anglerA"), join("anglerB")
	if a.Userid == b.Userid {
		t.Fatal("expected independent players")
	}
	if p := launch(a, "anglerA", "ru", 200); p.Region != "RU" {
		t.Fatal(p)
	}
	if p := launch(b, "anglerB", "en", 200); p.Region != "EN" {
		t.Fatal(p)
	}
	launch(a, "anglerA", "pt-BR", 400)
	launch(a, "anglerB", "fr", 401)
	if p := launch(a, "anglerA", "", 200); p.Locale != "ru-RU" {
		t.Fatal(p)
	}
	game("/login.php", "anglerA", "RU")
	game("/login.php", "anglerB", "EN")
	if p := launch(a, "anglerA", "fr", 200); p.Region != "FR" {
		t.Fatal(p)
	}
	if fresh := join("anglerA"); fresh.Region != "FR" {
		t.Fatal("launcher did not restore selected region")
	}
	game("/lv54/https://api.rf4game.ru/login.php", "anglerA", "FR")
	game("/lv54/https://api.rf4game.ru/login.php", "anglerB", "EN")
	if srv.cfg.Region != "CN" {
		t.Fatal("changed shared server region")
	}
}

func TestGameLocaleFollowsAccountLifecycle(t *testing.T) {
	srv, db := startJoinTestGateway(t)
	ctx := context.Background()
	create := func(name string) store.Account {
		t.Helper()
		acc, err := db.CreateAccount(ctx, store.AccountInput{
			Username: name, PasswordSHA1: sha1Hex("test-password"), CreatedBy: "admin",
		}, 1000001)
		if err != nil {
			t.Fatal(err)
		}
		return *acc
	}
	setRegion := func(uid int64) {
		t.Helper()
		if err := NewSQLiteStore(db, nil).SetGameLocale(ctx, uid, gameLocale{"ru-RU", "RU"}); err != nil {
			t.Fatal(err)
		}
	}
	loginRegion := func(name, want string) {
		t.Helper()
		uid, raw := postLoginXML(t, srv.Addr(), "/login.php", nil, url.Values{
			"login": {name}, "password": {sha1Hex("test-password")},
			"locale": {"zh-CN"}, "region": {"CN"},
		})
		var reply struct {
			Region string `xml:"region"`
		}
		if uid <= 0 || xml.Unmarshal([]byte(raw), &reply) != nil || reply.Region != want {
			t.Fatalf("%s login region=%q want %q", name, reply.Region, want)
		}
	}

	t.Run("profile deletion keeps account preference", func(t *testing.T) {
		acc := create("locale-profile-delete")
		setRegion(acc.Userid)
		if _, err := db.DeletePlayerProfile(ctx, acc.Userid); err != nil {
			t.Fatal(err)
		}
		if _, err := db.EnsureLoginProfile(ctx, acc.Userid); err != nil {
			t.Fatal(err)
		}
		loginRegion(acc.Username, "RU")
	})

	t.Run("account deletion clears preference before rebind", func(t *testing.T) {
		acc := create("locale-account-delete")
		setRegion(acc.Userid)
		profile, err := db.GetProfile(ctx, acc.Userid)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.DeleteAccount(ctx, acc.Userid); err != nil {
			t.Fatal(err)
		}
		if pref, err := NewSQLiteStore(db, nil).GameLocale(ctx, acc.Userid); err != nil || pref.Region != "" {
			t.Fatalf("account preference survived deletion: %+v %v", pref, err)
		}
		const rebound = "locale-account-rebound"
		if _, err := db.BindAccount(ctx, acc.Userid, profile.InstanceID, store.AccountInput{
			Username: rebound, PasswordSHA1: sha1Hex("test-password"), CreatedBy: "admin",
		}); err != nil {
			t.Fatal(err)
		}
		loginRegion(rebound, "CN")
	})
}

func TestLegacyGameLocaleHints(t *testing.T) {
	srv, _ := startJoinTestGateway(t)
	for _, tc := range []struct{ locale, region, want string }{
		{"ru-RU", "RU", "RU"}, {"en-US", "EN", "EN"}, {"fr-FR", "", "FR"}, {"pt-BR", "PT", "CN"}, {"", "", "CN"},
	} {
		uid, raw := postLoginXML(t, srv.Addr(), "/login.php", url.Values{"locale": {tc.locale}, "region": {tc.region}}, nil)
		if uid <= 0 || !strings.Contains(raw, "<region>"+tc.want+"</region>") {
			t.Errorf("legacy %+v failed", tc)
		}
		var reply struct {
			Token string `xml:"token"`
		}
		if err := xml.Unmarshal([]byte(raw), &reply); err != nil {
			t.Fatal(err)
		}
		next, renewed := postLoginXML(t, srv.Addr(), "/login_token.php", url.Values{"token": {reply.Token}}, nil)
		if next != uid || !strings.Contains(renewed, "<region>"+tc.want+"</region>") {
			t.Errorf("legacy reconnect without language hints lost %s", tc.want)
		}
		if p, err := srv.store.GameLocale(context.Background(), uid); err != nil || p.Region != "" {
			t.Fatal("automatic report persisted")
		}
	}
}
