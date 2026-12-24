package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"
)

// 00131 登记失败时，整个迁移事务必须回滚：不能留下标记表，也不能把 00131 写进
// schema_migrations，否则下次启动会跳过地理权重初始化。
func TestGeoWeightMigrationFailureRollsBack(t *testing.T) {
	original := migrationsFS
	t.Cleanup(func() { migrationsFS = original })

	patched := fstest.MapFS{}
	if err := fs.WalkDir(original, "migrations", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		body, err := fs.ReadFile(original, path)
		if err != nil {
			return err
		}
		patched[path] = &fstest.MapFile{Data: body}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	patched["migrations/00131_geo_fish_weight_override.sql"] = &fstest.MapFile{
		Data: []byte("CREATE TABLE geo_weight_failure_marker(id INTEGER); INSERT INTO no_such_table VALUES(1);"),
	}
	migrationsFS = patched

	path := filepath.Join(t.TempDir(), "rollback.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("注入失败迁移后 Migrate 必须报错")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	check, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()

	for _, tc := range []struct {
		query string
		want  int
	}{
		{`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'`, 0},
		{`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='fish_weight_geo_seed_state'`, 0},
		{`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='geo_weight_failure_marker'`, 0},
	} {
		var got int
		if err := check.QueryRow(tc.query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Fatalf("%s = %d，期望 %d", tc.query, got, tc.want)
		}
	}
}
