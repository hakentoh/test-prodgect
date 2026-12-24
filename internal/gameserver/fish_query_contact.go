package gameserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"rf4server/internal/proto"
)

// The assistant is a virtual contact, not a player account or an administrator.
const fishQueryContactUID int64 = 2147483647
const fishQueryContactName = "查鱼助手"

func hSocialMembers(ctx *Ctx) ([]byte, bool) {
	s := ctx.Sess.Srv
	s.locationMu.Lock()
	defer s.locationMu.Unlock()
	if room := ctx.Sess.activeRoom.Load(); room != nil {
		return encodeSocialTree(ctx, proto.U32Arr(chatMemberIDs(s.roomPeers(room))))
	}
	level, channel := s.currentLevel(ctx.Sess.Userid), sessChannel(ctx.Sess).Name
	ids := chatMemberIDs(s.locationPeers(level, channel), uint32(fishQueryContactUID), uint32(gearAssistantUID))
	ctx.Log.Debug("location_chat_members", "level", level,
		"channel", channel, "player_count", len(ids)-2)
	return encodeSocialTree(ctx, proto.U32Arr(ids))
}

const fishQueryHelp = "发送：鱼名 [地图]\n例如：河鲈；河鲈 下通古斯卡河。\n鱼名支持拼音前缀，如“圆腹”或“yuanfu”；多种匹配直接取第一种。\n默认当前地图，按路亚、手杆、底钓分组推荐，每组最多三条方案（区域、鱼饵和钓法）。仅支持已核对坐标的地图；按当前条件估算理论条/小时，不含客户端等待、非实际鱼获。\n查询一般很快；复杂地图请预留约3秒，结果通过个人消息返回。\n\n" +
	"计算说明：单竿、单饵无窝料，先粗筛区域再配饵，不保证全图最优。区域估算不逐点计算水深、底质和水流。\n" +
	"水陆说明：优先用中心与四角五点粗筛，缺表时依次参考本图水域标记和渔获落点。混合格可能含陆地。\n" +
	"可达说明：有本图水域数据时，区域只表示格内有水域依据；水域数据不足时不推荐区域。区域不保证人能走到岸边或抛得到；无路、无桥、不能涉水的地方到不了。回复里的距离是按最近一次位置上报算的直线距离与地图坐标差，不是路线，也不是可达承诺。\n" +
	"理论速率不含客户端等待、占竿、搏鱼、收鱼、重抛及落水就位保护，不是实际鱼获或未来一小时预测。"
const fishQueryBudget = 3 * time.Second
const fishQueryTimeoutReply = "查询超时（计算预算3秒），请稍后重试。"

