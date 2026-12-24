package gameserver

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func detachTestStack(t *testing.T, s *Server, rod, src string) string {
	t.Helper()
	r, err := s.mountStack(t.Context(), splitUID, rod, src, 46, 0, 2, splitOptions(false))
	if err != nil {
		t.Fatal(err)
	}
	child := mustItem(t, s.DB, r.MountedGUID)
	if child.Qty != 2 || splitSourceGUID(child) != src || child.RigGUID != rod || child.Container != "rig" {
		t.Fatal("拆分装配前置条件不符")
	}
	return child.GUID
}

func TestRigDetachRollback(t *testing.T) {
	for _, tc := range []struct{ name, event string }{
		{"source", "UPDATE OF qty ON item WHEN OLD.item_id='feedcompleted' AND OLD.container='backpack'"},
		{"child", "DELETE ON item WHEN OLD.container='rig'"},
		{"container", "UPDATE OF container ON item WHEN OLD.container='rig'"},
		{"fields", "UPDATE OF fields_json ON item WHEN OLD.item_id='mono_15095'"},
		{"read", ""}, {"json", ""}, {"quantity", ""}, {"child_json", ""}, {"missing_fields", ""},
		{"recipe", "DELETE ON groundbait_recipe"},
		{"parent", "UPDATE OF fields_json ON item WHEN OLD.item_id='feeder_10126_FD390'"},
		{"projection", "INSERT ON rig_component"},
		{"ignored_delete", "DELETE ON item WHEN OLD.container='rig'"},
		{"ignored_container", "UPDATE OF container ON item WHEN OLD.container='rig'"},
		{"all", "DELETE ON item WHEN OLD.container='rig'"},
		{"switch", "UPDATE OF qty ON item WHEN OLD.item_id='feedcompleted'"},
		{"setting", "DELETE ON rod_setting WHEN OLD.key='refill:0'"},
		{"ignored_source", "UPDATE OF qty ON item WHEN OLD.item_id='feedcompleted'"},
		{"ignored_recipe", "DELETE ON groundbait_recipe"},
		{"replace", "UPDATE OF fields_json ON item WHEN OLD.item_id='feeder_10126_FD390'"},
		{"commit", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newRigTestServer(t)
			db.SQL.SetMaxOpenConns(1)
			rod := baitTestRod(t, s)
			_, line := baitTestMount(t, s, rod, "mono_15095", 1, 0)
			src := splitTestItem(t, s, "feedcompleted", 5).GUID
			gbRecordRecipe(t, s, src, []string{"mix_groundpeas"})
			child := detachTestStack(t, s, rod, src)
			if mustItem(t, db, src).Qty != 3 {
				t.Fatal("来源余量应为三份")
			}
			sub := 3
			args := []*proto.Value{proto.U32(0), proto.Guid(rod)}
			switch tc.name {
			case "all":
				sub = 4
			case "switch", "setting":
				if err := db.UpsertRodSetting(t.Context(), rod, "refill:0", "pending"); err != nil {
					t.Fatal(err)
				}
				sub = 1
				args = append(args, proto.U32(16))
			case "replace":
				sub = 2
				next := splitTestItem(t, s, "mono_15094", 1)
				args = append(args, proto.U32(0), proto.Guid(next.GUID), proto.U32(0))
			case "container", "fields", "ignored_container", "json", "missing_fields":
				args = append(args, proto.U32(uint32(catLine)), proto.Guid(line), proto.U32(0))
			default:
				args = append(args, proto.U32(46), proto.Guid(child), proto.U32(0))
			}
			switch tc.name {
			case "read":
				// SQLite 允许动态类型。原始行可比较，但物品查询扫描到 int64 时失败。
				splitExec(t, db, "UPDATE item SET slot='invalid' WHERE guid=?", src)
				if _, err := db.GetItemByGUID(t.Context(), src); err == nil || err == sql.ErrNoRows {
					t.Fatal("未注入读取错误")
				}
			case "json":
				splitExec(t, db, "UPDATE item SET fields_json='[' WHERE guid=?", line)
			case "child_json":
				splitExec(t, db, "UPDATE item SET fields_json='[' WHERE guid=?", child)
			case "missing_fields":
				splitExec(t, db, "UPDATE item SET fields_json='[]' WHERE guid=?", line)
			case "quantity":
				splitExec(t, db, "UPDATE item SET fields_json='[]' WHERE guid=?", src)
			case "commit":
				splitExec(t, db, `PRAGMA foreign_keys=ON;
 CREATE TEMP TABLE absent(id INTEGER PRIMARY KEY);
 CREATE TEMP TABLE deferred_check(id INTEGER REFERENCES absent(id) DEFERRABLE INITIALLY DEFERRED);
 CREATE TEMP TRIGGER fail_commit AFTER DELETE ON item BEGIN INSERT INTO deferred_check VALUES(1); END`)
			default:
				cause := "ABORT,'injected'"
				if strings.HasPrefix(tc.name, "ignored_") {
					cause = "IGNORE"
				}
				splitExec(t, db, "CREATE TEMP TRIGGER fail_write BEFORE "+tc.event+" BEGIN SELECT RAISE("+cause+"); END")
			}
			before := splitState(t, db)
			sess, gc := newTunnelProbe(t, s)
			c := &Ctx{Sess: sess, Main: 17, Sub: sub, Tree: detachRequestTree(t, args...), ExpectResponse: true, DecodeOK: true, Log: logging.Discard()}
			r := s.dispatch.executeRequest(c, true)
			var source, remaining int
			var container, parent string
			if err := db.SQL.QueryRow(`SELECT (SELECT qty FROM item WHERE guid=?),coalesce((SELECT qty FROM item WHERE guid=?),0),container,coalesce(rig_guid,'') FROM item WHERE guid=?`, src, child, line).Scan(&source, &remaining, &container, &parent); err != nil {
				t.Fatal(err)
			}
			if splitState(t, db) != before || !r.hasResponse || !r.nativeFailure || r.errorText != nativeFailureReceipt || len(c.afterResponse) != 0 {
				t.Errorf("source=%d child=%d total=%d line=%s linked=%t unchanged=%t failure=%t callbacks=%d", source, remaining, source+remaining, container, parent == rod, splitState(t, db) == before, r.nativeFailure, len(c.afterResponse))
			}
			assertNoPush(t, gc, 10*time.Millisecond, "卸载失败")
		})
	}
}

