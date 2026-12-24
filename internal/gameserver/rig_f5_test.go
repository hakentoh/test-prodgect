package gameserver

import (
	"reflect"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// 按协议字段独立列出预期值，包含 BYTE 类型、空的 args(81) 和组件顺序。
func goldenRigF5(name string, rt, depth, clip, drag, speed, sel, avail uint64, items ...*proto.Value) *proto.Value {
	if items == nil {
		items = []*proto.Value{}
	}
	return proto.Obj("gbbhdkefnkn", 153,
		proto.FStr("STR", proto.S(name)), proto.FNum("BYTE", rt),
		proto.FVal("VAL", proto.Args(proto.S("81"), items...)), proto.FNum("U32", 0),
		proto.FNum("U32", depth), proto.FNum("U32", clip),
		proto.FNum("U32", drag), proto.FNum("U32", speed),
		proto.FNum("U32", sel), proto.FNum("U32", avail))
}

func checkRigF5(t *testing.T, got, want *proto.Value) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("f5 = %+v\nwant %+v", treeToPy(got), treeToPy(want))
	}
}

func TestRigF5Golden(t *testing.T) {
	const hook = "12000000000000000000000000000001"
	const bait = "27000000000000000000000000000001"
	comps := map[int64]rigComp{27: {GUID: bait, Extra: 350}, 12: {GUID: hook, Extra: 250}}
	checkRigF5(t, buildRig153Like(nil, "", 1, comps, 120, -4),
		goldenRigF5("rig_FloatSimple", 1, 120, 0, 15, 15, 0, 0xffffffff,
			proto.Obj("gcfcdnfmnbh", 152, proto.FNum("BYTE", 12), proto.FGuid(hook), proto.FNum("U32", 250)),
			proto.Obj("gcfcdnfmnbh", 152, proto.FNum("BYTE", 27), proto.FGuid(bait), proto.FNum("U32", 350))))
	checkRigF5(t, buildRig153Like(proto.U32(1), "rig_Lure", 5, nil, 0, 11000),
		goldenRigF5("rig_Lure", 5, 0, 10000, 15, 15, 0, 0xffffffff))

	src := goldenRigF5("legacy", 1, 100, 31, 17, 14, 16384, 16384)
	src.Fields[1].Num = nil
	popup := buildRig153Like(src, "rig_BottomPopup", 26, nil, 137, 0)
	checkRigF5(t, popup, goldenRigF5("rig_BottomPopup", 26, 137, 0, 17, 14, 16384, 64512))
	checkRigF5(t, buildRig153Like(popup, "chod", 28, nil, 112, 3),
		goldenRigF5("chod", 28, 112, 3, 17, 14, 16384, 64512))
	checkRigF5(t, buildRig153Like(popup, "bottom", 13, nil, 112, 31),
		goldenRigF5("bottom", 13, 112, 31, 17, 14, 0, 126))
	checkRigF5(t, buildRig153Like(popup, "simple", 12, nil, 0, 31),
		goldenRigF5("simple", 12, 0, 31, 17, 14, 16384, 0xffffffff))
	checkRigF5(t, buildRig153Like(src, "unknown", 99, nil, 0, 0),
		goldenRigF5("unknown", 99, 0, 0, 17, 14, 16384, 16384))
	src.Fields[7].Num = nil
	src.Fields[9].Num = ptrU64(0)
	checkRigF5(t, buildRig153Like(src, "unknown", 99, nil, 0, 0),
		goldenRigF5("unknown", 99, 0, 0, 17, 15, 16384, 0xffffffff))
}

// 预置未来的 created，单次写回必须恰好 +1，避免依赖测试执行速度。
func seedRigF5(t *testing.T, s *Server, rod string, f5 *proto.Value) *store.Item {
	t.Helper()
	row := mustItem(t, s.DB, rod)
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	fields[fieldIdxByCS(row.WireClass, csCreated)].Num = ptrU64(900000000000000000)
	fields[fieldIdxByCS(row.WireClass, csRigObject)] = proto.FVal("VAL", f5)
	if err := s.saveItemFields(t.Context(), row, fields); err != nil {
		t.Fatal(err)
	}
	return mustItem(t, s.DB, rod)
}

func checkRigF5Write(t *testing.T, s *Server, before *store.Item, want *proto.Value) *store.Item {
	t.Helper()
	return checkRigF5Writes(t, s, before, want, 1)
}

