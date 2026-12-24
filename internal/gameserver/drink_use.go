package gameserver

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
)

// foodSatietyFullThreshold：饱食度到这个值就视为“吃饱”，再吃只会浪费物品。
// 用略低于 1.0 的阈值，避免浮点累加尾差让玩家永远差一点点吃不饱。
const foodSatietyFullThreshold = 0.995

// operationResultPlayerFull 官服操作结果码 55：玩家已吃饱
// （kOperationResult_PlayerFull，客户端枚举 abadjfbfdjb.lpkkndpoicm）。
const operationResultPlayerFull = 55

type drinkUseReceipt struct {
	BodySHA256     string
	ExpectResponse bool
	Body           []byte
	CreatedAt      int64 `json:"created_at"`
}

// useAlcoholDrink 将扣物、酒兴/消耗品恢复和业务回执一起提交；其它物品沿用原处理器。
// 酒类按经验加成规则（drink_rules.go），食品/热饮按状态恢复规则
// （consumableRestoreForItem：咖啡→精力+少量饱食度、茶→舒适度、可可→饱食+精力、食品→饱食度）。
func (s *Server) useAlcoholDrink(ctx *Ctx) ([]byte, bool) {
	if !s.requireDB(ctx) {
		return nil, false
	}
	var tx *sql.Tx
	fail := func(message string) ([]byte, bool) {
		return failItemUse(ctx, tx, message)
	}
	failed := func(err error) ([]byte, bool) {
		ctx.Log.Warn("饮用未完成", "err", err)
		return fail("饮用未完成，请重试")
	}
	cctx, cancel := ctx.Sess.newPushContext()
	defer cancel()
	uid := ctx.Sess.Userid
	// tunableF 首次装载有 2 秒超时的表查询，不能发生在持锁事务内
	//（查询等待锁会超时并静默回退默认值）；统一在开事务前取好状态机参数，
	// 并叠加当前装备的精力上限/恢复加成。
	cond := s.conditionParamsForUID(cctx, uid)
	key, bodySHA := requestReceiptKey(ctx)
	receiptKey := fmt.Sprintf("drink-use:%d:%s:%d:%d:%d", uid, key.TokenHash, key.Main, key.Sub, key.CallID)
	var err error
	tx, err = beginEconomyTx(cctx, s.DB)
	if err != nil {
		return failed(err)
	}
	defer tx.Rollback()
	// 先取写锁，避免读取快照后再升级锁失败。
	if err := store.KVLockTx(cctx, tx, receiptKey); err != nil {
		return failed(err)
	}

	saved, _, err := store.KVGetTx(cctx, tx, receiptKey)
	if err == nil {
		var receipt drinkUseReceipt
		if err := json.Unmarshal([]byte(saved), &receipt); err != nil {
			return failed(err)
		}
		if receipt.BodySHA256 != bodySHA || receipt.ExpectResponse != ctx.ExpectResponse {
			return fail("饮用请求与已处理的请求不一致")
		}
		return receipt.Body, true
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return failed(err)
	}

	storage, hasStorage := ctx.ArgInt(0)
	if ctx.Tree == nil || ctx.Tree.Kind != proto.KindArgs || len(ctx.Tree.Items) != 2 {
		return nil, false
	}
	arg := ctx.Tree.ArgItem(1)
	if arg == nil || arg.Kind != proto.KindGuid || !validRigGUID(arg.Hex) {
		return nil, false
	}
	row, err := getItemTx(cctx, tx, arg.Hex)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false
	}
	if err != nil {
		return failed(err)
	}
	def, err := store.LookupItemDefForItem(cctx, tx, row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false
	}
	if err != nil {
		return failed(err)
	}
	rule, isDrink := drinkRuleForItem(def.ItemID)
	restoreKind, isConsumable := "", false
	if !isDrink {
		restoreKind, isConsumable = consumableRestoreForItem(def.ItemID)
		// 状态机总开关关闭时食品/热饮维持旧行为（落回通用 handler，不扣不恢复）。
		if isConsumable && !cond.Enabled {
			isConsumable = false
		}
		// 健康开关关闭时药品同样旁路：Sorbimax 不扣物也无恢复效果，
		// 落回通用 handler，避免"吃了白扔"。
		if isConsumable && restoreKind == "medicine" && !cond.HealthEnabled {
			isConsumable = false
		}
	}
	if !isDrink && !isConsumable {
		return nil, false
	}
	if ctx.Sess.Closed() {
		return fail("会话已关闭，请重新连接")
	}
	if !hasStorage || storage != 0 || row.UID != uid || row.Container != "backpack" || row.RigGUID != "" {
		return fail("只能使用自己背包中的消耗品")
	}
	if def.Category != 26 || row.WireClass != "aafdnnmleob" || row.TypeID != 128 {
		return fail("消耗品状态无效，请刷新背包")
	}
	fields, err := FieldsFromJSON(row.FieldsJSON)
	if err != nil {
		return failed(err)
	}
	qtyIdx := stackQtyFieldIdx(row.WireClass)
	if len(fields) != len(s.table.OpsFor(row.WireClass)) {
		return fail("饮品数量无效，请刷新背包")
	}
	if qtyIdx < 0 || qtyIdx >= len(fields) || fields[qtyIdx].Num == nil || row.Qty <= 0 ||
		u64Of(fields[qtyIdx].Num) != uint64(row.Qty) || uint64(row.Qty) > 0xffffffff {
		return fail("饮品数量无效，请刷新背包")
	}

	// 同一事务中先判饱，再扣物或写入酒兴。药品独立按健康值判断。
	// 已成功请求的重放已在前面返回原回执，不会因本次吃饱被误拒。
	if cond.Enabled {
		cur, err := store.EnsurePlayerConditionTx(cctx, tx, uid)
		if err != nil {
			return failed(err)
		}
		if restoreKind != "medicine" && cur.Secondary >= foodSatietyFullThreshold {
			_ = tx.Rollback()
			ctx.ReplyOperationResult(operationResultPlayerFull)
			return nil, true
		}
		if isConsumable && !consumableRestoreChanges(*cur, restoreKind, cond) {
			// 例如舒适度已满时喝茶，维持原背包快照，不白扣一份。
			return nil, false
		}
	}

	if isDrink {
		if _, err := store.AdvanceDrinkBonusesTx(cctx, tx, uid, s.drinkRunKey(), time.Now(), s.drinkOnline(uid), s.drinkMaxGap()); err != nil {
			return failed(err)
		}
	}
	if _, err := consumeItemQtyTx(cctx, tx, row, 1); err != nil {
		return failed(err)
	}
	if isDrink {
		if err := store.AddDrinkBonusTx(cctx, tx, uid, rule.Category, rule.Peak, rule.Duration, row.GUID); err != nil {
			return failed(err)
		}
	}
	if isConsumable {
		// 消耗品恢复：与扣物同事务，失败整体回滚。
		if err := applyConsumableRestoreTx(cctx, tx, uid, restoreKind, cond, time.Now()); err != nil {
			return failed(err)
		}
	}

	updated, removed, err := buildConsumedItemSnapshot(row, def)
	if err != nil {
		return failed(err)
	}
	body, err := proto.EncodeValue(buildRigSnapshot800(nil, updated, removed), ctx.Sess.Table())
	if err != nil {
		return failed(err)
	}
	receipt, err := json.Marshal(drinkUseReceipt{
		BodySHA256: bodySHA, ExpectResponse: ctx.ExpectResponse, Body: body,
		CreatedAt: time.Now().UnixMilli(),
	})
	if err != nil {
		return failed(err)
	}
	if err := store.KVInsertTx(cctx, tx, receiptKey, string(receipt)); err != nil {
		return failed(err)
	}
	if err := tx.Commit(); err != nil {
		return failed(err)
	}
	scheduleBaitChangePush(ctx, row.GUID, updated, removed, func(change baitChange) {
		ctx.Sess.pushBaitChange(change)
		if isDrink {
			// 酒兴播报：喝酒当刻即时推一条（开关默认关）。合并进已有的
			// AfterResponse 回调，避免多注册一个回调破坏 4/8 的响应结构断言。
			// 用回调执行时刻，而非事务开始时刻，避免慢事务里剩余时间少几秒。
			s.maybePushDrinkReport(ctx.Sess, time.Now())
		}
	})
	if isConsumable {
		// 恢复生效后立即补推一次 2/2，让对应状态条平滑回升。
		ctx.AfterResponse(func() { pushKeepalive(ctx.Sess) })
	}
	return body, true
}
