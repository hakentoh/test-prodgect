package gameserver

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 先取得 SQLite 写锁，再读取本次操作的父件、槽位和余量。
func beginRigTx(ctx context.Context, db *store.DB) (*sql.Tx, error) {
	tx, err := beginEconomyTx(ctx, db)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE item SET qty=qty WHERE 0"); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

// rigEdit 只持有本次事务读出的副本。退回记录在提交后才转换成客户端物品树。
type rigEdit struct {
	parent    *store.Item
	fields    []proto.Field
	field     *proto.Field
	comps     map[int64]rigComp
	displaced []string
	changed   bool
}

func (e *rigEdit) release(guid string) { e.displaced = append(e.displaced, guid) }

func (s *Server) editRig(ctx context.Context, parentGUID string, change func(*sql.Tx, *rigEdit) error) ([]*rigReleased, error) {
	tx, err := beginRigTx(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	parent, err := getItemTx(ctx, tx, parentGUID)
	if err != nil {
		return nil, fmt.Errorf("读取父件: %w", err)
	}
	fields, err := FieldsFromJSON(parent.FieldsJSON)
	if err != nil {
		return nil, err
	}
	e := &rigEdit{parent: parent, fields: fields, field: rigF5Field(fields, parent.WireClass)}
	if e.field != nil {
		e.comps = rigCompsOf(e.field.Val)
	} else if fieldIdxByCS(parent.WireClass, csRigObject) >= 0 {
		return nil, fmt.Errorf("竿缺少钓组字段")
	}
	if change != nil {
		if err := change(tx, e); err != nil {
			return nil, err
		}
	}
	released, err := s.saveRigEditTx(ctx, tx, e)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交装配: %w", err)
	}
	for _, rel := range released {
		if err := s.releaseTree(ctx, rel); err != nil {
			return nil, fmt.Errorf("装配已提交，退回快照生成失败: %w", err)
		}
	}
	return released, nil
}

// f5 重建后按实际数组顺序重新取序号。旧档的 350 饵位先归一再去重。
func (s *Server) saveRigEditTx(ctx context.Context, tx *sql.Tx, e *rigEdit) ([]*rigReleased, error) {
	if e.field != nil {
		stored := e.field.Val
		name, rt, _ := rigIdentity(stored)
		comps := rigCompsOf(stored)
		normalized := normalizeBaitIndexes(rt, comps)
		if dedupeRigSlots(rt, comps, e.release) || normalized {
			e.field.Val = rigF5Rebuild(stored, name, rt, comps, rigF5Depth(stored, name, rt), rigClipOf(stored))
			e.changed = true
		}
	}
	var released []*rigReleased
	for _, guid := range e.displaced {
		rel, err := s.releaseRigComponentTx(ctx, tx, e.parent, guid)
		if err != nil {
			return nil, err
		}
		if rel != nil {
			released = append(released, rel)
		}
	}
	if e.changed {
		if err := updateItemFieldsTx(ctx, s.DB, tx, e.parent, e.fields); err != nil {
			return nil, fmt.Errorf("保存父件: %w", err)
		}
	}
	if e.field != nil {
		if err := s.DB.ReplaceRigComponentsTx(ctx, tx, e.parent.GUID, rigProjection(e.parent.WireClass, e.fields, e.field.Val)); err != nil {
			return nil, fmt.Errorf("更新装配投影: %w", err)
		}
	}
	return released, nil
}

func (e *rigEdit) identity(ctx context.Context, tx *sql.Tx) (string, int64, error) {
	name, rt, ok := rigIdentity(e.field.Val)
	if !ok {
		def, err := store.LookupItemDefForItem(ctx, tx, e.parent)
		if err != nil {
			return "", 0, err
		}
		rt = defaultRigTypeForDef(def)
		if name == "" {
			name = rigNameForType(rt)
		}
	}
	return name, rt, nil
}

// 删除设置允许原本没有记录，但不能静默跳过已有记录。
func deleteRigSettingsTx(ctx context.Context, tx *sql.Tx, rod, predicate string, values ...any) error {
	where := " FROM rod_setting WHERE guid=? AND (" + predicate + ")"
	args := append([]any{rod}, values...)
	if _, err := tx.ExecContext(ctx, "DELETE"+where, args...); err != nil {
		return err
	}
	var remaining bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+where+")", args...).Scan(&remaining); err != nil {
		return err
	}
	if remaining {
		return fmt.Errorf("装配设置未清理")
	}
	return nil
}

