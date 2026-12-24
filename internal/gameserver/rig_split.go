package gameserver

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// mountStack 按 n 取用计件物品，n=0 时原件挂装。换装可能先把旧子件并回同一堆，
// 所以退回、取用、父件引用和投影共用一个事务。
func (s *Server) mountStack(ctx context.Context, uid int64, parentGUID, itemGUID string, slot, extra, n int64, opts rigSetOpts) (*rigSetResult, error) {
	hand := n > 0 && opts.HanditemFullStack && !opts.SplitStack
	batch := hand && s.tunableF("handitem_load_one", 1) != 0
	var limit int
	if slot == catLure {
		row, err := s.DB.GetItemByGUID(ctx, itemGUID)
		if err != nil {
			return nil, err
		}
		limit = int(s.baitMountComponentLimit(ctx, parentGUID, row))
	}
	tx, err := beginRigTx(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	current, err := getOwnedItemTx(ctx, tx, uid, parentGUID)
	if err != nil {
		return nil, err
	}
	fields, err := FieldsFromJSON(current.FieldsJSON)
	if err != nil {
		return nil, err
	}
	def, err := store.LookupItemDefForItem(ctx, tx, current)
	if err != nil {
		return nil, err
	}
	rt := defaultRigTypeForDef(def)
	field := rigF5Field(fields, current.WireClass)
	comps := map[int64]rigComp{}
	if field != nil {
		if _, typ, ok := rigIdentity(field.Val); ok {
			rt = typ
		}
		comps = rigCompsOf(field.Val)
		if _, special := categorySlotField[slot]; special {
			for _, rc := range rigProjection(current.WireClass, fields, field.Val) {
				if rc.Slot == slot {
					comps[rigCompKey(slot, 0)] = rigComp{Category: slot, GUID: rc.GUID}
				}
			}
		}
	} else {
		if fieldIdxByCS(current.WireClass, csRigObject) >= 0 {
			return nil, fmt.Errorf("竿缺少钓组字段")
		}
		rows, err := s.DB.ListRigComponentsTx(ctx, tx, parentGUID)
		if err != nil {
			return nil, err
		}
		for _, rc := range rows {
			comps[rigCompKey(rc.Slot, rc.Ordinal)] = rigComp{Category: rc.Slot, Ordinal: rc.Ordinal, GUID: rc.GUID, Extra: rc.Extra}
		}
	}
	if len(uniqueIndices(slotIndicesFor(rt, slot))) >= 2 {
		limit = 0
	}
	ordinal, oldGUID := selectRigTarget(comps, rt, slot, itemGUID, extra, limit)
	res := &rigSetResult{}
	// 手持工具只有一个装填引用。换品类时旧弹药不在新物品的槽位中。
	if hand && handitemWireClasses[current.WireClass] {
		oldGUID = handitemLoadedGUIDFromRow(current)
		ordinal = 0
		if oldGUID != "" && oldGUID != itemGUID {
			if err := expectOne(tx.ExecContext(ctx, "DELETE FROM rig_component WHERE rig_guid=? AND guid=?", parentGUID, oldGUID)); err != nil {
				return nil, err
			}
		}
	}
	var prev *rigReleased
	if oldGUID != "" && oldGUID != itemGUID {
		prev, err = s.releaseRigComponentTx(ctx, tx, current, oldGUID)
		if err != nil {
			return nil, err
		}
		if prev == nil && n > 0 {
			return nil, fmt.Errorf("旧组件归属已变化")
		}
	}
	src, err := getOwnedItemTx(ctx, tx, uid, itemGUID)
	if err != nil {
		return nil, err
	}
	if oldGUID == itemGUID && (src.Container != "rig" || src.RigGUID != parentGUID) {
		return nil, fmt.Errorf("重挂物品归属已变化")
	}
	if oldGUID != itemGUID && (src.Container != "backpack" || src.RigGUID != "") {
		return nil, fmt.Errorf("来源堆已不在背包")
	}
	var childFields []proto.Field
	if n > 0 {
		childFields, err = stackFields(src)
	} else {
		childFields, err = FieldsFromJSON(src.FieldsJSON)
	}
	if err != nil {
		return nil, err
	}
	var take int64
	var source string
	switch {
	case n == 0 || oldGUID == itemGUID: // 已挂载子件重挂，不能再拆分。
	case hand:
		take, source = materializeHanditemChild(src, batch)
	default:
		take, source = splitMountableChild(src, n)
	}
	mounted := src
	if take > 0 {
		mounted, err = s.createMountedChildTx(ctx, tx, src, childFields, parentGUID, source, take, slot)
		if err != nil {
			return nil, err
		}
	} else {
		if err := setMountFields(src, childFields, parentGUID, slot); err != nil {
			return nil, err
		}
		if err := expectOne(tx.ExecContext(ctx, "UPDATE item SET fields_json=?,rig_guid=?,container='rig',slot=? WHERE guid=?", src.FieldsJSON, parentGUID, slot, src.GUID)); err != nil {
			return nil, err
		}
	}
	comp := rigComp{Category: slot, Ordinal: ordinal, GUID: mounted.GUID, Extra: extra}
	if err := s.saveStackMountTx(ctx, tx, current, def, fields, rt, comp, mounted, oldGUID, opts, res); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	res.MountedGUID = mounted.GUID
	if err := s.stackMountSnapshot(ctx, res, prev, current, mounted, src, hand); err != nil {
		// 已提交不能当作装配被拒，保留实际挂载的 GUID，不暴露不完整的增量。
		return &rigSetResult{MountedGUID: mounted.GUID}, fmt.Errorf("装配已提交，快照生成失败: %w", err)
	}
	return res, nil
}

// 普通单件原样挂装。部分拆分才保留来源，整堆挂装避免客户端级联移除子件。
func splitMountableChild(src *store.Item, n int64) (int64, string) {
	if src.Qty == 1 {
		return 0, ""
	}
	if n >= src.Qty {
		return src.Qty, ""
	}
	return max(n, 1), src.GUID
}

// 一发最多五颗香煮成饵，其他窝料一份。装填和扣料共用这个上限。
func handitemBatchSize(itemID string) int64 {
	if isBoilItemID(itemID) {
		return 5
	}
	return 1
}

// 手持工具即使只剩一份也要创建子件。仅在原堆还有余量时保留其 GUID。
func materializeHanditemChild(src *store.Item, batch bool) (int64, string) {
	if n := handitemBatchSize(src.ItemID); batch && n < src.Qty {
		return n, src.GUID
	}
	return src.Qty, ""
}

func stackFields(row *store.Item) ([]proto.Field, error) {
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		return nil, err
	}
	qty, ok := itemStackQtyValue(row.WireClass, fields)
	if !ok || row.Qty <= 0 || int64(qty) != row.Qty {
		return nil, fmt.Errorf("计件数量无效或与库存不符: %s", row.ItemID)
	}
	if metaQtyFamily(row.WireClass) {
		if m := itemQtyFieldIdx(row.WireClass); m < 0 || m >= len(fields) {
			return nil, fmt.Errorf("缺少数量镜像: %s", row.ItemID)
		}
	}
	return fields, nil
}

