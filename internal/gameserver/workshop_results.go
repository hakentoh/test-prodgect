package gameserver

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"rf4server/internal/proto"
	"rf4server/internal/wiregen"
)

// 进工坊时客户端先发 21/5，再发 21/1。506.f1 为真时结果页显示“修理好了”。
// 这里只报告已结算工单。装备、钱包和在修状态由接单、完工事务维护。
func hWorkshopRedeem(c *Ctx) ([]byte, bool) {
	s := c.Sess
	out := proto.Args(proto.S("145"))
	ids := treeStrs(c.Tree)
	if len(ids) == 0 || ids[0] == "" {
		body, err := proto.EncodeValue(out, s.Table())
		return body, err == nil
	}
	if !s.Srv.requireDB(c) {
		return nil, false
	}
	// 刚好在倒计时结束和下一次保活之间进店，也应看到本次结果。
	s.tickWorkshop(time.Now())
	ctx, cancel := s.newPushContext()
	defer cancel()
	db := s.Srv.DB
	prefix := workshopResultKey(s.Userid, "")
	rows, err := db.KVEntriesGlob(ctx, prefix+"*")
	if err != nil {
		return nil, false
	}
	type notice struct{ key, value string }
	var notices []notice
	for rows.Next() {
		var n notice
		if err = rows.Scan(&n.key, &n.value); err != nil {
			break
		}
		if storeID, _, ok := strings.Cut(n.value, ":"); ok && storeID == ids[0] {
			notices = append(notices, n)
		}
	}
	rows.Close()
	if err != nil || rows.Err() != nil {
		return nil, false
	}
	for _, n := range notices {
		guid := strings.TrimPrefix(n.key, prefix)
		item, err := db.GetItemByGUID(ctx, guid)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && item.UID != s.Userid) {
			continue // 已删除或转交的物品只清提示，不再展示。
		}
		if err != nil {
			return nil, false
		}
		tree, err := s.Srv.ItemToTree(ctx, item)
		if err != nil {
			return nil, false
		}
		out.Items = append(out.Items, wiregen.MustMakeObj("dcfbndockbl", map[int]*proto.Value{
			0: tree,
			1: proto.U32(1),
		}))
	}
	body, err := proto.EncodeValue(out, s.Table())
	if err != nil {
		return nil, false
	}
	if len(notices) > 0 {
		c.AfterResponse(func() {
			if s.Closed() {
				return
			}
			ctx, cancel := s.newPushContext()
			defer cancel()
			for _, n := range notices {
				if _, err := db.KVDeleteIfValue(ctx, n.key, n.value); err != nil {
					s.log.Warn("清理工坊完工提示失败", "err", err)
				}
			}
		})
	}
	return body, true
}
