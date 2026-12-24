package gameserver

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/store"
)

// ---- 管理指令队列 ----
//
// 指令：{"op":"kick","uid":N} / {"op":"grant_item","uid":N,"item_id":"x","qty":1}
//       {"op":"send_mail","uid":N,"text":"..","items":[{item_id,qty}]}
//       {"op":"delete_profile","uid":N,"admin":"..","profile_instance":".."}
//       {"op":"broadcast","text":".."}

// AdminCommand 与存储层共用消息格式，确保领取前校验和实际消费按相同类型解码。
type AdminCommand = store.AdminCommand

// StartAdminSubscriber 轮询共享 SQLite 队列，每 500ms 处理一批管理指令。
// 返回的 channel 会在订阅 goroutine 完全退出后关闭，供宿主收口生命周期。
func (s *Server) StartAdminSubscriber(db *store.DB, stop <-chan struct{}) <-chan struct{} {
	done := make(chan struct{})
	if db == nil {
		close(done)
		return done
	}
	ctx, cancel := context.WithCancel(context.Background())
	// QueuePop and malformed-claim cleanup use the same context as the worker.
	// A stop signal therefore interrupts an in-flight SQLite operation instead
	// of waiting for the next polling tick before the worker can exit.
	go func() {
		select {
		case <-stop:
			cancel()
		case <-done:
			cancel()
		}
	}()
	go func() {
		defer close(done)
		defer cancel()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				for {
					raw, ok, err := db.QueuePop(ctx)
					if err != nil {
						s.log.Warn("管理指令领取失败", "err", err)
						break
					}
					if !ok {
						break
					}
					var cmd AdminCommand
					if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
						s.log.Warn("管理指令解析失败", "err", err)
						if discardErr := db.DiscardMalformedClaim(ctx, raw); discardErr != nil {
							s.log.Warn("核销异常管理指令失败", "err", discardErr)
						}
						continue
					}
					s.execAdminCmd(&cmd)
				}
			}
		}
	}()
	return done
}

// execAdminCmd 执行管理指令。
func (s *Server) execAdminCmd(cmd *AdminCommand) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	switch cmd.Op {
	case "kick":
		s.execAdminKick(ctx, cmd)
	case "reset_happy_hour":
		s.execAdminResetHappyHour(ctx, cmd)
	case "delete_profile":
		s.execAdminDeleteProfile(ctx, cmd)
	case "grant_item":
		s.execAdminGrantItem(ctx, cmd)
	case "set_item_qty":
		s.execAdminSetItemQty(ctx, cmd)
	case "delete_item":
		s.execAdminDeleteItem(ctx, cmd)
	case "add_keepnet":
		s.execAdminAddKeepnet(ctx, cmd)
	case "delete_keepnet":
		s.execAdminDeleteKeepnet(ctx, cmd)
	case "send_mail":
		s.execAdminSendMail(ctx, cmd)
	case "delete_mail":
		s.execAdminDeleteMail(ctx, cmd)
	case "arm_fish":
		s.execAdminArmFish(ctx, cmd)
	case "broadcast":
		s.execAdminBroadcast(cmd)
	case "reload_tunables":
		s.execAdminReloadTunables()
	case "reload_bait_rules":
		s.execAdminReloadBaitRules()
	case "reload_fish_zones":
		s.execAdminReloadFishZones()
	case "reload_fish_paint":
		s.execAdminReloadFishPaint()
	case "invalidate_fish_paint":
		s.execAdminInvalidateFishPaint(cmd)
	case "fish_tv_test":
		s.execAdminFishTVTest(cmd)
	case "achievement_push_test":
		s.execAdminAchievementPushTest(cmd)
	case "workshop_complete", "workshop_refund":
		s.execAdminNotifyWorkshop(ctx, cmd)
	case "refresh_player":
		s.execAdminRefreshPlayer(cmd)
	case "refresh_skills":
		s.execAdminRefreshSkills(cmd)
	default:
		s.log.Warn("未知管理指令", "op", cmd.Op)
	}
}

