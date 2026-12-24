package gameserver

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

// ---------------------------------------------------------------------------
// 24/10 social/public 公聊回显
// ---------------------------------------------------------------------------

// chatChannel 表示聊天频道。
type chatChannel struct {
	Name    string
	Region  string
	Users   int64
	Private bool
}

// sessChannel 读取会话的地理区域，独立于当前选中的自定义频道。
func sessChannel(sess *Session) chatChannel {
	def := chatChannel{Name: "nav1_03", Region: "CN", Users: 1}
	if v, ok := sess.GetState("channel"); ok {
		if m, isMap := v.(map[string]any); isMap {
			ch := def
			if s, isStr := m["name"].(string); isStr && s != "" {
				ch.Name = s
			}
			if s, isStr := m["region"].(string); isStr && s != "" {
				ch.Region = s
			}
			if n, isNum := m["users"].(int64); isNum && n > 0 {
				ch.Users = n
			}
			if b, isBool := m["private"].(bool); isBool {
				ch.Private = b
			}
			return ch
		}
	}
	return def
}

// buildChatEchoPush 构造 24/27 公聊回显推送，合同形状为 [obj:401, str, u32]：
//
//	args[0] = 401 lfbdbaffeai{f0 消息类型(0=玩家发言 CHAT_KIND_SAY), f1 文本,
//	          f2 发送者 uid, f3 FILETIME, f4 KV 参数(null)}
//	args[1] = locationId (empty for compatibility; recipients are scoped server-side)
//	args[2] = 频道在线人数
func buildChatEchoPush(loc, msg string, uid uint64, users uint32) *proto.Value {
	msgObj := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(0), // CHAT_KIND_SAY
		1: proto.StrVal(msg),
		2: proto.U32(uint32(uid)),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: proto.Null(),
	})
	return proto.Args524(msgObj, proto.StrVal(loc), proto.U32(users))
}

// pushSystemChat 经聊天推送通道发送一条系统提示。
// 默认走已验证的公聊回显（24/27，kind=0）；管理面板可调 tunables 探测
// 客户端的其他聊天通道与消息类型（约 30s 热生效）：
//
//	fish_tv_channel  27..31（24/27..31 是客户端接受的聊天推送族）
//	fish_tv_kind     401.f0 消息类型（0=玩家发言，其余待探测，可能有颜色）
func (s *Session) pushSystemChat(text string) {
	if s == nil || s.closed.Load() {
		return
	}
	channel := int(s.Srv.tunableF("fish_tv_channel", 27))
	kind := int(s.Srv.tunableF("fish_tv_kind", 0))
	s.pushChatProbe(channel, kind, text, nil)
}