// buildMountedChild 原地填写从来源 JSON 独立解析的 fields，返回尚未入库的子件。
// 取量和来源引用由调用方决定。写回来源时仍使用 src 的原始快照。
func buildMountedChild(src *store.Item, fields []proto.Field, parent, source string, take, slot int64) (*store.Item, error) {
	child := &store.Item{
		GUID: NewItemGUID(), UID: src.UID, ItemID: src.ItemID, NumericID: src.NumericID,
		WireClass: src.WireClass, TypeID: src.TypeID, Qty: take,
		Durability: src.Durability, Workmanship: src.Workmanship, CreatedTS: float64(time.Now().Unix()),
	}
	if !setStackCountFields(src.WireClass, fields, take) {
		return nil, fmt.Errorf("无法设置子件数量")
	}
	for cs, value := range map[string]string{csGUID: child.GUID, csSplitSource: source} {
		idx := fieldIdxByCS(src.WireClass, cs)
		// 转环、沉子等计件类没有来源堆字段。已声明的字段仍须校验快照布局。
		if cs == csSplitSource && idx < 0 {
			continue
		}
		if idx < 0 || idx >= len(fields) || (fields[idx].Op != "GUID16" && fields[idx].Op != "OPTGUID") {
			return nil, fmt.Errorf("子件缺少字段 %s", cs)
		}
		fields[idx].Hex = value
	}
	if c := fieldIdxByCS(src.WireClass, csCreated); c >= 0 && c < len(fields) {
		fields[c].Num = ptrU64(uint64(netTicksNow()))
	}
	if err := setMountFields(child, fields, parent, slot); err != nil {
		return nil, err
	}
	return child, nil
}

