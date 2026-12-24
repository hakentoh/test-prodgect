package gameserver

import (
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

func TestHanditemRangeBeforeFirstThrow(t *testing.T) {
	s, db := newRigTestServer(t)
	for _, tc := range []struct {
		id   string
		node int64
		want float32
	}{{"sim_cat_fb", 530, 53}, {"sim_ct_s", 331, 57}} {
		hand := splitTestItem(t, s, tc.id, 1)
		if err := db.SetSkillNode(t.Context(), splitUID, tc.node, 2); err != nil {
			t.Fatal(err)
		}
		c := dynamicTestCtx(s, rigRequestTree(t, proto.Guid(hand.GUID)))
		c.Main, c.Sub = 13, 4
		for _, handler := range []func(*Ctx) ([]byte, bool){hHanditemPrepare, hHanditemSetDist} {
			body, ok := handler(c)
			v, _, err := proto.DecodeValue(body, 0, s.Table())
			if !ok || err != nil || v.TypeID != 158 || v.Field(0).Hex != hand.GUID {
				t.Fatalf("%s 13/%d: %v", tc.id, c.Sub, err)
			}
			f := v.Field(1)
			if got := proto.F32FromBits(f.U32()); got != tc.want {
				t.Errorf("%s 13/%d: 投距 %g, want %g", tc.id, c.Sub, got, tc.want)
			}
			c.Sub = 7
		}
	}
}

func TestHanditemReloadUsesSelectedRecipe(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	hand := splitTestItem(t, s, "wh_pc_gb", 1)
	other := splitTestItem(t, s, "feedcompleted", 5)
	selected := splitTestItem(t, s, "feedcompleted", 3)
	splitExec(t, db, "UPDATE item SET created_ts=1 WHERE guid=?", other.GUID)
	gbRecordRecipe(t, s, other.GUID, []string{"mix_groundpeas"})
	gbRecordRecipe(t, s, selected.GUID, []string{"feedadds_corn"})
	sess, _ := newTunnelProbe(t, s)
	if _, ok := hHanditemSetComp(handitemCompCtx(t, sess, hand.GUID, selected.GUID)); !ok {
		t.Fatal("装填失败")
	}
	for i := 1; i <= 3; i++ {
		throwOnce(t, s, hand.GUID)
		if got := mustItem(t, db, other.GUID).Qty; got != 5 {
			t.Fatalf("第 %d 发改动了未选的窝料，剩 %d", i, got)
		}
		g := s.handitemLoadedGuid(ctx, hand.GUID)
		if i == 3 {
			if g != "" {
				t.Fatal("原堆用尽后不应换配方")
			}
		} else if mats := s.groundbaitInstanceMaterials(ctx, g); len(mats) != 1 || mats[0] != "feedadds_corn" {
			t.Fatalf("配方变为 %v", mats)
		}
	}
}

func TestHanditemBoilBatches(t *testing.T) {
	for _, id := range []string{"sim_ct_s", "sim_cat_sf"} {
		t.Run(id, func(t *testing.T) {
			s, db := newRigTestServer(t)
			ctx := t.Context()
			setWeatherTestTunable(t, s, "groundbait_enabled", "1")
			st := s.stateFor(splitUID)
			st.Loc = "gb-test-loc"
			hand := splitTestItem(t, s, id, 1)
			stack := splitTestItem(t, s, "boils_hvz_dg18", 1)
			s.mustSetStackCount(t, stack, 12)
			sess, _ := newTunnelProbe(t, s)
			if _, ok := hHanditemSetComp(handitemCompCtx(t, sess, hand.GUID, stack.GUID)); !ok {
				t.Fatal("装填失败")
			}
			for i, want := range []int64{5, 5, 2} {
				loaded := s.handitemLoadedGuid(ctx, hand.GUID)
				child := mustItem(t, db, loaded)
				if child.Qty != want || s.stackCountOf(ctx, child) != want {
					t.Fatalf("第 %d 发装填 %d, want %d", i+1, child.Qty, want)
				}
				req := rigRequestTree(t, proto.Guid(hand.GUID), wiregen.MustMakeObj("olieodeoaof", map[int]*proto.Value{0: proto.F32(12)}))
				c := dynamicTestCtx(s, req)
				c.Main, c.Sub, c.CallID = 13, 5, uint32(i+1)
				body, ok := hDynamicHanditemThrow(c)
				if !ok || s.dispatch.checkRegisteredResponse(13, 5, body, s.Table()) != "" {
					t.Fatal("13/5 响应错误")
				}
				var portions float64
				if err := db.SQL.QueryRowContext(ctx, "SELECT portions FROM groundbait_deposit WHERE txn_guid=?", handitemThrowTxn(hand.GUID, c.Sess.ID, c.CallID)).Scan(&portions); err != nil || portions != float64(want) {
					t.Fatalf("第 %d 发入账 %g, want %d: %v", i+1, portions, want, err)
				}
			}
			if s.handitemLoadedGuid(ctx, hand.GUID) != "" {
				t.Fatal("12 颗应在第三发用尽")
			}
		})
	}
}

func TestHanditemUnloadAfterThrow(t *testing.T) {
	for _, tc := range []struct {
		sub  int
		ammo string
		want int64
	}{{2, "boils_hvz_dg18", 7}, {3, "feedcompleted", 11}} {
		t.Run(tc.ammo, func(t *testing.T) {
			s, db := newRigTestServer(t)
			ctx := t.Context()
			hand := splitTestItem(t, s, "sim_cat_sf", 1)
			src := splitTestItem(t, s, tc.ammo, 1)
			s.mustSetStackCount(t, src, 12)
			sess, _ := newTunnelProbe(t, s)
			if _, ok := hHanditemSetComp(handitemCompCtx(t, sess, hand.GUID, src.GUID)); !ok {
				t.Fatal("装填失败")
			}
			throwOnce(t, s, hand.GUID)
			child := s.handitemLoadedGuid(ctx, hand.GUID)
			c := handitemCompCtx(t, sess, hand.GUID, child)
			c.Sub = 2
			handler := hHanditemRemoveComp
			if tc.sub == 3 {
				c.Sub = 3
				c.Tree = rigRequestTree(t, proto.Guid(hand.GUID))
				handler = hHanditemRemoveAll
			}
			body, ok := handler(c)
			v, _, err := proto.DecodeValue(body, 0, s.Table())
			if !ok || err != nil || v.TypeID != 800 || !loadOnePushHasGUID(deepGUIDs(v.Field(2).Val), child) || len(c.afterResponse) != 1 {
				t.Fatalf("13/%d 未移除子件或刷新来源堆: %v", tc.sub, err)
			}
			row := mustItem(t, db, src.GUID)
			if row.Qty != tc.want || s.stackCountOf(ctx, row) != tc.want || s.handitemLoadedGuid(ctx, hand.GUID) != "" {
				t.Fatalf("卸载后原堆应剩 %d, 实得 %d", tc.want, row.Qty)
			}
		})
	}
}

func TestHanditemSwitchAcrossCategories(t *testing.T) {
	s, db := newRigTestServer(t)
	ctx := t.Context()
	hand := splitTestItem(t, s, "sim_cat_sf", 1)
	stack := splitTestItem(t, s, "boils_hvz_dg18", 1)
	s.mustSetStackCount(t, stack, 12)
	feed := splitTestItem(t, s, "feedcompleted", 4)
	sess, _ := newTunnelProbe(t, s)
	for _, g := range []string{stack.GUID, feed.GUID} {
		if _, ok := hHanditemSetComp(handitemCompCtx(t, sess, hand.GUID, g)); !ok {
			t.Fatal("装填失败")
		}
	}
	if got := mustItem(t, db, stack.GUID).Qty; got != 12 {
		t.Fatalf("换装未合并原来的煮饵，剩 %d", got)
	}
	if comps, err := db.ListRigComponents(ctx, hand.GUID); err != nil || len(comps) != 1 || comps[0].GUID != s.handitemLoadedGuid(ctx, hand.GUID) {
		t.Fatalf("弹药格不一致: %+v %v", comps, err)
	}
}