func TestRigDetachConcurrent(t *testing.T) {
	for _, mode := range []string{"same", "replace", "shared"} {
		t.Run(mode, func(t *testing.T) {
			s, db := preparedRigServer(openTestDBFromTemplate(t, testDBRigItems), "rig")
			peerDB, err := store.Open(db.Path)
			if err != nil {
				t.Fatal(err)
			}
			defer peerDB.Close()
			peer, _ := preparedRigServer(peerDB, "rig")
			src := splitTestItem(t, s, "feedcompleted", 5).GUID
			rod := baitTestRod(t, s)
			child := detachTestStack(t, s, rod, src)
			other, second := rod, child
			if mode == "shared" {
				other = baitTestRod(t, s)
				second = detachTestStack(t, s, other, src)
			}
			var replacement string
			if mode == "replace" {
				replacement = splitTestItem(t, s, "feedcompleted", 1).GUID
			}
			start := make(chan struct{})
			done := make(chan string, 2)
			remove := func(s *Server, rod, child string) {
				<-start
				r := s.rigRemoveComponentInstance(t.Context(), splitUID, rod, 46, child, 0)
				if r == nil {
					done <- ""
					return
				}
				done <- r.DeletedGUID
			}
			go remove(s, rod, child)
			if mode == "replace" {
				go func() {
					<-start
					r := peer.rigSetComponent(t.Context(), splitUID, rod, 46, replacement, 0, splitOptions(false))
					done <- r.MountedGUID
				}()
			} else {
				go remove(peer, other, second)
			}
			close(start)
			seen := map[string]int{}
			for range 2 {
				select {
				case guid := <-done:
					seen[guid]++
				case <-time.After(10 * time.Second):
					t.Fatal("并发卸载阻塞")
				}
			}
			if mode == "replace" {
				if seen[replacement] != 1 || mustItem(t, db, replacement).RigGUID != rod || s.storedRigComponents(t.Context(), rod)[rigCompKey(46, 0)].GUID != replacement {
					t.Fatalf("替换件丢失 %v", seen)
				}
			} else if seen[child] != 1 || seen[second] != 1 {
				t.Fatalf("卸载结果不符 %v", seen)
			}
			if got := mustItem(t, db, src).Qty; got != 5 {
				t.Fatalf("来源余量=%d", got)
			}
			for _, guid := range []string{child, second} {
				if _, err := db.GetItemByGUID(t.Context(), guid); err != sql.ErrNoRows {
					t.Fatalf("子件未清理 %v", err)
				}
			}
		})
	}
}

