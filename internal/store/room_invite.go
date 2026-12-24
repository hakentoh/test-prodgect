package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"time"
)

// The session identifier is generated afresh by the desktop before each LAN start.
func RoomSession() string {
	id := os.Getenv("RF4_HUB_ROOM")
	if _, err := hex.DecodeString(id); err != nil || len(id) != 64 || os.Getenv("RF4_HUB_MANAGED") != "1" {
		return ""
	}
	return id
}

type roomPass struct {
	Room, Instance, Digest string
	Until                  int64
	Updated                float64
}

var ErrRoomInvite = errors.New("邀请无效或已过期")

func roomKey(id int64) string { return "hub-room-invite/" + strconv.FormatInt(id, 10) }
func hashInvite(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])
}

// One live invitation per account. Reissue and revocation invalidate old copies.
func (d *DB) RoomInvite(ctx context.Context, account *Account, revoke bool, now time.Time) (string, int64, error) {
	room := RoomSession()
	if room == "" || account == nil || account.InstanceID == "" || account.Status != AccountStatusActive {
		return "", 0, ErrRoomInvite
	}
	key := roomKey(account.Userid)
	if revoke {
		_, err := d.SQL.ExecContext(ctx, "DELETE FROM kv WHERE k=?", key)
		return "", 0, err
	}
	var data [32]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", 0, err
	}
	code := hex.EncodeToString(data[:])
	until := now.Add(10 * time.Minute).Unix()
	raw, err := json.Marshal(roomPass{room, account.InstanceID, hashInvite(code), until, account.UpdatedTS})
	if err != nil {
		return "", 0, err
	}
	if err = d.KVSet(ctx, key, string(raw)); err != nil {
		return "", 0, err
	}
	return code, until, nil
}

func (d *DB) RedeemRoomInvite(ctx context.Context, login, code string, now time.Time) (int64, bool) {
	room := RoomSession()
	if room == "" || len(code) != 64 {
		return 0, false
	}
	acc, found, err := d.LookupAccountByUsername(ctx, login)
	if err != nil || !found || acc.Status != AccountStatusActive || acc.InstanceID == "" {
		return 0, false
	}
	key := roomKey(acc.Userid)
	raw, found, err := d.KVGet(ctx, key)
	var pass roomPass
	if err != nil || !found || json.Unmarshal([]byte(raw), &pass) != nil || pass.Room != room || pass.Instance != acc.InstanceID ||
		pass.Until <= now.Unix() || pass.Updated != acc.UpdatedTS || subtle.ConstantTimeCompare([]byte(hashInvite(code)), []byte(pass.Digest)) != 1 {
		return 0, false
	}
	result, err := d.KVDeleteIfValue(ctx, key, raw)
	if err != nil {
		return 0, false
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return 0, false
	}
	current, ok, err := d.LookupAccountByUsername(ctx, login)
	if err != nil || !ok || current.Userid != acc.Userid || current.InstanceID != pass.Instance || current.Status != AccountStatusActive || current.UpdatedTS != pass.Updated {
		return 0, false
	}
	return current.Userid, true
}
