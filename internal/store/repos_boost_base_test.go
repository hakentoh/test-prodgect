package store

import (
	"context"
	"math"
	"path/filepath"
	"testing"

	"rf4server/internal/ecology/baitfirst"
)

// TestRecomputeAutoBoostV2UsesCurrentRules 锁定启动重算脚本 00113 的四条口径：
// 不夹取昼夜四项、普通档基础值取 tunable、手设基础值与手动稀有度重启不被覆盖、可重复执行。
func TestRecomputeAutoBoostV2UsesCurrentRules(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()

	var loc, fishKey string
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT b.loc,b.fish_key
		  FROM fish_active_boost b
		  JOIN brush_weight_preset p ON p.loc=b.loc AND p.fish_key=b.fish_key
		 WHERE b.source LIKE ? AND p.weight>12
		 LIMIT 1`, autoFishActiveBoostPrefix+"%").Scan(&loc, &fishKey); err != nil {
		t.Fatal(err)
	}
	// 脏曲线：单项 2 不在契约 [0,1] 内。夹取版会算成 1，当前口径应为 2。
	const curve = `[2,0,0,0]`
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_ecology(fish_key,diel_curve,enabled) VALUES(?,?,1)
		 ON CONFLICT(fish_key) DO UPDATE SET diel_curve=excluded.diel_curve`, fishKey, curve); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO tunables(key,value,updated_by,updated_ts) VALUES('fish_hotspot_boost_base','20','test',0)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
		t.Fatal(err)
	}

	readBoost := func(loc, fishKey string) float64 {
		var boost float64
		if err := db.SQL.QueryRowContext(ctx,
			`SELECT boost FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&boost); err != nil {
			t.Fatal(err)
		}
		return boost
	}
	if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readBoost(loc, fishKey); got != 10 {
		t.Fatalf("普通档取 tunable 20÷2 应为 10，实得 %v", got)
	}
	if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
		t.Fatalf("重复重算失败: %v", err)
	}
	if got := readBoost(loc, fishKey); got != 10 {
		t.Fatalf("重复重算结果变化: %v", got)
	}

	// 手设基础值 8 写入 boost=8÷2=4；重启重算必须跳过，列和 boost 都不能被打回。
	if err := db.SetFishBoostBase(ctx, loc, fishKey, 8, "tester"); err != nil {
		t.Fatal(err)
	}
	if got := readBoost(loc, fishKey); got != 4 {
		t.Fatalf("手设基础值写入后 boost 应为 4，实得 %v", got)
	}
	if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readBoost(loc, fishKey); got != 4 {
		t.Fatalf("手设基础值被启动重算覆盖: %v", got)
	}
	var base float64
	var manual int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost_base,boost_base_manual FROM fish_active_boost WHERE loc=? AND fish_key=?`,
		loc, fishKey).Scan(&base, &manual); err != nil || base != 8 || manual != 1 {
		t.Fatalf("手设基础值列被改: base=%v manual=%d err=%v", base, manual, err)
	}

	// 手动稀有度同理：rarity_class 与 boost 都不参与自动重算。
	var loc2, fish2 string
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT b.loc,b.fish_key
		  FROM fish_active_boost b
		  JOIN brush_weight_preset p ON p.loc=b.loc AND p.fish_key=b.fish_key
		 WHERE b.source LIKE ? AND p.weight>12 AND NOT (b.loc=? AND b.fish_key=?)
		 LIMIT 1`, autoFishActiveBoostPrefix+"%", loc, fishKey).Scan(&loc2, &fish2); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFishActiveBoostRarity(ctx, loc2, fish2, 1, "tester"); err != nil {
		t.Fatal(err)
	}
	before := readBoost(loc2, fish2)
	if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
		t.Fatal(err)
	}
	var after float64
	var rarity int64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class FROM fish_active_boost WHERE loc=? AND fish_key=?`,
		loc2, fish2).Scan(&after, &rarity); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("手动稀有度行的 boost 被启动重算覆盖: before=%v after=%v", before, after)
	}
	if rarity != 1 {
		t.Fatalf("手动稀有度标记被启动重算覆盖: %d", rarity)
	}
}