func TestRigDetachSettlement(t *testing.T) {
	for _, tc := range []struct {
		id      string
		missing bool
	}{
		{"feedcompleted", false}, {"feedcompleted", true}, {"dip_op_s", false}, {"feed_dry", false},
	} {
		name := tc.id
		if tc.missing {
			name += "_missing"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, db := newStaticRigTestServer(t)
			rod := baitTestRod(t, s)
			src := splitTestItem(t, s, tc.id, 1)
			s.mustSetStackCount(t, src, 5)
			slot, ok := s.itemCategoryOf(ctx, src)
			if !ok {
				t.Fatal("缺少物品定义")
			}
			if tc.id == "feedcompleted" {
				gbRecordRecipe(t, s, src.GUID, []string{"mix_groundpeas"})
			}
			r, err := s.mountStack(ctx, splitUID, rod, src.GUID, slot, 0, 2, splitOptions(false))
			if err != nil {
				t.Fatal(err)
			}
			child := r.MountedGUID
			if tc.missing {
				splitExec(t, db, "DELETE FROM groundbait_recipe WHERE instance_guid=?", src.GUID)
				splitExec(t, db, "DELETE FROM item WHERE guid=?", src.GUID)
			}
			result := s.rigRemoveComponentInstance(ctx, splitUID, rod, slot, child, 0)
			if result == nil {
				t.Fatal("卸载失败")
			}
			if tc.missing {
				row := assertBackpackRow(t, db, child, rod)
				if result.DeletedGUID != "" || result.ReturnedTree == nil || splitSourceGUID(row) != "" || row.Qty != 2 || len(s.groundbaitInstanceMaterials(ctx, child)) != 1 {
					t.Fatal("原堆已不存在时应保留子件及配方")
				}
			} else {
				row := mustItem(t, db, src.GUID)
				fields, err := FieldsFromJSON(row.FieldsJSON)
				if err != nil {
					t.Fatal(err)
				}
				if row.Qty != 5 || baitQuantity(row) != 5 || result.SourceGUID != src.GUID || result.SourceTree == nil || result.DeletedGUID != child {
					t.Fatal("来源回填或快照错误")
				}
				for _, idx := range []int{itemQtyFieldIdx(row.WireClass), qtyMirrorIdx(row.WireClass)} {
					if idx >= 0 && u64Of(fields[idx].Num) != 5 {
						t.Fatalf("镜像 %d 未同步", idx)
					}
				}
				if _, err := db.GetItemByGUID(ctx, child); err != sql.ErrNoRows {
					t.Fatal("子件未删除")
				}
				if tc.id == "feedcompleted" && (len(s.groundbaitInstanceMaterials(ctx, child)) != 0 || len(s.groundbaitInstanceMaterials(ctx, src.GUID)) != 1) {
					t.Fatal("仅应保留原堆配方")
				}
			}
			before := splitState(t, db)
			if again := s.rigRemoveComponentInstance(ctx, splitUID, rod, slot, child, 0); again != nil || splitState(t, db) != before {
				t.Fatal("重复卸载应无副作用")
			}
		})
	}
}

func TestRigDetachHanditem(t *testing.T) {
	ctx := t.Context()
	s, db := newRigTestServer(t)
	hand := splitTestItem(t, s, "wh_pc_gb", 1)
	src := splitTestItem(t, s, "feedcompleted", 5)
	gbRecordRecipe(t, s, src.GUID, []string{"mix_groundpeas"})
	r := s.rigSetComponent(ctx, splitUID, hand.GUID, 0, src.GUID, 0, splitOptions(true))
	child := r.MountedGUID
	if child == "" || s.handitemLoadedGuid(ctx, hand.GUID) != child {
		t.Fatal("装填失败")
	}
	before := splitState(t, db)
	splitExec(t, db, `CREATE TEMP TRIGGER fail_hand BEFORE UPDATE OF fields_json ON item WHEN OLD.item_id='wh_pc_gb' BEGIN SELECT RAISE(IGNORE); END`)
	c := &Ctx{Sess: newProbeSess(s), Main: 13, Sub: 2, Tree: detachRequestTree(t, proto.Guid(hand.GUID), proto.Guid(child)), ExpectResponse: true, DecodeOK: true, Log: logging.Discard()}
	if result := s.dispatch.executeRequest(c, true); !result.nativeFailure || len(c.afterResponse) != 0 || before != splitState(t, db) {
		t.Fatal("手持卸载失败后仍改变装填状态或响应成功")
	}
	splitExec(t, db, "DROP TRIGGER fail_hand")
	if result := s.rigRemoveItemComponent(ctx, splitUID, hand.GUID, child); result == nil || result.SourceTree == nil || result.SourceGUID != src.GUID || result.DeletedGUID != child {
		t.Fatal("卸载应合并原堆并通知移除装填子件")
	}
	if _, err := db.GetItemByGUID(ctx, child); err != sql.ErrNoRows {
		t.Fatalf("子件未删除: %v", err)
	}
	row := assertBackpackRow(t, db, src.GUID, hand.GUID)
	if row.Qty != 5 || len(s.groundbaitInstanceMaterials(ctx, src.GUID)) != 1 || s.handitemLoadedGuid(ctx, hand.GUID) != "" {
		t.Fatal("手持物数量、配方或引用不符")
	}
}

