package gameserver

import (
	"context"
	"testing"
)

// 回归（issue #573）：磨损落库必须同时写字段树并推进版本戳 adhajflcpcd。
// 线上 14/4 磨损走 catch_settlement.prepareCatchWear，本文件覆盖线上钓获磨损
// 与前导受力磨损落库后的版本戳推进。
//
// 客户端处理 4/22 时按物品标识找到现有配置，只有配置版本更高才替换
// （docs/analysis-client-fight-equipment-evidence-2026-12-05.md §4）；
// 搏鱼各件阈值读的就是配置里的强度（docs/analysis-fish-fight-physics-pull-line-2026-11-07.md §3.1）。
// 只更新 item.durability 列时版本戳不动，客户端跳过配置替换、继续用未磨损的旧强度，
// 最弱环判错件：主线 12.5kg 磨 12.8%（应剩 10.9kg）反而强于 12.151kg 的竿，结果断竿。

// pushedVersionStamp 读取该物品本次下发给客户端的树里的版本戳。
func pushedVersionStamp(t *testing.T, srv *Server, guid string) uint64 {
	t.Helper()
	row, err := srv.DB.GetItemByGUID(context.Background(), guid)
	if err != nil || row == nil {
		t.Fatalf("读取物品 %s 失败: %v", shortGUID(guid), err)
	}
	tree, err := srv.ItemToTree(context.Background(), row)
	if err != nil || tree == nil {
		t.Fatalf("构建物品树 %s 失败: %v", shortGUID(guid), err)
	}
	idx := fieldIdxByCS(tree.Class, csCreated)
	if idx < 0 || idx >= tree.FieldCount() {
		t.Fatalf("类 %s 没有版本戳字段 %s", tree.Class, csCreated)
	}
	return u64Of(tree.Fields[idx].Num)
}

// pushedStrength 读取该物品本次下发给客户端的强度（nlmnpekipjc，公斤）。
func pushedStrength(t *testing.T, srv *Server, guid string) float64 {
	t.Helper()
	row, err := srv.DB.GetItemByGUID(context.Background(), guid)
	if err != nil || row == nil {
		t.Fatalf("读取物品 %s 失败: %v", shortGUID(guid), err)
	}
	tree, err := srv.ItemToTree(context.Background(), row)
	if err != nil || tree == nil {
		t.Fatalf("构建物品树 %s 失败: %v", shortGUID(guid), err)
	}
	strength, ok := wireFloatAt(tree, csStrength)
	if !ok {
		t.Fatalf("物品 %s 树里没有强度字段", shortGUID(guid))
	}
	return strength
}

func mountRigForWearTest(t *testing.T, srv *Server, uid int64, itemIDs ...string) (rodGUID string, mounted []string) {
	t.Helper()
	ctx := context.Background()
	sess := newProbeSess(srv)
	rod, err := srv.CreateItem(ctx, uid, "tele_10180_4", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, itemID := range itemIDs {
		item, err := srv.CreateItem(ctx, uid, itemID, "backpack", 1)
		if err != nil {
			t.Fatal(err)
		}
		mountGearForTest(t, srv, sess, rod.GUID, item.GUID)
		mounted = append(mounted, item.GUID)
	}
	return rod.GUID, mounted
}

// TestCatchWearBumpsItemVersionStamp 钉住线上 14/4 钓获磨损写入：耐久下降必须推进版本戳。
func TestCatchWearBumpsItemVersionStamp(t *testing.T) {
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rodGUID, mounted := mountRigForWearTest(t, srv, uid, "bob_25001")
	floatGUID := mounted[0]
	state := srv.stateFor(uid)
	state.mu.Lock()
	state.GearGuid = rodGUID
	state.mu.Unlock()

	before := pushedVersionStamp(t, srv, floatGUID)
	row, err := srv.DB.GetItemByGUID(ctx, floatGUID)
	if err != nil || row == nil {
		t.Fatal(err)
	}
	beforeDurability := row.Durability

	fish := &RolledFish{FishGUID: newFishGUID(), Species: "perch", Grade: 1, WeightG: 642, LengthM: 0.2}
	if _, err := srv.settleCatchOnce(ctx, uid, fish, 1); err != nil {
		t.Fatalf("线上 14/4 结算失败: %v", err)
	}

	row, err = srv.DB.GetItemByGUID(ctx, floatGUID)
	if err != nil || row == nil {
		t.Fatal(err)
	}
	if row.Durability >= beforeDurability {
		t.Fatalf("钓获磨损应降低耐久: %.6f -> %.6f", beforeDurability, row.Durability)
	}
	if after := pushedVersionStamp(t, srv, floatGUID); after <= before {
		t.Fatalf("磨损后版本戳必须推进，客户端才会替换配置: %d -> %d", before, after)
	}
}

// TestLeaderStressWearBumpsItemVersionStamp 钉住搏鱼受力磨损：前导耐久下降同样要推进版本戳。
func TestLeaderStressWearBumpsItemVersionStamp(t *testing.T) {
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rodGUID, mounted := mountRigForWearTest(t, srv, uid, "br_leader_40077")
	leaderGUID := mounted[0]

	before := pushedVersionStamp(t, srv, leaderGUID)
	row, err := srv.DB.GetItemByGUID(ctx, leaderGUID)
	if err != nil || row == nil {
		t.Fatal(err)
	}
	beforeDurability := row.Durability

	w := &fightReelWear{rodGUID: rodGUID}
	srv.applyLeaderStressWear(ctx, uid, w, 600)

	row, err = srv.DB.GetItemByGUID(ctx, leaderGUID)
	if err != nil || row == nil {
		t.Fatal(err)
	}
	if row.Durability >= beforeDurability {
		t.Fatalf("前导受力磨损应降低耐久: %.6f -> %.6f", beforeDurability, row.Durability)
	}
	if after := pushedVersionStamp(t, srv, leaderGUID); after <= before {
		t.Fatalf("磨损后版本戳必须推进，客户端才会替换配置: %d -> %d", before, after)
	}
}

// TestWornLinePushesBelowRodStrength 钉住 #573 的承力口径：磨过的主线必须比竿弱，
// 下发强度按 def × 耐久折算（12.5kg 磨 12.8% → 10.9kg < 12.151kg 的竿）。
func TestWornLinePushesBelowRodStrength(t *testing.T) {
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rod, err := srv.CreateItem(ctx, uid, "spin_10121_SM70L_ny26", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	line, err := srv.CreateItem(ctx, uid, "braid_15078", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.persistItemDurability(ctx, line, 1-0.128); err != nil {
		t.Fatal(err)
	}

	rodKg := pushedStrength(t, srv, rod.GUID)
	lineKg := pushedStrength(t, srv, line.GUID)
	if lineKg >= rodKg {
		t.Fatalf("磨过的主线必须弱于竿: line=%.3fkg rod=%.3fkg", lineKg, rodKg)
	}
	if lineKg < 10.8 || lineKg > 11.0 {
		t.Fatalf("主线 12.5kg 磨 12.8%% 应下发约 10.9kg，实得 %.3fkg", lineKg)
	}
}
