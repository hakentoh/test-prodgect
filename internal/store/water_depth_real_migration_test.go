package store

import "testing"

// TestWaterDepthREALMigration 验证 00114：fish_water_mask.depth 从 INTEGER
// 表重建为 REAL，存量整数刻度原样搬入（值不变，语义仍是米制刻度），
// 列类型变成 REAL 后可存小数（厘米精度）。
func TestWaterDepthREALMigration(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 113)
	if _, err := db.SQL.Exec(`INSERT INTO fish_water_mask(loc,gx,gz,kind,depth,updated_ts)
		VALUES('level_001_lake',3,4,'pond',137,99)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}

	// 列类型 = REAL。
	var typ string
	if err := db.SQL.QueryRow(
		`SELECT type FROM pragma_table_info('fish_water_mask') WHERE name='depth'`).Scan(&typ); err != nil {
		t.Fatal(err)
	}
	if typ != "REAL" {
		t.Fatalf("depth 列类型 = %q，期望 REAL", typ)
	}
	// 存量值不变：137 整数搬入后读出仍是 137（float64）。
	var got float64
	if err := db.SQL.QueryRow(
		`SELECT depth FROM fish_water_mask WHERE loc='level_001_lake' AND gx=3 AND gz=4`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != 137 {
		t.Fatalf("迁移后 depth = %v，期望 137（值不变）", got)
	}
	// REAL 列可写小数（厘米精度）。
	if _, err := db.SQL.Exec(`UPDATE fish_water_mask SET depth=20.55 WHERE loc='level_001_lake' AND gx=3 AND gz=4`); err != nil {
		t.Fatal(err)
	}
	if err := db.SQL.QueryRow(
		`SELECT depth FROM fish_water_mask WHERE loc='level_001_lake' AND gx=3 AND gz=4`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != 20.55 {
		t.Fatalf("REAL 列写入小数失败: %v", got)
	}
	// 重复迁移幂等（schema_migrations 已登记，不重放）。
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='level_001_lake' AND gx=3 AND gz=4`, 1)
}
