package gameserver

// 17/15 收线速度（路亚族）持久化回归。
// 2026-11-07 抓包：客户端调“收线速度”发 17/15（f5.f7），调“摩擦”发 17/14（f5.f6）。
// 服务端此前只处理 17/14，17/15 的值被直接丢弃，重登后速度回到默认。

import (
	"context"
	"sync"
	"testing"

	"rf4server/internal/logging"
	"rf4server/internal/proto"
	"rf4server/internal/store"
)

func setReelSpeed(t *testing.T, sess *Session, guid string, speed uint32) {
	t.Helper()
	tree := proto.Args524(proto.Guid(guid), proto.U32(speed))
	body, handled := hRodSetSpeed(&Ctx{Sess: sess, Main: 17, Sub: 15, Tree: tree,
		DecodeOK: true, Log: logging.Discard()})
	if !handled || len(body) != 0 {
		t.Errorf("17/15 处理失败: handled=%v body=%d", handled, len(body))
	}
}

func checkReelSpeed(t *testing.T, srv *Server, guid string, want int64) {
	t.Helper()
	saved, ok := srv.rodReelSpeedSetting(t.Context(), guid)
	if !ok {
		t.Fatal("重读收线速度失败")
	}
	field := storedRigField(t, srv.DB, guid, 7)
	st := srv.fishingStateForRod(testUID, guid)
	st.mu.Lock()
	live := st.ReelSetting
	st.mu.Unlock()
	t.Logf("rod_setting=%d f5.f7=%d memory=%d", saved, field, live)
	if saved != want || int64(field) != want || live != want {
		t.Fatalf("三处收线速度应均为 %d", want)
	}
}