func (s *Server) createMountedChildTx(ctx context.Context, tx *sql.Tx, src *store.Item, fields []proto.Field, parent, source string, take, slot int64) (*store.Item, error) {
	child, err := buildMountedChild(src, fields, parent, source, take, slot)
	if err != nil {
		return nil, err
	}
	if err := store.InheritItemOriginTx(ctx, tx, src, child); err != nil {
		return nil, err
	}
	if err := insertItemTx(ctx, tx, child); err != nil {
		return nil, err
	}
	if err := cloneGroundbaitRecipeTx(ctx, tx, src.GUID, child.GUID, take == src.Qty); err != nil {
		return nil, err
	}
	if take == src.Qty {
		if err := expectOne(tx.ExecContext(ctx, "DELETE FROM item WHERE guid=?", src.GUID)); err != nil {
			return nil, err
		}
		src.Qty = 0
	} else if err := s.setStackCountTx(ctx, tx, src, src.Qty-take); err != nil {
		return nil, err
	}
	return child, nil
}

func setMountFields(row *store.Item, fields []proto.Field, parent string, slot int64) error {
	p := fieldIdxByCS(row.WireClass, csParent)
	if p < 0 || p >= len(fields) || (fields[p].Op != "OPTGUID" && fields[p].Op != "GUID16") {
		return fmt.Errorf("挂装物品父件字段无效")
	}
	fields[p].Hex = parent
	if i := fieldIdxByCS(row.WireClass, csSlotEnum); i >= 0 && i < len(fields) && fieldOpAt(row.WireClass, i) == "BYTE" {
		fields[i].Num = ptrU64(4)
	}
	bumpCreatedTicks(fields, row.WireClass)
	fj, err := FieldsToJSON(fields)
	if err != nil {
		return err
	}
	row.FieldsJSON, row.RigGUID, row.Container, row.Slot = fj, parent, "rig", slot
	return nil
}

// releaseRigComponentTx 只处理可退还的组件。事务内重读，不能用调用者缓存的余量。
func (s *Server) releaseRigComponentTx(ctx context.Context, tx *sql.Tx, parent *store.Item, guid string) (*rigReleased, error) {
	old, err := getItemTx(ctx, tx, guid)
	// 竿坯等物化件只有派生 GUID。旧档也可能保留已退包组件的引用。
	// 清除这些引用时没有库存需要退回。
	if err == sql.ErrNoRows || (err == nil && old.UID == parent.UID && old.Container == "backpack" && old.RigGUID == "") {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取组件 %s: %w", shortGUID(guid), err)
	}
	if old.UID != parent.UID || old.Container != "rig" || old.RigGUID != parent.GUID {
		return nil, fmt.Errorf("组件 %s 归属已变化", shortGUID(guid))
	}
	source, err := s.refundSplitChildTx(ctx, tx, old)
	if err != nil {
		return nil, fmt.Errorf("退回组件 %s: %w", shortGUID(guid), err)
	}
	if source != "" {
		return &rigReleased{GUID: guid, SourceGUID: source}, nil
	}
	if err := s.detachComponentToBackpackTx(ctx, tx, old); err != nil {
		return nil, fmt.Errorf("组件 %s 退包: %w", shortGUID(guid), err)
	}
	return &rigReleased{GUID: guid, Returned: true}, nil
}

// 空来源、原堆已用完或已移出背包时独立退包。查询故障不能当作原堆不存在。
func (s *Server) refundSplitChildTx(ctx context.Context, tx *sql.Tx, old *store.Item) (string, error) {
	source := splitSourceGUID(old)
	if len(source) != 32 || !validRigGUID(source) || source == old.GUID {
		return "", nil
	}
	def, err := store.LookupItemDefForItem(ctx, tx, old)
	if err != nil {
		return "", err
	}
	if !countableCategories[def.Category] {
		return "", nil
	}
	src, err := getOwnedItemTx(ctx, tx, old.UID, source)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取来源 %s: %w", shortGUID(source), err)
	}
	if src.NumericID != old.NumericID || src.Container != "backpack" || src.RigGUID != "" || src.Qty <= 0 {
		return "", nil
	}
	if def.Origin != nil {
		if src.ItemID != old.ItemID {
			return "", nil
		}
		ok, err := def.Origin.CanMerge(ctx, tx, src.GUID)
		if err != nil || !ok {
			return "", err
		}
	}
	if _, err := stackFields(src); err != nil {
		return "", err
	}
	if _, err := stackFields(old); err != nil {
		return "", err
	}
	if old.Qty > bundleQuantityLimit(src.WireClass)-src.Qty {
		return "", fmt.Errorf("来源数量溢出")
	}
	if err := s.setStackCountTx(ctx, tx, src, src.Qty+old.Qty); err != nil {
		return "", fmt.Errorf("回填来源 %s: %w", shortGUID(source), err)
	}
	if err := expectOne(tx.ExecContext(ctx, "DELETE FROM item WHERE guid=?", old.GUID)); err != nil {
		return "", fmt.Errorf("删除子件: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM container_slot WHERE guid=?", old.GUID); err != nil {
		return "", err
	}
	var linked bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM container_slot WHERE guid=?)", old.GUID).Scan(&linked); err != nil {
		return "", err
	}
	if linked {
		return "", fmt.Errorf("子件容器引用未清理")
	}
	if err := deleteMountRecipeTx(ctx, tx, old.GUID); err != nil {
		return "", fmt.Errorf("清理子件配方: %w", err)
	}
	return source, nil
}