func (s *Server) execAdminKick(ctx context.Context, cmd *AdminCommand) {
	reason := strings.TrimSpace(cmd.Reason)
	if reason == "" {
		reason = "admin_kick"
	}
	s.rememberRevokedGatewayTokens(cmd.RevokedTokenHashes, reason)
	// 先固定会话范围，避免读到有效封禁后又选中刚到期才登录的会话。
	sessions := s.sessionsForUID(cmd.UID)
	var ban store.Ban
	revokedOnly := false
	if reason == "banned" && s.DB != nil {
		var err error
		ban, err = s.DB.PlayerBan(ctx, cmd.UID)
		if err != nil {
			s.log.Warn("读取在线封禁提示失败", "uid", cmd.UID, "err", err)
		} else {
			revokedOnly = !ban.Active
		}
	}
	for _, sess := range sessions {
		// 到期或提前解封后，只断开这条指令实际吊销的旧会话。
		if revokedOnly && !slices.Contains(cmd.RevokedTokenHashes, gatewayTokenHash(sess.Token)) {
			continue
		}
		sess.disconnectWithBan(reason, ban)
		s.log.Info("管理指令：踢下线", "uid", cmd.UID, "reason", reason)
	}
}

func (s *Server) execAdminResetHappyHour(ctx context.Context, cmd *AdminCommand) {
	sessions := s.sessionsForUID(cmd.UID)
	if len(sessions) == 0 {
		if err := s.DB.ResetHappyHour(ctx, cmd.UID); err != nil {
			s.log.Warn("管理指令：重置欢乐时光失败", "uid", cmd.UID, "err", err)
			return
		}
	} else {
		for _, sess := range sessions {
			sess.resetHappyHour()
		}
	}
	s.log.Info("管理指令：重置欢乐时光", "uid", cmd.UID, "sessions", len(sessions))
}

func (s *Server) execAdminDeleteProfile(ctx context.Context, cmd *AdminCommand) {
	active, err := s.DB.ProfileDeleteClaimActive(ctx, cmd.UID, cmd.DeleteClaim)
	if err != nil {
		s.log.Warn("管理指令：未能确认删档请求，等待重新领取", "uid", cmd.UID, "err", err)
		return
	}
	if !active {
		return
	}
	p, perr := s.DB.GetProfile(ctx, cmd.UID)
	if perr != nil && !errors.Is(perr, sql.ErrNoRows) {
		s.log.Warn("管理指令：读取待删档案名失败", "uid", cmd.UID, "err", perr)
	}
	// 必须先关会话：Close 会回写欢乐时光、酒兴、钓鱼游等玩家行。
	// 旧指令迟到时跳过新档案的会话，真正删除时还会在写事务内核对实例。
	sessions := s.sessionsForUID(cmd.UID)
	if p == nil || p.InstanceID == cmd.ProfileInstance {
		for _, sess := range sessions {
			sess.Close("admin_delete_profile")
		}
	}
	n, err := s.DB.DeleteClaimedProfile(ctx, cmd.UID, cmd.DeleteClaim)
	if errors.Is(err, store.ErrProfileChanged) {
		s.log.Warn("管理指令：跳过过期删档请求", "uid", cmd.UID)
		return
	}
	if err != nil && !errors.Is(err, store.ErrPlayerNotFound) {
		s.log.Warn("管理指令：删除玩家档案失败", "uid", cmd.UID, "attempt", cmd.Attempt, "err", err)
		qctx, qcancel := context.WithTimeout(context.Background(), 2*time.Second)
		if qerr := s.DB.FinishFailedProfileDelete(qctx, cmd.UID, cmd.DeleteClaim, cmd.Attempt < 1); qerr != nil {
			s.log.Warn("管理指令：更新删档重试状态失败", "uid", cmd.UID, "err", qerr)
		}
		qcancel()
		return
	}
	// 档案已消失，进程内 per-UID 缓存必须一起清掉：本机固定 UID / IP 映射
	// 玩家重登会复用 uid，旧钓竿状态与旧地图不能留给新档案。
	s.clearPlayerRuntimeState(cmd.UID)
	admin := cmd.Admin
	if admin == "" {
		admin = "system"
	}
	name := "（档案已删除）"
	if p != nil && p.Name != "" {
		name = p.Name
	}
	auditCtx, auditCancel := context.WithTimeout(context.Background(), 2*time.Second)
	if aerr := s.DB.WritePlayerDeleteDoneAudit(auditCtx, admin, strconv.FormatInt(cmd.UID, 10), name); aerr != nil {
		s.log.Warn("管理指令：删除完成审计写入失败", "uid", cmd.UID, "err", aerr)
	}
	auditCancel()
	if err != nil {
		s.log.Info("管理指令：删除玩家档案（档案已不存在）", "uid", cmd.UID, "sessions", len(sessions))
	} else {
		s.log.Info("管理指令：删除玩家档案", "uid", cmd.UID, "sessions", len(sessions), "rows", n)
	}
}

