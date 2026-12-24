package store

import (
	"context"
	"math"
	"testing"

	"rf4server/internal/ecology/paint"
)

// 生态编辑器预设权重以服务器鱼种权重表为真源，旧预设表与静态值只在缺行时兜底。
func TestFishPaintPresetsUseServerWeightTable(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "克马羚诺也湖", "carp"
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_weight_override SET weight=42, enabled=1, updated_by='test' WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE brush_weight_preset SET weight=99 WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	if got := db.FishPaintPresets(ctx, loc)[fishKey]; got != 42 {
		t.Fatalf("预设权重=%d，期望服务器覆盖表 42（不是预设表 99）", got)
	}
	if got, ok := db.FishPaintPresetWeight(ctx, loc, fishKey); !ok || got != 42 {
		t.Fatalf("单鱼预设权重=%d/%v，期望 42/true", got, ok)
	}
}

// 鱼种页与生态编辑器互相生效，且都不回写静态渔获数。
func TestFishWeightOverrideAndPaintSyncBothWays(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "克马羚诺也湖", "carp"
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_weight_override SET weight=17, enabled=1 WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	var staticBefore float64
	if err := db.SQL.QueryRowContext(ctx, `SELECT catches FROM loc_fish WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&staticBefore); err != nil {
		t.Fatal(err)
	}

	// 鱼种页保存人工覆盖 → 生态编辑器基础权重跟着变。
	cfg, err := db.GetAdminFishConfig(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	for i := range cfg.Fish {
		if cfg.Fish[i].FishKey == fishKey {
			cfg.Fish[i].Weight = 23
		}
	}
	if err := db.SaveAdminFishConfig(ctx, FishConfigSave{Area: loc, Setting: cfg.Setting, Fish: cfg.Fish}, "test-admin"); err != nil {
		t.Fatal(err)
	}
	var paintWeight int
	if err := db.SQL.QueryRowContext(ctx, `SELECT weight FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&paintWeight); err != nil {
		t.Fatal(err)
	}
	if paintWeight != 23 {
		t.Fatalf("鱼种页改覆盖后生态权重=%d，期望 23", paintWeight)
	}

	// 生态编辑器改基础权重 → 鱼种页人工覆盖跟着变。
	p := &FishPaint{Loc: loc, FishKey: fishKey, Mode: "global", Weight: 31, Color: "#fff"}
	if err := db.SaveFishPaint(ctx, p, "test-admin"); err != nil {
		t.Fatal(err)
	}
	var override float64
	if err := db.SQL.QueryRowContext(ctx, `SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&override); err != nil {
		t.Fatal(err)
	}
	if override != 31 {
		t.Fatalf("生态编辑器改权重后人工覆盖=%v，期望 31", override)
	}

	// 上限按服务器静态值 100 收敛，且静态渔获数始终不动。
	if err := db.SaveAdminFishConfig(ctx, FishConfigSave{Area: loc, Setting: cfg.Setting,
		Fish: []FishConfigRow{{FishKey: fishKey, Weight: 150, Enabled: true}}}, "test-admin"); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL.QueryRowContext(ctx, `SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&override); err != nil {
		t.Fatal(err)
	}
	if override != 150 {
		t.Fatalf("人工覆盖应保持原值 150: %v", override)
	}
	if err := db.SQL.QueryRowContext(ctx, `SELECT weight FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&paintWeight); err != nil {
		t.Fatal(err)
	}
	if paintWeight != 100 {
		t.Fatalf("生态权重未截到上限 100: %d", paintWeight)
	}
	var staticAfter float64
	if err := db.SQL.QueryRowContext(ctx, `SELECT catches FROM loc_fish WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&staticAfter); err != nil {
		t.Fatal(err)
	}
	if staticAfter != staticBefore {
		t.Fatalf("静态权重被逆流改写: %v -> %v", staticBefore, staticAfter)
	}
}

// 鱼种页「恢复默认」清掉人工覆盖后，生态基础权重必须回落到同一有效权重，
// 不能继续显示被清掉的旧覆盖值；静态渔获数仍然只作为兜底。
func TestResetAdminFishConfigSyncsPaintFallback(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "克马羚诺也湖", "carp"
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_weight_override SET weight=42, enabled=1, updated_by='test' WHERE loc=? AND fish_key=?`,
		loc, fishKey); err != nil {
		t.Fatal(err)
	}
	p := &FishPaint{Loc: loc, FishKey: fishKey, Mode: "global", Weight: 42, Color: "#fff"}
	if err := db.SaveFishPaint(ctx, p, "test"); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetAdminFishConfig(ctx, loc); err != nil {
		t.Fatal(err)
	}
	var effective float64
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT COALESCE(
			(SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=?),
			(SELECT weight FROM fish_weight_base WHERE loc=? AND fish_key=?),
			(SELECT catches FROM loc_fish WHERE loc=? AND fish_key=?))`,
		loc, fishKey, loc, fishKey, loc, fishKey).Scan(&effective); err != nil {
		t.Fatal(err)
	}
	want := int(math.Round(effective))
	if want < 1 {
		want = 1
	}
	if want > 100 {
		want = 100
	}
	var got int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT weight FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("重置后生态权重=%d，期望回落到有效权重 %d", got, want)
	}
}

