package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	baitfirst "rf4server/internal/ecology/baitfirst"
)

func TestReplaceFishPaintLocRollsBackOnFailure(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	old := FishPaint{Loc: "lake", FishKey: "old", Mode: "global", Weight: 10, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &old, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.Exec(`
		CREATE TRIGGER reject_fish_paint_import
		BEFORE INSERT ON fish_paint
		WHEN NEW.fish_key='bad'
		BEGIN SELECT RAISE(ABORT,'bad row'); END`); err != nil {
		t.Fatal(err)
	}
	rows := []FishPaint{
		{Loc: "lake", FishKey: "new", Mode: "global", Weight: 20, Color: "#fff", Enabled: true},
		{Loc: "lake", FishKey: "bad", Mode: "global", Weight: 30, Color: "#fff", Enabled: true},
	}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, nil, "test"); err == nil {
		t.Fatal("replace should fail")
	}
	got, err := db.ListFishPaint(ctx, "lake")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].FishKey != "old" {
		t.Fatalf("failed replace did not preserve old rows: %+v", got)
	}
}

func TestReplaceFishPaintLocImportsBoosts(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	rows := []FishPaint{{
		Loc: "lake", FishKey: "carp", Mode: "global", Weight: 4, Color: "#fff",
		Enabled: true,
	}}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, map[string]FishBoost{
		"carp": {Boost: 9, Source: "admin"},
	}, "test"); err != nil {
		t.Fatal(err)
	}
	boost, rarity, source, found := db.FishActiveBoostInfoFor(ctx, "lake", "carp")
	if !found || boost != 9 || rarity != 1 || source != "admin" {
		t.Fatalf("imported boost=%v rarity=%d source=%q found=%v", boost, rarity, source, found)
	}
}

func TestDeleteFishPaintRemovesBoost(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	rows := []FishPaint{{Loc: "lake", FishKey: "carp", Mode: "global", Weight: 4, Color: "#fff", Enabled: true}}
	if err := db.ReplaceFishPaintLoc(ctx, "lake", rows, map[string]FishBoost{"carp": {Boost: 9, Source: "admin"}}, "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteFishPaint(ctx, "lake", "carp"); err != nil {
		t.Fatal(err)
	}
	if _, found := db.FishActiveBoostFor(ctx, "lake", "carp"); found {
		t.Fatal("deleted fish kept a stale boost row")
	}
}

