package store

import "testing"

// TestDropFishActiveZoneEnabledMigration 覆盖 00120 迁移：
// 空库跑到最新、v119 原值 0/1 升级、无关 tunable 保留、登记失败整体回滚且重试幂等。
func TestDropFishActiveZoneEnabledMigration(t *testing.T) {
	fresh := openIntegrityTestDB(t)
	assertCount(t, fresh, `SELECT COUNT(*) FROM tunables WHERE key='fish_active_zone_enabled'`, 0)
	assertCount(t, fresh, `SELECT COUNT(*) FROM schema_migrations WHERE version=120`, 1)

	for _, oldVal := range []string{"0", "1"} {
		t.Run("v119-value-"+oldVal, func(t *testing.T) {
			db := openCatchHistoryDBAtVersion(t, 119)
			mustExec(t, db, `UPDATE tunables SET value=? WHERE key='fish_active_zone_enabled'`, oldVal)
			assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_active_zone_enabled'`, 1)
			mustExec(t, db, `INSERT OR REPLACE INTO tunables(key,value,updated_by,updated_ts)
				VALUES('keep_me_tunable','42','test',0)`)
			if err := db.Migrate(); err != nil {
				t.Fatal(err)
			}
			assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_active_zone_enabled'`, 0)
			assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='keep_me_tunable' AND value='42'`, 1)
			assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=120`, 1)
			if err := db.Migrate(); err != nil {
				t.Fatalf("重复迁移应幂等: %v", err)
			}
			assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_active_zone_enabled'`, 0)
			assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=120`, 1)
		})
	}

	t.Run("rollback", func(t *testing.T) {
		db := openCatchHistoryDBAtVersion(t, 119)
		mustExec(t, db, `UPDATE tunables SET value='1' WHERE key='fish_active_zone_enabled';
			CREATE TRIGGER reject_zone_toggle BEFORE INSERT ON schema_migrations
			WHEN NEW.version=120 BEGIN SELECT RAISE(ABORT,'drop zone toggle failed'); END`)
		if err := db.Migrate(); err == nil {
			t.Fatal("必须回滚失败的迁移")
		}
		assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_active_zone_enabled' AND value='1'`, 1)
		assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=120`, 0)
		mustExec(t, db, `DROP TRIGGER reject_zone_toggle`)
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
		assertCount(t, db, `SELECT COUNT(*) FROM tunables WHERE key='fish_active_zone_enabled'`, 0)
		assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=120`, 1)
	})
}