// 整图导入生态配置时，每行基础权重必须同步回服务器人工覆盖表。
func TestReplaceFishPaintLocSyncsServerWeightTable(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "geo-import-loc", "carp"
	rows := []FishPaint{{
		Loc: loc, FishKey: fishKey, Mode: "global", Weight: 37, Color: "#fff", Enabled: true,
	}}
	if err := db.ReplaceFishPaintLoc(ctx, loc, rows, nil, "test-import"); err != nil {
		t.Fatal(err)
	}
	var got float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != 37 {
		t.Fatalf("整图导入后人工覆盖=%v，期望 37", got)
	}
}

// CSV 未列出的鱼（北顿涅茨河 bs_salmon）保留原覆盖值；迁移后生态基础权重仍须与之一致，
// 不能因为不在 CSV 里就继续显示 00117 内置的旧权重。
func TestGeoWeightMigrationSyncsNonCsvFish(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	if err := db.EnsureGeoFishWeights(ctx); err != nil {
		t.Fatal(err)
	}
	var overrideWeight float64
	var paintWeight int
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT o.weight, p.weight
		  FROM fish_weight_override o
		  JOIN fish_paint p ON p.loc=o.loc AND p.fish_key=o.fish_key
		 WHERE o.loc='北顿涅茨河' AND o.fish_key='bs_salmon'`).Scan(&overrideWeight, &paintWeight); err != nil {
		t.Fatal(err)
	}
	want := fishPresetWeightValue(overrideWeight)
	if paintWeight != want {
		t.Fatalf("非 CSV 鱼生态权重=%d，期望按保留覆盖值 %v 收敛为 %d", paintWeight, overrideWeight, want)
	}
}

func TestFishPresetWeightValueClampsSmallPositive(t *testing.T) {
	cases := map[float64]int{0: 0, 0.4: 1, 0.49: 1, 0.5: 1, 7.6: 8, 150: paint.PaintWeightCap}
	for in, want := range cases {
		if got := fishPresetWeightValue(in); got != want {
			t.Errorf("fishPresetWeightValue(%v)=%d，期望 %d", in, got, want)
		}
	}
}

// 只改颜色等非权重字段时，不能把人工覆盖表里超过上限的原始权重改写成夹取后的整数。
func TestSaveFishPaintColorOnlyKeepsOverride(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "克马羚诺也湖", "carp"
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_weight_override SET weight=150, enabled=1 WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_paint SET weight=100 WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	p := &FishPaint{Loc: loc, FishKey: fishKey, Mode: "global", Weight: 100, Color: "#123456"}
	if err := db.SaveFishPaint(ctx, p, "test-admin"); err != nil {
		t.Fatal(err)
	}
	var override float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&override); err != nil {
		t.Fatal(err)
	}
	if override != 150 {
		t.Fatalf("仅改颜色后人工覆盖=%v，期望保持 150", override)
	}
	p.Weight = 64
	if err := db.SaveFishPaint(ctx, p, "test-admin"); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&override); err != nil {
		t.Fatal(err)
	}
	if override != 64 {
		t.Fatalf("真正改权重后人工覆盖=%v，期望 64", override)
	}
}

// 整图导入同理：颜色/固定点变化不应改写人工覆盖权重。
func TestReplaceFishPaintLocColorOnlyKeepsOverride(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "克马羚诺也湖", "carp"
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_weight_override SET weight=150, enabled=1 WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_paint SET weight=100 WHERE loc=? AND fish_key=?`, loc, fishKey); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListFishPaint(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		t.Fatal("测试水域没有生态配置行")
	}
	for i := range rows {
		rows[i].Color = "#abcdef"
	}
	if err := db.ReplaceFishPaintLoc(ctx, loc, rows, nil, "test-import"); err != nil {
		t.Fatal(err)
	}
	var override float64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT weight FROM fish_weight_override WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&override); err != nil {
		t.Fatal(err)
	}
	if override != 150 {
		t.Fatalf("整图仅改颜色后人工覆盖=%v，期望保持 150", override)
	}
}