func (s *Server) changeRigType(ctx context.Context, uid int64, rod string, rt int64, player bool) ([]*rigReleased, error) {
	ctx = s.itemContext(ctx, uid)
	return s.editRig(ctx, rod, func(tx *sql.Tx, e *rigEdit) error {
		if e.field == nil || e.parent.UID != uid {
			return fmt.Errorf("竿归属或字段已变化")
		}
		name, from, err := e.identity(ctx, tx)
		if err != nil {
			return err
		}
		stored := e.field.Val
		depth := rigF5Depth(stored, name, from)
		if player && from != rt {
			if err := deleteRigSettingsTx(ctx, tx, rod, "key LIKE 'rebait:%' OR key LIKE 'refill:%' OR key LIKE 'bait_hook:%'"); err != nil {
				return err
			}
		}
		transitionRigComponents(from, rt, e.comps, player, e.release)
		dedupeRigSlots(rt, e.comps, e.release)
		if mapped := rigNameForType(rt); mapped != "" {
			name = mapped
			if name == rigNameLure {
				depth = 0
			}
		}
		e.field.Op = "VAL"
		e.field.Val = rigF5Rebuild(stored, name, rt, e.comps, depth, rigClipOf(stored))
		e.changed = true
		now := float64(time.Now().Unix())
		if player {
			if err := expectOne(tx.ExecContext(ctx, `INSERT INTO rod_setting(guid,key,value,updated_ts) VALUES(?,'rig_type_explicit','1',?)
 ON CONFLICT(guid,key) DO UPDATE SET value='1',updated_ts=excluded.updated_ts`, rod, now)); err != nil {
				return err
			}
		}
		return expectOne(tx.ExecContext(ctx, `INSERT INTO rig(guid,uid,rig_type,name,fields_json,created_ts) VALUES(?,?,?,'','{}',?)
 ON CONFLICT(guid) DO UPDATE SET rig_type=excluded.rig_type`, rod, uid, rt, now))
	})
}

type rigDetachRequest struct {
	slot, extra int64
	guid        string
	all         bool
}

// 按请求 GUID 精确定位。旧请求不能在换装后又拆掉同槽的新件。
func (req rigDetachRequest) targets(rows []store.RigComponent, rt int64) ([]store.RigComponent, int64) {
	if req.all {
		return rows, -1
	}
	var first *store.RigComponent
	for i := range rows {
		c := &rows[i]
		if req.slot != 0 && c.Slot != req.slot {
			continue
		}
		if validRigGUID(req.guid) {
			if c.GUID != req.guid {
				continue
			}
			first = c
			break
		}
		if req.slot == 0 {
			continue
		}
		if first == nil || c.Ordinal < first.Ordinal {
			first = c
		}
		if req.extra != 0 && c.Extra == req.extra {
			first = c
			break
		}
	}
	if first == nil {
		return nil, -1
	}
	out := []store.RigComponent{*first}
	if rt != rigTypeMarinePaternoster || first.Slot != catLead || first.Extra < 150 || first.Extra > 152 {
		return out, -1
	}
	// 以引线为锚，一次退回同支线的钩、弓角、拟饵/海饵和吸引成分。
	branch := first.Extra - 150
	for _, target := range [][2]int64{{catHook, 250}, {catLure, 250}, {catLure, 300}, {catBait, 300}, {catLure, 325}} {
		for _, c := range rows {
			if c.Slot == target[0] && c.Extra == target[1]+branch {
				out = append(out, c)
				break
			}
		}
	}
	return out, branch
}