// pushChatProbe 经指定聊天推送通道/消息类型发送文本。
// 28..31 的载荷形状官服未抓样（合同通配），按 [消息, 频道名] / [消息]
// 试探；无效组合客户端直接忽略。kv 非空时作为 401.f4 模板参数（kind=3
// 的钓获播报模板：键1=鱼种key 键2=重量 键6=榜单类型）。
func (s *Session) pushChatProbe(channel, kind int, text string, kv *proto.Value) {
	if s == nil || s.closed.Load() {
		return
	}
	f2 := uint32(s.Userid)
	// 探测专用外层覆盖：str 槽默认频道名、u32 槽默认人数。
	outerStr := ""
	outerU32 := uint32(0)
	haveOuter := false
	outerEmpty := false
	switch kind {
	case -26: // 探测专用：重量裸值放 f2
		kind = 26
		f2 = 7777
	case -27: // 探测专用：重量按 f32 位模式放 f2
		kind = 26
		f2 = proto.F32Bits(7777)
	case -28: // 探测专用：等级按 f32 位模式放 f2（k00"达到X级别"）
		kind = 0
		f2 = proto.F32Bits(34)
	case -29: // 外层=鱼名(中文)+重量f32位
		kind, outerStr, outerU32, haveOuter = 26, "丁鱵", proto.F32Bits(7777), true
	case -30: // 外层=鱼名(key)+重量f32位
		kind, outerStr, outerU32, haveOuter = 26, "g_tench", proto.F32Bits(7777), true
	case -31: // k03 普通钓获：外层=鱼名(中文)+重量f32位
		kind, outerStr, outerU32, haveOuter = 3, "丁鱵", proto.F32Bits(7777), true
	case -32: // 外层=频道名+重量f32位（str 保持合法频道名）
		kind, outerU32, haveOuter = 26, proto.F32Bits(7777), true
	case -33: // 外层=频道名+重量裸值
		kind, outerU32, haveOuter = 26, 7777, true
	case -34: // f1=重量数字文本，k26 奖杯模板
		kind = 26
	case -35: // f1=重量数字文本，k25 稀有奖杯（蓝冠）模板
		kind = 25
	case -36: // f1=重量数字文本，k03 普通钓获模板
		kind = 3
	case -37: // 探测专用：外层 locationId 传空串。客户端 ibopligjjbo.peilhchjenn
		// 对 locationId 与当前频道名做严格相等校验，仅空串无条件放行
		// （反编译 Assembly-CSharp/ibopligjjbo.cs 2026-11-04 核对）。
		kind = 0
		outerStr, outerU32, haveOuter, outerEmpty = "", 0, true, true
	}
	ch := sessChannel(s)
	users := ch.Users
	if users < 1 {
		users = 1
	}
	f4 := proto.Null()
	if kv != nil {
		f4 = kv
	}
	msgObj := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(uint32(kind)),
		1: proto.StrVal(text),
		2: proto.U32(f2),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: f4,
	})
	switch channel {
	case 28, 29:
		// 形状未抓样（合同为通配）：按 [消息, 频道名] 试探。
		s.Push(24, uint8(channel), proto.Args524(msgObj, proto.StrVal(ch.Name)))
	case 30, 31:
		s.Push(24, uint8(channel), proto.Args524(msgObj))
	default: // 27 及一切未知值回退到公聊回显形状
		// 外层 locationId 必须与客户端当前频道的名字严格相等才会被接受
		// （Assembly-CSharp ibopligjjbo.peilhchjenn 实证，2026-11-04 面板
		// 通道测试 D2/E2 对照确认）；我们无法保证 sessChannel 与客户端
		// 当前标签页一致，统一发空串——客户端对空串无条件放行，消息
		// 落进玩家当前打开的频道。
		str2 := proto.StrVal("")
		u3 := proto.U32(uint32(users))
		if haveOuter {
			if outerStr != "" || outerEmpty {
				str2 = proto.StrVal(outerStr)
			}
			u3 = proto.U32(outerU32)
		}
		s.Push(24, 27, proto.Args524(msgObj, str2, u3))
	}
}

// pushLevelUpChat announces the final attained level to the player's current zone.
// A normal chat message uses the actor UID for the client's author prefix.
func (s *Session) pushLevelUpChat(level int64) {
	if s == nil || s.Srv == nil || s.closed.Load() || level < 2 {
		return
	}
	// The native SAY renderer adds the author's name from f2.
	text := fmt.Sprintf(s.Srv.chatText(msgPlayerLevelUp), level)
	levelKey := s.Srv.currentLevel(s.Userid)
	channel := sessChannel(s).Name
	peers := s.Srv.locationPeers(levelKey, channel)
	if len(peers) == 0 && !s.Closed() {
		peers = append(peers, s)
	}
	body := buildChatEchoPush("", text, uint64(s.Userid), locationPlayerCount(peers))
	for _, peer := range peers {
		peer.queueLocationPush(levelKey, channel, 27, body)
	}
}

