package gameserver

import (
	"fmt"
	"strings"
)

// takeHookedChatFishLocked 在 st.mu 内按鱼领取一次播报；Hooked 被拒收重置时保留标记。
func (st *FishState) takeHookedChatFishLocked() (RolledFish, bool) {
	fish := st.Pending
	if fish == nil || fish.FishGUID == "" || !st.CastActive || st.Resolved || !st.Hooked ||
		st.hookedChatFishGUID == fish.FishGUID {
		return RolledFish{}, false
	}
	st.hookedChatFishGUID = fish.FishGUID
	return *fish, true
}

// notifyFishHooked 仅在开启详细播报时向同区玩家同步竿号、鱼名和重量。
func (s *Server) notifyFishHooked(sess *Session, fish RolledFish, rod string) bool {
	if s == nil || sess == nil || fish.FishGUID == "" || fish.Species == "" || fish.WeightG <= 0 {
		return false
	}
	if rod == "" {
		rod = fish.GearGUID
	}
	if rod == "" {
		return false
	}
	if s.tunableF("fish_hooked_chat", 0) <= 0 {
		s.announceFishingToPeers(sess, &fish, s.chatText(msgFishHookedPublic))
		return false
	}
	format := s.chatText(msgFishHooked)
	label := s.hookedRodLabel(sess.Userid, rod)
	ctx, cancel := newDBContext()
	species := s.speciesChatName(ctx, fish.Species)
	cancel()
	text := fmt.Sprintf(format, label, species, fish.WeightG/1000, fish.WeightG%1000)
	s.announceFishingToPeers(sess, &fish, text)
	return sess.Push(24, 27, buildChatEchoPush("", text, uint64(sess.Userid), 1)) != 0
}

// The handler deduplicates confirmed hooks by fish GUID. Ordinary catches
// are published only after settlement, without mirroring the owner's result.
func (s *Server) announceFishingToPeers(sess *Session, fish *RolledFish, msg string) {
	if s == nil || sess == nil || sess.Closed() || sess.Userid <= 0 || !locationKnown(sess) || fish == nil || fish.WeightG <= 0 || fish.Species == "" {
		return
	}
	level, ch := s.currentLevel(sess.Userid), sessChannel(sess)
	if ch.Private || (fish.LocLevel != "" && fish.LocLevel != level) || (fish.LocChannel != "" && fish.LocChannel != ch.Name) {
		return
	}
	peers := s.locationPeers(level, ch.Name)
	users := locationPlayerCount(peers)
	if users < 2 {
		return
	}
	if msg == "" {
		ctx, cancel := newDBContext()
		name := s.speciesChatName(ctx, fish.Species)
		cancel()
		msg = fmt.Sprintf(s.chatText(msgFishLanded), s.chatText(msgGradeOrdinary), name, formatWeightG(fish.WeightG))
	}
	body := buildChatEchoPush("", msg, uint64(sess.Userid), users)
	for _, peer := range peers {
		if peer.Userid != sess.Userid && !sessChannel(peer).Private {
			peer.queueLocationPush(level, ch.Name, 27, body)
		}
	}
}

func (s *Server) hookedRodLabel(uid int64, rod string) string {
	label := fmt.Sprintf(s.chatText(msgRodLabel), shortGUID(rod))
	if s.DB == nil {
		return label
	}
	ctx, cancel := newDBContext()
	defer cancel()
	shortcuts, err := s.DB.ListShortcuts(ctx, uid)
	if err == nil {
		// ListShortcuts 已按槽位排序；同一竿绑定多个快捷键时取最小编号。
		for _, shortcut := range shortcuts {
			if strings.EqualFold(shortcut.GUID, rod) {
				return fmt.Sprintf(s.chatText(msgRodShortcut), shortcut.Slot)
			}
		}
	}
	var name string
	if err := s.DB.SQL.QueryRowContext(ctx, `
		SELECT COALESCE(NULLIF(r.name,''),NULLIF(c.name_zh,''),NULLIF(c.name,''),i.item_id,'')
		FROM item i
		LEFT JOIN rig r ON r.guid=i.guid AND r.uid=i.uid
		LEFT JOIN item_catalog c ON c.item_id=i.item_id
		WHERE i.uid=? AND i.guid=?`, uid, rod).Scan(&name); err == nil && name != "" {
		return fmt.Sprintf(s.chatText(msgRodNamed), name, shortGUID(rod))
	}
	return label
}