func (s *Server) detachRig(ctx context.Context, uid int64, parent string, req rigDetachRequest) ([]*rigDetachResult, error) {
	ctx = s.itemContext(ctx, uid)
	if !req.all && (req.slot == catHook || req.slot == 0) {
		row, err := s.DB.GetItemByGUID(ctx, parent)
		if err != nil {
			return nil, err
		}
		if isLureRow(row) {
			res, err := s.removeLureHook(ctx, uid, parent, req.guid, req.extra)
			if err != nil || res == nil {
				return nil, err
			}
			return []*rigDetachResult{res}, nil
		}
	}
	released, err := s.editRig(ctx, parent, func(tx *sql.Tx, e *rigEdit) error {
		if e.parent.UID != uid {
			return fmt.Errorf("父件归属已变化")
		}
		var rows []store.RigComponent
		var name string
		var rt int64
		if e.field != nil {
			var err error
			name, rt, err = e.identity(ctx, tx)
			if err != nil {
				return err
			}
			rows = rigProjection(e.parent.WireClass, e.fields, e.field.Val)
		} else {
			list, err := s.DB.ListRigComponentsTx(ctx, tx, parent)
			if err != nil {
				return err
			}
			for _, c := range list {
				if c.GUID != "" {
					rows = append(rows, *c)
				}
			}
		}
		targets, branch := req.targets(rows, rt)
		if len(targets) == 0 && !req.all {
			// 陈旧请求不触发投影重建或旧档去重。
			e.field = nil
			return nil
		}
		if req.all {
			if err := deleteRigSettingsTx(ctx, tx, parent, "key LIKE 'rebait:%' OR key LIKE 'refill:%'"); err != nil {
				return err
			}
		} else if branch >= 0 {
			if err := deleteRigSettingsTx(ctx, tx, parent, "key=?", fmt.Sprintf("rebait:%d", branch)); err != nil {
				return err
			}
		}
		rebuild := false
		for _, c := range targets {
			if !req.all && branch < 0 && c.Slot == catBait {
				if err := deleteRigSettingsTx(ctx, tx, parent, "key=?", fmt.Sprintf("rebait:%d", c.Ordinal)); err != nil {
					return err
				}
			}
			e.release(c.GUID)
			if e.field == nil {
				if err := expectOne(tx.ExecContext(ctx, "DELETE FROM rig_component WHERE rig_guid=? AND slot=? AND ordinal=? AND guid=?", parent, c.Slot, c.Ordinal, c.GUID)); err != nil {
					return err
				}
				if handitemWireClasses[e.parent.WireClass] {
					if len(e.fields) <= handitemLoadedIdx || e.fields[handitemLoadedIdx].Op != "OPTGUID" {
						return fmt.Errorf("装填引用字段无效")
					}
					e.fields[handitemLoadedIdx].Hex = ""
					e.changed = true
				}
			} else if special, ok := categorySlotField[c.Slot]; ok {
				e.fields[fieldIdxByCS(e.parent.WireClass, special)] = proto.Field{Op: "OPTGUID"}
				e.changed = true
			} else {
				delete(e.comps, rigCompKey(c.Slot, c.Ordinal))
				rebuild = true
			}
		}
		if rebuild {
			stored := e.field.Val
			e.field.Op = "VAL"
			e.field.Val = rigF5Rebuild(stored, name, rt, e.comps, rigF5Depth(stored, name, rt), rigClipOf(stored))
			e.changed = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []*rigDetachResult
	for _, rel := range released {
		r := &rigDetachResult{CompGUID: rel.GUID, SourceGUID: rel.SourceGUID, SourceTree: rel.SourceTree, ReturnedTree: rel.ReturnTree}
		if !rel.Returned {
			r.DeletedGUID = rel.GUID
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Server) bumpRodVersion(ctx context.Context, uid int64, guid string) error {
	tx, err := beginRigTx(ctx, s.DB)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	row, err := getOwnedItemTx(ctx, tx, uid, guid)
	if err != nil {
		return err
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		return err
	}
	if err := updateItemFieldsTx(ctx, s.DB, tx, row, fields); err != nil {
		return err
	}
	return tx.Commit()
}
