package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func cafeBountyTestSlots(reward int64) []CafeBountySlot {
	out := make([]CafeBountySlot, 0, CafeBountySlotCount)
	for i := 0; i < CafeBountySlotCount; i++ {
		out = append(out, CafeBountySlot{
			Slot:          i,
			Species:       "bream",
			MinWeightG:    int64(100 + i*10),
			Quantity:      int64(1 + i%3),
			RewardCents:   reward + int64(i),
			PeriodSeconds: int64(3600 + i*60),
		})
	}
	return out
}

func TestCafeBountySaveVersionAndReset(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := context.Background()
	version, changed, err := db.SaveCafeBountyWater(ctx, " level_001_lake ", cafeBountyTestSlots(1000), "admin")
	if err != nil || version != 1 || !changed {
		t.Fatalf("首次保存错误: version=%d changed=%t err=%v", version, changed, err)
	}
	slots, version, err := db.GetCafeBountyWater(ctx, "level_001_lake")
	if err != nil || version != 1 || len(slots) != CafeBountySlotCount {
		t.Fatalf("首次读取错误: version=%d slots=%d err=%v", version, len(slots), err)
	}
	if slots[3].MinWeightG != 130 || slots[3].RewardCents != 1003 || slots[3].PeriodSeconds != 3780 {
		t.Fatalf("槽位内容不一致: %+v", slots[3])
	}
	waters, err := db.ListCafeBountyWaters(ctx)
	if err != nil || len(waters) != 1 || waters[0].Version != 1 || waters[0].UpdatedBy != "admin" {
		t.Fatalf("覆盖列表错误: %+v %v", waters, err)
	}

	// 内容完全相同再保存一次不应递增版本，避免重复点保存重置当前一轮订单。
	if v, changed, err := db.SaveCafeBountyWater(ctx, "level_001_lake", cafeBountyTestSlots(1000), "admin"); err != nil || v != 1 || changed {
		t.Fatalf("相同配置不应递增版本: version=%d changed=%t err=%v", v, changed, err)
	}

	if v, changed, err := db.SaveCafeBountyWater(ctx, "level_001_lake", cafeBountyTestSlots(2000), "ops"); err != nil || v != 2 || !changed {
		t.Fatalf("二次保存未递增版本: version=%d changed=%t err=%v", v, changed, err)
	}
	slots, version, err = db.GetCafeBountyWater(ctx, "level_001_lake")
	if err != nil || version != 2 || len(slots) != CafeBountySlotCount || slots[0].RewardCents != 2000 {
		t.Fatalf("二次保存未替换槽位: version=%d %+v %v", version, slots, err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM cafe_bounty_slot WHERE level_key='level_001_lake'`, CafeBountySlotCount)

	removed, err := db.ResetCafeBountyWater(ctx, "level_001_lake")
	if err != nil || !removed {
		t.Fatalf("重置失败: %v %v", removed, err)
	}
	slots, version, err = db.GetCafeBountyWater(ctx, "level_001_lake")
	if err != nil || version != 0 || len(slots) != 0 {
		t.Fatalf("重置后仍有覆盖: %+v %d %v", slots, version, err)
	}
	if list, err := db.ListCafeBountyWaters(ctx); err != nil || len(list) != 0 {
		t.Fatalf("重置后仍列出覆盖: %+v %v", list, err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM cafe_bounty_slot`, 0)

	// 关键回归：恢复内置后再保存必须沿用单调版本，不能从 1 重来，
	// 否则同一时间窗会命中上一轮 version=1 的旧订单行。
	version, changed, err = db.SaveCafeBountyWater(ctx, "level_001_lake", cafeBountyTestSlots(3000), "admin")
	if err != nil || version != 3 || !changed {
		t.Fatalf("重置后再保存版本未单调: version=%d changed=%t err=%v", version, changed, err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM cafe_bounty_water`, 1)
	if removed, err := db.ResetCafeBountyWater(ctx, "level_001_lake"); err != nil || !removed {
		t.Fatalf("二次重置应返回 true: %v %v", removed, err)
	}
	if removed, err := db.ResetCafeBountyWater(ctx, "level_001_lake"); err != nil || removed {
		t.Fatalf("已停用后再重置应返回 false: %v %v", removed, err)
	}
}

func TestCafeBountyRefreshBumpsVersionAndSeq(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := context.Background()
	if _, _, err := db.SaveCafeBountyWater(ctx, "level_001_lake", cafeBountyTestSlots(1000), "admin"); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Unix()
	version, seq, anchor, err := db.RefreshCafeBountyWater(ctx, "level_001_lake", "admin")
	if err != nil || version != 2 || seq != 1 || anchor < before || anchor > time.Now().Unix() {
		t.Fatalf("立即刷单失败: version=%d seq=%d anchor=%d err=%v", version, seq, anchor, err)
	}
	// 同一秒再刷一次：序号递增、锚点不推到未来，生成侧只接受不晚于当前时刻的锚点。
	version, seq, anchor2, err := db.RefreshCafeBountyWater(ctx, "level_001_lake", "admin")
	if err != nil || version != 3 || seq != 2 || anchor2 > time.Now().Unix() {
		t.Fatalf("同秒刷单把锚点推到未来或序号未递增: version=%d seq=%d anchor=%d err=%v", version, seq, anchor2, err)
	}

	// 内置水域没有覆盖行，刷单只递增序号与锚点，版本保持 0。
	version, seq, anchor, err = db.RefreshCafeBountyWater(ctx, "level_999_missing", "admin")
	if err != nil || version != 0 || seq != 1 || anchor <= 0 {
		t.Fatalf("内置水域刷单失败: version=%d seq=%d anchor=%d err=%v", version, seq, anchor, err)
	}
	st, err := db.GetCafeBountyState(ctx, "level_999_missing")
	if err != nil || st.Active || st.RefreshedAt != anchor || st.RefreshSeq != seq || len(st.Slots) != 0 {
		t.Fatalf("内置水域状态错误: %+v %v", st, err)
	}
	if at, gotSeq, err := db.GetCafeBountyAnchor(ctx, "level_999_missing"); err != nil || at != anchor || gotSeq != seq {
		t.Fatalf("锚点读取不一致: at=%d seq=%d err=%v", at, gotSeq, err)
	}

	// 重置只清锚点与槽位，保留刷单序号；否则「刷单 → 恢复内置 → 再刷单」
	// 会让 refresh_seq 回到 1，重新生成同版本、同 batch 的订单键。
	if _, err := db.ResetCafeBountyWater(ctx, "level_999_missing"); err != nil {
		t.Fatal(err)
	}
	if at, keptSeq, err := db.GetCafeBountyAnchor(ctx, "level_999_missing"); err != nil || at != 0 || keptSeq != seq {
		t.Fatalf("重置后锚点应清零但序号保留: at=%d seq=%d want=%d err=%v", at, keptSeq, seq, err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM cafe_bounty_refresh`, 2)
	// 重置后再刷单：序号继续递增，版本仍为 0（无覆盖）。
	version, seq, anchor, err = db.RefreshCafeBountyWater(ctx, "level_999_missing", "admin")
	if err != nil || version != 0 || seq != 2 || anchor <= 0 {
		t.Fatalf("重置后再刷单序号回退: version=%d seq=%d anchor=%d err=%v", version, seq, anchor, err)
	}
	if _, err := db.ResetCafeBountyWater(ctx, "level_001_lake"); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM cafe_bounty_refresh`, 2)
	// 覆盖水域同样保留序号：再刷一次从 3 继续。
	if version, seq, _, err := db.RefreshCafeBountyWater(ctx, "level_001_lake", "admin"); err != nil || version != 0 || seq != 3 {
		t.Fatalf("覆盖水域重置后序号回退: version=%d seq=%d err=%v", version, seq, err)
	}
}

func TestCafeBountySaveRejectsInvalidSlots(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := context.Background()
	base := cafeBountyTestSlots(1000)
	tests := map[string][]CafeBountySlot{
		"槽位不足": func() []CafeBountySlot { return base[:9] }(),
		"重复槽位": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[1].Slot = 0
			return rows
		}(),
		"空鱼种": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[2].Species = " "
			return rows
		}(),
		"条数为零": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[3].Quantity = 0
			return rows
		}(),
		"周期过短": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[4].PeriodSeconds = 59
			return rows
		}(),
		"悬赏为零": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[5].RewardCents = 0
			return rows
		}(),
		"重量超上限": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[6].MinWeightG = CafeBountyMaxWeightG + 1
			return rows
		}(),
		"悬赏超上限": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[7].RewardCents = CafeBountyMaxRewardCents + 1
			return rows
		}(),
		"条数超上限": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[8].Quantity = CafeBountyMaxQuantity + 1
			return rows
		}(),
		"周期超上限": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[9].PeriodSeconds = CafeBountyMaxPeriodSeconds + 1
			return rows
		}(),
		"鱼种过长": func() []CafeBountySlot {
			rows := cafeBountyTestSlots(1000)
			rows[2].Species = strings.Repeat("a", 65)
			return rows
		}(),
	}
	for name, slots := range tests {
		if _, _, err := db.SaveCafeBountyWater(ctx, "level_001_lake", slots, "admin"); !errors.Is(err, ErrCafeBountyInvalid) {
			t.Fatalf("%s: 期望 ErrCafeBountyInvalid，实得 %v", name, err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM cafe_bounty_water`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM cafe_bounty_slot`, 0)
}

func TestCafeWatersAndRoster(t *testing.T) {
	db := openIntegrityTestDB(t)
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO loc_alias(alias,loc) VALUES('level_900_test','测试湖'),('subloc_900','测试湖支流')`,
		`INSERT INTO loc_wiki_fish(loc,fish_key,fish_zh) VALUES('测试湖','bream','欧鳊'),('测试湖','roach','拟鲤'),('测试湖','n.pike','北方狗鱼')`,
		`INSERT INTO loc_fish(loc,fish_key,name_zh,catches) VALUES('测试湖','bream','欧鳊',20),('测试湖','roach','拟鲤',10)`,
		`INSERT INTO species_weight(fish_key,min_g,max_g) VALUES('bream',200,5000),('roach',30,1500)`,
	} {
		if _, err := db.SQL.Exec(q); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	waters, err := db.CafeWaters(ctx)
	if err != nil || len(waters) != 1 || waters[0].Level != "level_900_test" || waters[0].Name != "测试湖" {
		t.Fatalf("水域列表错误: %+v %v", waters, err)
	}
	roster, err := db.CafeRoster(ctx, "level_900_test")
	if err != nil || len(roster) != 3 {
		t.Fatalf("名册错误: %+v %v", roster, err)
	}
	if roster[0].FishKey != "bream" || roster[0].NameZh != "欧鳊" || roster[0].MaxG != 5000 || roster[2].MinG != 30 {
		t.Fatalf("名册内容错误: %+v", roster)
	}
	// loc_fish 没有该鱼种时回退 loc_wiki_fish.fish_zh，不能退化成原始 key。
	if roster[1].FishKey != "n.pike" || roster[1].NameZh != "北方狗鱼" {
		t.Fatalf("鱼种中文名未回退 fish_zh: %+v", roster[1])
	}
}