// releaseTree 只在提交后读取最终数量，同一来源的多个子件不会推送中间值。
func (s *Server) releaseTree(ctx context.Context, rel *rigReleased) error {
	guid := rel.SourceGUID
	if rel.Returned {
		guid = rel.GUID
	}
	row, err := s.DB.GetItemByGUID(ctx, guid)
	if err != nil {
		return err
	}
	tree, err := s.itemTree(ctx, row)
	if err != nil {
		return err
	}
	if rel.Returned {
		rel.ReturnTree = tree
	} else {
		rel.SourceTree = tree
	}
	return nil
}

func (s *Server) saveStackMountTx(ctx context.Context, tx *sql.Tx, parent *store.Item, def *store.ItemDef, fields []proto.Field, rt int64, comp rigComp, mounted *store.Item, oldGUID string, opts rigSetOpts, res *rigSetResult) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rig WHERE guid=?)", parent.GUID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if err := expectOne(tx.ExecContext(ctx, `INSERT INTO rig(guid,uid,rig_type,name,fields_json,created_ts)
 VALUES(?,?,?,'','{}',?)`, parent.GUID, parent.UID, rt, float64(time.Now().Unix()))); err != nil {
			return err
		}
	}
	field := rigF5Field(fields, parent.WireClass)
	if field == nil {
		if opts.ParentType == familyHanditem && handitemWireClasses[parent.WireClass] {
			if len(fields) <= handitemLoadedIdx || fields[handitemLoadedIdx].Op != "OPTGUID" {
				return fmt.Errorf("装填引用字段无效")
			}
			fields[handitemLoadedIdx].Hex = comp.GUID
			if err := updateItemFieldsTx(ctx, s.DB, tx, parent, fields); err != nil {
				return err
			}
		}
		return expectOne(tx.ExecContext(ctx, `INSERT INTO rig_component(rig_guid,slot,ordinal,guid,extra) VALUES(?,?,?,?,?)
   ON CONFLICT(rig_guid,slot,ordinal) DO UPDATE SET guid=excluded.guid,extra=excluded.extra`, parent.GUID, comp.Category, comp.Ordinal, comp.GUID, comp.Extra))
	}
	e := &rigEdit{parent: parent, fields: fields, field: field, changed: true}
	if special, ok := categorySlotField[comp.Category]; ok {
		idx := fieldIdxByCS(parent.WireClass, special)
		if idx < 0 || idx >= len(fields) {
			return fmt.Errorf("竿缺少专用装配字段")
		}
		fields[idx] = proto.Field{Op: "OPTGUID", Hex: comp.GUID}
		var err error
		res.Released, err = s.saveRigEditTx(ctx, tx, e)
		return err
	}
	stored := field.Val
	name, _, _ := rigIdentity(stored)
	if name == "" {
		name = rigNameForType(rt)
	}
	depth := rigF5Depth(stored, name, rt)
	comps := rigCompsOf(stored)
	placeRigComponent(comps, rt, comp, e.release)
	if comp.Category == catLure && marineHookSlotLure(rt, comp.Extra) {
		// 弓角自带钩。只退回同支线 300–302 的拟饵/海饵，保留 325–327 的吸引成分。
		branch := comp.Extra - 250
		for key, c := range comps {
			if c.Extra != 300+branch || (c.Category != catLure && c.Category != catBait) {
				continue
			}
			delete(comps, key)
			e.release(c.GUID)
			if err := deleteRigSettingsTx(ctx, tx, parent.GUID, "key=?", "bait_hook:"+c.GUID); err != nil {
				return err
			}
		}
		if err := deleteRigSettingsTx(ctx, tx, parent.GUID, "key=?", fmt.Sprintf("rebait:%d", branch)); err != nil {
			return err
		}
	}
	if !rigTypeFitsInstalledComps(rt, comps) {
		var explicit bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rod_setting WHERE guid=? AND key='rig_type_explicit' AND value='1')", parent.GUID).Scan(&explicit); err != nil {
			return err
		}
		if !explicit {
			if fitted, ok := fitMountedRig(def, comps); ok {
				rt = fitted
				if mapped := rigNameForType(rt); mapped != "" {
					name = mapped
				}
				if err := expectOne(tx.ExecContext(ctx, "UPDATE rig SET rig_type=? WHERE guid=?", rt, parent.GUID)); err != nil {
					return err
				}
			}
		}
	}
	field.Op = "VAL"
	field.Val = rigF5Rebuild(stored, name, rt, comps, depth, rigClipOf(stored))
	released, err := s.saveRigEditTx(ctx, tx, e)
	if err != nil {
		return err
	}
	for _, rel := range released {
		if rel.GUID == comp.GUID {
			return fmt.Errorf("新组件槽位冲突")
		}
	}
	res.Released = released
	if comp.Category != catBait && comp.Category != catLure {
		return nil
	}
	if comp.Category == catBait && !opts.KeepRebait {
		if err := deleteRigSettingsTx(ctx, tx, parent.GUID, "key=?", fmt.Sprintf("rebait:%d", comp.Ordinal)); err != nil {
			return err
		}
	}
	var oldHook string
	err = tx.QueryRowContext(ctx, "SELECT value FROM rod_setting WHERE guid=? AND key=?", parent.GUID, "bait_hook:"+oldGUID).Scan(&oldHook)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	ordinal := comp.Ordinal
	var hook string
	if comp.Category == catLure && hasFixedMarineBaitSlots(rt) {
		hook, err = activeLureHook(ctx, tx, mounted)
		if err != nil {
			return err
		}
		if hook == "" {
			if branch, ok := fixedMarineBranchOrdinal(rt, catLure, comp.Extra); ok {
				ordinal = branch
			} else if marineHookSlotLure(rt, comp.Extra) {
				return deleteRigSettingsTx(ctx, tx, parent.GUID, "key=?", "bait_hook:"+comp.GUID)
			}
		}
	}
	if hook == "" {
		hook = mountedBaitHook(rigCompsOf(field.Val), oldHook, ordinal)
	}
	if hook != "" {
		return expectOne(tx.ExecContext(ctx, `INSERT INTO rod_setting(guid,key,value,updated_ts) VALUES(?,?,?,?)
   ON CONFLICT(guid,key) DO UPDATE SET value=excluded.value,updated_ts=excluded.updated_ts`, parent.GUID, "bait_hook:"+comp.GUID, hook, float64(time.Now().Unix())))
	}
	return nil
}

func (s *Server) stackMountSnapshot(ctx context.Context, res *rigSetResult, prev *rigReleased, parent, mounted, src *store.Item, hand bool) error {
	var snapshotErr error
	tree := func(row *store.Item) *proto.Value {
		t, err := s.itemTree(ctx, row)
		if err != nil {
			snapshotErr = err
		}
		return t
	}
	fill := func(rel *rigReleased) {
		if err := s.releaseTree(ctx, rel); err != nil {
			snapshotErr = err
		}
	}
	source := func() {
		if mounted == src {
			return
		}
		if src.Qty == 0 {
			res.RemovedGUIDs = append(res.RemovedGUIDs, src.GUID)
		} else {
			res.SourceGUID = src.GUID
			res.SourceTree = tree(src)
			res.UpdatedTrees = append(res.UpdatedTrees, res.SourceTree)
		}
	}
	if hand {
		source()
	}
	for _, rel := range res.Released {
		fill(rel)
		if !rel.Returned {
			// 联动卸下的拆分子件已并回来源堆，客户端也要移除旧实例。
			res.RemovedGUIDs = append(res.RemovedGUIDs, rel.GUID)
		}
	}
	if prev != nil {
		if prev.Returned {
			fill(prev)
			res.ReplacedToBackpack = prev.GUID
			res.UpdatedTrees = append(res.UpdatedTrees, prev.ReturnTree)
		} else {
			res.RemovedGUIDs = append(res.RemovedGUIDs, prev.GUID)
			if prev.SourceGUID != src.GUID {
				fill(prev)
				res.UpdatedTrees = append(res.UpdatedTrees, prev.SourceTree)
				res.Released = append([]*rigReleased{prev}, res.Released...)
			}
		}
	}
	if !hand {
		source()
	}
	if mounted != src || len(splitSourceGUID(mounted)) == 32 {
		res.AddedTrees = []*proto.Value{tree(mounted)}
	} else {
		res.UpdatedTrees = append([]*proto.Value{tree(mounted)}, res.UpdatedTrees...)
	}
	res.UpdatedTrees = append(res.UpdatedTrees, tree(parent))
	res.UpdatedTrees = append(res.UpdatedTrees, releasedReturnTrees(res.Released)...)
	return snapshotErr
}
