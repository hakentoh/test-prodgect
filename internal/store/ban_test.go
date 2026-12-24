package store

import (
	"fmt"
	"io/fs"
	"os"
	"testing"
)

func TestBanMigrationAndExpiry(t *testing.T) {
	t.Parallel()
	db := openCatchHistoryDBAtVersion(t, 119)
	ctx := t.Context()
	if _, err := db.SQL.Exec(`INSERT INTO profile(uid,name,banned) VALUES(43,'old',1);
	CREATE TRIGGER fail_ban BEFORE INSERT ON schema_migrations WHEN NEW.version=122 BEGIN SELECT RAISE(ABORT,'test'); END;`); err != nil {
		t.Fatal(err)
	}
	instance := profileInstance(t, db, 43)
	if err := db.Migrate(); err == nil {
		t.Fatal("expected migration rollback")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('profile') WHERE name IN ('ban_until','ban_reason')`, 0)
	if p, err := db.GetProfile(ctx, 43); err != nil || p.InstanceID != instance || !p.Banned || p.BanUntil != 0 || p.BanReason != "" {
		t.Fatalf("rollback lost legacy ban: %+v %v", p, err)
	}
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_ban; ALTER TABLE profile ADD COLUMN ban_until INTEGER NOT NULL DEFAULT 0`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	if b, err := db.PlayerBan(ctx, 43); err != nil || b != (Ban{Active: true}) {
		t.Fatalf("legacy ban: %+v %v", b, err)
	}
	if _, err := db.SQL.Exec(`UPDATE profile SET ban_until=unixepoch(),ban_reason='old' WHERE uid=43`); err != nil {
		t.Fatal(err)
	}
	if b, err := db.IsBanned(ctx, 43); err != nil || b {
		t.Fatalf("expired: %v %v", b, err)
	}
	if p, err := db.GetProfile(ctx, 43); err != nil || p.InstanceID != instance || p.Banned || p.BanUntil != 0 || p.BanReason != "" {
		t.Fatalf("expired profile: %+v %v", p, err)
	}
	if list, err := db.TopPlayersByXP(ctx, 10); err != nil || len(list) != 1 || list[0].UID != 43 {
		t.Fatalf("expired ranking: %+v %v", list, err)
	}
}

func TestBanNoticeMigrationRollbackAndRetry(t *testing.T) {
	t.Parallel()
	db := openCatchHistoryDBAtVersion(t, 122)
	if _, err := db.SQL.Exec(`CREATE TRIGGER fail_notice BEFORE INSERT ON schema_migrations WHEN NEW.version=123 BEGIN SELECT RAISE(ABORT,'test'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("expected rollback")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='ban_login_notice'`, 0)
	if _, err := db.SQL.Exec(`DROP TRIGGER fail_notice`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='ban_login_notice'`, 1)
}

func TestBanMigrationFromPreviousBranchNumbers(t *testing.T) {
	t.Parallel()
	// 两版封禁分支分别占用过 118/119 和 120/121，原列及提示摘要须保留。
	for _, base := range []int64{117, 119} {
		t.Run(fmt.Sprintf("v%d", base), func(t *testing.T) {
			db := openCatchHistoryDBAtVersion(t, base)
			for i, suffix := range []string{"profile_ban_details.sql", "ban_login_notice.sql"} {
				body, err := fs.ReadFile(migrationsFS, fmt.Sprintf("migrations/%05d_%s", 122+i, suffix))
				if err != nil {
					t.Fatal(err)
				}
				mustExec(t, db, string(body))
				old := base + int64(i) + 1
				mustExec(t, db, `INSERT INTO schema_migrations VALUES(?,?,0)`, old, fmt.Sprintf("migrations/%05d_%s", old, suffix))
			}
			mustExec(t, db, `INSERT INTO profile(uid,name,banned,ban_until,ban_reason) VALUES(43,'old',1,unixepoch()+3600,'test');
				INSERT INTO ban_login_notice(digest,uid,expires) VALUES(zeroblob(32),43,unixepoch()+3600);`)
			for range 2 {
				if err := db.Migrate(); err != nil {
					t.Fatal(err)
				}
			}
			p, err := db.GetProfile(t.Context(), 43)
			if err != nil || p.InstanceID == "" || !p.Banned || p.BanUntil == 0 || p.BanReason != "test" {
				t.Fatalf("upgraded profile: %+v %v", p, err)
			}
			assertCount(t, db, `SELECT COUNT(*) FROM ban_login_notice WHERE digest=zeroblob(32) AND uid=43 AND expires>unixepoch()`, 1)
			assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version IN (118,119,122,123)`, 4)
		})
	}
}

func TestBanRollbackForLegacySeed(t *testing.T) {
	t.Parallel()
	db := openCatchHistoryDBAtVersion(t, 119)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO profile(uid,name,banned,ban_until,ban_reason) VALUES
		(43,'expired',1,unixepoch(),'old'),(44,'active',1,unixepoch()+3600,'active'),(45,'permanent',1,0,'permanent');
		INSERT INTO ban_login_notice(digest,uid,expires) VALUES(zeroblob(32),44,unixepoch()+3600);
		INSERT OR IGNORE INTO schema_migrations VALUES(121,'migrations/00121_fish_water_mask_seed.sql',0);`)
	instance := profileInstance(t, db, 44)
	script, err := os.ReadFile("assets/rollback_timed_ban.sql")
	if err != nil {
		t.Fatal(err)
	}
	// 清理迁移登记若失败，提示表和到期标记也须一并回滚。
	mustExec(t, db, `CREATE TRIGGER fail_downgrade BEFORE DELETE ON schema_migrations WHEN OLD.version=123
		BEGIN SELECT RAISE(ROLLBACK,'test'); END;`)
	if _, err := db.SQL.Exec(string(script)); err == nil {
		t.Fatal("回退脚本应报告登记清理失败")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM ban_login_notice WHERE uid=44`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM profile WHERE uid=43 AND banned=1`, 1)
	mustExec(t, db, `DROP TRIGGER fail_downgrade`)
	for range 2 {
		mustExec(t, db, string(script))
	}
	assertCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='ban_login_notice'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=123`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version IN (121,122)`, 2)
	assertCount(t, db, `SELECT COUNT(*) FROM profile WHERE uid=43 AND banned=0 AND ban_until=0 AND ban_reason=''`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM profile WHERE uid IN (44,45) AND banned=1`, 2)
	for range 2 {
		if err := db.Migrate(); err != nil {
			t.Fatal(err)
		}
	}
	if err := ValidateTableOwnership(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM ban_login_notice`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=123 AND name='migrations/00123_ban_login_notice.sql'`, 1)
	if p, err := db.GetProfile(t.Context(), 44); err != nil || p.InstanceID != instance || !p.Banned || p.BanUntil == 0 || p.BanReason != "active" {
		t.Fatalf("重新升级后封禁或档案发生变化: %+v %v", p, err)
	}
}
