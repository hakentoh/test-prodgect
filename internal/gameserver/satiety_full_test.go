package gameserver

import (
	"bytes"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// setSatiety 把测试玩家的饱食度写成指定值（不存在行时按默认值插入）。
func setSatiety(t *testing.T, s *Server, value float64) {
	t.Helper()
	if _, err := s.DB.SQL.Exec(`INSERT INTO player_condition(uid, primary_value, secondary_value, comfort_value, luck_penalty, updated_ts)
		VALUES(1000001, 0.85, ?, 1.0, 0, 0)
		ON CONFLICT(uid) DO UPDATE SET secondary_value=?`, value, value); err != nil {
		t.Fatal(err)
	}
}

func assertPlayerFull(t *testing.T, ctx *Ctx, use Handler) {
	t.Helper()
	body, handled := use(ctx)
	reply, _, duplicates, failure := ctx.replyCapture.snapshot()
	if !handled || body != nil || !failure || duplicates != 0 || len(ctx.afterResponse) != 0 ||
		!bytes.Equal(reply, proto.BuildFailureEnvelope(ctx.CallID, "RF4.API.APIError", "55")) {
		t.Fatalf("应只返回已吃饱(55): handled=%v body=%d failure=%v pushes=%d", handled, len(body), failure, len(ctx.afterResponse))
	}
}

func TestSatietyFullBeforeOtherEffects(t *testing.T) {
	s := newDrinkUseTestServer(t)
	for i, id := range []string{"carrot", "big_coffee", "ab_tea_can", "food_cacao", "tungus_vodka"} {
		t.Run(id, func(t *testing.T) {
			setConditionForUse(t, s, store.PlayerCondition{Primary: .50, Secondary: .995, Comfort: .10})
			item := drinkUseTestItem(t, s, id, 2, 0)
			assertPlayerFull(t, drinkUseTestCtx(t, s, uint32(i+1), item.GUID, 0), hItemUse)
			drinkUseTestQty(t, s, item.GUID, 2, 0)
			c, err := s.DB.EnsurePlayerCondition(t.Context(), 1000001)
			if err != nil || c.Primary != .50 || c.Secondary != .995 || c.Comfort != .10 {
				t.Fatalf("拒绝后状态变化: %+v err=%v", c, err)
			}
		})
	}
	drinkUseTestCount(t, s, "SELECT COUNT(*) FROM drink_bonus_effect", 0)
	drinkUseTestCount(t, s, "SELECT COUNT(*) FROM kv WHERE k LIKE 'drink-use:%'", 0)
}

func TestSatietyFullAfterLastBite(t *testing.T) {
	s := newDrinkUseTestServer(t)
	item := drinkUseTestItem(t, s, "carrot", 3, 0)
	setSatiety(t, s, .99)
	ctx := drinkUseTestCtx(t, s, 61, item.GUID, 0)
	body, ok := hItemUse(ctx)
	if !ok || len(body) == 0 {
		t.Fatal("饱食度 99% 应能进食")
	}
	retry := drinkUseTestCtx(t, s, 61, item.GUID, 0)
	if replay, ok := hItemUse(retry); !ok || !bytes.Equal(body, replay) || len(retry.afterResponse) != 0 {
		t.Fatal("已成功的请求重放应复用原回执")
	}
	assertPlayerFull(t, drinkUseTestCtx(t, s, 62, item.GUID, 0), hItemUse)
	drinkUseTestQty(t, s, item.GUID, 2, 0)
}

func TestKitchenEatFullPreservesFreeMeal(t *testing.T) {
	s := newDrinkUseTestServer(t)
	kitchen := func(call uint32) *Ctx {
		return &Ctx{Sess: newProbeSess(s), Main: 3, Sub: 13, CallID: call, ExpectResponse: true,
			Tree: proto.Args524(proto.StrVal("kitchen")), Log: s.log, replyCapture: &ctxReplyCapture{}}
	}
	setConditionForUse(t, s, store.PlayerCondition{Primary: 1, Secondary: 1, Comfort: .10})
	assertPlayerFull(t, kitchen(71), hKitchenEat)
	setSatiety(t, s, .50)
	if body, ok := hKitchenEat(kitchen(72)); !ok || !bytes.Equal(body, []byte{0}) {
		t.Fatal("吃饱被拒不应占用免费餐名额")
	}
}
