package gameserver

import (
	"encoding/json"
	"testing"

	"rf4server/internal/tunnel"
)

func TestOpenSessionMetadataBelongsToOneConnection(t *testing.T) {
	srv, _ := newDetachTestServer(t)
	op := tunnel.OpenPayload{Token: "test-metadata", Userid: 1000026, Reconnect: true, Metadata: &tunnel.SessionMetadata{LoginEpoch: 77, ContentHash: "first"}}
	for sid := uint64(1); sid <= 2; sid++ {
		raw, err := json.Marshal(op)
		if err != nil {
			t.Fatal(err)
		}
		srv.openSession(nil, sid, raw)
		sess := srv.byID(sid)
		if sess == nil {
			t.Fatal("missing session")
		}
		defer sess.Close("test")
		if sid == 1 && (sess.Metadata == nil || sess.Metadata.LoginEpoch != 77 || sess.Metadata.ContentHash != "first") {
			t.Fatalf("missing admission metadata: %+v", sess.Metadata)
		}
		if sid == 2 && sess.Metadata != nil {
			t.Fatal("reconnect inherited stale metadata from previous OPEN")
		}
		op.Metadata = nil
	}
}
