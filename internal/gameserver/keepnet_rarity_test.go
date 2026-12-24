package gameserver

import (
	"context"
	"testing"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// 用字面量锁定现有编码：f4 区分三档，f24 的 0x1 由两档稀有鱼共用。
func TestKeepnet25RarityField(t *testing.T) {
	s, db := newProgressSrv(t)
	if _, err := db.SQL.Exec(`INSERT INTO species_rarity(fish_key, rarity) VALUES('asp',2),('perch',1)`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, species   string
		grade           int64
		wantF4, wantF24 uint32
	}{
		{"普通", "unknown_fish", 1, 0, 0x0},
		{"稀有", "perch", 2, 1, 0x1},
		{"超稀有", "asp", 3, 2, 0x1},
		{"蓝冠未命名", "asp", 4, 2, 0x400000 | 0x1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := &store.KeepnetEntry{EchoGUID: "22222222222222222222222222222222", Species: tc.species, WeightG: 1200, LengthM: 0.55, Cat: tc.grade}
			tree := buildKeepnet25(entry, "", s.rarityOf25(entry.Species), "")
			checkKeepnetRarityWire(t, tree, tc.wantF4, tc.wantF24)
		})
	}
}

func TestKeepnetItemTreeRarityOverride(t *testing.T) {
	srv, _ := newEconomyTxTestServer(t)
	const uid int64 = 7358
	ctx := context.Background()
	// 显式写入旧快照。除 bit0 外，0x4、0x8、0x10 等位都应原样保留。
	for i, tc := range []struct {
		name            string
		rarity          int
		oldF4, oldF24   uint64
		wantF4, wantF24 uint32
	}{
		{"稀有补位", 1, 0, 0x4, 1, 0x5},
		{"超稀有补位", 2, 1, 0x1c, 2, 0x1d},
		{"缺条目清旧位", 0, 2, 0x1d, 0, 0x1c},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry, original := seedImportedKeepnetFish(t, srv, uid, 9+i, true)
			fields, err := FieldsFromJSON(original)
			if err != nil {
				t.Fatal(err)
			}
			fields[4].Num = ptrU64(tc.oldF4)
			fields[24].Num = ptrU64(tc.oldF24)
			snapshot, err := FieldsToJSON(fields)
			if err != nil {
				t.Fatal(err)
			}
			if err := srv.DB.UpdateItemFields(ctx, entry.EchoGUID, snapshot, 1, 1, 1, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := srv.DB.SQL.Exec(`DELETE FROM species_rarity WHERE fish_key='asp'`); err != nil {
				t.Fatal(err)
			}
			if tc.rarity != 0 {
				if _, err := srv.DB.SQL.Exec(`INSERT INTO species_rarity(fish_key, rarity) VALUES('asp',?)`, tc.rarity); err != nil {
					t.Fatal(err)
				}
			}
			tree := srv.keepnetItemTree(ctx, entry, entry.KeepLevel)
			checkKeepnetRarityWire(t, tree, tc.wantF4, tc.wantF24)
		})
	}
}

func checkKeepnetRarityWire(t *testing.T, tree *proto.Value, wantF4, wantF24 uint32) {
	t.Helper()
	body, err := proto.EncodeValue(tree, wiregen.Table())
	if err != nil {
		t.Fatal(err)
	}
	decoded := decodeKeepnetBody(t, body)
	if f := decoded.Field(4); f.Op != "BYTE" || f.U32() != wantF4 {
		t.Errorf("25.f4=%s/%d want BYTE/%d", f.Op, f.U32(), wantF4)
	}
	if f := decoded.Field(24); f.Op != "U32" || f.U32() != wantF24 {
		t.Errorf("25.f24=%s/%#x want U32/%#x", f.Op, f.U32(), wantF24)
	}
}