func (s *Server) execAdminGrantItem(ctx context.Context, cmd *AdminCommand) {
	rows, err := s.grantItemUnits(ctx, cmd.UID, cmd.ItemID, "backpack", cmd.Qty)
	if err != nil {
		s.log.Warn("管理指令：发物品失败", "uid", cmd.UID, "item", cmd.ItemID, "err", err)
	} else {
		for _, row := range rows {
			s.pushItemUpdate(cmd.UID, row)
		}
		s.log.Info("管理指令：发物品", "uid", cmd.UID, "item", cmd.ItemID,
			"qty", cmd.Qty, "rows", len(rows))
	}
}

func (s *Server) execAdminSetItemQty(ctx context.Context, cmd *AdminCommand) {
	auditOutcome := func(action, guid, detail string) {
		admin := cmd.Admin
		if admin == "" {
			admin = "system"
		}
		if err := s.DB.AuditLogWrite(ctx, admin, action, strconv.FormatInt(cmd.UID, 10), detail); err != nil {
			s.log.Warn("管理指令：写入数量修改结果审计失败", "action", action,
				"uid", cmd.UID, "guid", guid, "err", err)
		}
	}
	for _, guid := range cmd.GUIDs {
		updated, detail, err := s.setAdminItemQty(ctx, cmd, guid)
		if err != nil {
			s.log.Warn("管理指令：修改物品数量失败", "uid", cmd.UID, "guid", guid, "qty", cmd.Qty, "err", err)
			auditOutcome("item_quantity_failed", guid, detail)
			continue
		}
		s.pushItemUpdate(cmd.UID, updated)
		auditOutcome("item_quantity_done", guid, fmt.Sprintf("%s=%d", guid, cmd.Qty))
		s.log.Info("管理指令：修改物品数量", "uid", cmd.UID, "guid", guid, "qty", cmd.Qty)
	}
}

// 每个目标独立持锁、校验和提交。失败时返回既有审计原因，底层错误留给日志。
func (s *Server) setAdminItemQty(ctx context.Context, cmd *AdminCommand, guid string) (*store.Item, string, error) {
	ctx = s.itemContext(ctx, cmd.UID)
	const writeFailed = "write_readback_mismatch"
	tx, err := beginRigTx(ctx, s.DB)
	if err != nil {
		return nil, writeFailed, fmt.Errorf("锁定库存: %w", err)
	}
	defer tx.Rollback()
	row, err := getOwnedItemTx(ctx, tx, cmd.UID, guid)
	if err != nil {
		return nil, "missing_or_owner_mismatch", fmt.Errorf("读取本人实例: %w", err)
	}
	if row.Container == "rig" || row.RigGUID != "" {
		return nil, "mounted_instance", errors.New("挂载子实例禁止改量")
	}
	def, err := store.LookupItemDefForItem(ctx, tx, row)
	if err != nil {
		return nil, fmt.Sprintf("invalid_target_or_qty:%d", cmd.Qty), fmt.Errorf("读取物品定义: %w", err)
	}
	if !countableCategories[def.Category] || cmd.Qty < 1 || cmd.Qty > 1000000000 {
		return nil, fmt.Sprintf("invalid_target_or_qty:%d", cmd.Qty), errors.New("数量或物品类型无效")
	}
	if err := s.setStackCountTx(ctx, tx, row, cmd.Qty); err != nil {
		return nil, writeFailed, err
	}
	updated, err := getOwnedItemTx(ctx, tx, cmd.UID, guid)
	if err != nil {
		return nil, writeFailed, fmt.Errorf("回读修改后的物品: %w", err)
	}
	if updated.Qty != cmd.Qty || *updated != *row {
		return nil, writeFailed, errors.New("物品数量或字段回读不一致")
	}
	if err := tx.Commit(); err != nil {
		return nil, writeFailed, fmt.Errorf("提交数量修改: %w", err)
	}
	return updated, "", nil
}