func (s *Server) fishQueryReply(ctx context.Context, sess *Session, text string) (reply string) {
	copy := fishQueryCopyFor(s.chatLanguage())
	defer func() {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			reply = copy.timeout
		}
	}()
	args := strings.Fields(text)
	if copy.isHelp(text) || len(args) == 0 {
		return copy.help
	}
	for _, prefix := range copy.queryPrefixes {
		if strings.EqualFold(args[0], prefix) {
			args = args[1:]
			break
		}
	}
	if len(args) == 0 {
		return copy.help
	}
	// The contact queries the whole species, without a trophy-grade filter.
	req := FishQueryRequest{UID: sess.Userid, Map: s.currentLevel(sess.Userid), Grade: 1}
	var err error
	// Multi-word localized fish names share the space separator with the
	// optional map argument. Try the whole remaining text as a fish name first.
	req.Fish, err = s.resolveFishQuerySpecies(ctx, strings.Join(args, " "))
	if err != nil {
		resolved := false
		for i := len(args) - 1; i >= 1; i-- {
			fishKey, fishErr := s.resolveFishQuerySpecies(ctx, strings.Join(args[:i], " "))
			if fishErr != nil {
				continue
			}
			if len(args)-i > 1 {
				return copy.help
			}
			req.Fish = fishKey
			req.Map, err = s.resolveFishQueryMap(ctx, strings.Join(args[i:], " "))
			resolved = true
			break
		}
		if !resolved {
			return s.localizeFishQueryError(s.chatLanguage(), err)
		}
		if err != nil {
			return s.localizeFishQueryError(s.chatLanguage(), err)
		}
	}
	if s.tunableF("fish_weight_cap", 0) > 0 || s.tunableF("hook_entry_cap", 0) > 0 {
		st := s.stateFor(req.UID)
		st.mu.Lock()
		req.Gear = st.GearGuid
		st.mu.Unlock()
	}
	result, err := s.QueryFish(ctx, req)
	if err != nil {
		if errors.Is(err, errFishQueryRegionMapUnsupported) {
			return s.localizeFishQueryError(s.chatLanguage(), err)
		}
		if errors.Is(err, errFishQueryWaterInvalid) {
			s.log.Warn("查鱼水陆数据无效", "err", err)
			return s.localizeFishQueryError(s.chatLanguage(), errFishQueryWaterInvalid)
		}
		s.log.Warn("查鱼失败", "uid", req.UID, "err", err)
		if ctx.Err() != nil {
			return copy.timeout
		}
		if req.Gear == "" && (s.tunableF("fish_weight_cap", 0) > 0 || s.tunableF("hook_entry_cap", 0) > 0) {
			return copy.gearCap
		}
		return copy.unavailable
	}
	language := s.chatLanguage()
	for i := range result.Plans {
		result.Plans[i] = s.localizeFishQueryPlan(language, result.Plans[i])
	}
	playerLevel := s.currentLevel(sess.Userid)
	return formatFishQueryReplyWithPlayerLang(language, s.speciesChatName(ctx, req.Fish), result, s.fishQueryPlayerPosition(sess.Userid, sess.ID, playerLevel), playerLevel)
}

func formatFishQueryReply(fishName string, result *FishQueryResponse) string {
	return formatFishQueryReplyWithPlayer(fishName, result, fishQueryPlayerRef{}, "")
}

// fishQueryPlayerRef 是回复里可用的玩家位置。3/9 上报的是场景相对世界坐标
// （已减场景原点、未除以 5），换算与边界见 docs/fish-query-coordinates.md。
// 位置只在本次会话的进程内状态里，不落库；没有上报过就不给出距离。
type fishQueryPlayerRef struct {
	x, z float64
	ok   bool
}

// fishQueryPlayerPosition 只读已存在的钓鱼状态，不建状态、不重排咬钩定时器、
// 不写玩家数据，保持查鱼路径只读。任一竿有本次会话、当前地图上报的位置即可。
func (s *Server) fishQueryPlayerPosition(uid int64, sessionID uint64, currentLevel string) fishQueryPlayerRef {
	if sessionID == 0 || currentLevel == "" {
		return fishQueryPlayerRef{}
	}
	s.fishMu.Lock()
	rods := s.fishStates[uid]
	states := make([]*FishState, 0, len(rods))
	for _, st := range rods {
		if st != nil {
			states = append(states, st)
		}
	}
	s.fishMu.Unlock()
	for _, st := range states {
		// 只读：用内嵌 Mutex 而非 st.mu，避免 fishStateMutex.Unlock 的快照比较
		// 在查鱼这条只读路径上触发落库。互斥范围与 st.mu 相同。
		st.mu.Mutex.Lock()
		x, z, has := st.PosX, st.PosZ, st.HasPos
		posSessionID, posLevel := st.PosSessionID, st.PosLevel
		st.mu.Mutex.Unlock()
		if has && posSessionID == sessionID && posLevel == currentLevel &&
			validFishQueryCoordinate(x) && validFishQueryCoordinate(z) {
			return fishQueryPlayerRef{x: x, z: z, ok: true}
		}
	}
	return fishQueryPlayerRef{}
}

