package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestLegacyCatchPointMigration(t *testing.T) {
	t.Parallel()
	db := openCatchHistoryDBAtVersion(t, 117)
	const old = `[
		{"source":"catch_table","x":1122.7315327143374,"z":999.9604037562412,"radius":12,"px":9},
		{"source":"catch_table","x":1122.7,"z":1000,"radius":8,"hidden":true,"extra":"keep"},
		{"source":"catch_table","x":null,"z":1000},
		{"source":"catch_table","z":0},
		{"source":"manual","x":55,"z":65}
	]`
	if _, err := db.SQL.Exec(`UPDATE fish_paint SET zone_fixed_points_json=? WHERE loc='亚马河' AND fish_key='keta';
		INSERT INTO fish_paint(loc,fish_key,zone_fixed_points_json) VALUES('另一水域','keta',?),('亚马河','other',?);
		CREATE TRIGGER fail_verify BEFORE INSERT ON schema_migrations WHEN NEW.version=124
		BEGIN SELECT RAISE(ABORT,'forced rollback'); END`, old, old, old); err != nil {
		t.Fatal(err)
	}
	read := func(loc, fish string) string {
		t.Helper()
		var raw string
		if err := db.SQL.QueryRow(`SELECT zone_fixed_points_json FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fish).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if err := db.Migrate(); err == nil || read("亚马河", "keta") != old {
		t.Fatal("迁移登记失败应回滚来源修改")
	}
	if _, err := db.SQL.Exec("DROP TRIGGER fail_verify"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ loc, fish, first string }{
		{"亚马河", "keta", "catch_table"}, {"另一水域", "keta", "manual"}, {"亚马河", "other", "manual"},
	} {
		var pts []map[string]any
		if err := json.Unmarshal([]byte(read(tc.loc, tc.fish)), &pts); err != nil {
			t.Fatal(err)
		}
		if len(pts) != 5 || pts[0]["source"] != tc.first || pts[0]["z"] != 999.9604037562412 ||
			pts[0]["radius"] != 12.0 || pts[0]["px"] != 9.0 || pts[1]["z"] != 1000.0 ||
			pts[1]["hidden"] != true || pts[1]["extra"] != "keep" {
			t.Fatalf("%s/%s 配置损坏: %+v", tc.loc, tc.fish, pts)
		}
		for _, pt := range pts[1:] {
			if pt["source"] != "manual" {
				t.Fatalf("旧点仍可作为渔获: %+v", pt)
			}
		}
	}
}

func TestFishPaintSeedMigrationCounts(t *testing.T) {
	t.Parallel()
	db, err := Open(filepath.Join(t.TempDir(), "fish-paint-seed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}

	assertCount(t, db, `SELECT COUNT(*) FROM fish_paint`, 611)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_paint WHERE zone_fixed_points_json <> '[]'`, 501)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_paint WHERE zone_depth_bands_json <> '[]'`, 611)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_paint WHERE mode NOT IN ('global','area')`, 0)
}