func TestRodSetSpeedPersists17_15(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, block string }{
		{"normal", ""},
		{"setting", "CREATE TEMP TRIGGER reject_speed BEFORE INSERT ON rod_setting BEGIN SELECT RAISE(ABORT,'reject setting'); END"},
		{"fields", "CREATE TEMP TRIGGER reject_speed BEFORE UPDATE OF fields_json ON item BEGIN SELECT RAISE(ABORT,'reject fields'); END"},
		{"ignored_setting", "CREATE TEMP TRIGGER reject_speed BEFORE UPDATE ON rod_setting BEGIN SELECT RAISE(IGNORE); END"},
		{"ignored_fields", "CREATE TEMP TRIGGER reject_speed BEFORE UPDATE OF fields_json ON item BEGIN SELECT RAISE(IGNORE); END"},
		{"commit", `PRAGMA foreign_keys=ON;
			CREATE TEMP TABLE absent(id INTEGER PRIMARY KEY);
			CREATE TEMP TABLE deferred_check(id INTEGER REFERENCES absent(id) DEFERRABLE INITIALLY DEFERRED);
			CREATE TEMP TRIGGER reject_speed AFTER UPDATE OF fields_json ON item BEGIN INSERT INTO deferred_check VALUES(1); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, db := newRigTestServer(t)
			sess := newProbeSess(srv)
			rod, err := srv.CreateItem(t.Context(), testUID, "feeder_10125_FD360", "backpack", 1)
			if err != nil {
				t.Fatal(err)
			}
			setReelSpeed(t, sess, rod.GUID, 17)
			checkReelSpeed(t, srv, rod.GUID, 17)
			before := mustItem(t, db, rod.GUID)
			if tc.block != "" {
				splitExec(t, db, tc.block)
				setReelSpeed(t, sess, rod.GUID, 41)
				checkReelSpeed(t, srv, rod.GUID, 17)
				if mustItem(t, db, rod.GUID).FieldsJSON != before.FieldsJSON {
					t.Fatal("写入失败后竿字段或版本戳发生变化")
				}
				splitExec(t, db, "DROP TRIGGER reject_speed")
			}
			setReelSpeed(t, sess, rod.GUID, 41)
			checkReelSpeed(t, srv, rod.GUID, 41)
			if baitStackVersion(t, mustItem(t, db, rod.GUID)) <= baitStackVersion(t, before) {
				t.Fatal("成功写入后版本戳未推进")
			}
			// 同一玩家库、全新内存状态，走 14/1 的速度恢复路径。
			fresh, _ := preparedRigServer(db, "rig")
			tree := rigRequestTree(t, proto.Guid(rod.GUID))
			if _, handled := hCastPrepare(&Ctx{Sess: newProbeSess(fresh), Main: 14, Sub: 1,
				Tree: tree, DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}); !handled {
				t.Fatal("14/1 未处理")
			}
			checkReelSpeed(t, fresh, rod.GUID, 41)
		})
	}
}

func TestRodSetSpeedConcurrent(t *testing.T) {
	srv, db := newRigTestServer(t)
	sess := newProbeSess(srv)
	held := baitTestRod(t, srv)
	other := baitTestRod(t, srv)
	setReelSpeed(t, sess, held, 17)
	start := make(chan struct{})
	var writers sync.WaitGroup
	for speed := uint32(31); speed <= 50; speed++ {
		writers.Go(func() {
			<-start
			setReelSpeed(t, sess, other, speed)
		})
	}
	close(start)
	writers.Wait()
	got := storedRigField(t, db, other, 7)
	if got < 31 || got > 50 {
		t.Fatalf("并发写入后速度异常: %d", got)
	}
	checkReelSpeed(t, srv, other, int64(got))
	checkReelSpeed(t, srv, held, 17)
}

func TestRodSetSpeedMissingAndDamagedRig(t *testing.T) {
	srv, db := newRigTestServer(t)
	sess := newProbeSess(srv)
	seedShopRodDef(t, db)
	insertBareRod(t, db, testUID, testShopRodGUID, "feeder_10126_FD390", 5559)
	before := mustItem(t, db, testShopRodGUID)
	setReelSpeed(t, sess, testShopRodGUID, 17)
	row := mustItem(t, db, testShopRodGUID)
	if row.FieldsJSON != before.FieldsJSON || u32Of(srv.defaultRig153(t.Context(), row).Field(7).Num) != 17 {
		t.Fatal("缺少 f5 时应只保存设置并在重建时恢复速度")
	}
	for _, damaged := range []string{"[", `[{}, {}, {}, {}, {}, {"f":"val","v":{"t":"str","v":"bad"}}]`} {
		splitExec(t, db, "UPDATE item SET fields_json=? WHERE guid=?", damaged, testShopRodGUID)
		setReelSpeed(t, sess, testShopRodGUID, 41)
		saved, ok := srv.rodReelSpeedSetting(t.Context(), testShopRodGUID)
		st := srv.stateFor(testUID)
		st.mu.Lock()
		live := st.ReelSetting
		st.mu.Unlock()
		if !ok || saved != 17 || live != 17 || mustItem(t, db, testShopRodGUID).FieldsJSON != damaged {
			t.Fatalf("字段损坏时应保留原值: saved=%d live=%d", saved, live)
		}
	}
}

func TestRodSetDragKeepsReelSpeed(t *testing.T) {
	srv, db := newRigTestServer(t)
	sess := newProbeSess(srv)
	rod := baitTestRod(t, srv)
	setReelSpeed(t, sess, rod, 41)
	st := srv.fishingStateForRod(testUID, rod)
	for _, drag := range []uint32{29, 0} {
		st.mu.Lock()
		st.reelWear.valid = true
		st.mu.Unlock()
		tree := proto.Args524(proto.Guid(rod), proto.U32(drag))
		body, handled := hRodSetDrag(&Ctx{Sess: sess, Main: 17, Sub: 14, Tree: tree, DecodeOK: true, Log: logging.Discard()})
		st.mu.Lock()
		valid := st.reelWear.valid
		st.mu.Unlock()
		saved, ok := srv.rodReelDragSetting(t.Context(), rod)
		if !handled || len(body) != 0 || valid || !ok || saved != int64(drag) || storedRigField(t, db, rod, 6) != drag {
			t.Fatalf("17/14 摩擦档位=%d，保存值=%d 缓存有效=%v handled=%v body=%d", drag, saved, valid, handled, len(body))
		}
		checkReelSpeed(t, srv, rod, 41)
		setReelSpeed(t, sess, rod, 41)
		if storedRigField(t, db, rod, 6) != drag {
			t.Fatal("17/15 覆盖了 f5.f6")
		}
	}
}

// 外玩家竿 GUID 的 17/15 不得产生任何写入（竿设置、f5.f7、会话状态）。
func TestRodSetSpeedRejectsForeignRod(t *testing.T) {
	t.Parallel()
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	rod, err := srv.CreateItem(ctx, testUID, "feeder_10125_FD360", "backpack", 1)
	if err != nil {
		t.Fatalf("创建竿失败: %v", err)
	}
	srv.ensureRig(ctx, testUID, rod.GUID)

	attacker := &Session{ID: 2, Userid: 2000002, Srv: srv, log: logging.Discard()}
	tree := proto.Args524(proto.Guid(rod.GUID), proto.U32(77))
	if _, handled := hRodSetSpeed(&Ctx{Sess: attacker, Main: 17, Sub: 15, Tree: tree,
		DecodeOK: true, Log: logging.Discard()}); !handled {
		t.Fatal("17/15 未处理")
	}

	if got, err := db.GetRodSetting(ctx, rod.GUID, reelSpeedSettingKey); err == nil || got != "" {
		t.Fatalf("外玩家竿被写入收线速度: got=%q err=%v", got, err)
	}
	if field := storedRigField(t, db, rod.GUID, 7); field != 15 {
		t.Fatalf("外玩家竿 f5.f7 被改成 %d，期望保持默认 15", field)
	}
	st := srv.stateFor(attacker.Userid)
	st.mu.Lock()
	speed := st.ReelSetting
	st.mu.Unlock()
	if speed != 0 {
		t.Fatalf("被拒绝的 17/15 改了会话速度: %d", speed)
	}
}

// 外玩家竿 GUID 的 17/14 同样不得写入摩擦档位。
func TestRodSetDragRejectsForeignRod(t *testing.T) {
	t.Parallel()
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	rod, err := srv.CreateItem(ctx, testUID, "feeder_10125_FD360", "backpack", 1)
	if err != nil {
		t.Fatalf("创建竿失败: %v", err)
	}
	srv.ensureRig(ctx, testUID, rod.GUID)

	attacker := &Session{ID: 2, Userid: 2000002, Srv: srv, log: logging.Discard()}
	tree := proto.Args524(proto.Guid(rod.GUID), proto.U32(29))
	if _, handled := hRodSetDrag(&Ctx{Sess: attacker, Main: 17, Sub: 14, Tree: tree,
		DecodeOK: true, Log: logging.Discard()}); !handled {
		t.Fatal("17/14 未处理")
	}

	if got, err := db.GetRodSetting(ctx, rod.GUID, reelDragSettingKey); err == nil || got != "" {
		t.Fatalf("外玩家竿被写入摩擦档位: got=%q err=%v", got, err)
	}
	if field := storedRigField(t, db, rod.GUID, 6); field != 15 {
		t.Fatalf("外玩家竿 f5.f6 被改成 %d，期望保持默认 15", field)
	}
}

// 没有 17/15 保存记录时，14/1 的会话速度应跟新竿 f5.f7 的默认值 15 一致。
func TestCastPrepareDefaultsReelSpeedWithoutSavedSetting(t *testing.T) {
	t.Parallel()
	srv, _ := newRigTestServer(t)
	ctx := context.Background()
	rod, err := srv.CreateItem(ctx, testUID, "tele_10012_tl16", "backpack", 1)
	if err != nil {
		t.Fatalf("创建竿失败: %v", err)
	}
	sess := newProbeSess(srv)
	tree := rigRequestTree(t, proto.Guid(rod.GUID))
	if _, handled := hCastPrepare(&Ctx{Sess: sess, Main: 14, Sub: 1, Tree: tree,
		DecodeOK: true, ExpectResponse: true, Log: logging.Discard()}); !handled {
		t.Fatal("14/1 未处理")
	}
	st := srv.stateFor(testUID)
	st.mu.Lock()
	speed := st.ReelSetting
	st.mu.Unlock()
	if speed != 15 {
		t.Fatalf("无保存记录时会话速度=%d，期望与新竿默认值一致（15）", speed)
	}
}

// storedRigField 读取竿实例 f5 的第 idx 个 u32 字段。
func storedRigField(t *testing.T, db *store.DB, guid string, idx int) uint32 {
	t.Helper()
	row, err := db.GetItemByGUID(context.Background(), guid)
	if err != nil || row == nil {
		t.Fatalf("重读竿实例失败: %v", err)
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		t.Fatal(err)
	}
	fi := fieldIdxByCS(row.WireClass, csRigObject)
	if fi < 0 || fi >= len(fields) || fields[fi].Val == nil || fields[fi].Val.FieldCount() <= idx {
		t.Fatalf("竿实例 f5 缺失 f%d", idx)
	}
	return u32Of(fields[fi].Val.Field(idx).Num)
}

func TestBuildRig153LikePreservesReelSettings(t *testing.T) {
	t.Parallel()
	src := buildRig153Full("rig_Lure", 5, nil, 0, 0, 0, 0)
	src.Fields[6] = proto.Field{Op: "U32", Num: ptrU64(24)}
	src.Fields[7] = proto.Field{Op: "U32", Num: ptrU64(41)}

	got := buildRig153Like(src, "rig_Lure", 5, nil, 0, 0)
	if drag := u32Of(got.Field(6).Num); drag != 24 {
		t.Fatalf("重建钓组把摩擦档位冲成 %d，期望 24", drag)
	}
	if speed := u32Of(got.Field(7).Num); speed != 41 {
		t.Fatalf("重建钓组把收线速度冲成 %d，期望 41", speed)
	}
}

// 存量竿没有 f5 时，登录会走 defaultRig153；已保存的摩擦/速度也要回填。
func TestDefaultRig153RestoresSavedReelSettings(t *testing.T) {
	t.Parallel()
	srv, db := newRigTestServer(t)
	ctx := context.Background()
	seedShopRodDef(t, db)
	insertBareRod(t, db, testUID, testShopRodGUID, "feeder_10126_FD390", 5559)
	if err := db.UpsertRodSetting(ctx, testShopRodGUID, reelDragSettingKey, "24"); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertRodSetting(ctx, testShopRodGUID, reelSpeedSettingKey, "41"); err != nil {
		t.Fatal(err)
	}
	row, err := db.GetItemByGUID(ctx, testShopRodGUID)
	if err != nil || row == nil {
		t.Fatalf("读取竿实例失败: %v", err)
	}
	rig := srv.defaultRig153(ctx, row)
	if drag := u32Of(rig.Field(6).Num); drag != 24 {
		t.Fatalf("缺失 f5 时摩擦档位=%d，期望 24", drag)
	}
	if speed := u32Of(rig.Field(7).Num); speed != 41 {
		t.Fatalf("缺失 f5 时收线速度=%d，期望 41", speed)
	}
}