// formatFishQueryReplyWithPlayer 在区域行后追加玩家相对位置。playerLevel 非空且
// 与方案地图相同时才输出：3/9 是玩家当前场景的相对坐标，跨图比较没有意义。
func formatFishQueryReplyWithPlayer(fishName string, result *FishQueryResponse, ref fishQueryPlayerRef, playerLevel string) string {
	return formatFishQueryReplyWithPlayerLang("zh", fishName, result, ref, playerLevel)
}

// formatFishQueryPlayerOffset 给出玩家到区域最近点的水平直线距离与地图坐标差。
// 3/9 上报的是场景相对世界坐标（已减原点、未除以 5），区域边界是同一场景的连续
// 显示坐标，所以玩家显示坐标 = 上报值 / 5，直线距离 = 5 × hypot(显示坐标差)。
// 这里只做几何换算，不含地形连通性、岸线或抛距；解释统一放在游戏帮助里。
func formatFishQueryPlayerOffset(region FishQueryRegion, ref fishQueryPlayerRef) (string, bool) {
	if !ref.ok || !validFishQueryCoordinate(region.MinX) || !validFishQueryCoordinate(region.MinZ) ||
		!validFishQueryCoordinate(region.MaxX) || !validFishQueryCoordinate(region.MaxZ) ||
		region.MaxX < region.MinX || region.MaxZ < region.MinZ {
		return "", false
	}
	px, pz := ref.x/fishQueryWorldUnitsPerMapUnit, ref.z/fishQueryWorldUnitsPerMapUnit
	if !validFishQueryCoordinate(px) || !validFishQueryCoordinate(pz) {
		return "", false
	}
	// 区域左闭右开，取闭包上的最近点：玩家已在格内时距离为 0。
	nx := math.Min(math.Max(px, region.MinX), region.MaxX)
	nz := math.Min(math.Max(pz, region.MinZ), region.MaxZ)
	dx, dz := nx-px, nz-pz
	meters := fishQueryWorldUnitsPerMapUnit * math.Hypot(dx, dz)
	if !validFishQueryCoordinate(meters) {
		return "", false
	}
	return fmt.Sprintf("距你约 %.0f 米（地图差 X %s / Z %s，直线）", meters, formatFishQueryDelta(dx), formatFishQueryDelta(dz)), true
}

func formatFishQueryDelta(v float64) string {
	rounded := math.Round(v*10) / 10
	if rounded == 0 {
		return "0"
	}
	return fmt.Sprintf("%+.1f", rounded)
}

func formatFishQueryRegion(r FishQueryRegion) string {
	return formatFishQueryRegionLang("zh", r)
}

func fishQueryMethodLabel(plan FishQueryPlan) string {
	return fishQueryMethodLabelLang("zh", plan)
}

func (s *Server) receiveFishQuery(ctx *Ctx, text string) ([]byte, bool) {
	if !ctx.ExpectResponse {
		return nil, true
	}
	parent, cancelPush := ctx.Sess.newPushContext()
	queryCtx, cancelQuery := context.WithTimeout(parent, fishQueryBudget)
	text = strings.TrimSpace(text)
	reply := fishQueryCopyFor(s.chatLanguage()).help
	if len([]rune(text)) <= 100 {
		reply = s.fishQueryReply(queryCtx, ctx.Sess, text)
	}
	cancelQuery()
	cancelPush()
	c, cancel := ctx.Sess.newPushContext()
	defer cancel()
	tx, err := beginEconomyTx(c, s.DB)
	if err != nil {
		ctx.ReplyFailure("System.IO.IOException", fishQueryCopyFor(s.chatLanguage()).saveFailed)
		return nil, true
	}
	defer func() { _ = tx.Rollback() }()
	id, err := insertContactReply(c, tx, ctx.Sess.Userid, fishQueryContactUID, reply)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		ctx.ReplyFailure("System.IO.IOException", fishQueryCopyFor(s.chatLanguage()).saveFailed)
		return nil, true
	}
	ctx.AfterResponse(func() {
		mailCtx, cancel := ctx.Sess.newPushContext()
		defer cancel()
		s.notifyMail(mailCtx, ctx.Sess.Userid, id)
	})
	return []byte{0}, true
}