// pushChatRaw 绕过推送形状守卫的探测通道：参数可能在外层 args 里
// （24/27 合同只登记了 [401, 频道名, 人数]，官方钓获播报可能带第 4 项）。
// variant: 101=24/27+[401,loc,users,KV×3]  102=24/28+[401,KV×3]
//
//	103=24/30+[401,KV×3]            104=24/27+[401,loc,users,DICT]
//	105=24/29+[401,KV×3]            106=24/31+[401,KV×3]
func (s *Session) pushChatRaw(variant, kind int, text string) {
	if s == nil || s.closed.Load() {
		return
	}
	ch := sessChannel(s)
	users := ch.Users
	if users < 1 {
		users = 1
	}
	k1, k2, k6 := "1", "2", "6"
	v1, v2, v6 := "g_tench", "7777", "0"
	kvs := []*proto.Value{
		proto.KV(&k1, &v1), proto.KV(&k2, &v2), proto.KV(&k6, &v6),
	}
	msgObj := wiregen.MustMakeObj("lfbdbaffeai", map[int]*proto.Value{
		0: proto.U32(uint32(kind)),
		1: proto.StrVal(text),
		2: proto.U32(uint32(s.Userid)),
		3: proto.U64(uint64(proto.WindowsFiletimeNow())),
		4: proto.Null(),
	})
	kvArr := &proto.Value{Kind: proto.KindArray, Items: kvs}
	kvDict := proto.DictOf("",
		proto.Pair{K: &k1, V: proto.StrVal(v1)},
		proto.Pair{K: &k2, V: proto.StrVal(v2)},
		proto.Pair{K: &k6, V: proto.StrVal(v6)},
	)
	var body *proto.Value
	switch variant {
	case 101:
		body = proto.Args524(msgObj, proto.StrVal(ch.Name), proto.U32(uint32(users)), kvArr)
	case 104:
		body = proto.Args524(msgObj, proto.StrVal(ch.Name), proto.U32(uint32(users)), kvDict)
	case 102, 105, 103, 106:
		body = proto.Args524(msgObj, kvArr)
	default:
		return
	}
	bodyBytes, err := proto.EncodeValue(body, s.Srv.Table())
	if err != nil {
		return
	}
	sub := uint8(27)
	switch variant {
	case 102:
		sub = 28
	case 103:
		sub = 30
	case 105:
		sub = 29
	case 106:
		sub = 31
	}
	s.PushRaw(24, sub, bodyBytes)
}

// fishTVKv 构造 401.f4 的鱼名和重量参数。
// 容器为 [0x03][1B len "135"][u16 count][元素...]，类型名是 wiregen typeid
// 400 的十进制字符串 "135"；元素带 typed 对象头 [0x01][u32le 400]。
// 键1 = 展示文本（0x14 短字符串，中文鱼名）、键2 = 重量（0x0D u32，
// 客户端按克/公斤显示）。客户端 4.0.25034 实机验证可渲染且连接稳定。
func fishTVKv(text string, weightG int64) *proto.Value {
	if text == "" {
		text = "g_tench"
	}
	if weightG < 0 {
		weightG = 0
	}
	head := append([]byte{}, fishKVElem(1, 0, true)[:5]...) // [0x01][u32le 400] typed 头
	k1 := append(head, 0x01, 0x14, byte(len(text)))
	k1 = append(k1, text...)
	k2 := fishKVElem(2, uint32(weightG), true)
	return fishKVRaw(fishKVArr("135", 2, k1, k2))
}

