package store

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestItemGUIDsByContainerType(t *testing.T) {
	db := openMigratedTestDB(t)
	ctx := t.Context()
	if _, err := db.SQL.ExecContext(ctx, `INSERT INTO item(guid,uid,container,type_id,slot,created_ts) VALUES
        ('b',731,'backpack',162,2,1),('a',731,'backpack',162,2,1),
        ('earlier',731,'backpack',162,2,NULL),('first',731,'backpack',162,1,7),
        ('other',732,'backpack',162,1,0),('house',731,'house',162,1,0),
        ('rod',731,'backpack',157,1,0),('unknown',731,'backpack',NULL,1,0)`); err != nil {
		t.Fatal(err)
	}
	got, err := db.ItemGUIDsByContainerType(ctx, 731, "backpack", 162)
	if err != nil || !slices.Equal(got, []string{"first", "earlier", "a", "b"}) {
		t.Fatalf("筛选或顺序错误: %v, %v", got, err)
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := db.ItemGUIDsByContainerType(canceled, 731, "backpack", 162); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// 同一背包中只有两张船票。两条路径都重读候选，避免把已移出的票当成有效票。
func BenchmarkTicketCandidates(b *testing.B) {
	db := openMigratedTestDB(b)
	seedSnapshotItems(b, db, 1000)
	if _, err := db.SQL.ExecContext(b.Context(), "UPDATE item SET type_id=162 WHERE guid IN (printf('%032x',1),printf('%032x',1000))"); err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"all", "typed"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			ctx := b.Context()
			for b.Loop() {
				var ids []string
				var err error
				if name == "all" {
					ids, err = db.ItemGUIDsByContainers(ctx, 731, []string{"backpack"})
				} else {
					ids, err = db.ItemGUIDsByContainerType(ctx, 731, "backpack", 162)
				}
				if err != nil {
					b.Fatal(err)
				}
				n := 0
				for _, id := range ids {
					row, err := db.GetItemByGUID(ctx, id)
					if err != nil {
						b.Fatal(err)
					}
					if row.TypeID == 162 {
						n++
					}
				}
				if n != 2 {
					b.Fatal(n)
				}
			}
		})
	}
}
