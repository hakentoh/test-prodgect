package gameserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"rf4server/internal/store"
)

const WorkshopInstantKey = "workshop_instant_repair"

// 报价和付款直接读取同一个开关。不能用 30 秒的玩法缓存，否则刚清空的队列会重新出现计时工单。
func workshopInstant(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var on bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tunables WHERE key=? AND value='1')", WorkshopInstantKey).Scan(&on)
	return on, err
}

// CompletePendingWorkshopTx 在后台保存开关的写事务中完成全服已付款工单。
// 使用共享玩家库，无须在线会话。游戏服只负责推送提交后的最新装备和退款通知。
func CompletePendingWorkshopTx(ctx context.Context, db *store.DB, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "SELECT k,v FROM kv WHERE k GLOB 'workshop:*'")
	if err != nil {
		return err
	}
	defer rows.Close()
	type pending struct{ key, raw string }
	var jobs []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.key, &p.raw); err != nil {
			return err
		}
		jobs = append(jobs, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, p := range jobs {
		user, _, _ := strings.Cut(strings.TrimPrefix(p.key, "workshop:"), ":")
		uid, err := strconv.ParseInt(user, 10, 64)
		var job workshopJob
		if err != nil || uid <= 0 || json.Unmarshal([]byte(p.raw), &job) != nil || job.GUID == "" || workshopKey(uid, job.GUID) != p.key {
			return fmt.Errorf("工坊工单无效 %q", p.key)
		}
		storeID := job.WorkshopID
		if !validWorkshopStoreID(storeID) {
			var level string
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE(last_level_key,'') FROM profile WHERE uid=?", uid).Scan(&level); err != nil {
				return err
			}
			storeID = workshopForLevel(travelLevelKey(level))
		}
		done, refund, err := finishWorkshopTx(ctx, db, tx, uid, job, p.raw, storeID)
		if err != nil {
			return err
		}
		if !done {
			continue
		}
		cmd := store.AdminCommand{Op: "workshop_complete", UID: uid, ItemID: job.ItemID, GUIDs: []string{job.GUID}}
		if refund {
			cmd.Op = "workshop_refund"
		}
		payload, err := json.Marshal(cmd)
		if err != nil {
			return err
		}
		if err := db.QueuePushTx(ctx, tx, string(payload)); err != nil {
			return err
		}
	}
	return nil
}