func (s *Server) execAdminDeleteItem(ctx context.Context, cmd *AdminCommand) {
	deleted := make([]string, 0, len(cmd.GUIDs))
	for _, guid := range cmd.GUIDs {
		row, err := s.DB.GetItemByGUID(ctx, guid)
		if err != nil || row == nil || row.UID != cmd.UID {
			continue
		}
		if row.RigGUID != "" || row.Container == "rig" {
			detached := s.rigRemoveItemComponent(ctx, cmd.UID, row.RigGUID, guid)
			if detached == nil {
				continue
			}
			if detached.DeletedGUID == guid {
				deleted = append(deleted, guid)
				continue
			}
		}
		if err := s.DB.DeleteItemCascade(ctx, guid); err != nil {
			s.log.Warn("管理指令：删除物品失败", "uid", cmd.UID, "guid", guid, "err", err)
			continue
		}
		deleted = append(deleted, guid)
	}
	if len(deleted) > 0 {
		for _, sess := range s.sessionsForUID(cmd.UID) {
			sess.Push4_21(deleted)
			sess.Push2_1()
		}
	}
	s.log.Info("管理指令：删除物品", "uid", cmd.UID, "count", len(deleted))
}

func (s *Server) execAdminAddKeepnet(ctx context.Context, cmd *AdminCommand) {
	if cmd.Keepnet == nil {
		s.log.Warn("管理指令：增加护网鱼缺少数据", "uid", cmd.UID)
		return
	}
	entry := *cmd.Keepnet
	entry.UID = cmd.UID
	entry.Cat = s.rollGradeDB(ctx, entry.Species, entry.WeightG)
	if entry.EchoGUID == "" {
		entry.EchoGUID = newFishGUID()
	}
	if entry.TS <= 0 {
		entry.TS = float64(time.Now().UnixNano()) / 1e9
	}
	if entry.LengthM <= 0 && entry.WeightG > 0 {
		lp := lengthSeed[entry.Species]
		if lp[0] == 0 {
			lp = [2]float64{defaultSpeciesLengthK, defaultSpeciesLengthP}
		}
		lp[0], lp[1] = calibratedLengthKP(entry.Species, lp[0], lp[1])
		entry.LengthM = math.Round(speciesLengthM(entry.Species, lp[0], lp[1], float64(entry.WeightG))*100000) / 100000
	}
	if err := s.DB.KeepnetInsert(ctx, &entry); err != nil {
		s.log.Warn("管理指令：增加护网鱼失败", "uid", cmd.UID, "species", entry.Species, "err", err)
	} else {
		s.log.Info("管理指令：增加护网鱼", "uid", cmd.UID, "guid", shortGUID(entry.EchoGUID),
			"species", entry.Species, "weight", entry.WeightG)
	}
}

func (s *Server) execAdminDeleteKeepnet(ctx context.Context, cmd *AdminCommand) {
	if err := s.DB.KeepnetDelete(ctx, cmd.UID, cmd.KeepnetGUIDs); err != nil {
		s.log.Warn("管理指令：删除护网鱼失败", "uid", cmd.UID, "err", err)
	} else {
		s.log.Info("管理指令：删除护网鱼", "uid", cmd.UID, "count", len(cmd.KeepnetGUIDs))
	}
}

func (s *Server) execAdminSendMail(ctx context.Context, cmd *AdminCommand) {
	ids, err := s.DB.InsertAdminMail(ctx, cmd.UID, cmd.Text, cmd.Items)
	if err != nil {
		s.log.Warn("管理指令：发邮件失败", "uid", cmd.UID, "err", err)
		return
	}
	for _, id := range ids {
		s.notifyMail(ctx, cmd.UID, id)
	}
}

func (s *Server) execAdminDeleteMail(ctx context.Context, cmd *AdminCommand) {
	// 服主清理由后台发件校验漏洞留下的坏邮件（领取侧会回业务错误，
	// 但玩家自己删不掉，只能由服主处理）。
	deleted := 0
	for _, raw := range cmd.MailIDs {
		id := parseMailIDArg(strings.TrimSpace(raw))
		if id <= 0 {
			s.log.Warn("管理指令：删除邮件跳过非法 id", "uid", cmd.UID, "raw", raw)
			continue
		}
		if err := s.DB.MailDelete(ctx, cmd.UID, id); err != nil {
			s.log.Warn("管理指令：删除邮件失败", "uid", cmd.UID, "mail", id, "err", err)
			continue
		}
		deleted++
	}
	s.log.Info("管理指令：删除邮件", "uid", cmd.UID, "count", deleted)
}

