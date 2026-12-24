package gateway

import (
	"encoding/json"
	"net/url"
	"rf4server/internal/store"
	"strings"
	"testing"
	"time"
)

func TestRoomTicketTLSLogin(t *testing.T) {
	t.Setenv("RF4_HUB_MANAGED", "1")
	t.Setenv("RF4_HUB_ROOM", strings.Repeat("e", 64))
	srv, db := startJoinTestGateway(t)
	a, err := db.CreateAccount(t.Context(), store.AccountInput{Username: "lake", PasswordSHA1: sha1Hex("password")}, 1000001)
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := db.RoomInvite(t.Context(), a, false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"login": {"lake"}, "room_ticket": {ticket}}
	for _, want := range []int{200, 401} {
		resp, err := joinTestClient().PostForm("https://"+srv.Addr()+joinLoginEndpoint, form)
		if err != nil {
			t.Fatal(err)
		}
		var session joinLoginResponse
		if resp.StatusCode != want {
			resp.Body.Close()
			t.Fatal(resp.StatusCode, want)
		}
		if want == 200 && (json.NewDecoder(resp.Body).Decode(&session) != nil || session.Userid != a.Userid || session.Token == "") {
			t.Fatal("wrong session")
		}
		resp.Body.Close()
	}
}