// TestRecomputeAutoBoostV2EmptyCurveUsesRealDivision 锁定空曲线回 4 时仍走浮点除法：
// SQLite 里常量 21 与 4 都是整数，不 CAST AS REAL 会得到 5 而不是 5.25。
func TestRecomputeAutoBoostV2EmptyCurveUsesRealDivision(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	var loc, fishKey string
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT b.loc,b.fish_key
		  FROM fish_active_boost b
		  JOIN brush_weight_preset p ON p.loc=b.loc AND p.fish_key=b.fish_key
		 WHERE b.source LIKE ? AND p.weight>12
		 LIMIT 1`, autoFishActiveBoostPrefix+"%").Scan(&loc, &fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_ecology(fish_key,diel_curve,enabled) VALUES(?,'',1)
		 ON CONFLICT(fish_key) DO UPDATE SET diel_curve='',enabled=1`, fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO tunables(key,value,updated_by,updated_ts) VALUES('fish_hotspot_boost_base','21','test',0)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
		t.Fatal(err)
	}
	if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
		t.Fatal(err)
	}
	var boost float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&boost); err != nil {
		t.Fatal(err)
	}
	if boost != 5.25 {
		t.Fatalf("空曲线应按 21÷4=5.25，实得 %v", boost)
	}
}

// TestRecomputeAutoBoostV2MatchesGoDielCurve 锁定启动脚本与 Go 侧 DielCurveSum 对
// 「契约内越界值不夹取」与「契约外脏数据整体回 4」两种情形完全一致，重启不翻面。
func TestRecomputeAutoBoostV2MatchesGoDielCurve(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	var loc, fishKey string
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT b.loc,b.fish_key
		  FROM fish_active_boost b
		  JOIN brush_weight_preset p ON p.loc=b.loc AND p.fish_key=b.fish_key
		 WHERE b.source LIKE ? AND p.weight>12
		 LIMIT 1`, autoFishActiveBoostPrefix+"%").Scan(&loc, &fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO tunables(key,value,updated_by,updated_ts) VALUES('fish_hotspot_boost_base','20','test',0)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
		t.Fatal(err)
	}
	for _, curve := range []string{
		`[0.2,"abc",0.3,0.5]`,   // 非数字项：Go 解析失败 → 4
		`[1e999,0,0,0]`,         // 溢出为 Inf：Go 判定非有限 → 4
		`[null,1,1,1]`,          // null 项：Go 整体回 4，SQL type 非数字也整体回 4
		`[1,false,1,1]`,         // 第 3 轮 P3-2：布尔项两侧都回 4（旧 SQL typeof 把 false 当整数会接受）
		`[true,true,true,true]`, // 全布尔：同上
		`[1,null,1,1]`,          // null 单项：防回归，与上面 null 行同集合
		`[1.5,0.2,0.3,0]`,       // 合法数字但越界：不夹取，照加为 2
		`[1,1,1,1]`,
	} {
		if _, err := db.SQL.ExecContext(ctx,
			`INSERT INTO fish_ecology(fish_key,diel_curve,enabled) VALUES(?,?,1)
			 ON CONFLICT(fish_key) DO UPDATE SET diel_curve=excluded.diel_curve`, fishKey, curve); err != nil {
			t.Fatal(err)
		}
		if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
			t.Fatal(err)
		}
		var boost float64
		if err := db.SQL.QueryRowContext(ctx,
			`SELECT boost FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&boost); err != nil {
			t.Fatal(err)
		}
		want := baitfirst.DefaultHotspotBoost(20, baitfirst.DielCurveSum(curve))
		if boost != want {
			t.Fatalf("curve=%s SQL boost=%v, Go 口径 boost=%v（DielCurveSum=%v）", curve, boost, want, baitfirst.DielCurveSum(curve))
		}
	}
}

