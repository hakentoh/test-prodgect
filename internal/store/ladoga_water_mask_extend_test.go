package store

import (
	"context"
	"testing"
)

// 00132 把拉多加湖群岛水域标记从「客户端水面体 0..2000 方块」补齐到
// 纸地图/声呐区覆盖的整个地形范围，保住落在原方块外的真实固定点。

func TestLadogaWaterMaskExtendCoversTerrainAndFixedPoints(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 123) // 00132 尚未执行
	ctx := context.Background()
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}

	// 追加格覆盖纸图地形范围 gx/gz ∈ [-62,311]。最新 main 的 00121 已写入
	// 原方块 [0,249]² 内 61833 格真实水深(1..52m)，故深度断言只针对本迁移
	// 追加的方块外格，这些格按纸图 6 档中值取 7..48m。
	var gx0, gx1, gz0, gz1 float64
	if err := db.SQL.QueryRow(`SELECT MIN(gx),MAX(gx),MIN(gz),MAX(gz)
		FROM fish_water_mask WHERE loc='拉多加湖群岛'`).Scan(&gx0, &gx1, &gz0, &gz1); err != nil {
		t.Fatal(err)
	}
	if gx0 != -62 || gx1 != 311 || gz0 != -62 || gz1 != 311 {
		t.Fatalf("掩码范围应为 gx/gz [-62,311]，实得 gx %.0f..%.0f gz %.0f..%.0f", gx0, gx1, gz0, gz1)
	}
	var d0, d1 float64
	if err := db.SQL.QueryRow(`SELECT MIN(depth),MAX(depth) FROM fish_water_mask
		WHERE loc='拉多加湖群岛' AND (gx<0 OR gx>249 OR gz<0 OR gz>249)`).Scan(&d0, &d1); err != nil {
		t.Fatal(err)
	}
	if d0 < 7 || d1 > 48 {
		t.Fatalf("新增格深度超出纸图色阶中值范围: %.1f..%.1f", d0, d1)
	}

	// 原掩码方块外、z≈2330 的真实固定点所在格必须成为水域。
	fixed := [][2]int{{35, 292}, {73, 303}, {83, 291}, {103, 290}, {104, 291}, {221, 285}, {224, 290}}
	for _, p := range fixed {
		var has int
		if err := db.SQL.QueryRow(`SELECT COUNT(*) FROM fish_water_mask
			WHERE loc='拉多加湖群岛' AND gx=? AND gz=? AND depth>0`, p[0], p[1]).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != 1 {
			t.Fatalf("固定点格 (%d,%d) 未成为水域", p[0], p[1])
		}
	}

	// 重复迁移幂等。
	n, err := rowCount(ctx, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='拉多加湖群岛'`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	n2, err := rowCount(ctx, db, `SELECT COUNT(*) FROM fish_water_mask WHERE loc='拉多加湖群岛'`)
	if err != nil {
		t.Fatal(err)
	}
	if n2 != n {
		t.Fatalf("重复迁移改变了掩码格数: %d -> %d", n, n2)
	}
}

func TestLadogaWaterMaskExtendKeepsExistingCells(t *testing.T) {
	db := openCatchHistoryDBAtVersion(t, 123)
	if _, err := db.SQL.Exec(`INSERT INTO fish_water_mask(loc,gx,gz,kind,depth,updated_ts)
		VALUES('拉多加湖群岛',104,291,'pond',42.5,999)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(); err != nil {
		t.Fatal(err)
	}
	var depth float64
	var ts int64
	if err := db.SQL.QueryRow(`SELECT depth,updated_ts FROM fish_water_mask
		WHERE loc='拉多加湖群岛' AND gx=104 AND gz=291`).Scan(&depth, &ts); err != nil {
		t.Fatal(err)
	}
	if depth != 42.5 || ts != 999 {
		t.Fatalf("已有格被覆盖: depth=%v ts=%v", depth, ts)
	}
}

func rowCount(ctx context.Context, db *DB, q string) (int, error) {
	var n int
	err := db.SQL.QueryRowContext(ctx, q).Scan(&n)
	return n, err
}
