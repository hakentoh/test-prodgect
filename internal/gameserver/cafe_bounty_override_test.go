package gameserver

import (
	"context"
	"reflect"
	"testing"
	"time"

	"rf4server/internal/store"
)

// 后台覆盖：10 个槽位的条件原样进入订单模板，版本号带偏移；重置后回退内置报价。
func TestCafeBountyOverrideDrivesTemplates(t *testing.T) {
	t.Parallel()
	srv, db := newEconomyTxTestServer(t)
	importFishStaticForProbe(t, db)
	ctx := context.Background()
	const level = "level_001_lake"
	roster, err := db.CafeRoster(ctx, level)
	if err != nil || len(roster) < 2 {
		t.Fatalf("水域名册不可用: %d %v", len(roster), err)
	}
	slots := make([]store.CafeBountySlot, 0, store.CafeBountySlotCount)
	for i := 0; i < store.CafeBountySlotCount; i++ {
		slots = append(slots, store.CafeBountySlot{
			Slot:          i,
			Species:       roster[i%len(roster)].FishKey,
			MinWeightG:    int64(111 + i),
			Quantity:      int64(1 + i%3),
			RewardCents:   int64(900 + i),
			PeriodSeconds: int64(3600 + 60*i),
		})
	}
	version, changed, err := db.SaveCafeBountyWater(ctx, level, slots, "tester")
	if err != nil || version != 1 || !changed {
		t.Fatalf("保存覆盖失败: version=%d changed=%t err=%v", version, changed, err)
	}

	now := int64(1700000000)
	got, err := srv.cafeTemplates(ctx, level, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != store.CafeBountySlotCount {
		t.Fatalf("订单数错误: %d", len(got))
	}
	for i, o := range got {
		want := slots[i]
		if o.Species != want.Species || o.MinWeightG != want.MinWeightG || o.Quantity != want.Quantity ||
			o.RewardCents != want.RewardCents || o.PeriodSeconds != want.PeriodSeconds {
			t.Fatalf("槽位 %d 未按配置生成: %+v want %+v", i, o, want)
		}
		if o.PhaseSeconds < 0 || o.PhaseSeconds >= o.PeriodSeconds {
			t.Fatalf("槽位 %d 相位非法: %d/%d", i, o.PhaseSeconds, o.PeriodSeconds)
		}
		if o.OfferSize < 1 || o.OfferSize > 4 {
			t.Fatalf("槽位 %d 档位非法: %d", i, o.OfferSize)
		}
		if o.PricingVersion != cafeBountyPricingBase+version {
			t.Fatalf("槽位 %d 版本号错误: %d", i, o.PricingVersion)
		}
	}
	again, err := srv.cafeTemplates(ctx, level, now)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatalf("同一时刻生成不稳定: %v", err)
	}

	// 全局周期缩放只作用于内置报价；后台配置的周期必须原样生效。
	if _, err := db.SQL.Exec(`INSERT OR REPLACE INTO tunables(key,value) VALUES('cafe_order_time_scale','0.5')`); err != nil {
		t.Fatal(err)
	}
	scaled, err := srv.cafeTemplates(ctx, level, now)
	if err != nil || !reflect.DeepEqual(got, scaled) {
		t.Fatalf("后台配置被 time_scale 缩放: %v", err)
	}

	// 立即刷单：版本递增，相位钉到锚点，当前一轮从锚点重新计时。
	version2, seq, refreshedAt, err := db.RefreshCafeBountyWater(ctx, level, "tester")
	if err != nil || version2 != version+1 || seq != 1 {
		t.Fatalf("立即刷单失败: version=%d seq=%d err=%v", version2, seq, err)
	}
	refreshed, err := srv.cafeTemplates(ctx, level, refreshedAt+1)
	if err != nil || len(refreshed) != store.CafeBountySlotCount {
		t.Fatalf("刷单后生成失败: %d %v", len(refreshed), err)
	}
	for i, o := range refreshed {
		if o.PricingVersion != cafeBountyPricingBase+version2 {
			t.Fatalf("槽位 %d 刷单后版本未递增: %d", i, o.PricingVersion)
		}
		if want := refreshedAt % o.PeriodSeconds; o.PhaseSeconds != want {
			t.Fatalf("槽位 %d 相位未锚定: got=%d want=%d", i, o.PhaseSeconds, want)
		}
	}
	refreshedOrders, err := db.GetCafeOrders(ctx, 2, "cafe1", level, refreshedAt+1, 3600, refreshed)
	if err != nil {
		t.Fatal(err)
	}
	for i, order := range refreshedOrders {
		if order.ExpiresAt != refreshedAt+refreshed[i].PeriodSeconds {
			t.Fatalf("槽位 %d 未从刷单时刻重新计时: expires=%d want=%d", i, order.ExpiresAt, refreshedAt+refreshed[i].PeriodSeconds)
		}
	}

	orders, err := db.GetCafeOrders(ctx, 1, "cafe1", level, now, 3600, got)
	if err != nil {
		t.Fatal(err)
	}
	for i, order := range orders {
		if order.RewardCents != slots[i].RewardCents || order.Species != slots[i].Species || order.MinWeightG != slots[i].MinWeightG {
			t.Fatalf("落库订单与配置不一致: %+v", order)
		}
	}

	if _, err := db.ResetCafeBountyWater(ctx, level); err != nil {
		t.Fatal(err)
	}
	fallback, err := srv.cafeTemplates(ctx, level, now)
	if err != nil || len(fallback) != 10 {
		t.Fatalf("重置后未回退内置报价: %d %v", len(fallback), err)
	}
	if fallback[0].PricingVersion != cafeRewards.Version {
		t.Fatalf("重置后版本号仍为覆盖: %d", fallback[0].PricingVersion)
	}
	for _, o := range fallback {
		if o.PricingVersion != cafeRewards.Version {
			t.Fatalf("内置订单混入覆盖版本: %+v", o)
		}
	}

	// 内置水域也要能立即刷单：序号换版本、相位钉到锚点，订单行与题目一起换新。
	before, err := db.GetCafeOrders(ctx, 3, "cafe1", level, now, 3600, fallback)
	if err != nil {
		t.Fatal(err)
	}
	builtinVersion, builtinSeq, anchor, err := db.RefreshCafeBountyWater(ctx, level, "tester")
	// 前面覆盖路径刷过 1 次，重置后序号保留，所以内置刷单从 2 继续。
	if err != nil || builtinVersion != 0 || builtinSeq != 2 || anchor <= 0 {
		t.Fatalf("内置水域刷单失败: version=%d seq=%d anchor=%d err=%v", builtinVersion, builtinSeq, anchor, err)
	}
	anchored, err := srv.cafeTemplates(ctx, level, anchor+1)
	if err != nil || len(anchored) != 10 {
		t.Fatalf("内置刷单后生成失败: %d %v", len(anchored), err)
	}
	differed := 0
	for i, o := range anchored {
		if o.PricingVersion != cafeBountyBuiltinRefreshBase+builtinSeq {
			t.Fatalf("槽位 %d 内置刷单版本未换到独立区间: %d", i, o.PricingVersion)
		}
		if want := anchor % o.PeriodSeconds; o.PhaseSeconds != want {
			t.Fatalf("槽位 %d 内置相位未锚定: got=%d want=%d", i, o.PhaseSeconds, want)
		}
		if o.Species != fallback[i].Species || o.RewardCents != fallback[i].RewardCents {
			differed++
		}
	}
	if differed == 0 {
		t.Fatal("内置刷单只换订单行、没有换题目：随机种子必须混入刷新序号")
	}
	after, err := db.GetCafeOrders(ctx, 3, "cafe1", level, anchor+1, 3600, anchored)
	if err != nil {
		t.Fatal(err)
	}
	for i, order := range after {
		if order.ID == before[i].ID {
			t.Fatalf("槽位 %d 刷单后仍命中旧订单行: %s", i, order.ID)
		}
		if order.ExpiresAt != anchored[i].PhaseSeconds+((anchor+1)-anchored[i].PhaseSeconds)/anchored[i].PeriodSeconds*anchored[i].PeriodSeconds+anchored[i].PeriodSeconds {
			t.Fatalf("槽位 %d 未从锚点重新计时: expires=%d", i, order.ExpiresAt)
		}
	}
	// 同一秒再刷一次：序号递增，即使锚点与相位相同也必须换一批订单行。
	_, seq2, anchor2, err := db.RefreshCafeBountyWater(ctx, level, "tester")
	if err != nil || seq2 != builtinSeq+1 || anchor2 > time.Now().Unix() {
		t.Fatalf("同秒刷单失败: seq=%d anchor=%d err=%v", seq2, anchor2, err)
	}
	again, err = srv.cafeTemplates(ctx, level, anchor2+1)
	if err != nil || len(again) != 10 {
		t.Fatalf("同秒再刷生成失败: %d %v", len(again), err)
	}
	if again[0].PricingVersion == anchored[0].PricingVersion {
		t.Fatalf("同秒再刷版本未递增: %d", again[0].PricingVersion)
	}
	// 固定同一个锚点、只改序号：题目也必须不同。同秒连点（锚点相同）时
	// 只靠 anchor 做种子会让鱼种/重量/奖励完全一样，序号必须真正参与种子。
	fixedA, err := CafeDefaultTemplates(ctx, db, level, anchor+1, 1, anchor, 1)
	if err != nil {
		t.Fatal(err)
	}
	fixedB, err := CafeDefaultTemplates(ctx, db, level, anchor+1, 1, anchor, 2)
	if err != nil {
		t.Fatal(err)
	}
	topicDiff := 0
	for i := range fixedA {
		if fixedA[i].Species != fixedB[i].Species || fixedA[i].MinWeightG != fixedB[i].MinWeightG ||
			fixedA[i].RewardCents != fixedB[i].RewardCents || fixedA[i].Quantity != fixedB[i].Quantity {
			topicDiff++
		}
	}
	if topicDiff == 0 {
		t.Fatal("同一锚点不同序号题目完全相同：随机种子必须混入 refresh_seq")
	}
	// 刷单 → 恢复内置 → 再刷单：序号不回退，不能复用上一轮的订单行。
	if _, err := db.ResetCafeBountyWater(ctx, level); err != nil {
		t.Fatal(err)
	}
	_, seqAfterReset, anchorAfterReset, err := db.RefreshCafeBountyWater(ctx, level, "tester")
	if err != nil || seqAfterReset != seq2+1 || anchorAfterReset > time.Now().Unix() {
		t.Fatalf("重置后再刷单序号回退: seq=%d anchor=%d err=%v", seqAfterReset, anchorAfterReset, err)
	}
	reopened, err := srv.cafeTemplates(ctx, level, anchorAfterReset+1)
	if err != nil || len(reopened) != 10 {
		t.Fatalf("重置后再刷生成失败: %d %v", len(reopened), err)
	}
	reopenedOrders, err := db.GetCafeOrders(ctx, 3, "cafe1", level, anchorAfterReset+1, 3600, reopened)
	if err != nil {
		t.Fatal(err)
	}
	for i, order := range reopenedOrders {
		if order.ID == after[i].ID {
			t.Fatalf("槽位 %d 重置后再刷单复用了旧订单行: %s", i, order.ID)
		}
	}
	if _, err := db.ResetCafeBountyWater(ctx, level); err != nil {
		t.Fatal(err)
	}
	restored, err := srv.cafeTemplates(ctx, level, now)
	if err != nil || !reflect.DeepEqual(restored, fallback) {
		t.Fatalf("重置锚点后未回到确定性相位: %v", err)
	}
}