// TestBoostBaseMigrationAndPerFish 锁定服务层新增的三列迁移与逐鱼基础值读写：
// 空库能建列、tunable seed 落地、重复迁移幂等、逐鱼基础值只影响该鱼。
func TestBoostBaseMigrationAndPerFish(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "boost-base.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL.Close()
	ctx := context.Background()
	if err := db.Migrate(); err != nil {
		t.Fatalf("首次迁移失败: %v", err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatalf("重复迁移失败（应幂等）: %v", err)
	}

	// 三列与 tunable seed 必须存在。
	cols := map[string]bool{}
	rows, err := db.SQL.QueryContext(ctx, `PRAGMA table_info(fish_active_boost)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, c := range []string{"rarity_override", "boost_base", "boost_base_manual"} {
		if !cols[c] {
			t.Fatalf("缺少列 %s", c)
		}
	}
	if got := db.tunableFloat(ctx, "fish_hotspot_boost_base", 0); got != 15 {
		t.Fatalf("tunable seed 错误: %v", got)
	}

	// 逐鱼基础值：设一条鱼不写 tunable、不碰其它鱼。
	if err := db.SetFishBoostBase(ctx, "lake", "carp", 20, "tester"); err != nil {
		t.Fatal(err)
	}
	if got := db.FishBoostBaseFor(ctx, "lake", "carp"); got != 20 {
		t.Fatalf("逐鱼基础值读回错误: %v", got)
	}
	var tunable string
	if err := db.SQL.QueryRowContext(ctx, `SELECT value FROM tunables WHERE key='fish_hotspot_boost_base'`).Scan(&tunable); err != nil || tunable != "15" {
		t.Fatalf("tunable 被误改: %q err=%v", tunable, err)
	}
}

// TestDielCurveNullMatchesGo 独立锁定审核第 3 条：昼夜曲线含 null 时，
// Go 的 DielCurveSum 与启动重算 SQL 必须都整体回落到四项和 4，重启不翻面。
func TestDielCurveNullMatchesGo(t *testing.T) {
	if got := baitfirst.DielCurveSum(`[null,1,1,1]`); got != 4 {
		t.Fatalf("Go DielCurveSum 遇 null 应回 4，实得 %v", got)
	}
	db, err := Open(filepath.Join(t.TempDir(), "boost-v2-null.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.SQL.Close()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var loc, fishKey string
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT b.loc,b.fish_key FROM fish_active_boost b
		JOIN brush_weight_preset p ON p.loc=b.loc AND p.fish_key=b.fish_key
		WHERE b.source LIKE ? AND p.weight>12 LIMIT 1`, autoFishActiveBoostPrefix+"%").Scan(&loc, &fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_ecology(fish_key,diel_curve,enabled) VALUES(?,?,1)
		 ON CONFLICT(fish_key) DO UPDATE SET diel_curve=excluded.diel_curve`, fishKey, `[null,1,1,1]`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO tunables(key,value,updated_by,updated_ts) VALUES('fish_hotspot_boost_base','20','test',0)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value`); err != nil {
		t.Fatal(err)
	}
	if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
		t.Fatal(err)
	}
	var boost float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&boost); err != nil {
		t.Fatal(err)
	}
	want := baitfirst.DefaultHotspotBoost(20, 4) // 20 ÷ 4 = 5
	if boost != want {
		t.Fatalf("含 null 曲线：SQL boost=%v, want=%v（两侧都按四项和 4）", boost, want)
	}
}

