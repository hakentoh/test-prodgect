package gameserver

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSandwichCatchUsesEligibleBait(t *testing.T) {
	s, db := seedBaitWeightTest(t)
	setBaitRuleSwitch(t, s, "1")
	_, err := db.SQL.Exec(`INSERT OR REPLACE INTO item_catalog(item_id,name_zh) VALUES('fly','苍蝇'),('worm_01','蚯蚓');
		INSERT INTO fish_bait_override(fish_zh,allow_json,deny_json) VALUES('常见拟鲤','["蚯蚓"]','["苍蝇"]');
		INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts)
		VALUES('rules-test','frog',0,0,'test',0),('rules-test','c.roach',1,1,'test',0)`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, ids := range [][]string{{"fly"}, {"worm_01"}, {"fly", "worm_01"}, {"worm_01", "fly"}} {
		t.Run(strings.Join(ids, "+"), func(t *testing.T) {
			rod, err := s.CreateItem(ctx, testUID, "tele_10180_4", "backpack", 1)
			if err != nil {
				t.Fatal(err)
			}
			if !s.rigSetType(ctx, testUID, rod.GUID, 1) {
				t.Fatal("手竿浮钓装配失败")
			}
			hook := mountHookForBaitTest(t, s, rod.GUID, 0)
			var mounted []string
			for i, id := range ids {
				_, guid := baitTestMount(t, s, rod.GUID, id, 5, 350+int64(i))
				mounted = append(mounted, guid)
			}
			c := fishRollContext{now: time.Unix(worldDayEpochUnix+1500, 0), biteRoll: func() float64 { return 0 }}
			f := s.rollFishForRig(ctx, testUID, rod.GUID, "level_900_rules", ids[0], neutralFishingSkillBonus(), c)
			if len(ids) == 1 && ids[0] == "fly" {
				if f != nil {
					t.Fatal("单挂禁饵不应出鱼")
				}
				return
			}
			if f == nil || f.Species != "c.roach" || f.BaitItem != "worm_01" {
				t.Fatalf("拟鲤只吃蚯蚓，判鱼结果 %+v", f)
			}
			f.QualBait = s.qualificationMountedBait(ctx, f)
			saved := rolledFishFromStore(rolledFishToStore(f))
			if saved.QualBait.ID != "worm_01" || len(saved.QualBait.Mounted) != len(ids) {
				t.Fatalf("资格任务快照错误 %+v", saved.QualBait)
			}
			if catchBaitItem(saved, ids[0]) != "worm_01" || saved.HookGUID != hook ||
				!saved.BaitsKnown || saved.BaitGUIDs != strings.Join(mounted, " ") {
				t.Fatalf("恢复后咬饵或扣饵快照错误 %+v", saved)
			}
			for range 2 {
				if _, err := s.settleCatchOnce(ctx, testUID, saved, 1); err != nil {
					t.Fatal(err)
				}
			}
			var count int
			var logged string
			if err := db.SQL.QueryRow("SELECT COUNT(*), MIN(bait) FROM catch_log WHERE catch_guid=?", f.FishGUID).Scan(&count, &logged); err != nil {
				t.Fatal(err)
			}
			if count != 1 || logged != "worm_01" {
				t.Fatalf("重放结算后渔获条数=%d 饵=%s", count, logged)
			}
		})
	}
}

func TestSandwichBaitScores(t *testing.T) {
	s, _ := seedBaitWeightTest(t)
	for _, ids := range [][]string{{"rule_other", "rule_worm"}, {"rule_worm", "rule_other"}} {
		c := fishRollContext{baits: ids, baitScores: make(map[string]baitScores)}
		weights := []float64{1}
		s.applyCompanionBaitWeights(t.Context(), c, ids[0], []string{"c.roach"}, weights, 1)
		scores := c.baitScores["c.roach"]
		if weights[0] != 8 || !reflect.DeepEqual(scores.ids, ids) {
			t.Fatalf("最高档应决定鱼种权重，两个饵都可咬：%v %+v", weights, scores)
		}
		for i, id := range ids {
			want := map[string]float64{"rule_other": 2, "rule_worm": 8}[id]
			if scores.weights[i] != want {
				t.Fatalf("%s 归属权重=%g，期望 %g", id, scores.weights[i], want)
			}
		}
	}
	// 精确食性模式通过整组检查后，两个合法饵都按自己的分数参与归属。
	setBaitRuleTunable(t, s, "bait_exact_only", "1")
	c := fishRollContext{baitScores: make(map[string]baitScores)}
	ids := []string{"rule_worm", "rule_neutral"}
	_, w := s.filterFishBaitSet("rules-test", ids, []string{"c.roach"}, []float64{1}, time.Unix(worldDayEpochUnix, 0), c)
	scores := c.baitScores["c.roach"]
	if !reflect.DeepEqual(scores.ids, ids) || len(w) != 1 ||
		w[0] != max(scores.weights[0], scores.weights[1])*baitPreferredMultiplier(2) {
		t.Fatalf("组合加成与归属权重不一致：%v %+v", w, scores)
	}
}

func TestCombinationBaitMountReplaceDetachAndRestore(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := context.Background()
	const uid = int64(1000001)
	rod, err := s.CreateItem(ctx, uid, "feeder_10126_FD390", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	mount := func(id string, index int64) string {
		t.Helper()
		item, err := s.CreateItem(ctx, uid, id, "backpack", 5)
		if err != nil {
			t.Fatal(err)
		}
		result := s.rigSetComponent(ctx, uid, rod.GUID, 27, item.GUID, index, rigSetOpts{ParentType: familyRod, EnforceCategory: true, SplitStack: true})
		if result.Rejected || result.MountedGUID == "" {
			t.Fatalf("mount %s rejected: %+v", id, result)
		}
		return result.MountedGUID
	}
	first := mount("worm_01", 350)
	second := mount("muckworm", 351)
	check := func(ids []string, ordinals []int64) {
		t.Helper()
		// 丢弃派生索引再恢复，验证实例、存档与投影使用同一饵位。
		if err := db.ReplaceRigComponents(ctx, rod.GUID, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.reconcileRigProjection(ctx, rod.GUID); err != nil {
			t.Fatal(err)
		}
		var gotIDs []string
		comps := s.storedRigComponents(ctx, rod.GUID)
		for _, key := range rigCompKeysOfCategory(comps, 27) {
			item, err := db.GetItemByGUID(ctx, comps[key].GUID)
			if err != nil || item == nil {
				t.Fatalf("mounted bait=%v err=%v", item, err)
			}
			gotIDs = append(gotIDs, item.ItemID)
		}
		if !reflect.DeepEqual(gotIDs, ids) {
			t.Fatalf("current baits=%v want=%v", gotIDs, ids)
		}
		rows, err := db.ListRigComponents(ctx, rod.GUID)
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, row := range rows {
			if row.Slot == 27 {
				got = append(got, row.Ordinal)
				if row.Extra != 350+row.Ordinal {
					t.Fatalf("bait index drifted: %+v", row)
				}
			}
		}
		if !reflect.DeepEqual(got, ordinals) {
			t.Fatalf("ordinals=%v want=%v", got, ordinals)
		}
	}
	check([]string{"worm_01", "muckworm"}, []int64{0, 1})
	// 普通换饵不能误替换副饵，也不能自动增加第三种饵。
	third := mount("fly", 0)
	check([]string{"fly", "muckworm"}, []int64{0, 1})
	if row, _ := db.GetItemByGUID(ctx, first); row != nil && row.RigGUID == rod.GUID {
		t.Fatal("old primary bait remained mounted")
	}
	if result := s.rigRemoveItemComponent(ctx, uid, rod.GUID, third); result == nil {
		t.Fatal("primary bait detach failed")
	}
	check([]string{"muckworm"}, []int64{1})
	mount("worm_01", 350)
	check([]string{"worm_01", "muckworm"}, []int64{0, 1})
	if result := s.rigRemoveItemComponent(ctx, uid, rod.GUID, second); result == nil {
		t.Fatal("secondary bait detach failed")
	}
	check([]string{"worm_01"}, []int64{0})
}
