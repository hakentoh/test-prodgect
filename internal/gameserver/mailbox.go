package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/store"
	"rf4server/internal/wiregen"
)

// 邮箱 19/x。
//
// 协议字段 f5 恒为 0（Message）；数据库中的 kind 仅用于内部区分文本和附件，
// 不能作为协议 type 下发。邮件 GUID 是数字 id 的 32 位十六进制形式。
//
// 领取失败反馈不用 kOperationResult_* 枚举：该枚举没有"邮件附件发不出来"
// 这一语义，实机验证码 65 会显示成"没有足够的技能点来升级能力"（误导玩家）。
// 改用普通异常 + 中文 message，见 notifyMailClaimFailed。

func mailIDToGUID(id int64) string { return fmt.Sprintf("%032x", uint64(id)) }

func mailGUIDToID(g string) int64 {
	v, err := strconv.ParseInt(g, 16, 64)
	if err != nil {
		return 0
	}
	return v
}

// parseMailIDArg 解析管理指令里的邮件 id 参数，返回 0 表示非法。
//
// 必须区分两种形式：协议字段是 32 位十六进制 GUID（mailIDToGUID 的产物），
// 而管理后台按十进制入队（handlePlayerMailDelete）。若一律按十六进制解析，
// 十进制 "10" 会被读成 16，导致删错邮件、且后台仍显示"已排队"。
func parseMailIDArg(raw string) int64 {
	if raw == "" {
		return 0
	}
	// 32 位纯十六进制 = GUID 形式；其余按十进制。
	if len(raw) == 32 && isHex32(raw) {
		return mailGUIDToID(raw)
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// 19/7 会把当前页的助手回复移出未读集合。连续翻页时按上页末尾的
// 邮件 ID 续读，避免在缩短后的列表上再次跳过已读行。只缓存游标，不缓存正文。
type mailPageCursor struct {
	nextOffset, lastID int64
}

// hMailList 19/6：guidarr（分页 offset/limit）。
func hMailList(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	ints := treeInts(ctx.Tree)
	offset, limit := int64(0), int64(-1)
	if len(ints) > 0 {
		offset = int64(ints[0])
	}
	if len(ints) > 1 {
		limit = int64(ints[1])
	}
	pushCtx, cancelPush := ctx.Sess.newPushContext()
	mails, err := ctx.Sess.Srv.DB.MailList(pushCtx, ctx.Sess.Userid, true)
	cancelPush()
	if err != nil {
		return nil, false
	}
	const cursorKey = "mail.page"
	start := offset
	if v, ok := ctx.Sess.GetState(cursorKey); ok && offset > 0 {
		if prev, ok := v.(mailPageCursor); ok && prev.nextOffset == offset {
			start = 0
			for start < int64(len(mails)) && mails[start].ID >= prev.lastID {
				start++
			}
		}
	}
	var guids []string
	var lastID int64
	for i, m := range mails {
		if int64(i) < start {
			continue
		}
		if limit >= 0 && int64(len(guids)) >= limit {
			break
		}
		lastID = m.ID
		guids = append(guids, mailIDToGUID(m.ID))
	}
	body, err := proto.EncodeValue(proto.GuidArr(guids), ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	next := mailPageCursor{}
	if limit > 0 && int64(len(guids)) == limit {
		next = mailPageCursor{nextOffset: offset + limit, lastID: lastID}
	}
	ctx.Sess.SetState(cursorKey, next)
	return body, true
}

// buildMail11062 读信详情（f0 text、f1 附件 args("308")[11063]、f2 guid、f3 FILETIME、f4 sender、f5 type=0）。
func (s *Server) buildMail11062(ctx context.Context, m *store.MailRow) *proto.Value {
	items := proto.Args(proto.S("308"))
	if m.ItemsJSON != "" {
		var list []store.MailItem
		if err := json.Unmarshal([]byte(m.ItemsJSON), &list); err == nil {
			// 新旧附件都按物品定义补展示信息，不修改领取快照。
			for _, it := range list {
				g := it.GUID
				if g == "" {
					g = NewItemGUID()
				}
				var category uint32
				var manufacturer, family string
				asset := it.ItemID
				if def, err := s.DB.GetItemDefByItemID(ctx, it.ItemID); err == nil {
					category = uint32(def.Category)
					asset = mailPreview(def)
					manufacturer, family = def.Kind, def.Brand
				} else {
					s.log.Warn("邮件附件展示定义读取失败", "mail", m.ID, "item", it.ItemID, "err", err)
				}
				items.Items = append(items.Items, wiregen.MustMakeObj("fhobhhbebdg", map[int]*proto.Value{
					0: proto.Guid(g),
					1: proto.U32(category),
					2: proto.StrVal(it.ItemID),
					3: proto.StrVal(asset),
					4: proto.StrVal(manufacturer),
					5: proto.StrVal(family),
					6: proto.U32(uint32(it.Qty)),
				}))
			}
		}
	}
	var text *string
	if m.Text != "" {
		text = &m.Text
	}
	return wiregen.MustMakeObj("hoabkabpoom", map[int]*proto.Value{
		0: proto.Str(text),
		1: items,
		2: proto.Guid(mailIDToGUID(m.ID)),
		3: proto.U64(uint64(proto.UnixToFiletime(int64(m.CreatedTS)))),
		4: proto.U32(uint32(m.Sender)),
		5: proto.U32(0), // MailboxItemTypes.Message
	})
}

// notifyMail 在邮件事务提交后向收件人的全部在线会话发送完整邮件快照。
// 空参数不会给客户端提供新条目；附件仍须通过领取接口进入背包。
func (s *Server) notifyMail(ctx context.Context, uid, id int64) {
	mail, err := s.DB.MailGet(ctx, uid, id)
	if err != nil {
		s.log.Warn("邮件在线通知读取失败", "uid", uid, "mail_id", id, "err", err)
		return
	}
	if mail.Read != 0 {
		return
	}
	body := proto.Args524(s.buildMail11062(ctx, mail))
	var sent int
	for _, sess := range s.sessionsForUID(uid) {
		if sess.Push(19, 10, body) != 0 {
			sent++
		} else {
			s.log.Warn("邮件在线通知发送失败", "uid", uid, "mail_id", id, "sid", sess.ID)
		}
	}
	s.log.Info("邮件在线通知", "uid", uid, "mail_id", id, "sessions", sent)
}

// isAssistantReply 报告这封邮件是否为虚拟助手（查鱼/钓具）的未读纯文本回复。
//
// 19/10 只通知新回复，不能据此判断玩家已读。仅在 19/7 读取详情后置读。
// 带附件或附件快照的助手邮件
// （例如手工塞进去的礼包）保持未读，仍由 19/3 领取事务在入包后置读，
// 避免读一眼详情就把还没领的附件藏掉。
func isAssistantReply(m *store.MailRow) bool {
	return isVirtualContact(m.Sender) && m.Read == 0 && m.Kind == 0 &&
		m.ItemsJSON == "" && m.AttachmentSnapshotVersion == 0
}

// hMailGet 19/7：args("524")[11062...]。
func hMailGet(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	out := proto.Args524()
	var replyIDs []int64
	for _, g := range deepGUIDs(ctx.Tree) {
		id := mailGUIDToID(g)
		if id == 0 {
			continue
		}
		pushCtx, cancelPush := ctx.Sess.newPushContext()
		m, err := ctx.Sess.Srv.DB.MailGet(pushCtx, ctx.Sess.Userid, id)
		cancelPush()
		if err == nil && m != nil {
			pushCtx, cancelPush := ctx.Sess.newPushContext()
			mail := ctx.Sess.Srv.buildMail11062(pushCtx, m)
			cancelPush()
			out.Items = append(out.Items, mail)
			if isAssistantReply(m) {
				replyIDs = append(replyIDs, m.ID)
			}
		}
	}
	body, err := proto.EncodeValue(out, ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	// 仅在详情编码成功后置读本次返回的助手回复。附件仍由领取事务处理。
	if len(replyIDs) > 0 {
		ids, err := json.Marshal(replyIDs)
		if err != nil {
			return nil, false
		}
		pushCtx, cancelPush := ctx.Sess.newPushContext()
		defer cancelPush()
		if _, err := ctx.Sess.Srv.DB.SQL.ExecContext(pushCtx, `UPDATE mail SET read=1
			WHERE uid=? AND sender IN (?,?) AND read=0 AND kind=0
			AND COALESCE(items_json,'')='' AND COALESCE(attachment_snapshot_version,0)=0
			AND id IN (SELECT value FROM json_each(?))`,
			ctx.Sess.Userid, fishQueryContactUID, gearAssistantUID, string(ids)); err != nil {
			ctx.Log.Warn("19/7 标记助手回复已读失败", "err", err)
		}
	}
	return body, true
}

// hMailSendMessage 19/1：args = [收件人 uid, 正文]，响应 null。
func hMailSendMessage(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	ints := treeInts(ctx.Tree)
	texts := treeStrs(ctx.Tree)
	toUID := int64(0)
	if len(ints) > 0 {
		toUID = int64(ints[0])
	}
	text := ""
	if len(texts) > 0 {
		text = texts[0]
	}
	if toUID == fishQueryContactUID {
		return srv.receiveFishQuery(ctx, text)
	}
	if toUID == gearAssistantUID {
		return srv.receiveGearAssistant(ctx, text)
	}
	if toUID > 0 && toUID != ctx.Sess.Userid {
		cctx, cancel := ctx.Sess.newPushContext()
		defer cancel()
		tx, err := beginEconomyTx(cctx, srv.DB)
		var mailID int64
		if err == nil {
			defer func() { _ = tx.Rollback() }()
			var result sql.Result
			result, err = tx.ExecContext(cctx, `
				INSERT INTO mail(uid, sender, kind, text, items_json, created_ts, read)
				VALUES(?,?,0,?,NULL,?,0)`, toUID, ctx.Sess.Userid, text, float64(time.Now().Unix()))
			if err == nil {
				mailID, err = result.LastInsertId()
			}
			if err == nil {
				err = tx.Commit()
			}
		}
		if err != nil {
			ctx.Log.Warn("19/1 发送文本邮件失败", "to", toUID, "err", err)
		} else {
			srv.notifyMail(cctx, toUID, mailID)
		}
	}
	return []byte{0x00}, true
}

// setTreeQty 修改物品树中的数量字段（仅用于 19/2 的回执快照）。
func setTreeQty(tree *proto.Value, qty int64) {
	if tree == nil || tree.Kind != proto.KindObj {
		return
	}
	setItemQty(tree.Class, tree.Fields, uint64(qty))
}

const mailItemSnapshotVersion int64 = 1

// mailItemSnapshotFromRow 在寄件事务内复制源 item 行的完整实例状态。
// 计件物品只寄出 count，因此 fields_json 内的数量也同步为本次寄出的数量；
// 非计件物品保持字段快照不变。GUID 仍是源实例 GUID，领取时再按既有规则
// 决定保留（非计件）还是重分配（计件）。
func mailItemSnapshotFromRow(row *store.Item, qty int64, countable bool) (store.MailItem, error) {
	if row == nil {
		return store.MailItem{}, fmt.Errorf("空物品快照")
	}
	if row.GUID == "" || row.ItemID == "" || row.WireClass == "" || row.FieldsJSON == "" {
		return store.MailItem{}, fmt.Errorf("物品实例数据不完整: %s", row.GUID)
	}
	if qty < 1 {
		qty = 1
	}
	fieldsJSON := row.FieldsJSON
	if countable {
		fields, err := FieldsFromJSON(row.FieldsJSON)
		if err != nil {
			return store.MailItem{}, err
		}
		if setItemQty(row.WireClass, fields, uint64(qty)) {
			fieldsJSON, err = FieldsToJSON(fields)
			if err != nil {
				return store.MailItem{}, err
			}
		}
	}
	return store.MailItem{
		GUID:            row.GUID,
		ItemID:          row.ItemID,
		Qty:             qty,
		SnapshotVersion: mailItemSnapshotVersion,
		UID:             row.UID,
		NumericID:       row.NumericID,
		WireClass:       row.WireClass,
		TypeID:          row.TypeID,
		Container:       row.Container,
		Slot:            row.Slot,
		RigGUID:         row.RigGUID,
		BuyPrice:        row.BuyPrice,
		FieldsJSON:      fieldsJSON,
		Durability:      row.Durability,
		Workmanship:     row.Workmanship,
		CreatedTS:       row.CreatedTS,
	}, nil
}

// prepareMailSnapshotItem 用附件快照重建待入库物品。
// 没有快照的附件由 prepareNewItem 按定义生成。领取时计件附件分配新 GUID，
// 非计件附件保留源 GUID。
func (s *Server) prepareMailSnapshotItem(ctx context.Context, uid int64, att store.MailItem) (*store.Item, error) {
	if !att.HasItemSnapshot() {
		return nil, fmt.Errorf("邮件附件快照不完整: %s", att.ItemID)
	}
	def, err := s.DB.GetItemDefByItemID(ctx, att.ItemID)
	if err != nil {
		return nil, fmt.Errorf("附件定义不存在: %s: %w", att.ItemID, err)
	}
	if def == nil {
		return nil, fmt.Errorf("附件定义不存在: %s", att.ItemID)
	}
	countable := countableCategories[def.Category]
	guid := NewItemGUID()
	if !countable && isHex32(att.GUID) {
		guid = strings.ToLower(att.GUID)
	}
	fields, err := FieldsFromJSON(att.FieldsJSON)
	if err != nil {
		return nil, fmt.Errorf("附件字段快照损坏: %s: %w", att.ItemID, err)
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("附件字段快照为空: %s", att.ItemID)
	}
	fields = alignFieldsToOps(&store.Item{
		GUID: guid, NumericID: def.NumericID, WireClass: att.WireClass,
		Durability: att.Durability, Workmanship: att.Workmanship,
	}, fields)
	if q := fieldIdxByCS(att.WireClass, csGUID); q >= 0 && q < len(fields) {
		fields[q].Hex = guid
	}
	if q := fieldIdxByCS(att.WireClass, csNumericID); q >= 0 && q < len(fields) {
		fields[q].Num = ptrU64(uint64(def.NumericID))
	}
	qty := att.Qty
	if qty < 1 {
		qty = 1
	}
	if countable {
		setItemQty(att.WireClass, fields, uint64(qty))
	}
	fieldsJSON, err := FieldsToJSON(fields)
	if err != nil {
		return nil, err
	}
	numericID := att.NumericID
	if numericID <= 0 {
		numericID = def.NumericID
	}
	typeID := att.TypeID
	if typeID <= 0 {
		typeID = fallbackTypeID
		if cls, ok := categoryWireClass[def.Category]; ok {
			typeID = cls.TypeID
		}
	}
	return &store.Item{
		GUID:        guid,
		UID:         uid,
		ItemID:      def.ItemID,
		NumericID:   numericID,
		WireClass:   att.WireClass,
		TypeID:      typeID,
		Container:   "backpack",
		Slot:        0,
		RigGUID:     "",
		Qty:         qty,
		BuyPrice:    att.BuyPrice,
		FieldsJSON:  fieldsJSON,
		Durability:  att.Durability,
		Workmanship: att.Workmanship,
		CreatedTS:   att.CreatedTS,
	}, nil
}

// hMailSendItem 19/2：args 整数 [收件人 uid, 数量]，深扫描首个 Guid。
// 扣件、创建收件箱附件在同一事务中；响应 args(61)[寄出物品快照]。
func hMailSendItem(ctx *Ctx) ([]byte, bool) {
	srv := ctx.Sess.Srv
	if !srv.requireDB(ctx) {
		return nil, false
	}
	uid := ctx.Sess.Userid
	ints := treeInts(ctx.Tree)
	guids := deepGUIDs(ctx.Tree)
	out := proto.Args(proto.S("61"))
	if len(ints) == 0 || len(guids) == 0 {
		body, _ := proto.EncodeValue(out, ctx.Sess.Table())
		return body, true
	}
	toUID := int64(ints[0])
	count := int64(1)
	if len(ints) > 1 {
		count = int64(ints[1])
	}
	if toUID <= 0 || toUID == uid || isVirtualContact(toUID) || guids[0] == "" {
		body, _ := proto.EncodeValue(out, ctx.Sess.Table())
		return body, true
	}
	if count < 1 {
		count = 1
	}
	cctx, cancel := ctx.Sess.newPushContext()
	defer cancel()
	row, err := srv.DB.GetItemByGUID(cctx, guids[0])
	if err != nil || row == nil || row.UID != uid || row.Container != "backpack" {
		body, _ := proto.EncodeValue(out, ctx.Sess.Table())
		return body, true
	}
	have := srv.stackCountOf(cctx, row)
	if have < 1 {
		have = 1
	}
	if count > have {
		count = have
	}
	snapshot, _ := srv.ItemToTree(cctx, row)
	if snapshot != nil {
		setTreeQty(snapshot, count)
	}

	tx, err := beginEconomyTx(cctx, srv.DB)
	if err != nil {
		ctx.Log.Warn("19/2 开启事务失败", "err", err)
		return []byte{0x0F}, true
	}
	defer func() { _ = tx.Rollback() }()
	locked, err := getOwnedItemTx(cctx, tx, uid, guids[0])
	if err != nil || locked.Container != "backpack" {
		body, _ := proto.EncodeValue(out, ctx.Sess.Table())
		return body, true
	}
	reallyHave := stackCountTx(cctx, tx, locked)
	if reallyHave < 1 {
		reallyHave = 1
	}
	if count > reallyHave {
		count = reallyHave
	}
	def, err := itemDefByItemIDTx(cctx, tx, locked.ItemID)
	if err != nil {
		ctx.Log.Warn("19/2 读取寄件定义失败", "item", locked.ItemID, "err", err)
		return []byte{0x0F}, true
	}
	mailItem, err := mailItemSnapshotFromRow(locked, count, countableCategories[def.Category])
	if err != nil {
		ctx.Log.Warn("19/2 抓取物品快照失败", "guid", locked.GUID, "err", err)
		return []byte{0x0F}, true
	}
	got, err := consumeItemQtyTx(cctx, tx, locked, count)
	if err != nil || got != count {
		ctx.Log.Warn("19/2 扣除寄件失败", "guid", guids[0], "err", err, "got", got)
		return []byte{0x0F}, true
	}
	raw, err := json.Marshal([]store.MailItem{mailItem})
	if err != nil {
		return []byte{0x0F}, true
	}
	result, err := tx.ExecContext(cctx, `
		INSERT INTO mail(uid, sender, kind, text, items_json, attachment_snapshot_version, created_ts, read)
		VALUES(?,?,1,'',?,?,?,0)`, toUID, uid, string(raw), mailItemSnapshotVersion, float64(time.Now().Unix()))
	if err != nil {
		ctx.Log.Warn("19/2 创建附件邮件失败", "to", toUID, "err", err)
		return []byte{0x0F}, true
	}
	mailID, err := result.LastInsertId()
	if err != nil {
		ctx.Log.Warn("19/2 读取邮件编号失败", "err", err)
		return []byte{0x0F}, true
	}
	if err := tx.Commit(); err != nil {
		ctx.Log.Warn("19/2 事务提交失败", "err", err)
		return []byte{0x0F}, true
	}
	srv.notifyMail(cctx, toUID, mailID)
	if locked.Qty == 0 {
		ctx.Sess.Push4_21([]string{locked.GUID})
	}
	if snapshot != nil {
		out.Items = append(out.Items, snapshot)
	}
	body, err := proto.EncodeValue(out, ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	ctx.Log.Info("19/2 寄出物品", "to", toUID, "guid", shortGUID(guids[0]), "qty", count)
	return body, true
}

// isHex32 判断字符串是否为 32 位十六进制 GUID。
func isHex32(v string) bool {
	if len(v) != 32 {
		return false
	}
	for _, c := range v {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// acceptMails 领取附件：先在事务外构造全部物品，再在事务内发放并标记已读。
// 任一件物品失败都会回滚并保持邮件未读。可堆叠物品合并到已有堆，
// 领取成功后通过 4/22 推送更新客户端背包缓存。
//
// 返回的 error 非 nil 表示本次领取存在玩家可见的失败：调用方必须回成业务错误，
// 不能回 null 成功——否则玩家点了没反应、物品也不进包，只能靠服主查日志才能发现
// （见 specs/changes/mail-claim-visible-failure）。
//
// 失败分两类，处理方式不同：
//   - 单封邮件自身的校验失败（附件定义缺失、快照损坏、数量超限等）：只跳过这封，
//     其余邮件照常发放。否则一封坏邮件会让"一键领取"永久卡死，玩家连好邮件都领不出来。
//   - 事务/数据库级失败：整体回滚，保证不出现"扣了一半"的中间态。
//
// (0, nil, nil) 表示没有可领取的未读邮件，属于正常空操作。
func (s *Server) acceptMails(ctx *Ctx, ids []int64) (int, []*store.Item, error) {
	cctx, cancel := ctx.Sess.newPushContext()
	defer cancel()
	uid := ctx.Sess.Userid
	type claimPlan struct {
		id              int64
		itemsJSON       string
		snapshotVersion int64
		prepared        []*store.Item
		// invalid 表示这封邮件自身校验不通过，准备阶段已跳过，不参与发放。
		invalid bool
	}
	var plans []claimPlan
	// skipped 记录"这封邮件本身领不出来"的原因，逐封隔离，不拖累其它邮件。
	var skipped []error
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		m, err := s.DB.MailGet(cctx, uid, id)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && m == nil) {
			// 邮件确实不存在（或已被并发删除）：正常空操作。
			continue
		}
		if err != nil {
			// 读库失败不能当作"没有邮件"吞掉——那会让本次领取悄悄变成空操作。
			ctx.Log.Warn("19/3 读取邮件失败", "mail", id, "err", err)
			return 0, nil, fmt.Errorf("读取邮件 %d 失败: %w", id, err)
		}
		if m.Read != 0 {
			continue
		}
		plan := claimPlan{id: id, itemsJSON: m.ItemsJSON, snapshotVersion: m.AttachmentSnapshotVersion}
		if m.ItemsJSON != "" {
			var attachments []store.MailItem
			if err := json.Unmarshal([]byte(m.ItemsJSON), &attachments); err != nil {
				ctx.Log.Warn("19/3 附件 JSON 损坏", "mail", id, "err", err)
				skipped = append(skipped, fmt.Errorf("邮件 %d 附件数据损坏: %w", id, err))
				plan.invalid = true
				// 只跳过这一封，后面的邮件照常发放。
				continue
			}
			for _, att := range attachments {
				if m.AttachmentSnapshotVersion > 0 && !att.HasItemSnapshot() {
					ctx.Log.Warn("19/3 附件快照不完整", "mail", id, "item", att.ItemID)
					skipped = append(skipped, fmt.Errorf("邮件 %d 附件快照不完整: %s", id, att.ItemID))
					plan.invalid = true
					break
				}
				def, derr := s.DB.GetItemDefByItemID(cctx, att.ItemID)
				if derr != nil || def == nil {
					ctx.Log.Warn("19/3 附件定义不存在", "mail", id, "item", att.ItemID, "err", derr)
					skipped = append(skipped, fmt.Errorf("邮件 %d 附件物品不存在: %s", id, att.ItemID))
					plan.invalid = true
					break
				}
				if def.Category == bundleCategory {
					openable := bundleOpenable(def)
					if att.BuyPrice != 0 && !openable {
						ctx.Log.Warn("19/3 组合包有购买价值，需人工处理", "mail", id, "item", att.ItemID)
						skipped = append(skipped, fmt.Errorf("邮件 %d 组合包需人工处理: %s", id, att.ItemID))
						plan.invalid = true
						break
					}
					if openable {
						// 礼盒附件以本体发放，一包一件（非计件）；玩家 4/8
						// 使用时拆开。饵料盒维持展开发放。
						packs := att.Qty
						if packs < 1 {
							packs = 1
						}
						if packs > maxBundlePreparedItems {
							ctx.Log.Warn("19/3 礼盒附件数量超过上限", "mail", id,
								"item", att.ItemID, "qty", packs, "limit", maxBundlePreparedItems)
							skipped = append(skipped, fmt.Errorf("礼盒附件数量 %d 超过上限 %d: %s",
								packs, maxBundlePreparedItems, att.ItemID))
							plan.invalid = true
							break
						}
						for i := int64(0); i < packs; i++ {
							it, berr := s.prepareNewItem(cctx, uid, att.ItemID, "backpack", 1, "")
							if berr != nil {
								ctx.Log.Warn("19/3 礼盒附件构造失败", "mail", id, "item", att.ItemID, "err", berr)
								skipped = append(skipped, fmt.Errorf("邮件 %d 礼盒附件构造失败: %s: %w", id, att.ItemID, berr))
								plan.invalid = true
								break
							}
							plan.prepared = append(plan.prepared, it)
						}
						continue
					}
					items, berr := s.prepareBundleItems(cctx, uid, att.ItemID, "backpack", att.Qty)
					if berr != nil {
						ctx.Log.Warn("19/3 组合包展开失败", "mail", id, "item", att.ItemID, "err", berr)
						skipped = append(skipped, fmt.Errorf("邮件 %d 组合包展开失败: %s: %w", id, att.ItemID, berr))
						plan.invalid = true
						break
					}
					plan.prepared = append(plan.prepared, items...)
					continue
				}
				if def.Category == couponCategory {
					// 梦鱼券一张一个实例：附件写 999 张就落 999 行。
					// 券没有逐实例差异（字段全是定义属性），直接按定义重建，
					// 不走快照，避免多行复用同一个快照 GUID 撞主键。
					couponQty := att.Qty
					if couponQty < 1 {
						couponQty = 1
					}
					rows, rerr := s.prepareCouponRows(cctx, uid, att.ItemID, "backpack", couponQty)
					if rerr != nil {
						ctx.Log.Warn("19/3 梦鱼券构造失败", "mail", id, "qty", couponQty, "err", rerr)
						skipped = append(skipped, fmt.Errorf("邮件 %d 梦鱼券构造失败: %w", id, rerr))
						plan.invalid = true
						break
					}
					plan.prepared = append(plan.prepared, rows...)
					continue
				}
				var it *store.Item
				if m.AttachmentSnapshotVersion > 0 {
					it, err = s.prepareMailSnapshotItem(cctx, uid, att)
					if err != nil {
						ctx.Log.Warn("19/3 附件快照重建失败", "mail", id, "item", att.ItemID, "err", err)
						skipped = append(skipped, fmt.Errorf("邮件 %d 附件快照重建失败: %s: %w", id, att.ItemID, err))
						plan.invalid = true
						break
					}
				} else {
					// 没有实例快照时，按 GUID、item_id 和 qty 从定义重建。
					qty := att.Qty
					if qty < 1 {
						qty = 1
					}
					guid := ""
					if !countableCategories[def.Category] && isHex32(att.GUID) {
						guid = strings.ToLower(att.GUID)
					}
					it, err = s.prepareNewItem(cctx, uid, att.ItemID, "backpack", 1, guid)
					if err != nil {
						ctx.Log.Warn("19/3 附件构造失败", "mail", id, "item", att.ItemID, "err", err)
						skipped = append(skipped, fmt.Errorf("邮件 %d 附件构造失败: %s: %w", id, att.ItemID, err))
						plan.invalid = true
						break
					}
					if countableCategories[def.Category] {
						it.Qty = qty
						if fields, ferr := FieldsFromJSON(it.FieldsJSON); ferr == nil && setItemQty(it.WireClass, fields, uint64(qty)) {
							if fj, jerr := FieldsToJSON(fields); jerr == nil {
								it.FieldsJSON = fj
							}
						}
					}
				}
				plan.prepared = append(plan.prepared, it)
			}
		}
		if plan.invalid {
			continue
		}
		plans = append(plans, plan)
	}
	if len(plans) == 0 {
		// 没有可发放的邮件：若原因是坏邮件，仍要报错让玩家看到，而不是假装成功。
		return 0, nil, errors.Join(skipped...)
	}

	tx, err := beginEconomyTx(cctx, s.DB)
	if err != nil {
		ctx.Log.Warn("19/3 开启事务失败", "err", err)
		return 0, nil, fmt.Errorf("领取附件开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var granted []*store.Item
	for _, plan := range plans {
		var currentJSON string
		var currentSnapshotVersion int64
		var read int64
		err := tx.QueryRowContext(cctx, `
			SELECT COALESCE(items_json,''), COALESCE(attachment_snapshot_version,0), read
			FROM mail WHERE uid=? AND id=?`,
			uid, plan.id).Scan(&currentJSON, &currentSnapshotVersion, &read)
		if err == sql.ErrNoRows || read != 0 {
			continue
		}
		if err != nil || currentJSON != plan.itemsJSON || currentSnapshotVersion != plan.snapshotVersion {
			ctx.Log.Warn("19/3 邮件在领取期间发生变化", "mail", plan.id, "err", err)
			return 0, nil, fmt.Errorf("邮件 %d 在领取期间发生变化，请重试", plan.id)
		}
		for _, prepared := range plan.prepared {
			row, _, gerr := grantPreparedItemTx(cctx, tx, prepared, true)
			if gerr != nil {
				ctx.Log.Warn("19/3 附件入包失败", "mail", plan.id, "item", prepared.ItemID, "err", gerr)
				return 0, nil, fmt.Errorf("邮件 %d 附件入包失败: %s: %w", plan.id, prepared.ItemID, gerr)
			}
			granted = append(granted, row)
		}
		if _, err := tx.ExecContext(cctx, `UPDATE mail SET items_json=NULL, attachment_snapshot_version=0, read=1 WHERE uid=? AND id=? AND read=0`,
			uid, plan.id); err != nil {
			ctx.Log.Warn("19/3 标记邮件已读失败", "mail", plan.id, "err", err)
			return 0, nil, fmt.Errorf("邮件 %d 标记已读失败: %w", plan.id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		ctx.Log.Warn("19/3 提交失败", "err", err)
		return 0, nil, fmt.Errorf("领取附件提交失败: %w", err)
	}
	if len(granted) > 0 {
		trees := make([]*proto.Value, 0, len(granted))
		for _, row := range granted {
			if tree, terr := s.ItemToTree(cctx, row); terr == nil {
				trees = append(trees, tree)
			}
		}
		if len(trees) > 0 {
			ctx.Sess.Push(4, 22, proto.Args(proto.S("61"), trees...))
		}
	}
	ctx.Log.Info("领取附件", "count", len(granted), "skipped", len(skipped))
	// 好邮件已入包并置读；坏邮件的原因仍要回给玩家，让他知道还有东西没领出来。
	return len(granted), granted, errors.Join(skipped...)
}

// notifyMailClaimFailed 在领取失败时给出一条玩家可读的原因。
//
// 为什么不走 kOperationResult_* 枚举：abadjfbfdjb 的每个码都是为别的场景
// 设计的（"生产失败""技能点不足"等），没有一个是"这封邮件的附件发不出来"。
// 2026-11-10 实机验证：码 65 在客户端显示成"没有足够的技能点来升级能力"，
// 把玩家引向完全错误的方向（去点技能），比原来的静默失败更糟。
//
// 因此改用普通异常 + 中文 message（与 campfire/econ/fish_query 等既有路径一致，
// 客户端会把 message 直接显示出来）：既不依赖枚举取值，也不必改动客户端。
func (s *Server) notifyMailClaimFailed(ctx *Ctx, err error) {
	if ctx == nil || ctx.Sess == nil || err == nil {
		return
	}
	ctx.ReplyFailure("System.InvalidOperationException",
		"邮件附件领取失败："+err.Error()+"。邮件已保留，请联系服主处理。")
}

// hMailAccept 19/3：领取单封附件。
//
// 成功回 null。存在无法领取的附件（数量超限、定义缺失、快照损坏等）时
// 邮件保持未读，并回失败信封说明原因；不再静默回 null。
func hMailAccept(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	var ids []int64
	for _, g := range deepGUIDs(ctx.Tree) {
		ids = append(ids, mailGUIDToID(g))
	}
	if _, _, err := ctx.Sess.Srv.acceptMails(ctx, ids); err != nil {
		ctx.Log.Warn("19/3 领取附件失败", "err", err)
		ctx.Sess.Srv.notifyMailClaimFailed(ctx, err)
		return nil, true
	}
	return []byte{0x00}, true
}

// hMailAcceptAll 19/4：一键领取全部未读附件。
//
// 与 19/3 一致：任何一封领不出来都回可读错误，可领的部分已入包并置读。
func hMailAcceptAll(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	pushCtx, cancelPush := ctx.Sess.newPushContext()
	mails, err := ctx.Sess.Srv.DB.MailList(pushCtx, ctx.Sess.Userid, true)
	cancelPush()
	if err != nil {
		// 读不到未读列表时不能回 null 成功：玩家会以为"已经全部领完"。
		ctx.Log.Warn("19/4 读取未读邮件失败", "err", err)
		ctx.ReplyFailure("System.InvalidOperationException",
			"读取邮箱失败，请稍后重试。")
		return nil, true
	}
	var ids []int64
	for _, m := range mails {
		ids = append(ids, m.ID)
	}
	if _, _, err := ctx.Sess.Srv.acceptMails(ctx, ids); err != nil {
		ctx.Log.Warn("19/4 一键领取附件失败", "err", err)
		ctx.Sess.Srv.notifyMailClaimFailed(ctx, err)
		return nil, true
	}
	return []byte{0x00}, true
}

// hMailRemove / hMailRemoveAll。
func hMailRemove(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	for _, g := range deepGUIDs(ctx.Tree) {
		if id := mailGUIDToID(g); id > 0 {
			pushCtx, cancelPush := ctx.Sess.newPushContext()
			_ = ctx.Sess.Srv.DB.MailDelete(pushCtx, ctx.Sess.Userid, id)
			cancelPush()
		}
	}
	return []byte{0x00}, true
}

func hMailRemoveAll(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	pushCtx, cancelPush := ctx.Sess.newPushContext()
	_ = ctx.Sess.Srv.DB.MailDeleteAll(pushCtx, ctx.Sess.Userid)
	cancelPush()
	return []byte{0x00}, true
}

// hMailInfo 19/5：pbndmldbfai(133){f0=未领取邮件数}。
func hMailInfo(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.Srv.requireDB(ctx) {
		return nil, false
	}
	pushCtx, cancelPush := ctx.Sess.newPushContext()
	mails, err := ctx.Sess.Srv.DB.MailList(pushCtx, ctx.Sess.Userid, true)
	cancelPush()
	if err != nil {
		return nil, false
	}
	obj := wiregen.MustMakeObj("pbndmldbfai", map[int]*proto.Value{
		0: proto.U32(uint32(len(mails))),
		1: proto.U32(0),
		2: proto.U32(0),
	})
	body, err := proto.EncodeValue(obj, ctx.Sess.Table())
	if err != nil {
		return nil, false
	}
	return body, true
}

func registerMailHandlers(d *Dispatch) {
	d.Register(19, 1, hMailSendMessage)
	d.Register(19, 2, hMailSendItem)
	d.Register(19, 3, hMailAccept)
	d.Register(19, 4, hMailAcceptAll)
	d.Register(19, 5, hMailInfo)
	d.Register(19, 6, hMailList)
	d.Register(19, 7, hMailGet)
	d.Register(19, 8, hMailRemove)
	d.Register(19, 9, hMailRemoveAll)
}
