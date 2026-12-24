package gameserver

import "testing"

func TestPVABatchUsesSelectedMaterials(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	for i, tc := range []struct {
		name, size              string
		request                 uint64
		dry, mesh, extraMesh    int64
		want, dryLeft, meshLeft int64
	}{
		{"干混合有余料", "l", 1, 14, 60, 0, 2, 4, 59},
		{"干混合不够一根", "l", 1, 4, 60, 0, 0, 4, 60},
		{"余料制作48根", "s", 1, 48, 50, 0, 48, 0, 49},
		{"一米网做整批", "m", 1, 60, 1, 0, 30, 0, 0},
		{"临时网袋编号只扣一米", "m", 0, 60, 7, 8, 30, 0, 14},
		{"指定三根", "s", 3, 60, 60, 0, 3, 57, 59},
		{"指定三根只需一米网", "s", 3, 60, 1, 0, 3, 57, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uid := int64(1050100 + i)
			if _, err := db.EnsureProfile(ctx, uid); err != nil {
				t.Fatal(err)
			}
			other := feedTestSeed(t, s, uid, "feed_dry", 60, []string{"mix_combi"})
			dry := feedTestSeed(t, s, uid, "feed_dry", tc.dry, []string{"mix_groundpeas"})
			mesh := feedTestSeed(t, s, uid, "hvz_pva_material", tc.mesh, nil)
			meshGUID := mesh.GUID
			if tc.extraMesh > 0 {
				feedTestSeed(t, s, uid, "hvz_pva_material", tc.extraMesh, nil)
				meshGUID = NewItemGUID()
			}
			slots := []craftSlot{
				{ItemID: "craft_feed_pva_material", GUID: meshGUID, Species: "hvz_pva_material"},
				{ItemID: "craft_mat_feed_dry", GUID: dry.GUID},
			}
			if ok := craftOKSlots(t, s, uid, "craft_feed_pva_"+tc.size, slots, tc.request); ok != (tc.want > 0) {
				t.Fatalf("制作成功=%v，预期产出 %d 根", ok, tc.want)
			}
			if row, err := db.GetItemByGUID(ctx, other.GUID); err != nil || row == nil || row.Qty != 60 {
				t.Fatalf("未选择的干混合被扣除: %+v %v", row, err)
			}
			for id, want := range map[string]int64{
				"pva_stick_" + tc.size: tc.want,
				"feed_dry":             60 + tc.dryLeft,
				"hvz_pva_material":     tc.meshLeft,
			} {
				if got := countOfItem(t, s, ctx, uid, id); got != want {
					t.Errorf("%s 库存 %d，预期 %d", id, got, want)
				}
			}
		})
	}
}

func TestPVABatchGrantFailureRollsBack(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	const uid = 1050110
	if _, err := db.EnsureProfile(ctx, uid); err != nil {
		t.Fatal(err)
	}
	dry := feedTestSeed(t, s, uid, "feed_dry", 60, []string{"mix_combi"})
	mesh := feedTestSeed(t, s, uid, "hvz_pva_material", 12, nil)
	if _, err := db.SQL.ExecContext(ctx, `CREATE TRIGGER fail_pva_batch BEFORE INSERT ON item
		WHEN NEW.item_id='pva_stick_l' BEGIN SELECT RAISE(ABORT,'PVA grant failed'); END`); err != nil {
		t.Fatal(err)
	}
	if craftOKSlots(t, s, uid, "craft_feed_pva_l", []craftSlot{
		{ItemID: "craft_mat_feed_dry", GUID: dry.GUID},
		{ItemID: "craft_feed_pva_material", GUID: mesh.GUID},
	}, 1) {
		t.Fatal("入库失败却返回制作成功")
	}
	for id, want := range map[string]int64{"feed_dry": 60, "hvz_pva_material": 12, "pva_stick_l": 0} {
		if got := countOfItem(t, s, ctx, uid, id); got != want {
			t.Errorf("入库失败后 %s 库存 %d，预期 %d", id, got, want)
		}
	}
}

func TestPVAMaterialSlots(t *testing.T) {
	db := openRecipeTestDB(t)
	s := newSkillsCraftServer(t, db)
	ctx := t.Context()
	for i, tc := range []struct {
		size    string
		dryEach int64
	}{{"s", 1}, {"m", 2}, {"l", 5}} {
		t.Run(tc.size, func(t *testing.T) {
			uid := int64(1050010 + i)
			if _, err := db.EnsureProfile(ctx, uid); err != nil {
				t.Fatal(err)
			}
			recipe := "craft_feed_pva_" + tc.size
			dry := feedTestSeed(t, s, uid, "feed_dry", 60, []string{"mix_groundpeas"})
			net := feedTestSeed(t, s, uid, "hvz_pva_material", 60, nil)
			thread := feedTestSeed(t, s, uid, "hvz_pva_string", 60, nil)
			stock := func() [4]int64 {
				return [4]int64{
					countOfItem(t, s, ctx, uid, "feed_dry"),
					countOfItem(t, s, ctx, uid, "hvz_pva_material"),
					countOfItem(t, s, ctx, uid, "hvz_pva_string"),
					countOfItem(t, s, ctx, uid, "pva_stick_"+tc.size),
				}
			}
			mix := craftSlot{ItemID: "craft_mat_feed_dry", GUID: dry.GUID}
			mesh := craftSlot{ItemID: "craft_feed_pva_material", GUID: net.GUID}
			for _, bad := range []struct {
				name  string
				slots []craftSlot
			}{
				{"缺干混合", []craftSlot{mesh}},
				{"缺网袋", []craftSlot{mix}},
				{"重复干混合", []craftSlot{mix, mesh, mix}},
				{"两个干混合槽", []craftSlot{mix, mix}},
				{"重复网袋", []craftSlot{mesh, mix, mesh}},
				{"未知网袋槽", []craftSlot{mix, {ItemID: "other", GUID: net.GUID}}},
				{"交换槽位", []craftSlot{{ItemID: mix.ItemID, GUID: net.GUID}, {ItemID: mesh.ItemID, GUID: dry.GUID}}},
				{"网袋错放在干混合槽", []craftSlot{{ItemID: mix.ItemID, GUID: net.GUID}, mesh}},
				{"同类水溶线不能代替网袋", []craftSlot{mix, {ItemID: mesh.ItemID, GUID: thread.GUID}}},
			} {
				t.Run(bad.name, func(t *testing.T) {
					before := stock()
					ok := craftOKSlots(t, s, uid, recipe, bad.slots, 1)
					if after := stock(); ok || after != before {
						t.Errorf("材料不符应整体拒绝，成功=%v，干混合、网袋、水溶线、棒子库存 %v → %v", ok, before, after)
					}
				})
			}
			// 临时网袋 GUID 没有关联库存实例，仍可按静态配方找到同款网袋。
			mesh.GUID = "00112233445566778899aabbccddeeff"
			mesh.Species = "hvz_pva_material"
			before := stock()
			if !craftOKSlots(t, s, uid, recipe, []craftSlot{mesh, mix}, 2) {
				t.Fatal("调换材料顺序并指定临时网袋 GUID 应可制作")
			}
			after := stock()
			if before[0]-after[0] != 2*tc.dryEach || before[1]-after[1] != 1 || before[2] != after[2] || after[3] <= before[3] {
				t.Errorf("调换材料顺序后耗料或产出不符，库存 %v → %v", before, after)
			}
		})
	}
}
