package gameserver

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"rf4server/internal/store"
)

type stackOrigin struct {
	known string
	seen  []string
	fail  error
}

func (o *stackOrigin) Record(context.Context, store.SQLExecer, string, string) error {
	return o.fail
}

func (o *stackOrigin) CanMerge(ctx context.Context, q store.ItemQuery, guid string) (bool, error) {
	o.seen = append(o.seen, guid)
	if o.fail != nil {
		return false, o.fail
	}
	var ok bool
	err := q.QueryRowContext(ctx, "SELECT guid=? FROM item WHERE guid=?", o.known, guid).Scan(&ok)
	return ok, err
}

func TestItemOriginFiltersOnlyEligibleStacks(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	ctx := t.Context()
	const id = "fish_pieces"
	first := preparedStack(t, s, id, 10, 10)
	second := preparedStack(t, s, id, 20, 11)
	other := preparedStack(t, s, id, 30, 12)
	other.Container = "rig"
	later := preparedStack(t, s, id, 40, 13)
	first.Slot, second.Slot, later.Slot = 1, 2, 3
	for _, it := range []*store.Item{first, second, other, later} {
		if err := db.InsertItem(ctx, it); err != nil {
			t.Fatal(err)
		}
	}
	gift := preparedStack(t, s, id, 5, 14)
	origin := &stackOrigin{known: second.GUID}
	gift.Origin = origin
	tx := stackTestTx(t, db)
	row, merged, err := grantPreparedItemTx(ctx, tx, gift, true)
	if err != nil || !merged || row.GUID != second.GUID || row.Qty != 25 || !slices.Equal(origin.seen, []string{first.GUID, second.GUID}) {
		t.Fatalf("普通发放: %+v, %v, 候选 %v", row, err, origin.seen)
	}
	row, err = grantEventStageGiftItemTx(ctx, tx, gift)
	if err != nil || row.GUID != second.GUID || row.Qty != 30 {
		t.Fatalf("阶段礼物: %+v, %v", row, err)
	}
	origin.fail = sql.ErrNoRows
	if _, _, err := grantPreparedItemTx(ctx, tx, gift, true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("检查失败被当成没有匹配堆: %v", err)
	}
	if _, err := getItemTx(ctx, tx, gift.GUID); err != sql.ErrNoRows {
		t.Fatalf("查询失败后仍创建物品: %v", err)
	}
}

type rigCatalogProbe struct {
	store.ItemCatalog
}

func (rigCatalogProbe) ForItem(ctx context.Context, q store.ItemQuery, owner int64, row *store.Item) (*store.ItemDef, error) {
	var attrs string
	if err := q.QueryRowContext(ctx, "SELECT attrs FROM test_rod WHERE uid=? AND guid=?", owner, row.GUID).Scan(&attrs); err != nil {
		return nil, err
	}
	return &store.ItemDef{NumericID: row.NumericID, ItemID: row.ItemID, Category: gearCatRod, AttrsJSON: attrs}, nil
}

func TestItemCatalogRigFallbackUsesOpenTransaction(t *testing.T) {
	s, db := newRigTestServer(t)
	db.SQL.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s.ItemCatalog = rigCatalogProbe{}
	tx := stackTestTx(t, db)
	if _, err := tx.ExecContext(ctx, `CREATE TEMP TABLE test_rod(uid INTEGER, guid TEXT, attrs TEXT);
		INSERT INTO test_rod VALUES(7,'my-rod','{"fopbhlmkcpe":16}')`); err != nil {
		t.Fatal(err)
	}
	rod := &store.Item{GUID: "my-rod", UID: 7, ItemID: "extra.rod", NumericID: 81001}
	name, typ := s.resolveRigIdentityForWrite(ctx, tx, nil, rod, replaceRigName)
	if ctx.Err() != nil || name != "rig_MarineBottomClassic" || typ != 55 {
		t.Fatalf("缺省竿型未读到事务内的实例: %q %d, %v", name, typ, ctx.Err())
	}
	other := store.WithItemCatalog(ctx, 8, rigCatalogProbe{})
	if got := store.ItemCatalogOwner(s.itemContext(other, 7)); got != 8 {
		t.Fatalf("覆盖了调用方的玩家目录: %d", got)
	}
}

func TestItemOriginRefillUsesStableID(t *testing.T) {
	s, db := newStaticRigTestServer(t)
	bait := preparedStack(t, s, "fish_pieces", 4, 10)
	other := preparedStack(t, s, "dip_op_c", 8, 11)
	for _, row := range []*store.Item{bait, other} {
		if err := db.InsertItem(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	tx := stackTestTx(t, db)
	request := slotBaitRefill{NumericID: other.NumericID, ItemID: bait.ItemID}
	got, err := s.refillSourceTx(t.Context(), tx, splitUID, request)
	if err != nil || got.GUID != bait.GUID {
		t.Fatalf("编号复用时应选原物品: %+v, %v", got, err)
	}
	request.ItemID = ""
	got, err = s.refillSourceTx(t.Context(), tx, splitUID, request)
	if err != nil || got.GUID != other.GUID {
		t.Fatalf("原版记录仍按编号选取: %+v, %v", got, err)
	}
}

func (rigCatalogProbe) ByItemID(_ context.Context, _ store.ItemQuery, owner int64, id string) (*store.ItemDef, error) {
	return &store.ItemDef{NumericID: 81000 + owner, ItemID: id, Category: gearCatRod}, nil
}

func TestItemCatalogNeverBorrowsAnotherPlayersBinding(t *testing.T) {
	s, db := newRigTestServer(t)
	s.ItemCatalog = rigCatalogProbe{}
	ctx := store.WithItemCatalog(t.Context(), 8, s.ItemCatalog)
	if _, err := db.SQL.ExecContext(ctx, "CREATE TABLE test_rod(uid INTEGER, guid TEXT, attrs TEXT)"); err != nil {
		t.Fatal(err)
	}
	rod := &store.Item{GUID: "unknown", UID: 7, ItemID: "extra.rod", NumericID: 81007}
	if def, err := s.itemDefForRow(ctx, rod); err != sql.ErrNoRows || def != nil {
		t.Fatalf("跨玩家回退借用了活动目录: %+v, %v", def, err)
	}
	if it, err := s.prepareNewItem(ctx, rod.UID, rod.ItemID, "backpack", 1, ""); err == nil || it != nil {
		t.Fatalf("用其他玩家的目录发放了物品: %+v, %v", it, err)
	}
	if _, err := s.CreateItem(ctx, rod.UID, rod.ItemID, "backpack", 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("跨玩家直接发放未拒绝: %v", err)
	}
	rod.UID = 8
	if def, err := s.itemDefForRow(ctx, rod); err != nil || def.NumericID != 81008 {
		t.Fatalf("同玩家回退不可用: %+v, %v", def, err)
	}
}
