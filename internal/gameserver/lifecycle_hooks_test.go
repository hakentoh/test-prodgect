package gameserver

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/proto"
)

type requestProbe struct {
	before func(RequestInfo) RequestDecision
	after  func(RequestInfo)
}

func (p requestProbe) BeforeRequest(req RequestInfo) RequestDecision {
	if p.before == nil {
		return RequestDecision{}
	}
	return p.before(req)
}
func (p requestProbe) AfterRequest(req RequestInfo) { p.after(req) }

func TestRequestHookDecision(t *testing.T) {
	for _, tc := range []struct {
		name        string
		decision    RequestDecision
		wantFailure bool
	}{
		{"allow", RequestDecision{}, false},
		{"replace", RequestDecision{Body: emptyArgsBody()}, false},
		{"deny", RequestDecision{Reject: true, Reason: "policy", Body: emptyArgsBody()}, true},
		{"malformed", RequestDecision{Body: []byte{1}}, true},
		{"trailing", RequestDecision{Body: append(emptyArgsBody(), 0)}, true},
		{"panic", RequestDecision{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServer(config.Game{}, logging.Discard(), nil)
			h := newReceiptTestSession(t, s, 88, "test")
			calls, observed := 0, 0
			input := []byte{0}
			want := input
			if tc.name == "replace" {
				want = emptyArgsBody()
			}
			s.SetRequestHook(requestProbe{before: func(req RequestInfo) RequestDecision {
				if tc.name == "panic" {
					panic("preflight")
				}
				if req.UserID != h.sess.Userid || req.SessionID != 88 || req.Command != "250/7" || req.CallID != 7 || !req.ExpectResponse {
					t.Errorf("unexpected request %+v", req)
				}
				req.Body[0] = 42
				return tc.decision
			}, after: func(req RequestInfo) {
				observed++
				if !bytes.Equal(req.Body, want) {
					t.Errorf("observed %x, want %x", req.Body, want)
				}
			}})
			s.dispatch.Register(250, 7, func(c *Ctx) ([]byte, bool) {
				calls++
				if !bytes.Equal(c.Body, want) || !c.DecodeOK || c.Tree == nil || (tc.name == "replace") != (c.Tree.Kind == proto.KindArgs) {
					t.Errorf("body=%x decoded=%v tree=%+v", c.Body, c.DecodeOK, c.Tree)
				}
				return emptyArgsBody(), true
			})
			h.send(250, 7, 7, input, 0)
			got := waitReceiptResponse(t, h)
			if tc.wantFailure {
				if got.Marker != -3 || got.CallID != 7 || calls != 0 || observed != 0 {
					t.Fatalf("unexpected rejection %+v handler=%d events=%d", got, calls, observed)
				}
			} else if got.Marker != -2 || got.CallID != 7 || calls != 1 || observed != 1 {
				t.Fatalf("unexpected response %+v handler=%d events=%d", got, calls, observed)
			}
		})
	}
}

