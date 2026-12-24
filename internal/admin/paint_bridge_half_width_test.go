package admin

import (
	"context"
	"testing"

	"rf4server/internal/config"
	"rf4server/internal/logging"
)

// 写入链传进来的 loc 是中文水域名（loc_alias.loc），不是 level key；
// bridge 必须先解析成 level key 再查 fishmaps，否则半径上限永远回落到 200 m。
func TestPaintBridgeMapHalfWidthMResolvesChineseLoc(t *testing.T) {
	db := testDB(t)
	for _, row := range []string{
		`INSERT INTO loc_alias(alias, loc) VALUES ('level_001_lake', '测试湖')`,
		`INSERT INTO loc_alias(alias, loc) VALUES ('level_012_north_sea', '挪威海')`,
	} {
		if _, err := db.SQL.Exec(row); err != nil {
			t.Fatal(err)
		}
	}
	srv := NewServer(config.Admin{HTTPAddr: "127.0.0.1:0", JWTSecret: "test"}, db, logging.Discard(), WebFS())
	b := &paintBridge{s: srv}
	ctx := context.Background()

	for _, tc := range []struct {
		loc   string
		want  float64
		found bool
	}{
		{"测试湖", 300, true},  // Scenes[level_001_lake].Size = 600
		{"挪威海", 2695, true}, // 海图不在 Scenes，按 level key 特判
		{"未登记水域", 0, false}, // 解析不到 level key，交给 paint 侧回落
	} {
		got, ok := b.MapHalfWidthM(ctx, tc.loc)
		if got != tc.want || ok != tc.found {
			t.Errorf("MapHalfWidthM(%q) = (%v,%v), want (%v,%v)", tc.loc, got, ok, tc.want, tc.found)
		}
	}
}