// TestSaveFishPaintKeepsPerFishBoostBase 锁定审核第 4 条的配套：保存一条鱼的鱼群设置
// （触发 refreshAutoFishActiveBoostTx）不能把管理员设过的逐鱼 boost_base 打回缺省 15，
// 重算出的 boost 必须继续按该鱼自己的基础值算。
func TestSaveFishPaintKeepsPerFishBoostBase(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	var loc, fishKey string
	var weight int
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT p.loc,p.fish_key,CAST(p.weight AS INTEGER) FROM brush_weight_preset p
		WHERE p.weight>12 LIMIT 1`).Scan(&loc, &fishKey, &weight); err != nil {
		t.Fatal(err)
	}
	// 先落一条 fish_paint 与自动来源倍率行，再设逐鱼基础值 20（manual=1）。
	p := FishPaint{Loc: loc, FishKey: fishKey, Mode: "global", Weight: weight,
		Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFishBoostBase(ctx, loc, fishKey, 20, "admin"); err != nil {
		t.Fatal(err)
	}
	boostBefore := readBoostValue(t, db, loc, fishKey)
	// 再保存一次（权重不变），refreshAutoFishActiveBoostTx 会用 defaultBoostTx 重算。
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	var base float64
	var manual int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(boost_base,0),COALESCE(boost_base_manual,0)
		   FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&base, &manual); err != nil {
		t.Fatal(err)
	}
	if base != 20 || manual != 1 {
		t.Fatalf("保存鱼群设置后逐鱼基础值被打回: base=%v manual=%v", base, manual)
	}
	boostAfter := readBoostValue(t, db, loc, fishKey)
	if boostAfter != boostBefore {
		t.Fatalf("保存鱼群设置后倍率变了: before=%v after=%v", boostBefore, boostAfter)
	}
}

func readBoostValue(t *testing.T, db *DB, loc, fishKey string) float64 {
	t.Helper()
	var boost float64
	if err := db.SQL.QueryRowContext(t.Context(),
		`SELECT boost FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&boost); err != nil {
		t.Fatal(err)
	}
	return boost
}

// TestPreviewFishBoostMatchesWrite 锁定复审 P2-2：只读预览必须与真实写入同公式，
// 否则服务层 preview 判过、store 用另一套 base 落库，冷格下限校验就失真。
// 两条路径各测一次：base 覆盖（SetFishBoostBase）与 rarity 覆盖（SetFishActiveBoostRarity），
// 含 rarity=0 取消覆盖方向。
func TestPreviewFishBoostMatchesWrite(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	var loc, fishKey string
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT b.loc,b.fish_key FROM fish_active_boost b
		JOIN brush_weight_preset p ON p.loc=b.loc AND p.fish_key=b.fish_key
		WHERE p.weight>12 LIMIT 1`).Scan(&loc, &fishKey); err != nil {
		t.Fatal(err)
	}
	// 固定昼夜曲线，避免依赖种子数据的随机性。
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_ecology(fish_key,diel_curve,enabled) VALUES(?,?,1)
		 ON CONFLICT(fish_key) DO UPDATE SET diel_curve=excluded.diel_curve`, fishKey, `[1,1,1,1]`); err != nil {
		t.Fatal(err)
	}

	// base 覆盖：preview(base=20, rarity=-1) 必须等于 SetFishBoostBase(20) 后读回。
	const newBase = 20.0
	preview := db.PreviewFishBoost(ctx, loc, fishKey, newBase, -1)
	if err := db.SetFishBoostBase(ctx, loc, fishKey, newBase, "test"); err != nil {
		t.Fatal(err)
	}
	if got := readBoostValue(t, db, loc, fishKey); math.Abs(got-preview) > 1e-9 {
		t.Fatalf("base 覆盖 preview=%v 与写入后=%v 不一致", preview, got)
	}

	// rarity 手动档：preview(base=0, rarity=1) 必须等于 SetFishActiveBoostRarity(1) 后读回。
	// 注意此时库内已有 boost_base_manual=1，两路径都应沿用该显式 base。
	previewRarity := db.PreviewFishBoost(ctx, loc, fishKey, 0, 1)
	if err := db.SetFishActiveBoostRarity(ctx, loc, fishKey, 1, "test"); err != nil {
		t.Fatal(err)
	}
	if got := readBoostValue(t, db, loc, fishKey); math.Abs(got-previewRarity) > 1e-9 {
		t.Fatalf("rarity 覆盖 preview=%v 与写入后=%v 不一致", previewRarity, got)
	}

	// rarity=0 取消覆盖回权重档：preview 同样必须与写入一致。
	previewCancel := db.PreviewFishBoost(ctx, loc, fishKey, 0, 0)
	if err := db.SetFishActiveBoostRarity(ctx, loc, fishKey, 0, "test"); err != nil {
		t.Fatal(err)
	}
	if got := readBoostValue(t, db, loc, fishKey); math.Abs(got-previewCancel) > 1e-9 {
		t.Fatalf("rarity=0 preview=%v 与写入后=%v 不一致", previewCancel, got)
	}
}