func TestRequestHookReceiptBoundary(t *testing.T) {
	s, db := newReceiptTestServer(t, filepath.Join(t.TempDir(), "request-events.db"))
	defer db.Close()
	h := newReceiptTestSession(t, s, 1, "hook-receipt")
	var events []uint32
	s.SetRequestHook(requestProbe{
		before: func(req RequestInfo) RequestDecision {
			if req.CallID == 9 {
				return RequestDecision{Reject: true}
			}
			return RequestDecision{}
		},
		after: func(req RequestInfo) {
			events = append(events, req.CallID)
			if req.CallID == 1 {
				panic("observer")
			}
		},
	})
	var calls []uint32
	handler := func(c *Ctx) ([]byte, bool) {
		calls = append(calls, c.CallID)
		switch c.CallID {
		case 2:
			c.ReplyFailure("System.InvalidOperationException", "rejected")
			return nil, true
		case 3, 5:
			panic("handler")
		}
		return emptyArgsBody(), true
	}
	s.dispatch.Register(250, 7, handler)
	s.dispatch.Register(24, 1, handler)
	for _, id := range []uint32{1, 1, 2, 2, 3, 3} {
		h.send(250, 7, id, emptyArgsBody(), 0)
		got := waitReceiptResponse(t, h)
		if got.CallID != id || (id == 1 && got.Marker != -2) || (id != 1 && got.Marker != -3) {
			t.Fatalf("response=%+v", got)
		}
	}
	h.send(250, 7, 1, []byte{0}, 0) // 同号不同体，拒绝执行。
	h.send(250, 7, 4, emptyArgsBody(), 1)
	h.send(250, 7, 4, emptyArgsBody(), 1)
	h.send(250, 7, 5, emptyArgsBody(), 1) // 无应答的 panic 也不能成功通知。
	h.send(24, 1, 6, emptyArgsBody(), 1)
	h.send(24, 1, 6, emptyArgsBody(), 1) // 跳过回执的命令每次都执行。
	h.send(250, 7, 9, emptyArgsBody(), 1)
	if _, err := db.SQL.Exec("CREATE TRIGGER fail_hook_receipt BEFORE UPDATE ON request_receipts BEGIN SELECT RAISE(ABORT, 'failed'); END"); err != nil {
		t.Fatal(err)
	}
	h.send(250, 7, 8, emptyArgsBody(), 0)
	if !slices.Equal(calls, []uint32{1, 2, 3, 4, 5, 6, 6, 8}) || !slices.Equal(events, []uint32{1, 4, 6, 6}) {
		t.Fatalf("calls=%v events=%v", calls, events)
	}
	var n int
	if err := db.SQL.QueryRow("SELECT COUNT(*) FROM request_receipts WHERE call_id=9").Scan(&n); err != nil || n != 0 {
		t.Fatalf("rejected receipts=%d err=%v", n, err)
	}
	assertNoReceiptResponse(t, h)
}

type sessionProbe struct {
	opened, closed func(SessionInfo)
}

func (p sessionProbe) OnSessionOpened(info SessionInfo) { p.opened(info) }
func (p sessionProbe) OnSessionClosed(info SessionInfo) { p.closed(info) }

func TestSessionObserverPairingAndIsolation(t *testing.T) {
	s, _ := newDetachTestServer(t)
	defer s.CloseAll()
	var events []int
	s.SetSessionObserver(sessionProbe{
		opened: func(info SessionInfo) {
			events = append(events, int(info.SessionID))
			if info.UserID != 1000026 {
				t.Errorf("user=%d", info.UserID)
			}
			if info.SessionID == 1 {
				info.Metadata.ModIDs[0] = "changed"
				info.Metadata.Capabilities[0] = "changed"
				info.Metadata.ContentHash = "changed"
				panic("opened")
			}
			if info.Metadata != nil {
				t.Error("reconnect inherited metadata")
			}
			s.byID(info.SessionID).Close("during_open")
			if len(events) != 3 {
				t.Error("close callback ran inside open callback")
			}
		},
		closed: func(info SessionInfo) {
			events = append(events, -int(info.SessionID))
			if info.SessionID == 1 && (info.Metadata == nil || info.Metadata.ModIDs[0] != "pack" || info.Metadata.Capabilities[0] != "chat" || info.Metadata.ContentHash != "original") {
				t.Errorf("metadata=%+v", info.Metadata)
			}
			panic("closed")
		},
	})
	s.openSession(nil, 1, []byte(`{"userid":1000026,"token":"test","reconnect":true,"metadata":{"modIds":["pack"],"capabilities":["chat"],"contentHash":"original"}}`))
	first := s.byID(1)
	if first == nil || first.Metadata == nil || first.Metadata.ContentHash != "original" {
		t.Fatal("OPEN metadata changed")
	}
	s.openSession(nil, 2, []byte(`{"userid":1000026,"token":"test","reconnect":true}`))
	first.Close("again")
	newSession(s, 3, "early", 1000026, nil).Close("not_admitted")
	if !slices.Equal(events, []int{1, -1, 2, -2}) || s.SessionCount() != 0 {
		t.Fatalf("events=%v live=%d", events, s.SessionCount())
	}
}
