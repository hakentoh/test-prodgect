package gameserver

import (
	"math"
	"testing"
)

// 炸轮门槛（17/9 轮侧候选）与锁轮承力（`spec.ReelDragKg`）是两个物理量，
// 关系按轮型分三类，这三条用例分别钉住：
//   1. 普通收录轮型：两者相等（都是 root_spec × 轴承耐久）。
//   2. 电轮（elcon_*）：锁轮承力再叠电机容量与 `electric_locked_multiplier`，
//      炸轮门槛不叠——电轮在锁轮态被泄力钳住，不从 17/9 走炸轮路径。
//   3. 未收录轮型：炸轮按定义额定泄力折算，摩擦片磨穿时锁轮承力归零而门槛不归零。

// TestReelBreakStrengthMatchesLockedDragOnListedReels 非电轮收录轮型：两者必须相等。
// 分叉会让轴承磨到一半时，断件候选按一半判、派鱼上限却仍按满值放行。
func TestReelBreakStrengthMatchesLockedDragOnListedReels(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	for _, itemID := range []string{"spin_6043", "spin_5274", "bclp_5004"} {
		reel, err := srv.CreateItem(ctx, reviewWearUID, itemID, "backpack", 1)
		if err != nil {
			t.Fatalf("%s: %v", itemID, err)
		}
		fields, err := FieldsFromJSON(reel.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		bearing, _, _, ok := srv.selectedReelPart(ctx, fields, reelPartCatBearing)
		if !ok || !setReelChildDurability(bearing, 0.5) {
			t.Fatalf("%s: 设置轴承耐久失败", itemID)
		}
		fj, err := FieldsToJSON(fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.UpdateItemFields(ctx, reel.GUID, fj, reel.Qty, reel.Durability, reel.Workmanship, reel.RigGUID); err != nil {
			t.Fatal(err)
		}
		row := reloadReel(t, db, reel.GUID)
		rowFields, err := FieldsFromJSON(row.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		brk, ok := srv.reelBreakStrength(ctx, row, rowFields)
		if !ok {
			t.Fatalf("%s: 炸轮门槛不可用", itemID)
		}
		locked := srv.reelLockedDragFromRow(ctx, row)
		if math.Abs(brk-locked) > 1e-6 {
			t.Fatalf("%s: 炸轮门槛 %v 与锁轮承力 %v 分叉", itemID, brk, locked)
		}
	}
}

// TestReelBreakStrengthIgnoresMotorOnElectricReels 电轮：炸轮门槛 = root_spec × 轴承耐久，
// 锁轮承力另叠电机口径，两者相差电机倍率。这不是 bug——电轮锁轮态被泄力钳在锁轮承力，
// 张力到不了 root_spec，所以电轮在锁轮态不会从 17/9 走炸轮。
func TestReelBreakStrengthIgnoresMotorOnElectricReels(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	// elcon_5968/5969 是规格表收录的电轮（tier=exact，root_spec 378/411）。
	for _, itemID := range []string{"elcon_5968", "elcon_5969", "elcon_6003"} {
		reel, err := srv.CreateItem(ctx, reviewWearUID, itemID, "backpack", 1)
		if err != nil {
			t.Fatalf("%s: %v", itemID, err)
		}
		root, listed := reelRootSpec(itemID)
		if !listed {
			t.Fatalf("%s 不在规格表，用例前提失效", itemID)
		}
		row := reloadReel(t, db, reel.GUID)
		rowFields, err := FieldsFromJSON(row.FieldsJSON)
		if err != nil {
			t.Fatal(err)
		}
		brk, ok := srv.reelBreakStrength(ctx, row, rowFields)
		if !ok {
			t.Fatalf("%s: 炸轮门槛不可用", itemID)
		}
		if math.Abs(brk-root) > 1e-4 {
			t.Fatalf("%s: 炸轮门槛=%v，期望按 root_spec=%v（不吃电机倍率）", itemID, brk, root)
		}
		locked := srv.reelLockedDragFromRow(ctx, row)
		if locked <= 0 {
			t.Fatalf("%s: 锁轮承力应>0，实得 %v", itemID, locked)
		}
		// 锁轮承力 = 倍率 × min(root_spec × 轴承, 电机容量)。电机容量低于机械承力时它被
		// 电机钳住，因此与炸轮门槛不相等；相等说明口径变回去了，文档需同步更新。
		if math.Abs(locked-brk) <= 1e-6 {
			t.Fatalf("%s: 电轮两者不应相等（炸轮 %v / 锁轮 %v），文档口径已变需同步更新", itemID, brk, locked)
		}
		// 该差值必须来自实测的电机口径，不是随手算歪：锁轮承力 / 倍率 应等于电机容量，
		// 且小于炸轮门槛——这正是「电轮锁轮态被电机钳住，张力到不了 root_spec」。
		if core := locked / srv.electricLockedMultiplier(); !(core < brk) {
			t.Fatalf("%s: 锁轮承力的底数 %v 应低于炸轮门槛 %v", itemID, core, brk)
		}
	}
}

// TestReelBreakStrengthSurvivesWornWasherOnUnlistedReel 未收录轮型：摩擦片磨穿后
// 锁轮承力归零（泄力失效），但炸轮门槛只按轴承耐久折算，不能一起归零——否则
// 磨穿摩擦片就让轮子永远炸不掉。
func TestReelBreakStrengthSurvivesWornWasherOnUnlistedReel(t *testing.T) {
	srv, db := newRigTestServer(t)
	ctx := t.Context()
	reel, err := srv.CreateItem(ctx, reviewWearUID, "old_spinreel", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	row := reloadReel(t, db, reel.GUID)
	if _, listed := reelRootSpec(row.ItemID); listed {
		t.Skipf("%s 已进入规格表，回退用例失效", row.ItemID)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	if worn, found := srv.degradeFrictionWasherFields(ctx, row, fields, 1); !worn || !found {
		t.Fatal("未能磨穿摩擦片")
	}
	if bearing, _, _, ok := srv.selectedReelPart(ctx, fields, reelPartCatBearing); ok {
		setReelChildDurability(bearing, 0.5)
	}
	row.FieldsJSON, err = FieldsToJSON(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateItemFields(ctx, row.GUID, row.FieldsJSON, row.Qty, row.Durability, row.Workmanship, row.RigGUID); err != nil {
		t.Fatal(err)
	}
	row = reloadReel(t, db, row.GUID)
	rowFields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	if got := srv.reelLockedDragFromRow(ctx, row); got > 1e-9 {
		t.Fatalf("摩擦片磨穿后锁轮承力应归零，实得 %v", got)
	}
	brk, ok := srv.reelBreakStrength(ctx, row, rowFields)
	if !ok || brk <= 0 {
		t.Fatalf("炸轮门槛不应随摩擦片磨穿归零: kg=%v ok=%v", brk, ok)
	}
}