func TestEcologyColumnMigrationsHandlePartialColumns(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 90)
	if _, err := db.SQL.Exec(`ALTER TABLE fish_paint ADD COLUMN group_name TEXT NOT NULL DEFAULT ''`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('fish_paint') WHERE name='group_name'`, 1)
}

func TestEcologyZoneEnabledBackfillSurvivesExistingColumn(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 93)
	if _, err := db.SQL.Exec(`
		ALTER TABLE fish_paint ADD COLUMN zone_enabled INTEGER NOT NULL DEFAULT 1;
		INSERT INTO fish_paint(loc,fish_key,mode,weight,color,deep_min_m,cells_json,enabled,updated_ts,updated_by,group_name,zone_mode,zone_points_json)
		VALUES('lake','global','global',10,'#fff',8,'',1,0,'','','random','');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM fish_paint WHERE fish_key='global' AND zone_enabled=0`, 1)
}

func TestFishActiveBoostDefaultsSeeded(t *testing.T) {
	db := openMigratedTestDB(t)
	var presetCount int
	if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM brush_weight_preset WHERE weight>0`).Scan(&presetCount); err != nil {
		t.Fatal(err)
	}
	if presetCount == 0 {
		t.Fatal("brush weight presets are empty")
	}
	assertCount(t, db, `
		SELECT COUNT(*)
		  FROM brush_weight_preset p
		  LEFT JOIN fish_active_boost b ON b.loc=p.loc AND b.fish_key=p.fish_key
		 WHERE p.weight>0 AND b.loc IS NULL`, 0)
	// 逐条按同一公式核对种子值（库里可能带昼夜曲线，不能写死 6/4、8/4、15/4）。
	rows, err := db.SQL.Query(`
		SELECT p.weight, COALESCE(e.diel_curve,''), b.boost, b.rarity_class, b.source
		  FROM brush_weight_preset p
		  JOIN fish_active_boost b ON b.loc=p.loc AND b.fish_key=p.fish_key
		  LEFT JOIN fish_ecology e ON e.fish_key=p.fish_key
		 WHERE p.weight>0`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var weight, boost float64
		var curve, source string
		var rarity int64
		if err := rows.Scan(&weight, &curve, &boost, &rarity, &source); err != nil {
			t.Fatal(err)
		}
		wantRarity := baitfirst.RarityClassForWeight(weight)
		wantBoost := baitfirst.DefaultHotspotBoost(baitfirst.BoostBaseForRarity(wantRarity, baitfirst.DefaultBoostBase), baitfirst.DielCurveSum(curve))
		if boost != wantBoost || rarity != wantRarity {
			t.Fatalf("seed weight=%v curve=%s source=%s boost=%v rarity=%d, want %v/%d",
				weight, curve, source, boost, rarity, wantBoost, wantRarity)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveFishPaintRefreshesAutoBoostAndKeepsManual(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	var loc, fishKey string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT loc,fish_key FROM brush_weight_preset WHERE weight>0 LIMIT 1`,
	).Scan(&loc, &fishKey); err != nil {
		t.Fatal(err)
	}
	const curve = `[1,0.5,0.2,0.3]`
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_ecology(fish_key,diel_curve,enabled) VALUES(?,?,1)
		 ON CONFLICT(fish_key) DO UPDATE SET diel_curve=excluded.diel_curve`,
		fishKey, curve); err != nil {
		t.Fatal(err)
	}
	p := FishPaint{Loc: loc, FishKey: fishKey, Mode: "global", Weight: 50, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	wantRarity := baitfirst.RarityClassForWeight(float64(p.Weight))
	wantBoost := baitfirst.DefaultHotspotBoost(baitfirst.BoostBaseForRarity(wantRarity, baitfirst.DefaultBoostBase), baitfirst.DielCurveSum(curve))
	var boost float64
	var rarity int64
	var source string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class,source FROM fish_active_boost WHERE loc=? AND fish_key=?`,
		loc, fishKey).Scan(&boost, &rarity, &source); err != nil {
		t.Fatal(err)
	}
	if boost != wantBoost || rarity != wantRarity || !strings.HasPrefix(source, autoFishActiveBoostPrefix) {
		t.Fatalf("auto boost=%v rarity=%d source=%q, want %v/%d/auto", boost, rarity, source, wantBoost, wantRarity)
	}

	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_active_boost SET boost=9,rarity_class=4,source='admin' WHERE loc=? AND fish_key=?`,
		loc, fishKey); err != nil {
		t.Fatal(err)
	}
	p.Weight = 4
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	var found bool
	boost, rarity, source, found = db.FishActiveBoostInfoFor(ctx, loc, fishKey)
	if !found || boost != 9 || rarity != 4 || source != "admin" {
		t.Fatalf("manual boost changed: %v/%d/%q found=%v", boost, rarity, source, found)
	}
}

func TestRecomputeAutoFishActiveBoostsAfterEcologyLoad(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	var loc, fishKey string
	var weight float64
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT b.loc,b.fish_key,CAST(p.weight AS REAL)
		  FROM fish_active_boost b
		  JOIN brush_weight_preset p ON p.loc=b.loc AND p.fish_key=b.fish_key
		 WHERE b.source LIKE ? AND p.weight>0
		 LIMIT 1`, autoFishActiveBoostPrefix+"%").Scan(&loc, &fishKey, &weight); err != nil {
		t.Fatal(err)
	}
	const curve = `[1,0.36,0.09,0.14]`
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_ecology(fish_key,diel_curve,enabled) VALUES(?,?,1)
		 ON CONFLICT(fish_key) DO UPDATE SET diel_curve=excluded.diel_curve`,
		fishKey, curve); err != nil {
		t.Fatal(err)
	}
	if err := db.RecomputeAutoFishActiveBoosts(ctx); err != nil {
		t.Fatal(err)
	}
	wantRarity := baitfirst.RarityClassForWeight(weight)
	wantBoost := baitfirst.DefaultHotspotBoost(baitfirst.BoostBaseForRarity(wantRarity, baitfirst.DefaultBoostBase), baitfirst.DielCurveSum(curve))
	var boost float64
	var rarity int64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class FROM fish_active_boost WHERE loc=? AND fish_key=?`,
		loc, fishKey).Scan(&boost, &rarity); err != nil {
		t.Fatal(err)
	}
	if boost != wantBoost || rarity != wantRarity {
		t.Fatalf("startup recompute boost=%v rarity=%d, want %v/%d", boost, rarity, wantBoost, wantRarity)
	}
}

// 旧库升级演练：00105 重算自动生成行、保留手改行，且重复执行结果不变。
func TestRecomputeBoostMigrationKeepsManualRows(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "boost-recompute.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var loc, fishKey string
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT loc,fish_key FROM fish_active_boost WHERE source LIKE 'fish_config_all%' LIMIT 1`,
	).Scan(&loc, &fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_active_boost SET boost=99 WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		 VALUES('migration-loc','manual-fish',42,4,'admin',0)`); err != nil {
		t.Fatal(err)
	}
	body, err := fs.ReadFile(migrationsFS, "migrations/00105_recompute_fish_active_boost.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // 可重复执行
		if _, err := db.SQL.ExecContext(ctx, string(body)); err != nil {
			t.Fatalf("第 %d 次重算迁移: %v", i+1, err)
		}
	}
	wantBoost, wantRarity, _, found := db.FishActiveBoostInfoFor(ctx, loc, fishKey)
	if !found {
		t.Fatal("auto row missing")
	}
	var gotBoost float64
	var gotRarity int64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey,
	).Scan(&gotBoost, &gotRarity); err != nil {
		t.Fatal(err)
	}
	if gotBoost != wantBoost || gotRarity != wantRarity {
		t.Fatalf("auto row boost=%v rarity=%d, want %v/%d", gotBoost, gotRarity, wantBoost, wantRarity)
	}
	var manual float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost FROM fish_active_boost WHERE loc='migration-loc' AND fish_key='manual-fish'`,
	).Scan(&manual); err != nil {
		t.Fatal(err)
	}
	if manual != 42 {
		t.Fatalf("manual row changed: boost=%v, want 42", manual)
	}
}

