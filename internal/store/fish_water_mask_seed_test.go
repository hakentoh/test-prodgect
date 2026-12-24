package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"testing"
)

// 00121 内置水域标记种子（17 张水域 / 108,732 格）的全量摘要。
const builtinWaterMaskDigest = "ba2cbb0ebc530eba963ac4ff4bb4bb9c9d959b9e5612f0af8a97f946ca415e16"

// 00132 在 00121 种子之上为拉多加湖群岛追加方块外水域格 70,581 个。
// 本文件锁定的是 00121 种子本身，叠加 00132 的测试期望值需加上这个增量。
const ladogaExtendAddedCells = 70581

func waterMaskDigest(t *testing.T, db *DB) (int, string) {
	t.Helper()
	rows, err := db.SQL.Query(
		`SELECT loc,gx,gz,kind,depth,updated_ts FROM fish_water_mask ORDER BY loc,gz,gx`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	h := sha256.New()
	n := 0
	for rows.Next() {
		var loc, kind string
		var gx, gz int
		var depth float64
		var ts int64
		if err := rows.Scan(&loc, &gx, &gz, &kind, &depth, &ts); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%s|%d|%d|%s|%s|%d\n", loc, gx, gz, kind,
			strconv.FormatFloat(depth, 'f', -1, 64), ts)
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return n, hex.EncodeToString(h.Sum(nil))
}

// TestBuiltInWaterMaskSeed 锁定 00121 内置水域标记的规模、分类、深度范围与逐行摘要。
// 用迁移到 00121 为止的库，避免后续 00132 拉多加扩展混入种子摘要。
func TestBuiltInWaterMaskSeed(t *testing.T) {
	t.Parallel()
	db := openCatchHistoryDBAtVersion(t, 121)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask`, 108732)
	assertCount(t, db, `SELECT COUNT(DISTINCT loc) FROM fish_water_mask`, 17)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='挪威海'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE kind='sea'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE kind='pond'`, 71874)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE kind='river'`, 36792)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE kind='dead'`, 66)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE depth < 1 OR depth > 255`, 0)
	n, digest := waterMaskDigest(t, db)
	if n != 108732 || digest != builtinWaterMaskDigest {
		t.Fatalf("内置水域标记摘要 = %d/%s，期望 108732/%s", n, digest, builtinWaterMaskDigest)
	}
}

// TestBuiltInWaterMaskSeedSkipsExistingMap 已有水域标记的水域保持原样，空水域才补内置整图。
func TestBuiltInWaterMaskSeedSkipsExistingMap(t *testing.T) {
	t.Parallel()
	db := openCatchHistoryDBAtVersion(t, 117)
	if _, err := db.SQL.Exec(`INSERT INTO fish_water_mask(loc,gx,gz,kind,depth,updated_ts)
		VALUES('亚马河',7,7,'pond',3.5,999)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='亚马河'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask
		WHERE loc='亚马河' AND gx=7 AND gz=7 AND depth=3.5`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='挪威海'`, 0)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='下通古斯卡河'`, 6595)
	// 全量迁移到最新后还包含 00132 的拉多加扩展格。
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask`, 108732-6671+1+ladogaExtendAddedCells)
}

// TestBuiltInWaterMaskSeedRollsBackOnFailure 迁移登记失败时 00121 整批回滚：
// 自定义水域格原样保留、不留下部分内置种子、不登记版本 121；去掉触发器后重试成功且重复迁移幂等。
func TestBuiltInWaterMaskSeedRollsBackOnFailure(t *testing.T) {
	t.Parallel()
	db := openCatchHistoryDBAtVersion(t, 117)
	if _, err := db.SQL.Exec(`INSERT INTO fish_water_mask(loc,gx,gz,kind,depth,updated_ts)
		VALUES('亚马河',7,7,'pond',3.5,999);
		CREATE TRIGGER reject_water_seed BEFORE INSERT ON schema_migrations
		WHEN NEW.version=121 BEGIN SELECT RAISE(ABORT,'water seed failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err == nil {
		t.Fatal("必须回滚失败的迁移")
	}
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='亚马河' AND gx=7 AND gz=7
		AND kind='pond' AND depth=3.5 AND updated_ts=999`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=121`, 0)

	mustExec(t, db, `DROP TRIGGER reject_water_seed`)
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	n, digest := waterMaskDigest(t, db)
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask`, 108732-6671+1+ladogaExtendAddedCells)
	assertCount(t, db, `SELECT COUNT(*) FROM schema_migrations WHERE version=121`, 1)
	if err := db.Migrate(); err != nil {
		t.Fatalf("重复迁移应幂等: %v", err)
	}
	n2, digest2 := waterMaskDigest(t, db)
	if n2 != n || digest2 != digest {
		t.Fatalf("重复迁移改变了内置种子: %d/%s -> %d/%s", n, digest, n2, digest2)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='亚马河' AND gx=7 AND gz=7
		AND kind='pond' AND depth=3.5 AND updated_ts=999`, 1)
}
