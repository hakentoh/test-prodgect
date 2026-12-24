package store

import "testing"

func TestCrawfishLayerMigration(t *testing.T) {
	assertCount(t, openMigratedTestDB(t), "SELECT COUNT(*) FROM schema_migrations WHERE version=134", 1)
	db := openCatchHistoryDBAtVersion(t, 133)
	mustExec(t, db, `INSERT INTO fish_ecology(fish_key,profile_version,layer_min,layer_pref,layer_max,enabled)
		VALUES ('crawfish',5,.30,.615,.72,0),('frog',5,.30,.615,.72,1);
		CREATE TRIGGER reject_crawfish BEFORE INSERT ON schema_migrations
		WHEN NEW.version=134 BEGIN SELECT RAISE(ABORT,'test rollback'); END`)
	if err := db.Migrate(); err == nil {
		t.Fatal("登记失败应回滚")
	}
	assertCount(t, db, "SELECT COUNT(*) FROM schema_migrations WHERE version=134", 0)
	assertCount(t, db, "SELECT COUNT(*) FROM fish_ecology WHERE layer_min=.30 AND layer_pref=.615 AND layer_max=.72", 2)
	mustExec(t, db, "DROP TRIGGER reject_crawfish")
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
		assertCount(t, db, "SELECT COUNT(*) FROM fish_ecology WHERE fish_key='crawfish' AND layer_min=.90 AND layer_pref=.98 AND layer_max=1 AND enabled=0", 1)
		assertCount(t, db, "SELECT COUNT(*) FROM fish_ecology WHERE fish_key='frog' AND layer_min=.30 AND layer_pref=.615 AND layer_max=.72", 1)
	}
	custom := openCatchHistoryDBAtVersion(t, 133)
	mustExec(t, custom, `INSERT INTO fish_ecology(fish_key,profile_version,layer_min,layer_pref,layer_max)
		VALUES ('crawfish',5,.30,.65,.72)`)
	if err := custom.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, custom, "SELECT COUNT(*) FROM fish_ecology WHERE fish_key='crawfish' AND layer_pref=.65", 1)
}