func TestRigDetachAdminFailure(t *testing.T) {
	s, db := newRigTestServer(t)
	rod := baitTestRod(t, s)
	_, line := baitTestMount(t, s, rod, "mono_15095", 1, 0)
	before := splitState(t, db)
	splitExec(t, db, `CREATE TEMP TRIGGER fail_detach BEFORE UPDATE OF container ON item BEGIN SELECT RAISE(ABORT,'injected'); END`)
	s.execAdminDeleteItem(t.Context(), &AdminCommand{UID: splitUID, GUIDs: []string{line}})
	if before != splitState(t, db) {
		t.Fatal("卸载失败不应继续删除装备")
	}
	const place = "level_018_moskitnoe"
	if err := db.AddTripGrants(t.Context(), splitUID, place, []string{line}, []string{"mono_15095"}); err != nil {
		t.Fatal(err)
	}
	if n := s.recallTripEquipment(t.Context(), splitUID, place); n != 0 || before != splitState(t, db) {
		t.Fatal("卸载失败不应回收装备")
	}
	splitExec(t, db, "UPDATE item SET slot='bad' WHERE guid=?", line)
	if n := s.recallTripEquipment(t.Context(), splitUID, place); n != 0 {
		t.Fatal("读取失败不应视为已回收")
	}
	if grants, err := db.UnrecalledTripGrants(t.Context(), splitUID, place); err != nil || len(grants) != 1 {
		t.Fatal("回收失败应保留发放记录")
	}
}

func TestRigDetachLureFailure(t *testing.T) {
	for _, mode := range []string{"read", "remove", "replace"} {
		t.Run(mode, func(t *testing.T) {
			s, db := newRigTestServer(t)
			lure := splitTestItem(t, s, "spinnerbaits_1244", 1)
			hook := splitTestItem(t, s, "c_hook_20712", 1)
			if r := s.rigSetComponent(t.Context(), splitUID, lure.GUID, catHook, hook.GUID, 250, rigSetOpts{ParentType: familyLure, EnforceCategory: true, SplitStack: true}); r.Rejected {
				t.Fatal(r.Err)
			}
			sub := 2
			target := hook.GUID
			if mode == "replace" {
				sub = 1
				target = splitTestItem(t, s, "c_hook_20712", 1).GUID
			}
			if mode == "read" {
				splitExec(t, db, "UPDATE item SET slot='bad' WHERE guid=?", hook.GUID)
			} else {
				splitExec(t, db, `CREATE TEMP TRIGGER ignore_return BEFORE UPDATE OF container ON item WHEN OLD.container='rig' BEGIN SELECT RAISE(IGNORE); END`)
			}
			before := splitState(t, db)
			c := &Ctx{Sess: newProbeSess(s), Main: 15, Sub: sub, Tree: detachRequestTree(t, proto.U32(0), proto.Guid(lure.GUID), proto.U32(catHook), proto.Guid(target), proto.U32(250)), ExpectResponse: true, DecodeOK: true, Log: logging.Discard()}
			if result := s.dispatch.executeRequest(c, true); !result.nativeFailure || result.errorText != nativeFailureReceipt || len(c.afterResponse) != 0 || before != splitState(t, db) {
				t.Fatal("拟饵钩退回失败后仍改变装配或响应成功")
			}
		})
	}
}