// TestBoostMigrationFromLegacyVersion 锁定契约三条中的「旧版本升级到最新」：
// 停在 00110 之前的库升级后，四个新列/种子落地，且 00099 已落库的倍率行完整保留。
// 历史版本号 109 是刻意固定的，PR-4 删旧列时不得改它，只能在末尾追加新用例。
func TestBoostMigrationFromLegacyVersion(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 109)
	ctx := t.Context()
	// 升级前先记一条已存在的倍率行，验证升级不动它。
	var loc, fishKey string
	var oldBoost float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT loc,fish_key,boost FROM fish_active_boost ORDER BY loc,fish_key LIMIT 1`).Scan(&loc, &fishKey, &oldBoost); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatalf("旧库升级失败: %v", err)
	}
	// 三列（00110 rarity_override / 00112 boost_base, boost_base_manual）已加。
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fish_active_boost')
		WHERE name IN ('rarity_override','boost_base','boost_base_manual')`, 3)
	// 两个 tunable 种子落地且保留管理员已有值（用例这里是空库种子，验默认值）。
	assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_hotspot_boost_base' AND value='15'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_paint_activity_source'`, 0)
	// 旧倍率行原值不变、默认 0 使旧行口径等价。
	var boost, rarity, base float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_override,boost_base FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).
		Scan(&boost, &rarity, &base); err != nil {
		t.Fatal(err)
	}
	if boost != oldBoost || rarity != 0 || base != 0 {
		t.Fatalf("旧倍率行被升级改写: boost %v→%v rarity=%v base=%v", oldBoost, boost, rarity, base)
	}
}

// TestBoostMigrationFailureLeavesDBReadable 锁定契约三条中的「迁移失败后库仍可读」：
// 用 BEFORE INSERT 触发器让 00113 登记失败，断言失败后旧库数据完好、可读，
// 去掉触发器后可重跑成功（整个 Migrate 是事务，失败不写坏库）。
func TestBoostMigrationFailureLeavesDBReadable(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 109)
	ctx := t.Context()
	var rowsBefore int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM fish_active_boost`).Scan(&rowsBefore); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`CREATE TRIGGER reject_activity_source BEFORE INSERT ON schema_migrations
		WHEN NEW.name='migrations/00113_fish_paint_activity_source.sql'
		BEGIN SELECT RAISE(ABORT,'activity source migration failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("00113 登记失败应让 Migrate 报错")
	}
	// 失败后库仍可读：升级前的倍率行一条不少，没有半途写坏的痕迹。
	assertCount(t, db, `SELECT COUNT(*) FROM fish_active_boost`, rowsBefore)
	// 用 QueryRow 而非 QueryContext，避免未关闭的 Rows 占住单连接造成后续 Exec 死锁。
	var probe string
	if err := db.SQL.QueryRowContext(ctx, `SELECT loc FROM fish_active_boost LIMIT 1`).Scan(&probe); err != nil {
		t.Fatalf("迁移失败后库不可读: %v", err)
	}
	if _, err := db.SQL.Exec(`DROP TRIGGER reject_activity_source`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatalf("去掉触发器后重跑失败: %v", err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_paint_activity_source'`, 0)
}