func TestBaitFirstRollDefaultsOff(t *testing.T) {
	db := openMigratedTestDB(t)
	var value string
	if err := db.SQL.QueryRow(`SELECT value FROM tunables WHERE key='bait_first_roll_enabled'`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "0" {
		t.Fatalf("bait_first_roll_enabled=%q, want 0", value)
	}
}

func TestFishActiveBoostFallsBackToCurrentPaintWeight(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	p := FishPaint{Loc: "custom-lake", FishKey: "rare", Mode: "global", Weight: 4, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	boost, rarity, source, found := db.FishActiveBoostInfoFor(ctx, p.Loc, p.FishKey)
	if !found || boost != 1.5 || rarity != 1 || source != "fish_config_all_20261202_tier6_8_15" {
		t.Fatalf("fallback boost=%v rarity=%d source=%q found=%v", boost, rarity, source, found)
	}
}

func TestFishActiveBoostDefaultTierTracksChangedPaintWeight(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := context.Background()
	p := FishPaint{Loc: "克马羚诺也湖", FishKey: "midori_g", Mode: "global", Weight: 50, Color: "#fff", Enabled: true}
	if err := db.SaveFishPaint(ctx, &p, "test"); err != nil {
		t.Fatal(err)
	}
	boost, rarity, source, found := db.FishActiveBoostInfoFor(ctx, p.Loc, p.FishKey)
	if !found || boost != 3.75 || rarity != 4 || source == "" {
		t.Fatalf("default tier stayed stale: boost=%v rarity=%d source=%q found=%v", boost, rarity, source, found)
	}
	if err := db.UpdateFishActiveBoostValue(ctx, p.Loc, p.FishKey, 9, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, rarity, _, _ := db.FishActiveBoostInfoFor(ctx, p.Loc, p.FishKey); rarity != 4 {
		t.Fatalf("admin boost rarity=%d, want current tier 4", rarity)
	}
}

func TestEcologyMigrationsRemapLegacyBranch(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 74)
	type branchMigration struct {
		version int64
		oldName string
		file    string
	}
	migrations := []branchMigration{
		{75, "migrations/00075_fish_paint.sql", "migrations/00087_fish_paint.sql"},
		{76, "migrations/00076_brush_weight_preset.sql", "migrations/00088_brush_weight_preset.sql"},
		{77, "migrations/00077_fish_active_zone.sql", "migrations/00089_fish_active_zone.sql"},
		{78, "migrations/00078_fish_water_mask.sql", "migrations/00090_fish_water_mask.sql"},
		{79, "migrations/00079_fish_active_zone_manual.sql", "migrations/00091_fish_active_zone_manual.sql"},
		{80, "migrations/00080_fish_paint_group.sql", "migrations/00092_fish_paint_group.sql"},
		{81, "migrations/00081_fish_zone_pins.sql", "migrations/00093_fish_zone_pins.sql"},
		{82, "migrations/00082_fish_zone_enabled.sql", "migrations/00094_fish_zone_enabled.sql"},
		{83, "migrations/00083_fish_global_zone_points.sql", "migrations/00095_fish_global_zone_points.sql"},
		{84, "migrations/00084_bait_first_tunables.sql", "migrations/00096_bait_first_tunables.sql"},
		{85, "migrations/00085_fish_hotspot_cells.sql", "migrations/00097_fish_hotspot_cells.sql"},
		{86, "migrations/00086_fish_active_boost.sql", "migrations/00098_fish_active_boost.sql"},
	}
	for _, m := range migrations {
		body, err := fs.ReadFile(migrationsFS, m.file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.Exec(string(body)); err != nil {
			t.Fatalf("seed legacy migration %s: %v", m.oldName, err)
		}
		if _, err := db.SQL.Exec(`INSERT INTO schema_migrations VALUES(?,?,0)`, m.version, m.oldName); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=75 AND name='migrations/00075_runtime_uid_indexes.sql'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE name IN (
		'migrations/00075_fish_paint.sql','migrations/00076_brush_weight_preset.sql',
		'migrations/00077_fish_active_zone.sql','migrations/00078_fish_water_mask.sql',
		'migrations/00079_fish_active_zone_manual.sql','migrations/00080_fish_paint_group.sql',
		'migrations/00081_fish_zone_pins.sql','migrations/00082_fish_zone_enabled.sql',
		'migrations/00083_fish_global_zone_points.sql','migrations/00084_bait_first_tunables.sql',
		'migrations/00085_fish_hotspot_cells.sql','migrations/00086_fish_active_boost.sql')`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version BETWEEN 87 AND 99`, 13)
}
