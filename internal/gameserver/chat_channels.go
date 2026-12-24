package gameserver

import (
	"crypto/sha256"
	"sort"
	"strings"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

// 频道随最后一个成员离线而释放。房间对象不可变，重新创建同名房间也不会
// 收到旧房间排队的消息。成员变更与区域移动、接管共用 locationMu。
type chatRoom struct {
	name         string
	id           uint32
	passwordHash [sha256.Size]byte
}

// 调用方持有 locationMu。只从在线会话取成员，避免维护第二套登录索引。
func (s *Server) roomPeers(room *chatRoom) []*Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	var peers []*Session
	for _, peer := range s.sessions {
		if !peer.Closed() && peer.Userid > 0 && peer.joinedRoom == room {
			peers = append(peers, peer)
		}
	}
	return peers
}

// 助手仅出现在区域成员列表中，真实玩家按 UID 去重排序。
func chatMemberIDs(peers []*Session, assistants ...uint32) []uint32 {
	ids := assistants
	seen := make(map[uint32]bool, len(peers)+len(assistants))
	for _, id := range assistants {
		seen[id] = true
	}
	for _, peer := range peers {
		id := uint32(peer.Userid)
		if !peer.Closed() && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	players := ids[len(assistants):]
	sort.Slice(players, func(i, j int) bool { return players[i] < players[j] })
	return ids
}

// 402 的区域频道沿用按需加载成员，私有频道附上实际的跨地图成员。
func (sess *Session) channelDTO(room *chatRoom) *proto.Value {
	s := sess.Srv
	ch := sessChannel(sess)
	name, id, kind := ch.Name, uint32(1), uint32(0)
	var users uint32
	members := proto.Null()
	if room == nil {
		users = max(1, locationPlayerCount(s.locationPeers(s.currentLevel(sess.Userid), name)))
	} else {
		name, id, kind = room.name, room.id, 1
		ids := chatMemberIDs(s.roomPeers(room))
		users = uint32(len(ids))
		members = proto.U32Arr(ids)
	}
	return wiregen.MustMakeObj("godhiicbgng", map[int]*proto.Value{
		0: proto.StrVal(name), 1: proto.StrVal(name), 2: proto.StrVal(ch.Region),
		3: proto.U32(users), 4: proto.U32(kind), 5: proto.Bool(false),
		6: members, 7: proto.U32(id), 8: proto.Bool(false),
	})
}

func hSocialChatList(ctx *Ctx) ([]byte, bool) {
	sess := ctx.Sess
	sess.joinDefaultLocation()
	sess.Srv.locationMu.Lock()
	defer sess.Srv.locationMu.Unlock()
	list := proto.Args(proto.S("137"), sess.channelDTO(nil))
	if sess.joinedRoom != nil {
		list.Items = append(list.Items, sess.channelDTO(sess.joinedRoom))
	}
	return encodeSocialTree(ctx, list)
}

// 24/6 按名称创建，24/7 可通过名称或列表中的 f7 编号选择。
func hSocialSelect(ctx *Ctx) ([]byte, bool) {
	sess := ctx.Sess
	// 保留参数位置，空名称后面的口令不能当作频道名下发。
	first := ctx.Tree
	if first.IsKind(proto.KindArgs) || first.IsKind(proto.KindValList) {
		first = first.ArgItem(0)
	}
	name := strings.TrimSpace(first.StrOr())
	password := ctx.Tree.ArgItem(1).StrOr()
	var number uint64
	if ctx.Sub == 7 && (first.IsKind(proto.KindU32) || first.IsKind(proto.KindU64)) {
		number = first.Num
	}
	if (name == "" && number == 0) || len(name) > 128 || number > 1<<32-1 {
		ctx.ReplyFailure("System.ArgumentException", "Invalid channel")
		return nil, true
	}
	sess.joinDefaultLocation()
	dto := sess.selectChatRoom(ctx.Sub == 6, name, uint32(number), password)
	if dto == nil {
		ctx.ReplyFailure("System.InvalidOperationException", "Channel unavailable")
		return nil, true
	}
	return encodeSocialTree(ctx, dto)
}

// 选择区域时保留已加入的房间，便于从列表切回。加入其他房间才替换成员关系。
func (sess *Session) selectChatRoom(create bool, name string, id uint32, password string) *proto.Value {
	s := sess.Srv
	s.locationMu.Lock()
	defer s.locationMu.Unlock()
	if sess.Closed() || sess.Userid <= 0 {
		return nil
	}
	if id == 1 || name == sessChannel(sess).Name {
		if create || !locationKnown(sess) {
			return nil
		}
		sess.activeRoom.Store(nil)
		return sess.channelDTO(nil)
	}
	s.mu.Lock()
	var room *chatRoom
	for _, peer := range s.sessions {
		if r := peer.joinedRoom; !peer.Closed() && r != nil && (r.name == name || r.id == id) {
			room = r
			break
		}
	}
	s.mu.Unlock()
	if create {
		if room != nil {
			return nil
		}
		s.nextChatRoomID++
		room = &chatRoom{name: name, id: 1 + s.nextChatRoomID, passwordHash: sha256.Sum256([]byte(password))}
	} else if room == nil || (room != sess.joinedRoom && room.passwordHash != sha256.Sum256([]byte(password))) {
		return nil
	}
	old := sess.joinedRoom
	sess.joinedRoom = room
	sess.activeRoom.Store(room)
	if old != room {
		s.notifyRoomMember(old, sess.Userid, false)
		s.notifyRoomMember(room, sess.Userid, true)
	}
	return sess.channelDTO(room)
}

func (s *Server) notifyRoomMember(room *chatRoom, uid int64, joined bool) {
	if room == nil {
		return
	}
	peers := s.roomPeers(room)
	connections := 0
	for _, peer := range peers {
		if peer.Userid == uid {
			connections++
		}
	}
	if (joined && connections != 1) || (!joined && connections != 0) {
		return
	}
	sub := uint8(29)
	if joined {
		sub = 28
	}
	body := proto.Args524(proto.U32(uint32(uid)), proto.StrVal(room.name))
	for _, peer := range peers {
		if peer.Userid != uid && peer.activeRoom.Load() == room {
			peer.queueChatPush(locationPush{room: room, channel: room.name, sub: sub, body: body})
		}
	}
}
