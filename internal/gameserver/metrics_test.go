package gameserver

import (
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
	"rf4server/internal/metrics"
	"rf4server/internal/proto"
)

// 创建第二个宿主后，旧宿主的推送和会话退出仍必须计入自己的注册表。
func TestServerMetricsFollowSessionOwner(t *testing.T) {
	first := metrics.NewServer("", "first")
	srv := NewServer(config.Game{}, logging.Discard(), first)
	srv.openSession(nil, 42, []byte(`{"token":"metrics-test","userid":42,"reconnect":true}`))
	t.Cleanup(srv.CloseAll)
	sess := srv.byID(42)
	if sess == nil {
		t.Fatal("missing first session")
	}
	second := metrics.NewServer("", "second")
	_ = NewServer(config.Game{}, logging.Discard(), second)
	if sess.encodePush(0, 1, proto.Null()) != nil {
		t.Fatal("expected push guard rejection")
	}

	check := func(obs *metrics.Server, active, rejected float64) {
		t.Helper()
		families, err := obs.Registry().Gather()
		if err != nil {
			t.Fatal(err)
		}
		gotActive, gotRejected := -1.0, -1.0
		for _, family := range families {
			switch family.GetName() {
			case "gameserver_sessions_active":
				gotActive = family.GetMetric()[0].GetGauge().GetValue()
			case "gameserver_push_rejected_total":
				gotRejected = family.GetMetric()[0].GetCounter().GetValue()
			}
		}
		if gotActive != active || gotRejected != rejected {
			t.Errorf("active/rejected = %v/%v, want %v/%v", gotActive, gotRejected, active, rejected)
		}
	}
	check(first, 1, 1)
	check(second, 0, 0)
	sess.Close("test")
	check(first, 0, 1)
	check(second, 0, 0)
}
