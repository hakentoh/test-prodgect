package gameserver

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func (s *Server) stackableItem(t *testing.T, row *store.Item) bool {
	t.Helper()
	def, err := s.DB.GetItemDef(t.Context(), row.NumericID)
	if err != nil {
		t.Fatal(err)
	}
	return countableCategories[def.Category]
}

// 保留调用方原快照，测试按需回读落库后的物品。
func (s *Server) mustSetStackCount(t *testing.T, row *store.Item, count int64) {
	t.Helper()
	tx, err := beginEconomyTx(t.Context(), s.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	snapshot := *row
	if err := s.setStackCountTx(t.Context(), tx, &snapshot, count); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// 用同一隧道的下一条同步帧界定本次指令的所有推送。
func checkQuantityPushes(t *testing.T, sess *Session, frames <-chan *proto.Envelope, qty int64, want ...*store.Item) {
	t.Helper()
	end := sess.Push(24, 27, buildChatEchoPush("", "end", uint64(sess.Userid), 1))
	for _, row := range want {
		env := nextPush(t, frames)
		if env.Main != 4 || env.Sub != 22 {
			t.Fatalf("期望物品推送，收到 %d/%d", env.Main, env.Sub)
		}
		body, _, err := proto.DecodeValue(env.Body, 0, sess.Table())
		if err != nil || body.ArgCount() != 1 || !pushHasGUID(deepGUIDs(body), row.GUID) {
			t.Fatalf("推送缺少 %s: %v", row.GUID, err)
		}
		fields := body.ArgItem(0).Fields
		for _, i := range []int{stackQtyFieldIdx(row.WireClass), itemQtyFieldIdx(row.WireClass), qtyMirrorIdx(row.WireClass)} {
			if i >= 0 && (i >= len(fields) || u64Of(fields[i].Num) != uint64(qty)) {
				t.Fatalf("%s 推送 f%d 未同步到 %d", row.ItemID, i, qty)
			}
		}
	}
	if env := nextPush(t, frames); env.CallID != end {
		t.Errorf("多余推送 %d/%d", env.Main, env.Sub)
	}
}

func checkQuantityAudits(t *testing.T, db *store.DB, want ...string) {
	t.Helper()
	rows, err := db.SQL.QueryContext(t.Context(), `SELECT admin, target, action, detail FROM audit_log
        WHERE action IN ('item_quantity_done','item_quantity_failed') ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var admin, target, action, detail string
		if err := rows.Scan(&admin, &target, &action, &detail); err != nil {
			t.Fatal(err)
		}
		if admin != "operator" || target != "1000001" {
			t.Errorf("审计身份错误 %s/%s", admin, target)
		}
		got = append(got, action+" "+detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("审计 %v，期望 %v", got, want)
	}
}

const quantityWriteFailed = "item_quantity_failed write_readback_mismatch"

func TestAdminQuantityRollback(t *testing.T) {
	const reject = `CREATE TEMP TRIGGER reject BEFORE UPDATE OF qty ON item BEGIN SELECT RAISE(ABORT,'reject quantity'); END`
	for _, tc := range []struct {
		name, id, setup string
		qty             int64
	}{
		{"reject", "feedcompleted", reject, 10},
		{"reject_same", "feedcompleted", reject, 5},
		{"ignore_same", "feedcompleted", `CREATE TEMP TRIGGER skip BEFORE UPDATE ON item BEGIN SELECT RAISE(IGNORE); END`, 5},
		{"json_same", "feedcompleted", `UPDATE item SET fields_json='[' WHERE item_id='feedcompleted'`, 5},
		{"missing_qty", "feedcompleted", `UPDATE item SET fields_json='[]' WHERE item_id='feedcompleted'`, 10},
		{"invalid_qty", "feedcompleted", `UPDATE item SET fields_json=json_set(fields_json,'$[10].f','str') WHERE item_id='feedcompleted'`, 10},
		{"missing_mirror", "feedcompleted", `UPDATE item SET fields_json=json_remove(fields_json,'$[#-1]','$[#-1]') WHERE item_id='feedcompleted'`, 10},
		{"invalid_mirror", "feedcompleted", `UPDATE item SET fields_json=json_set(fields_json,'$[22].f','str') WHERE item_id='feedcompleted'`, 10},
		{"missing_meta", "dip_op_c", `UPDATE item SET fields_json=json_remove(fields_json,'$[#-1]','$[#-1]') WHERE item_id='dip_op_c'`, 10},
		{"readback_mirror", "feedcompleted", `CREATE TEMP TRIGGER corrupt AFTER UPDATE OF qty ON item BEGIN
            UPDATE item SET fields_json=json_set(NEW.fields_json,'$[22].v',99) WHERE guid=NEW.guid;
            END`, 10},
		{"commit_same", "feedcompleted", `PRAGMA foreign_keys=ON;
            CREATE TEMP TABLE absent(id INTEGER PRIMARY KEY);
            CREATE TEMP TABLE deferred_check(id INTEGER REFERENCES absent(id) DEFERRABLE INITIALLY DEFERRED);
            CREATE TEMP TRIGGER fail_commit AFTER UPDATE ON item BEGIN INSERT INTO deferred_check VALUES(1); END`, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := newRigTestServer(t)
			row := splitTestItem(t, s, tc.id, 5)
			sess, frames := progressNotificationSession(t, s, 1)
			splitExec(t, db, tc.setup)
			before := *mustItem(t, db, row.GUID)
			s.execAdminCmd(&AdminCommand{Op: "set_item_qty", UID: splitUID, Admin: "operator", GUIDs: []string{row.GUID}, Qty: tc.qty})
			if after := mustItem(t, db, row.GUID); *after != before {
				t.Errorf("失败后库存变化 %d -> %d，字段变化=%t", before.Qty, after.Qty, before.FieldsJSON != after.FieldsJSON)
			}
			checkQuantityAudits(t, db, quantityWriteFailed)
			checkQuantityPushes(t, sess, frames, tc.qty)
		})
	}
}

func TestAdminQuantityBatch(t *testing.T) {
	s, db := newRigTestServer(t)
	first := splitTestItem(t, s, "fish_pieces", 1)
	bad := splitTestItem(t, s, "feedcompleted", 5)
	last := splitTestItem(t, s, "dip_op_c", 1)
	sess, frames := progressNotificationSession(t, s, 1)
	splitExec(t, db, `CREATE TEMP TRIGGER reject BEFORE UPDATE ON item WHEN OLD.guid='`+bad.GUID+`' BEGIN SELECT RAISE(ABORT,'reject quantity'); END`)
	before := *mustItem(t, db, bad.GUID)
	s.execAdminCmd(&AdminCommand{Op: "set_item_qty", UID: splitUID, Admin: "operator", GUIDs: []string{first.GUID, bad.GUID, last.GUID}, Qty: 5})
	if *mustItem(t, db, bad.GUID) != before {
		t.Error("失败目标被修改")
	}
	checkGrantStack(t, db, mustItem(t, db, first.GUID), 5)
	checkGrantStack(t, db, mustItem(t, db, last.GUID), 5)
	checkQuantityAudits(t, db, "item_quantity_done "+first.GUID+"=5", quantityWriteFailed, "item_quantity_done "+last.GUID+"=5")
	checkQuantityPushes(t, sess, frames, 5, first, last)
}

func TestAdminQuantityAbsolute(t *testing.T) {
	s, db := newRigTestServer(t)
	row := splitTestItem(t, s, "feedcompleted", 5)
	sess, frames := progressNotificationSession(t, s, 1)
	// 存量窝料的显示镜像可能为空，但槽类型仍正确。
	splitExec(t, db, `UPDATE item SET fields_json=json_set(fields_json,'$[22].v',NULL) WHERE guid=?`, row.GUID)
	var audits []string
	for _, n := range []int64{10, 10, 1, 1000000000, 0, -1, 1000000001} {
		before := *mustItem(t, db, row.GUID)
		s.execAdminCmd(&AdminCommand{Op: "set_item_qty", UID: splitUID, Admin: "operator", GUIDs: []string{row.GUID}, Qty: n})
		got := mustItem(t, db, row.GUID)
		if n < 1 || n > 1000000000 {
			if *got != before {
				t.Fatal("越界数量写入库存")
			}
			checkQuantityPushes(t, sess, frames, n)
			audits = append(audits, fmt.Sprintf("item_quantity_failed invalid_target_or_qty:%d", n))
			continue
		}
		checkGrantStack(t, db, got, n)
		if before.FieldsJSON == got.FieldsJSON {
			t.Fatal("重复设置同值仍应刷新版本戳")
		}
		before.Qty, before.FieldsJSON = n, got.FieldsJSON
		if *got != before {
			t.Fatal("改量改变了其他物品列")
		}
		checkQuantityPushes(t, sess, frames, n, row)
		audits = append(audits, fmt.Sprintf("item_quantity_done %s=%d", row.GUID, n))
	}
	checkQuantityAudits(t, db, audits...)
}

func TestSetStackCountTxInputs(t *testing.T) {
	s, db := newRigTestServer(t)
	row := splitTestItem(t, s, "fish_pieces", 1)
	tx, err := beginEconomyTx(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := s.setStackCountTx(t.Context(), tx, nil, 1); err == nil {
		t.Fatal("接受了空物品")
	}
	for _, guid := range []string{"", zeroGUID, "bad", strings.Repeat("x", 32)} {
		bad := *row
		bad.GUID = guid
		if err := s.setStackCountTx(t.Context(), tx, &bad, 1); err == nil || !strings.Contains(err.Error(), "GUID") {
			t.Fatalf("无效 GUID 未被拒绝: %v", err)
		}
	}
	if err := s.setStackCountTx(t.Context(), tx, row, -1); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	checkGrantStack(t, db, row, 0)
}

func TestSetStackCountTxFailure(t *testing.T) {
	for _, fault := range []string{"reject", "deleted", "json", "readonly"} {
		t.Run(fault, func(t *testing.T) {
			s, db := newRigTestServer(t)
			row := splitTestItem(t, s, "feedcompleted", 5)
			var cause string
			switch fault {
			case "reject":
				splitExec(t, db, `CREATE TEMP TRIGGER reject BEFORE UPDATE ON item BEGIN SELECT RAISE(ABORT,'reject quantity'); END`)
				cause = "reject quantity"
			case "deleted":
				splitExec(t, db, "DELETE FROM item WHERE guid=?", row.GUID)
				cause = "物品写入行数异常: 0"
			case "json":
				row.FieldsJSON = "["
				cause = "fields_json"
			case "readonly":
				enableReadOnlyDB(t, db)
				defer disableReadOnlyDB(t, db)
			}
			before := *row
			tx, err := beginEconomyTx(t.Context(), db)
			if err != nil {
				t.Fatal(err)
			}
			err = s.setStackCountTx(t.Context(), tx, row, 10)
			if rb := tx.Rollback(); rb != nil {
				t.Fatal(rb)
			}
			if err == nil || !strings.Contains(err.Error(), cause) || *row != before {
				t.Fatalf("失败后对象变化=%t 错误=%v", *row != before, err)
			}
			if fault != "deleted" {
				checkGrantStack(t, db, mustItem(t, db, row.GUID), 5)
			} else if _, err := db.GetItemByGUID(t.Context(), row.GUID); err != sql.ErrNoRows {
				t.Fatalf("已删除的物品仍存在或读取失败: %v", err)
			}
		})
	}
}