func (s *Server) execAdminArmFish(ctx context.Context, cmd *AdminCommand) {
	st := s.stateFor(cmd.UID)
	f := &RolledFish{FishGUID: newFishGUID(), Species: cmd.Species, WeightG: cmd.WeightG, Grade: cmd.Grade, LocLevel: s.currentLevel(cmd.UID)}
	if f.Species == "" {
		r := s.rollFish(st.Loc, st.Bait)
		if r == nil {
			s.log.Warn("管理指令：当前没有匹配鱼，请指定鱼种", "uid", cmd.UID)
			return
		}
		f.Species = r.Species
		if f.WeightG == 0 {
			f.WeightG = r.WeightG
		}
	}
	if f.WeightG == 0 {
		f.WeightG = 500
	}
	f.Grade = s.rollGradeDB(ctx, f.Species, f.WeightG)
	if f.LengthM == 0 {
		lp := lengthSeed[f.Species]
		if lp[0] == 0 {
			lp = [2]float64{defaultSpeciesLengthK, defaultSpeciesLengthP}
		}
		lp[0], lp[1] = calibratedLengthKP(f.Species, lp[0], lp[1])
		f.LengthM = math.Round(speciesLengthM(f.Species, lp[0], lp[1], float64(f.WeightG))*100000) / 100000
	}
	st.mu.Lock()
	st.Armed = f
	st.mu.Unlock()
	s.log.Info("管理指令：下一杆指定鱼", "uid", cmd.UID, "species", f.Species, "weight", f.WeightG, "grade", f.Grade)
}

func (s *Server) execAdminBroadcast(cmd *AdminCommand) {
	s.log.Info("管理指令：广播（占位）", "text", cmd.Text)
}

func (s *Server) execAdminReloadTunables() {
	s.tunMu.Lock()
	s.tunCache = nil // 强制下次读取刷新
	s.tunMu.Unlock()
	// 缺行倍率回退依赖 fish_hotspot_boost_base；基础值变更后必须清掉判鱼侧缓存，
	// 否则后台直读新值、判鱼侧继续使用旧倍率最长约 30 秒。
	s.invalidateFishActiveBoosts()
	dbCtx, cancelDB := newDBContext()
	err := s.reloadFishEcologyCache(dbCtx)
	cancelDB()
	if err != nil {
		s.log.Warn("鱼种生态缓存刷新失败", "err", err)
	}
	dbCtx, cancelDB = newDBContext()
	err = s.reloadHookBiteProfiles(dbCtx)
	cancelDB()
	if err != nil {
		s.log.Warn("鱼钩型号咬口缓存刷新失败", "err", err)
	}
	s.log.Info("管理指令：运行参数已刷新")
}

func (s *Server) execAdminReloadBaitRules() {
	s.invalidateBaitOverrides()
	s.log.Info("管理指令：鱼饵规则覆盖已刷新")
}

func (s *Server) execAdminReloadFishZones() {
	s.fishZoneMu.Lock()
	s.fishZoneCache = nil
	s.fishZoneMu.Unlock()
	s.log.Info("管理指令：区域鱼种名册已刷新")
}

func (s *Server) execAdminReloadFishPaint() {
	s.invalidateFishPaint()
	s.invalidateFishActiveBoosts()
	s.log.Info("管理指令：鱼群设置分布已刷新")
}

func (s *Server) execAdminInvalidateFishPaint(cmd *AdminCommand) {
	// 热点/倍率/科组编辑后只失效缓存；热点直读 fish_paint 即时生效。
	// 旧活跃区重掷链（rebuild/invalidate_fish_active_zones）已随旧涂色模型删除。
	s.invalidateFishPaint()
	s.invalidateFishActiveBoosts()
	s.log.Info("管理指令：鱼群设置缓存已失效", "水域", cmd.Loc)
}