// 鱼种页保存与恢复默认后，库里落盘的判鱼派生配置必须与新权重算出的值一致，
// 不能出现后台显示新权重、判鱼读旧值的分叉。
func TestAdminFishWeightSaveRefreshesDerivedConfig(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "克马羚诺也湖", "carp"
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		VALUES(?,?,99,4,'fish_config_all_test',0)
		ON CONFLICT(loc,fish_key) DO UPDATE SET boost=99, rarity_class=4, source='fish_config_all_test'`,
		loc, fishKey); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAdminFishConfig(ctx, FishConfigSave{Area: loc, Setting: FishBiteSetting{},
		Fish: []FishConfigRow{{FishKey: fishKey, Weight: 2, Enabled: true}}}, "test-admin"); err != nil {
		t.Fatal(err)
	}
	assertStoredBoostMatchesComputed(t, db, loc, fishKey)

	if err := db.ResetAdminFishConfig(ctx, loc); err != nil {
		t.Fatal(err)
	}
	assertStoredBoostMatchesComputed(t, db, loc, fishKey)
}

// 鱼种页保存 (0,1) 的正权重也要落到生态权重 1，不能因为四舍五入成 0 就跳过同步。
func TestAdminFishWeightSaveSyncsSmallPositiveWeight(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc, fishKey = "克马羚诺也湖", "carp"
	if err := db.SaveAdminFishConfig(ctx, FishConfigSave{Area: loc, Setting: FishBiteSetting{},
		Fish: []FishConfigRow{{FishKey: fishKey, Weight: 0.4, Enabled: true}}}, "test-admin"); err != nil {
		t.Fatal(err)
	}
	var got int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT weight FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("鱼种页保存 0.4 后生态权重=%d，期望 1", got)
	}
}

// 地理权重初始化只同步 enabled=1 且 weight>0 的覆盖行；禁用或零权重不能写成生态权重 1。
func TestGeoWeightInitSkipsDisabledAndZeroOverrides(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc = "克马羚诺也湖"

	// 在种子写入前造两条无效覆盖：禁用行与零权重行，生态/预设表先给一个旧值。
	if _, err := db.SQL.ExecContext(ctx, `
		INSERT INTO fish_weight_override(loc,fish_key,weight,enabled,updated_by,updated_ts)
		VALUES(?,?,0,0,'test',0),(?,?,0,1,'test',0)`, loc, "disabled_fish", loc, "zero_fish"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"disabled_fish", "zero_fish"} {
		if _, err := db.SQL.ExecContext(ctx, `
			INSERT INTO fish_paint(loc,fish_key,mode,weight,color,enabled,updated_ts,updated_by)
			VALUES(?,?,'global',7,'#fff',1,0,'test')`, loc, key); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL.ExecContext(ctx, `
			INSERT INTO brush_weight_preset(loc,fish_key,name_zh,weight)
			VALUES(?,?,'test',9)`, loc, key); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.EnsureGeoFishWeights(ctx); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"disabled_fish", "zero_fish"} {
		var paintWeight, presetWeight int
		if err := db.SQL.QueryRowContext(ctx,
			`SELECT weight FROM fish_paint WHERE loc=? AND fish_key=?`, loc, key).Scan(&paintWeight); err != nil {
			t.Fatal(err)
		}
		if err := db.SQL.QueryRowContext(ctx,
			`SELECT weight FROM brush_weight_preset WHERE loc=? AND fish_key=?`, loc, key).Scan(&presetWeight); err != nil {
			t.Fatal(err)
		}
		if paintWeight != 7 || presetWeight != 9 {
			t.Fatalf("%s 无效覆盖被写成生态权重: paint=%d preset=%d，期望保留 7/9", key, paintWeight, presetWeight)
		}
	}
}

func assertStoredBoostMatchesComputed(t *testing.T, db *DB, loc, fishKey string) {
	t.Helper()
	ctx := context.Background()
	var storedBoost float64
	var storedRarity int64
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).
		Scan(&storedBoost, &storedRarity); err != nil {
		t.Fatal(err)
	}
	_, computedRarity, _, found := db.FishActiveBoostInfoFor(ctx, loc, fishKey)
	if !found {
		t.Fatal("判鱼派生配置未找到")
	}
	computedBoost, _, _, _ := db.FishActiveBoostInfoFor(ctx, loc, fishKey)
	if math.Abs(storedBoost-computedBoost) > 1e-6 || storedRarity != computedRarity {
		t.Fatalf("落盘派生配置=%v/%d，期望按当前权重算得 %v/%d", storedBoost, storedRarity, computedBoost, computedRarity)
	}
}
