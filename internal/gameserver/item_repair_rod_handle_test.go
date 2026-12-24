package gameserver

import (
	"context"
	"math"
	"testing"
)

// TestMigrateLegacyRodHandleDurability 锁定存量手把节耐久归位。
//
// 旧物化把竿树 f1 抄成建竿那一刻的竿本体耐久；断竿门槛改按 f1 计算后，
// 这些陈旧值会把门槛永久压低。迁移必须把它归 1，且只执行一次——玩家之后
// 把手把节修到损坏，不能被重启复活。
func TestMigrateLegacyRodHandleDurability(t *testing.T) {
	t.Parallel()
	srv, db := newDetachTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)

	rod, err := srv.CreateItem(ctx, uid, "feeder_10126_FD390", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	handleIdx := fieldIdxByCS("cnolibojkao", "ofpkgghjmmf")
	if handleIdx < 0 {
		t.Fatal("竿树缺少手把节槽 ofpkgghjmmf")
	}
	readHandle := func() float64 {
		t.Helper()
		row, err := db.GetItemByGUID(ctx, rod.GUID)
		if err != nil || row == nil {
			t.Fatalf("读竿失败: %v", err)
		}
		fields, err := FieldsFromJSON(row.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		return reelChildDurability(fields[handleIdx].Val)
	}
	writeHandle := func(v float64) {
		t.Helper()
		row, err := db.GetItemByGUID(ctx, rod.GUID)
		if err != nil || row == nil {
			t.Fatalf("读竿失败: %v", err)
		}
		fields, err := FieldsFromJSON(row.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		if !setReelChildDurability(fields[handleIdx].Val, v) {
			t.Fatalf("写手把节耐久 %v 失败", v)
		}
		fj, err := FieldsToJSON(fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.UpdateItemFields(ctx, row.GUID, fj, row.Qty, row.Durability, row.Workmanship, row.RigGUID); err != nil {
			t.Fatal(err)
		}
	}

	// 模拟老档：f1 手把节带着建竿时的竿本体耐久（0.4），竿本体本身也是 0.4。
	row, err := db.GetItemByGUID(ctx, rod.GUID)
	if err != nil || row == nil {
		t.Fatalf("读竿失败: %v", err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !setReelChildDurability(fields[handleIdx].Val, 0.4) {
		t.Fatal("写手把节耐久失败")
	}
	fj, err := FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateItemFields(ctx, rod.GUID, fj, row.Qty, 0.4, row.Workmanship, row.RigGUID); err != nil {
		t.Fatal(err)
	}

	// 归位前：断竿门槛被陈旧值压低。
	spec := srv.loadGearSpec(ctx, srv.rigGearIDs(ctx, uid, rod.GUID))
	row, err = db.GetItemByGUID(ctx, rod.GUID)
	if err != nil || row == nil {
		t.Fatalf("读竿失败: %v", err)
	}
	def, err := srv.itemDefForRow(ctx, row)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := spec.RodPowerKg, rodPowerKg(def)*0.4; math.Abs(got-want) > 1e-5 {
		t.Fatalf("迁移前断竿强度=%v，期望按陈旧手把节折算为 %v", got, want)
	}

	if err := srv.RepairItemPhysics(ctx); err != nil {
		t.Fatalf("RepairItemPhysics: %v", err)
	}
	if got := readHandle(); math.Abs(got-1) > 1e-5 {
		t.Fatalf("迁移后手把节耐久=%v，期望归 1", got)
	}
	row, err = db.GetItemByGUID(ctx, rod.GUID)
	if err != nil || row == nil {
		t.Fatalf("读竿失败: %v", err)
	}
	fields, err = FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	if got := reelChildDurability(fields[0].Val); math.Abs(got-1) > 1e-5 {
		t.Fatalf("迁移不应改写竿坯耐久，实得 %v", got)
	}
	if math.Abs(row.Durability-0.4) > 1e-5 {
		t.Fatalf("迁移不应改写竿本体耐久，实得 %v，期望 0.4", row.Durability)
	}

	// 玩家随后把手把节磨损到 0.25：迁移已执行过，重启不能复活。
	writeHandle(0.25)
	if err := srv.RepairItemPhysics(ctx); err != nil {
		t.Fatalf("第二次 RepairItemPhysics: %v", err)
	}
	if got := readHandle(); math.Abs(got-0.25) > 1e-5 {
		t.Fatalf("迁移重复执行复活了手把节：%v", got)
	}
}