func checkRigF5Writes(t *testing.T, s *Server, before *store.Item, want *proto.Value, writes uint64) *store.Item {
	t.Helper()
	row := mustItem(t, s.DB, before.GUID)
	checkRigF5(t, rigStoredF5(t, row), want)
	if got, expected := baitStackVersion(t, row), baitStackVersion(t, before)+writes; got != expected {
		t.Fatalf("created = %d, want %d", got, expected)
	}
	return row
}

func checkRigF5Projection(t *testing.T, s *Server, rod string, want ...*store.RigComponent) {
	t.Helper()
	got, err := s.DB.ListRigComponents(t.Context(), rod)
	if err != nil || len(got) != len(want) {
		t.Fatalf("rig_component 行数 = %d, want %d, err=%v", len(got), len(want), err)
	}
	for i := range want {
		if *got[i] != *want[i] {
			t.Fatalf("rig_component[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRigF5Settings(t *testing.T) {
	s, db := newRigTestServer(t)
	rod := baitTestRod(t, s)
	ctx := t.Context()
	src := goldenRigF5("rig_Lure", 5, 0, 21, 17, 14, 4, 126)
	src.Fields[1].Num = nil
	before := seedRigF5(t, s, rod, src)
	row := *before
	if !s.rodRigSetClipRow(ctx, &row, 12345) || row.FieldsJSON != before.FieldsJSON {
		t.Fatal("设置轮管卡失败或改写了入参")
	}
	checkRigF5Write(t, s, before, goldenRigF5("rig_Lure", 12, 0, 10000, 17, 14, 4, 0xffffffff))
	before = seedRigF5(t, s, rod, src)
	row = *before
	if !s.rodRigSetDepthRow(ctx, &row, 153) || row.FieldsJSON != before.FieldsJSON {
		t.Fatal("设置深度失败或改写了入参")
	}
	after := checkRigF5Write(t, s, before, goldenRigF5("rig_Lure", 12, 153, 21, 17, 14, 4, 0xffffffff))

	if _, err := db.SQL.ExecContext(ctx, "CREATE TRIGGER fail_write BEFORE UPDATE OF fields_json ON item BEGIN SELECT RAISE(ABORT,'fail'); END"); err != nil {
		t.Fatal(err)
	}
	if !s.rodRigSetClipRow(ctx, after, 48) || s.rodRigSetDepthRow(ctx, after, 123) {
		t.Fatal("写失败时轮管卡返回 true，深度返回 false")
	}
	if mustItem(t, db, rod).FieldsJSON != after.FieldsJSON {
		t.Fatal("失败写入改变了竿快照")
	}
}

func TestRigF5Live(t *testing.T) {
	s, db := newRigTestServer(t)
	rod, err := s.CreateItem(t.Context(), 1000001, "spin_10001_S60L", "backpack", 1)
	if err != nil {
		t.Fatal(err)
	}
	src := goldenRigF5("legacy", 12, 200, 27, 17, 14, 4, 126)
	before := seedRigF5(t, s, rod.GUID, src)
	if err := db.UpsertRodSetting(t.Context(), rod.GUID, reelClipSettingKey, "42"); err != nil {
		t.Fatal(err)
	}
	checkRigF5(t, s.liveRig153(t.Context(), before, src), goldenRigF5("rig_Lure", 5, 0, 42, 17, 14, 4, 126))
	if mustItem(t, db, rod.GUID).FieldsJSON != before.FieldsJSON {
		t.Fatal("渲染改变了竿快照")
	}
}

func TestRigF5BaitWrites(t *testing.T) {
	ctx := t.Context()
	s, db := newRigTestServer(t)
	rod := baitTestRod(t, s)
	hook := mountHookForBaitTest(t, s, rod, 0)
	_, bait := baitTestMount(t, s, rod, "worm_01", 3, 350)
	h := rigCompObj(catHook, rigComp{GUID: hook, Extra: 250})
	b := rigCompObj(catBait, rigComp{GUID: bait, Extra: 350})
	src := goldenRigF5("rig_Lure", 5, 0, 27, 17, 14, 4, 126, h, b)
	src.Fields[1].Num = nil
	before := seedRigF5(t, s, rod, src)
	if err := s.reconcileRigProjection(ctx, rod); err != nil {
		t.Fatal(err)
	}
	parent := *before
	tx, err := db.SQL.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := removeConsumedRigReferenceTx(ctx, db, tx, &parent, bait); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	want := goldenRigF5("rig_Lure", 0, 100, 27, 17, 14, 4, 126, h)
	after := checkRigF5Write(t, s, before, want)
	if after.FieldsJSON != parent.FieldsJSON {
		t.Fatal("事务写入没有同步 parent.FieldsJSON")
	}
	// 单独移除引用不刷新投影，随后按钩排序才会替换投影。
	hookRow := &store.RigComponent{Slot: catHook, GUID: hook, Extra: 250}
	baitRow := &store.RigComponent{Slot: catBait, GUID: bait, Extra: 350}
	checkRigF5Projection(t, s, rod, hookRow, baitRow)
	src.Fields[2].Val.Items = []*proto.Value{h}
	before = seedRigF5(t, s, rod, src)
	if _, err := db.SQL.ExecContext(ctx, "CREATE TRIGGER fail_projection BEFORE INSERT ON rig_component BEGIN SELECT RAISE(ABORT,'fail'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.orderBaitsByHook(ctx, 1000001, rod); err == nil || mustItem(t, db, rod).FieldsJSON != before.FieldsJSON {
		t.Fatal("投影写入失败应回滚 f5 和版本戳并返回错误")
	}
	checkRigF5Projection(t, s, rod, hookRow, baitRow)
	if _, err := db.SQL.ExecContext(ctx, "DROP TRIGGER fail_projection"); err != nil {
		t.Fatal(err)
	}
	if err := s.orderBaitsByHook(ctx, 1000001, rod); err != nil {
		t.Fatal(err)
	}
	checkRigF5Write(t, s, before, want)
	checkRigF5Projection(t, s, rod, hookRow)
}

func TestRigF5Refill(t *testing.T) {
	ctx := t.Context()
	s, rod, _, _, child := refillFixture(t, false, 4)
	src := rigStoredF5(t, mustItem(t, s.DB, rod))
	src.Fields[0] = proto.FStr("STR", proto.S("rig_Lure"))
	src.Fields[1].Num = nil
	src.Fields[4].Num = ptrU64(0)
	src.Fields[5].Num = ptrU64(27)
	src.Fields[6].Num = ptrU64(17)
	src.Fields[7].Num = ptrU64(14)
	seedRigF5(t, s, rod, src)
	if _, err := s.consumeBaitEvent(ctx, 1000001, rod, "use", []string{child}, true); err != nil {
		t.Fatal(err)
	}
	empty := rigStoredF5(t, mustItem(t, s.DB, rod))
	empty.Fields[1].Num = nil
	empty.Fields[4].Num = ptrU64(0)
	before := seedRigF5(t, s, rod, empty)
	change, err := s.reloadSlotBait(ctx, 1000001, rod)
	if err != nil || len(change.Updated) != 4 {
		t.Fatalf("补饵: %+v, err=%v", change, err)
	}
	replacement := change.Updated[2]
	var rows []*store.RigComponent
	for _, item := range src.Fields[2].Val.Items {
		if item.Fields[1].Hex == child {
			item.Fields[1].Hex = replacement
		}
		rows = append(rows, &store.RigComponent{Slot: int64(item.Fields[0].U32()), GUID: item.Fields[1].Hex, Extra: int64(item.Fields[2].U32())})
	}
	src.Fields[1].Num = ptrU64(0)
	src.Fields[4].Num = ptrU64(100)
	checkRigF5Write(t, s, before, src)
	checkRigF5Projection(t, s, rod, rows...)
}

func TestRigF5Assembly(t *testing.T) {
	ctx := t.Context()
	s, db := newRigTestServer(t)
	rod := baitTestRod(t, s)
	hook := mountHookForBaitTest(t, s, rod, 0)
	h := rigCompObj(catHook, rigComp{GUID: hook, Extra: 250})
	src := goldenRigF5("legacy", 12, 0, 27, 17, 14, 4, 126, h, h)
	before := seedRigF5(t, s, rod, src)
	if err := s.reconcileRigProjection(ctx, rod); err != nil {
		t.Fatal(err)
	}
	after := checkRigF5Write(t, s, before, goldenRigF5("legacy", 12, 100, 27, 17, 14, 4, 0xffffffff, h))
	checkRigF5Projection(t, s, rod, &store.RigComponent{Slot: catHook, GUID: hook, Extra: 250})
	if err := s.reconcileRigProjection(ctx, rod); err != nil || mustItem(t, db, rod).FieldsJSON != after.FieldsJSON {
		t.Fatalf("重复投影不应重写竿: %v", err)
	}

	src.Fields[1].Num = nil
	src.Fields[2].Val.Items = []*proto.Value{h}
	before = seedRigF5(t, s, rod, src)
	if s.rigRemoveComponentInstance(ctx, 1000001, rod, catHook, hook, 0) == nil {
		t.Fatal("拆钩失败")
	}
	after = checkRigF5Write(t, s, before, goldenRigF5("legacy", 12, 100, 27, 17, 14, 4, 0xffffffff))
	checkRigF5Projection(t, s, rod)
	rt := int64(5)
	if _, err := s.changeRigType(ctx, 1000001, rod, rt, true); err != nil {
		t.Fatal("换型失败")
	}
	checkRigF5Write(t, s, after, goldenRigF5("rig_Lure", 5, 0, 27, 17, 14, 4, 0xffffffff))
	if got, ok, err := db.GetRigType(ctx, rod); err != nil || !ok || got != rt {
		t.Fatalf("rig_type=%d, ok=%v err=%v", got, ok, err)
	}
}

func TestRigF5Paternoster(t *testing.T) {
	s, _ := newRigTestServer(t)
	rod := paternosterTestRod(t, s)
	lead := paternosterMountRet(t, s, rod, catLead, "sh_leader_40815", 150)
	hook := paternosterMountRet(t, s, rod, catHook, "clas_20163", 250)
	before := seedRigF5(t, s, rod, goldenRigF5("branch", 57, 122, 27, 17, 14, 4, 126,
		rigCompObj(catLead, rigComp{GUID: lead, Extra: 150}), rigCompObj(catHook, rigComp{GUID: hook, Extra: 250})))
	if out, err := s.detachRig(t.Context(), 1000001, rod, rigDetachRequest{slot: catLead, extra: 150, guid: lead}); err != nil || len(out) != 2 {
		t.Fatalf("拆支线: err=%v out=%v", err, out)
	}
	checkRigF5Write(t, s, before, goldenRigF5("branch", 57, 122, 27, 17, 14, 4, 126))
	checkRigF5Projection(t, s, rod)
}

func TestRigF5Damage(t *testing.T) {
	for _, part := range []string{"hook", "line", "rod"} {
		t.Run(part, func(t *testing.T) {
			ctx := t.Context()
			s, db := rigServerWithDB(openItemTestDB(t), "rig")
			rod := baitTestRod(t, s)
			hook := mountHookForBaitTest(t, s, rod, 0)
			src := goldenRigF5("legacy", 12, 0, 27, 17, 14, 4, 126,
				rigCompObj(catHook, rigComp{GUID: hook, Extra: 250}))
			want := goldenRigF5("legacy", 12, 100, 27, 17, 14, 4, 0xffffffff)
			writes := uint64(1)
			var line string
			switch part {
			case "hook":
				// 缺 f1 时事务内会通过 DB 查询竿定义，需要第二个连接。
				db.SQL.SetMaxOpenConns(2)
				src.Fields[1].Num = nil
				want.Fields[0].Str = proto.S("rig_BottomSimple")
			case "line":
				_, line = baitTestMount(t, s, rod, "mono_15095", 1, 0)
			case "rod":
				writes = 2 // 先清耐久，再写钓组。
				want = goldenRigF5("legacy", 12, 100, 27, 15, 15, 0, 0xffffffff)
			}
			before := seedRigF5(t, s, rod, src)
			if err := s.reconcileRigProjection(ctx, rod); err != nil {
				t.Fatal(err)
			}
			var err error
			switch part {
			case "hook":
				_, err = s.breakComponentTx(ctx, 1000001, rod, hook, catHook)
			case "line":
				_, err = s.breakLineTxWithLineOut(ctx, 1000001, rod, line, catLine, 10000)
			case "rod":
				_, err = s.breakRodTx(ctx, 1000001, rod, rod, 0)
			}
			if err != nil {
				t.Fatal(err)
			}
			checkRigF5Writes(t, s, before, want, writes)
			checkRigF5Projection(t, s, rod)
		})
	}
}