func (s *Server) execAdminFishTVTest(cmd *AdminCommand) {
	// 鱼汛通道探测：向指定玩家（0=全部在线会话）推送一条测试消息。
	var targets []*Session
	if cmd.UID != 0 {
		targets = s.sessionsForUID(cmd.UID)
	} else {
		s.mu.Lock()
		for _, sess := range s.sessions {
			if sess != nil && !sess.Closed() {
				targets = append(targets, sess)
			}
		}
		s.mu.Unlock()
	}
	text := cmd.Text
	if text == "" {
		text = fmt.Sprintf("鱼汛通道测试 ch=%d kind=%d", cmd.Channel, cmd.Kind)
	}
	kv := fishTVKvShape(cmd.KVShape, cmd.Species, cmd.WeightG)
	if cmd.KVShape >= 100 {
		// 外层参数探测：绕过推送形状守卫。
		rawVariant := int(cmd.KVShape)
		for _, sess := range targets {
			sess.pushChatRaw(rawVariant, int(cmd.Kind), text)
		}
		s.log.Info("管理指令：鱼汛外层参数探测", "uid", cmd.UID,
			"variant", rawVariant, "kind", cmd.Kind, "targets", len(targets))
		return
	}
	for _, sess := range targets {
		sess.pushChatProbe(int(cmd.Channel), int(cmd.Kind), text, kv)
	}
	s.log.Info("管理指令：鱼汛通道测试", "uid", cmd.UID,
		"channel", cmd.Channel, "kind", cmd.Kind, "kv_shape", cmd.KVShape, "targets", len(targets))
}

func (s *Server) execAdminAchievementPushTest(cmd *AdminCommand) {
	// 成就解锁弹窗探测：向指定玩家（0=全部在线）发一种候选推送。
	variant := cmd.Text
	if variant == "" {
		variant = "3_3"
	}
	achID := cmd.AchID
	if achID == 0 {
		achID = 101
	}
	var targets []*Session
	if cmd.UID != 0 {
		targets = s.sessionsForUID(cmd.UID)
	} else {
		s.mu.Lock()
		for _, sess := range s.sessions {
			if sess != nil && !sess.Closed() {
				targets = append(targets, sess)
			}
		}
		s.mu.Unlock()
	}
	sent := 0
	for _, sess := range targets {
		if sess.pushAchievementProbe(variant, achID, cmd.NotifyType) {
			sent++
		}
	}
	s.log.Info("管理指令：成就推送探针", "uid", cmd.UID, "variant", variant,
		"ach_id", achID, "notify_type", cmd.NotifyType, "targets", len(targets), "sent", sent)
}

func (s *Server) execAdminNotifyWorkshop(ctx context.Context, cmd *AdminCommand) {
	for _, sess := range s.sessionsForUID(cmd.UID) {
		for _, guid := range cmd.GUIDs {
			sess.notifyWorkshop(ctx, guid, cmd.ItemID, cmd.Op == "workshop_refund")
		}
	}
}

func (s *Server) execAdminRefreshPlayer(cmd *AdminCommand) {
	for _, sess := range s.sessionsForUID(cmd.UID) {
		sess.Push2_1()
	}
	s.log.Info("管理指令：刷新玩家档案", "uid", cmd.UID)
}

func (s *Server) execAdminRefreshSkills(cmd *AdminCommand) {
	for _, sess := range s.sessionsForUID(cmd.UID) {
		sess.Push2_4SkillTree("admin refresh")
	}
	s.log.Info("管理指令：刷新技能面板", "uid", cmd.UID)
}

const revokedGatewayTokenTTL = 2 * time.Minute

type revokedGatewayToken struct {
	expires time.Time
	reason  string
}

func (s *Server) rememberRevokedGatewayTokens(hashes []string, reason string) {
	if len(hashes) == 0 {
		return
	}
	now := time.Now()
	expires := now.Add(revokedGatewayTokenTTL)
	s.revokedMu.Lock()
	defer s.revokedMu.Unlock()
	if s.revokedTokens == nil {
		s.revokedTokens = map[string]revokedGatewayToken{}
	}
	for token, entry := range s.revokedTokens {
		if !entry.expires.After(now) {
			delete(s.revokedTokens, token)
		}
	}
	for _, hash := range hashes {
		if strings.TrimSpace(hash) != "" {
			s.revokedTokens[hash] = revokedGatewayToken{expires: expires, reason: reason}
		}
	}
}

func gatewayTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Server) revokedGatewayTokenReason(token string) (string, bool) {
	if token == "" {
		return "", false
	}
	hash := gatewayTokenHash(token)
	now := time.Now()
	s.revokedMu.Lock()
	defer s.revokedMu.Unlock()
	for revoked, entry := range s.revokedTokens {
		if !entry.expires.After(now) {
			delete(s.revokedTokens, revoked)
			continue
		}
		if hash == revoked {
			return entry.reason, true
		}
	}
	return "", false
}

var _ = slog.Default
