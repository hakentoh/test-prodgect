package store

import (
	"context"
	"io/fs"
	"testing"
)

// 每个水域的权重行必须与该水域名册一一对应：既不能少（少一条鱼就少一种可能），
// 也不能多（多出来的鱼会被判鱼逻辑追加进候选池，等于该水域凭空出现本地没有的鱼）。
func TestFishWeightOverrideMatchesRoster(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	var locs, overridden int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT loc) FROM loc_wiki_fish`).Scan(&locs); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT COUNT(DISTINCT loc) FROM fish_weight_override`).Scan(&overridden); err != nil {
		t.Fatal(err)
	}
	if overridden != locs {
		t.Fatalf("覆盖权重的水域=%d，名册水域=%d", overridden, locs)
	}
	var missing, extra int
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM loc_wiki_fish w
		LEFT JOIN fish_weight_override o ON o.loc=w.loc AND o.fish_key=w.fish_key
		WHERE o.fish_key IS NULL`).Scan(&missing); err != nil {
		t.Fatal(err)
	}
	if missing != 0 {
		t.Fatalf("有 %d 条名册鱼没有权重", missing)
	}
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM fish_weight_override o
		LEFT JOIN loc_wiki_fish w ON w.loc=o.loc AND w.fish_key=o.fish_key
		WHERE w.fish_key IS NULL`).Scan(&extra); err != nil {
		t.Fatal(err)
	}
	if extra != 0 {
		t.Fatalf("有 %d 条权重不属于该水域名册", extra)
	}
}