// fishTVKvShape 按 shape 编号构造 401.f4 钓获模板 KV 参数（键1=鱼种key
// 键2=重量 键6=榜单类型），用于探测客户端的模板渲染形状。
func fishTVKvShape(shape int64, fishKey string, weightG int64) *proto.Value {
	k1, k2, k6 := "1", "2", "6"
	v1 := fishKey
	if v1 == "" {
		v1 = "g_tench"
	}
	v2 := fmt.Sprintf("%d", weightG)
	if weightG <= 0 {
		v2 = "3280"
	}
	v6 := "0"
	kvs := []*proto.Value{
		proto.KV(&k1, &v1),
		proto.KV(&k2, &v2),
		proto.KV(&k6, &v6),
	}
	switch shape {
	case 1:
		return &proto.Value{Kind: proto.KindArray, Items: kvs}
	case 2:
		return proto.Args524(kvs...)
	case 3:
		fk, wk, bk := "fish", "weight", "board"
		return &proto.Value{Kind: proto.KindArray, Items: []*proto.Value{
			proto.KV(&fk, &v1), proto.KV(&wk, &v2), proto.KV(&bk, &v6),
		}}
	case 4:
		// DICT，字符串值。
		return proto.DictOf("",
			proto.Pair{K: &k1, V: proto.StrVal(v1)},
			proto.Pair{K: &k2, V: proto.StrVal(v2)},
			proto.Pair{K: &k6, V: proto.StrVal(v6)},
		)
	case 5:
		// DICT，键2/键6 用数值。
		w, _ := strconv.ParseInt(v2, 10, 64)
		b, _ := strconv.ParseInt(v6, 10, 64)
		return proto.DictOf("",
			proto.Pair{K: &k1, V: proto.StrVal(v1)},
			proto.Pair{K: &k2, V: proto.U32(uint32(w))},
			proto.Pair{K: &k6, V: proto.U32(uint32(b))},
		)
	case 6:
		// 无码 ARGLIST 包 KV。
		return proto.Args(nil, kvs...)
	case 7:
		// 扁平字符串对：[k1,v1,k2,v2,...] 的 ARGLIST。
		return proto.Args(nil,
			proto.StrVal(k1), proto.StrVal(v1),
			proto.StrVal(k2), proto.StrVal(v2),
			proto.StrVal(k6), proto.StrVal(v6),
		)
	case 8:
		// 带 DTO 类型名的 DICT。
		return proto.DictOf("epbgnjmmiem",
			proto.Pair{K: &k1, V: proto.StrVal(v1)},
			proto.Pair{K: &k2, V: proto.StrVal(v2)},
			proto.Pair{K: &k6, V: proto.StrVal(v6)},
		)
	case 9:
		// 单个 KV，不套容器。
		return proto.KV(&k2, &v2)
	case 10:
		// STR3：[鱼种, 重量, 空]。
		empty := ""
		return proto.Str3(&v1, &v2, &empty)
	case 11:
		// args("61") 装 KV。
		code := "61"
		return proto.Args(&code, kvs...)
	case 12:
		// 裸数值：f4 直接是重量 U32。
		w, _ := strconv.ParseInt(v2, 10, 64)
		return proto.U32(uint32(w))
	case 20:
		// f4 = 判鱼 27 对象（fgogccpglhb：f1=鱼种key f2=档位 f4=重量）。
		w, _ := strconv.ParseInt(v2, 10, 64)
		return wiregen.MustMakeObj("fgogccpglhb", map[int]*proto.Value{
			1: proto.StrVal(v1),
			2: proto.U32(3),
			4: proto.U32(uint32(w)),
		})
	case 30:
		// 官方 KV 数组：直接返回生产 fishTVKv（typed 数组 "135" + 对象头
		// 元素），保证面板探测的推送字节与生产一致。
		w, _ := strconv.ParseInt(v2, 10, 64)
		return fishTVKv(v1, w)
	case 40:
		return &proto.Value{Kind: proto.KindKVList}
	case 41:
		w, _ := strconv.ParseInt(v2, 10, 64)
		return proto.KVList(proto.KVEntry{Key: 2, Val: proto.U32(uint32(w))})
	case 42:
		return proto.KVList(proto.KVEntry{Key: 1, Val: proto.StrVal(v1)})
	case 43:
		w, _ := strconv.ParseInt(v2, 10, 64)
		return &proto.Value{Kind: proto.KindKVArr, Items: []*proto.Value{
			{Kind: proto.KindKVEntry, Marker: 1, Items: []*proto.Value{proto.StrVal(v1)}},
			{Kind: proto.KindKVEntry, Marker: 2, Items: []*proto.Value{proto.U32(uint32(w))}},
		}}
	case 44:
		return &proto.Value{Kind: proto.KindTypedArr, TypeName: "System.String"}
	case 45:
		return &proto.Value{Kind: proto.KindTypedArr, TypeName: "dejdolfnooh, Assembly-CSharp"}
	case 50:
		return &proto.Value{Kind: proto.KindTypedArr, TypeName: v1}
	case 51:
		w, _ := strconv.ParseInt(v2, 10, 64)
		return proto.KVListCustom(v1,
			proto.KVEntry{Key: 1, Val: proto.StrVal(v1)},
			proto.KVEntry{Key: 2, Val: proto.U32(uint32(w))})
	}
	return nil
}

// fishKVRaw 把原始字节包成直通值（KindRaw：Hex 原样上线）。
func fishKVRaw(b []byte) *proto.Value {
	return &proto.Value{Kind: proto.KindRaw, Hex: hex.EncodeToString(b)}
}

// fishKVArr 构造 0x03 对象数组容器：[0x03][1B len 类型名][u16 count][元素...]。
// 类型名必须是数字字符串（wiregen typeid 的十进制形式），如 "400"→"135"。
func fishKVArr(typeName string, count int, elems ...[]byte) []byte {
	b := []byte{0x03, byte(len(typeName))}
	b = append(b, typeName...)
	b = append(b, proto.PackU16(uint32(count))...)
	for _, e := range elems {
		b = append(b, e...)
	}
	return b
}

