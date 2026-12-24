package gameserver

// 消耗品无效果时不得白扣：状态条已在上限时使用该消耗品，物品必须保留。
//
// 期望值全部按 tunables 缺省值手算，不用被测代码回算：
// 咖啡 +0.15 精力 / +0.15 饱食度、茶 +0.30 舒适、药品 -0.50 健康（f4）。

import (
	"database/sql"
	"errors"
	"math"
	"testing"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// drinkUseTestGone 断言最后一份用完后实例行已被删除（数量归零即移除，不留在背包里）。
func drinkUseTestGone(t *testing.T, s *Server, guid string) {
	t.Helper()
	if _, err := s.DB.GetItemByGUID(t.Context(), guid); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("物品应已被移除: guid=%s err=%v", guid, err)
	}
}

// setConditionForUse 覆盖测试玩家的状态行；updated_ts 推到未来，
// 避免读取路径顺手推进状态、污染用例期望值。
func setConditionForUse(t *testing.T, s *Server, c store.PlayerCondition) {
	t.Helper()
	c.UID = 1000001
	c.UpdatedTS = float64(time.Now().Unix()) + 3600
	if err := s.DB.UpsertPlayerCondition(t.Context(), c); err != nil {
		t.Fatal(err)
	}
}

// 精力停在自然恢复上限 0.85 时喝咖啡：应补满到 1.0 并扣物。
// 这是官服口径的关键差异——0.85 是自然恢复封顶，不是上限，
// 最后 15% 正是靠回精力饮料补上的。
func TestCoffeeFillsBeyondNaturalRegenCap(t *testing.T) {
	t.Parallel()
	s := newDrinkUseTestServer(t)
	setConditionForUse(t, s, store.PlayerCondition{Primary: 0.85, Secondary: 0.30, Comfort: 0.10})
	coffee := drinkUseTestItem(t, s, "big_coffee", 1, 0)
	if body, handled := s.useAlcoholDrink(drinkUseTestCtx(t, s, 76, coffee.GUID, 0)); !handled || len(body) == 0 {
		t.Fatalf("0.85 时咖啡应生效: handled=%v body=%d", handled, len(body))
	}
	drinkUseTestGone(t, s, coffee.GUID)
	row, err := s.DB.EnsurePlayerCondition(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(row.Primary-1.0) > 1e-9 {
		t.Fatalf("咖啡应把 0.85 补到 1.0: %v", row.Primary)
	}
}

// 精力顶满但饱食未满时喝咖啡：咖啡也回饱食度，仍应生效并扣物；
// 饱食度 0.30+0.15=0.45，精力钳在硬上限 1.0。
func TestCoffeeRestoresSatietyWhenEnergyCapped(t *testing.T) {
	t.Parallel()
	s := newDrinkUseTestServer(t)
	setConditionForUse(t, s, store.PlayerCondition{Primary: 1.0, Secondary: 0.30, Comfort: 0.10})
	coffee := drinkUseTestItem(t, s, "big_coffee", 1, 0)
	if body, handled := s.useAlcoholDrink(drinkUseTestCtx(t, s, 77, coffee.GUID, 0)); !handled || len(body) == 0 {
		t.Fatalf("精力顶满但饱食未满时咖啡应生效: handled=%v body=%d", handled, len(body))
	}
	drinkUseTestGone(t, s, coffee.GUID)
	row, err := s.DB.EnsurePlayerCondition(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(row.Secondary-0.45) > 1e-9 {
		t.Fatalf("咖啡应恢复饱食度 0.30+0.15: %v", row.Secondary)
	}
	if row.Primary != 1.0 {
		t.Fatalf("精力已在硬上限，不应越界: %v", row.Primary)
	}
}

// 精力未满时喝咖啡：正常生效并扣 1，精力 0.50+0.15=0.65、饱食度 0.30+0.15=0.45。
func TestCoffeeBelowEnergyCapStillConsumes(t *testing.T) {
	t.Parallel()
	s := newDrinkUseTestServer(t)
	setConditionForUse(t, s, store.PlayerCondition{Primary: 0.50, Secondary: 0.30, Comfort: 0.10})
	coffee := drinkUseTestItem(t, s, "big_coffee", 1, 0)
	if body, handled := s.useAlcoholDrink(drinkUseTestCtx(t, s, 71, coffee.GUID, 0)); !handled || len(body) == 0 {
		t.Fatalf("精力未满时咖啡应被消耗通道处理: handled=%v body=%d", handled, len(body))
	}
	drinkUseTestGone(t, s, coffee.GUID)
	row, err := s.DB.EnsurePlayerCondition(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(row.Primary-0.65) > 1e-9 {
		t.Fatalf("咖啡应恢复精力 0.50+0.15: %v", row.Primary)
	}
	if math.Abs(row.Secondary-0.45) > 1e-9 || row.Comfort != 0.10 {
		t.Fatalf("咖啡应恢复饱食度 0.30+0.15、不动舒适: %+v", row)
	}
}

// 饱食度满时吃药：药品不碰饱食度，不能被「已吃饱」拦住；f4 0.60-0.50=0.10。
func TestMedicineNotBlockedByFullSatiety(t *testing.T) {
	t.Parallel()
	s := newDrinkUseTestServer(t)
	if _, err := s.DB.SQL.Exec(`INSERT INTO item_def(numeric_id,item_id,category,attrs_json)
		VALUES(900100,'pill_pack',26,'{"fopbhlmkcpe":3,"aekjeoifnkk":1}')`); err != nil {
		t.Fatal(err)
	}
	setConditionForUse(t, s, store.PlayerCondition{Primary: 1.0, Secondary: 1.0, Comfort: 1.0, LuckPenalty: 0.60})
	pill := drinkUseTestItem(t, s, "pill_pack", 2, 0)
	if body, handled := s.useAlcoholDrink(drinkUseTestCtx(t, s, 72, pill.GUID, 0)); !handled || len(body) == 0 {
		t.Fatalf("饱食满时药品仍应生效: handled=%v body=%d", handled, len(body))
	}
	drinkUseTestQty(t, s, pill.GUID, 1, 0)
	row, err := s.DB.EnsurePlayerCondition(t.Context(), 1000001)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(row.LuckPenalty-0.10) > 1e-9 {
		t.Fatalf("药品应回健康 0.60-0.50: %v", row.LuckPenalty)
	}
	if row.Secondary != 1.0 {
		t.Fatalf("药品不应动饱食度: %+v", row)
	}
}

// hItemUse 层：无效果时落回通用 handler 后仍要回出合法包体，
// 且客户端能正常解码（走的是所有普通物品同一条 args(61)+800 快照路径）。
func TestItemUseFallsBackWithValidBodyWhenNoEffect(t *testing.T) {
	t.Parallel()
	s := newDrinkUseTestServer(t)
	setConditionForUse(t, s, store.PlayerCondition{Primary: 1.0, Secondary: 0.50, Comfort: 1.0})
	tea := drinkUseTestItem(t, s, "ab_tea_can", 1, 0)
	ctx := drinkUseTestCtx(t, s, 75, tea.GUID, 0)
	body, handled := hItemUse(ctx)
	if !handled {
		t.Fatal("4/8 必须被处理（落回通用 handler）")
	}
	if len(body) == 0 {
		t.Fatal("落回通用 handler 也必须回出包体，不能空回")
	}
	if _, present, _, failure := ctx.replyCapture.snapshot(); present || failure {
		t.Fatalf("无效果回落不是错误，不应回失败信封: present=%v failure=%v", present, failure)
	}
	// 包体必须能被同一张表解码回 800 快照，否则客户端强转会失败。
	if _, _, err := proto.DecodeValue(body, 0, s.Table()); err != nil {
		t.Fatalf("通用 handler 包体解码失败: %v", err)
	}
	drinkUseTestQty(t, s, tea.GUID, 1, 0)
}

// 自然恢复的天花板是 EnergyRegenCap，不是硬上限 EnergyMax。
// 用生产默认恢复速率跑，保证一拍的增量足以跨过边界——
// 恢复速率取小值时增量碰不到封顶，测不出这条约束。
func TestNaturalRegenStopsAtRegenCap(t *testing.T) {
	t.Parallel()
	p := testConditionParams()
	p.EnergyRegenPerHour = defEnergyRegenPerHour // 生产默认值
	p.EnergyRegenFoodCost = 0
	for _, secs := range []float64{5, 10, 60, 600} {
		// 场景一：恰好停在封顶。增量再大也不该继续往上爬。
		cur := store.PlayerCondition{Primary: 0.85, Secondary: 1.0, Comfort: 1.0, UpdatedTS: 1000}
		next := advancePlayerCondition(cur, 1000+secs, p, conditionEnv{})
		if math.Abs(next.Primary-p.EnergyRegenCap) > 1e-9 {
			t.Fatalf("停在封顶 %.0fs 后应为 %v，实得 %v", secs, p.EnergyRegenCap, next.Primary)
		}
		// 场景二：从下方接近，只能补到封顶，不能越过。
		lower := store.PlayerCondition{Primary: 0.60, Secondary: 1.0, Comfort: 1.0, UpdatedTS: 1000}
		back := advancePlayerCondition(lower, 1000+secs, p, conditionEnv{})
		if back.Primary < 0.60 || back.Primary > p.EnergyRegenCap+1e-9 {
			t.Fatalf("自然恢复应落在 [0.60, %v]，%.0fs 实得 %v", p.EnergyRegenCap, secs, back.Primary)
		}
	}
}

// 消耗品把精力顶到硬上限后，后续的自然恢复拍不能把它压回自然封顶。
func TestCoffeeEnergySurvivesKeepaliveTick(t *testing.T) {
	t.Parallel()
	p := testConditionParams()
	p.EnergyRegenPerHour = defEnergyRegenPerHour // 生产默认值：旧实现在这里会立刻越过封顶并压回
	p.EnergyRegenFoodCost = 0
	cur := store.PlayerCondition{Primary: 1.0, Secondary: 0.80, Comfort: 1.0, UpdatedTS: 1000}
	next := advancePlayerCondition(cur, 1000+60, p, conditionEnv{})
	if math.Abs(next.Primary-1.0) > 1e-9 {
		t.Fatalf("自然恢复拍不应把 1.0 压回 %v", next.Primary)
	}
}