// 权重是图内相对值：必须为正且不超过服务器静态上限 100。
// 地理生态优化表按图内相对值给出（各图最大值 38–60），判鱼时按同一分母等比参与，
// 不要求库里最大值恰好顶到 100。
func TestFishWeightOverrideNormalizedPerWater(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	var invalid int
	if err := db.SQL.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM fish_weight_override WHERE weight <= 0`).Scan(&invalid); err != nil {
		t.Fatal(err)
	}
	if invalid != 0 {
		t.Fatalf("有 %d 条权重非正数", invalid)
	}
	rows, err := db.SQL.QueryContext(ctx,
		`SELECT loc, MAX(weight), MIN(weight) FROM fish_weight_override GROUP BY loc`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var loc string
		var maxW, minW float64
		if err := rows.Scan(&loc, &maxW, &minW); err != nil {
			t.Fatal(err)
		}
		if maxW > 100 {
			t.Errorf("%s 的最大权重=%v，超过服务器静态上限 100", loc, maxW)
		}
		if minW < 1 {
			t.Errorf("%s 的最小权重=%v，期望不小于 1", loc, minW)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// 统计基线保留 rf4info 原始口径，不再要求与人工覆盖同值；两表必须一一对应，
// 这样「恢复默认」能从基线回填，人工覆盖也不会给名册外鱼种凭空加权重。
func TestFishWeightBaseMatchesOverride(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	var baseRows, ovRows int
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM fish_weight_base`).Scan(&baseRows); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM fish_weight_override`).Scan(&ovRows); err != nil {
		t.Fatal(err)
	}
	if baseRows != ovRows {
		t.Fatalf("基础权重行=%d，覆盖行=%d", baseRows, ovRows)
	}
	var missingBase, missingOverride int
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM fish_weight_override o
		LEFT JOIN fish_weight_base b ON b.loc=o.loc AND b.fish_key=o.fish_key
		WHERE b.fish_key IS NULL`).Scan(&missingBase); err != nil {
		t.Fatal(err)
	}
	if missingBase != 0 {
		t.Fatalf("有 %d 条覆盖权重没有基础权重", missingBase)
	}
	if err := db.SQL.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM fish_weight_base b
		LEFT JOIN fish_weight_override o ON o.loc=b.loc AND o.fish_key=b.fish_key
		WHERE o.fish_key IS NULL`).Scan(&missingOverride); err != nil {
		t.Fatal(err)
	}
	if missingOverride != 0 {
		t.Fatalf("有 %d 条基础权重没有对应覆盖权重", missingOverride)
	}
}

// 保存鱼口设置会把整图行一起提交；未改动的周档行不能被管理员账号改写成“人工”。
func TestAdminFishWeightSavePreservesOfficialRows(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc = "克马羚诺也湖"
	cfg, err := db.GetAdminFishConfig(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	// 地理生态优化迁移把覆盖表改成了人工口径；本用例只验证「未改动的 official 行不会被改写」，
	// 所以在这里显式造一行 official，不依赖迁移后的默认来源标签。
	if len(cfg.Fish) == 0 {
		t.Fatal("测试水域没有鱼种")
	}
	if _, err := db.SQL.ExecContext(ctx,
		`UPDATE fish_weight_override SET updated_by='rf4info' WHERE loc=? AND fish_key=?`,
		loc, cfg.Fish[0].FishKey); err != nil {
		t.Fatal(err)
	}
	cfg, err = db.GetAdminFishConfig(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	official := -1
	sourceBefore := map[string]string{}
	for i, row := range cfg.Fish {
		sourceBefore[row.FishKey] = row.WeightSource
		if row.WeightSource == "official" && official < 0 {
			official = i
		}
	}
	if official < 0 {
		t.Fatal("测试水域没有周档统计权重")
	}
	if err := db.SaveAdminFishConfig(ctx, FishConfigSave{
		Area: loc, Setting: cfg.Setting, Fish: cfg.Fish,
	}, "test-admin"); err != nil {
		t.Fatal(err)
	}
	cfg, err = db.GetAdminFishConfig(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range cfg.Fish {
		if got := row.WeightSource; got != sourceBefore[row.FishKey] {
			t.Fatalf("仅保存咬钩参数后 %s 来源=%q，期望保持 %q", row.FishKey, got, sourceBefore[row.FishKey])
		}
	}

	cfg.Fish[official].Weight += 1
	if err := db.SaveAdminFishConfig(ctx, FishConfigSave{
		Area: loc, Setting: cfg.Setting, Fish: cfg.Fish,
	}, "test-admin"); err != nil {
		t.Fatal(err)
	}
	cfg, err = db.GetAdminFishConfig(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Fish[official].WeightSource; got != "manual" {
		t.Fatalf("改动权重后来源=%q，期望 manual", got)
	}
	for i, row := range cfg.Fish {
		if i != official && row.WeightSource != sourceBefore[row.FishKey] {
			t.Fatalf("未改动的 %s 来源=%q，期望保持 %q", row.FishKey, row.WeightSource, sourceBefore[row.FishKey])
		}
	}
}

// 重置某图时，运行时应回到周档统计基线；只有没有基线的旧库才回退静态渔获数。
func TestResetAdminFishConfigRestoresOfficialBaseline(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	const loc = "克马羚诺也湖"
	cfg, err := db.GetAdminFishConfig(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	// 地理生态优化迁移后覆盖行是人工口径；这里任取一条有统计基线的鱼，
	// 改完再重置，验证恢复的是 fish_weight_base 而不是被改过的人工值。
	var target FishConfigRow
	for _, row := range cfg.Fish {
		if row.BaseWeight > 0 {
			target = row
			break
		}
	}
	if target.FishKey == "" {
		t.Fatal("测试水域没有周档统计权重")
	}
	target.Weight += 2
	if err := db.SaveAdminFishConfig(ctx, FishConfigSave{
		Area: loc, Setting: cfg.Setting, Fish: []FishConfigRow{target},
	}, "test-admin"); err != nil {
		t.Fatal(err)
	}
	if err := db.ResetAdminFishConfig(ctx, loc); err != nil {
		t.Fatal(err)
	}
	cfg, err = db.GetAdminFishConfig(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range cfg.Fish {
		if row.FishKey != target.FishKey {
			continue
		}
		if row.WeightSource != "official" || row.Weight != row.BaseWeight || !row.Enabled {
			t.Fatalf("重置后权重行=%+v，期望恢复周档基线", row)
		}
		return
	}
	t.Fatalf("重置后找不到鱼种 %s", target.FishKey)
}

// 迁移必须可重复执行：周档行数与数值不变。
func TestFishWeightOverrideMigrationIsRepeatable(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	snapshot := func() map[[2]string]float64 {
		rows, err := db.SQL.QueryContext(ctx,
			`SELECT loc,fish_key,weight FROM fish_weight_override`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		out := map[[2]string]float64{}
		for rows.Next() {
			var loc, fish string
			var weight float64
			if err := rows.Scan(&loc, &fish, &weight); err != nil {
				t.Fatal(err)
			}
			out[[2]string{loc, fish}] = weight
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := snapshot()
	body, err := fs.ReadFile(migrationsFS, "migrations/00131_geo_fish_weight_override.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL.ExecContext(ctx, string(body)); err != nil {
		t.Fatal(err)
	}
	after := snapshot()
	if len(before) != len(after) {
		t.Fatalf("重复执行后行数 %d → %d", len(before), len(after))
	}
	for key, weight := range before {
		if after[key] != weight {
			t.Fatalf("重复执行后 %v 权重 %v → %v", key, weight, after[key])
		}
	}
}

// 渔获条数反映的是玩家怎么钓，不是水里各有多少：热门的鱼会被放大。
// 因此每张图的权重都要做幂压缩，把「第一名占比 <= 20%、前三名 <= 52%」压到同一手感。
// 这条测试锁住该上限，防止以后有人把压缩逻辑删掉退回原始占比。
func TestFishWeightOverrideCapsConcentration(t *testing.T) {
	db := openStaticTestDB(t)
	ctx := context.Background()
	rows, err := db.SQL.QueryContext(ctx,
		`SELECT loc, fish_key, weight FROM fish_weight_override ORDER BY loc, weight DESC`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	byLoc := map[string][]float64{}
	for rows.Next() {
		var loc, fish string
		var w float64
		if err := rows.Scan(&loc, &fish, &w); err != nil {
			t.Fatal(err)
		}
		byLoc[loc] = append(byLoc[loc], w)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(byLoc) == 0 {
		t.Fatal("没有任何水域权重")
	}
	for loc, weights := range byLoc {
		total := 0.0
		for _, w := range weights {
			total += w
		}
		if total <= 0 {
			t.Fatalf("%s 权重合计为 0", loc)
		}
		top1 := weights[0] / total
		top3 := top1
		for i := 1; i < 3 && i < len(weights); i++ {
			top3 += weights[i] / total
		}
		if top1 > 0.201 {
			t.Errorf("%s 第一名占比 %.1f%%，超过上限 20%%", loc, top1*100)
		}
		if top3 > 0.521 {
			t.Errorf("%s 前三名占比 %.1f%%，超过上限 52%%", loc, top3*100)
		}
	}
}