// fishKVElem 构造单个 KV 元素字节：
//
//	typed=false：[键][int marker 0x0D][u32le 重量]（裸元素）
//	typed=true ：[0x01][u32le 400][键][0x0D][u32le 重量]（typed 对象头元素）
func fishKVElem(key byte, weight uint32, typed bool) []byte {
	var b []byte
	if typed {
		b = append(b, 0x01)
		b = append(b, proto.PackU32(400)...)
	}
	b = append(b, key, 0x0D)
	b = append(b, proto.PackU32(weight)...)
	return b
}

// 自动刷新和查询均保留显式选择。24/1 的区域更新只改变地理位置。
func hSocialCurrent(ctx *Ctx) ([]byte, bool) {
	sess := ctx.Sess
	sess.joinDefaultLocation()
	sess.Srv.locationMu.Lock()
	defer sess.Srv.locationMu.Unlock()
	return encodeSocialTree(ctx, sess.channelDTO(sess.activeRoom.Load()))
}

// hSocialMove 处理 24/1 social/move：客户端在上船、跨水域时上报目标频道名。
//
// Return the channel DTO with f1 equal to the requested location. The native
// callback compares that field before installing the new channel. A generic
// display name causes retries; null leaves the old channel ID installed.
func hSocialMove(ctx *Ctx) ([]byte, bool) {
	name := strings.TrimSpace(argFirstStr(ctx.Tree))
	if name == "" || len(name) > 128 {
		return hSocialCurrent(ctx)
	}
	srv := ctx.Sess.Srv
	srv.locationMu.Lock()
	defer srv.locationMu.Unlock()
	if ctx.Sess.Closed() {
		return nil, true
	}
	known := locationKnown(ctx.Sess)
	ch := sessChannel(ctx.Sess)
	level := ctx.Sess.Srv.currentLevel(ctx.Sess.Userid)

	ctx.Sess.SetState("channel", map[string]any{
		"name":    name,
		"region":  ch.Region,
		"users":   ch.Users,
		"private": false,
	})
	if !known || ch.Name != name {
		ctx.Log.Debug("location_chat_move", "level", level, "old_channel", ch.Name, "channel", name)
		if known {
			ctx.Sess.Srv.notifyLocationMember(ctx.Sess.Userid, level, ch.Name, false)
		}
		ctx.Sess.Srv.joinLocationChannel(ctx.Sess, level, name)
	}
	// 24/1 必须确认上报的区域名。当前选中的房间由 24/2、24/3 单独返回。
	return encodeSocialTree(ctx, ctx.Sess.channelDTO(nil))
}

// hSocialPublic 处理 24/10 公聊，命令本身不返回响应。
//
// 普通发言通过 24/27 回显，客户端只接受 27..31 的聊天推送，不能直接推送 24/10。
// 推送由 buildChatEchoPush 构造并经过形状合同校验。空消息不广播；
// GM 指令不回显原文也不广播。
func hSocialPublic(ctx *Ctx) ([]byte, bool) {
	if !ctx.Sess.allowPublicChat(time.Now()) {
		return nil, true
	}
	msg := argFirstStr(ctx.Tree)
	if msg == "" {
		return nil, true // 空消息不返回响应也不广播
	}
	if strings.HasPrefix(msg, "/") {
		ctx.Log.Info("24/10 GM 指令（Go 未实现，不回显）", "text", msg)
		return nil, true
	}
	// Keep the wire location empty for client compatibility. Queue metadata
	// still scopes recipients and rejects stale events before delivery.
	srv := ctx.Sess.Srv
	srv.locationMu.Lock()
	room := ctx.Sess.activeRoom.Load()
	if ctx.Sess.Closed() || (room == nil && !locationKnown(ctx.Sess)) {
		srv.locationMu.Unlock()
		return nil, true
	}
	push := locationPush{room: room, sub: 27}
	var peers []*Session
	if room != nil {
		push.channel = room.name
		peers = srv.roomPeers(room)
	} else {
		push.level = srv.currentLevel(ctx.Sess.Userid)
		push.channel = sessChannel(ctx.Sess).Name
		peers = srv.locationPeers(push.level, push.channel)
	}
	srv.locationMu.Unlock()
	push.body = buildChatEchoPush("", msg, uint64(ctx.Sess.Userid), locationPlayerCount(peers))
	for _, peer := range peers {
		if peer.activeRoom.Load() == room {
			peer.queueChatPush(push)
		}
	}
	return nil, true // fire-and-forget，不返回响应
}
