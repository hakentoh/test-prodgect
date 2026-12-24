package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ErrCafeBountyInvalid 表示后台咖啡厅悬赏配置不满足结构约束。
var ErrCafeBountyInvalid = errors.New("咖啡厅悬赏配置无效")

// 后台悬赏槽位的数量与数值边界。管理端与生成侧共用同一组口径。
const (
	CafeBountySlotCount        = 10
	CafeBountyMaxQuantity      = 1000
	CafeBountyMinWeightG       = 1
	CafeBountyMaxWeightG       = 2000000
	CafeBountyMinRewardCents   = 1
	CafeBountyMaxRewardCents   = 1000000000
	CafeBountyMinPeriodSeconds = 60
	CafeBountyMaxPeriodSeconds = 604800
)

// CafeBountySlot 是一个悬赏槽位的完整条件。
type CafeBountySlot struct {
	Slot          int    `json:"slot"`
	Species       string `json:"species"`
	MinWeightG    int64  `json:"min_weight_g"`
	Quantity      int64  `json:"quantity"`
	RewardCents   int64  `json:"reward_cents"`
	PeriodSeconds int64  `json:"period_seconds"`
}

// CafeBountyWater 是某个水域的覆盖版本信息。
type CafeBountyWater struct {
	LevelKey  string  `json:"level"`
	Version   int64   `json:"version"`
	UpdatedBy string  `json:"updated_by"`
	UpdatedTs float64 `json:"updated_ts"`
}

// CafeBountyState 是生成与后台共用的一次快照：覆盖槽位、版本、是否启用，
// 以及「立即刷单」的锚点与序号。内置水域没有覆盖行，但可能有刷单记录。
type CafeBountyState struct {
	Slots       []CafeBountySlot
	Version     int64
	Active      bool
	RefreshedAt int64
	RefreshSeq  int64
}

// CafeWaterOption 是后台水域下拉的一项：alias 是咖啡厅订单使用的 level key，
// name 是静态库里的中文水域名（前端再按界面语言翻译）。
type CafeWaterOption struct {
	Level string `json:"level"`
	Name  string `json:"name"`
}

// CafeRosterFish 是该水域可下单的鱼种，附带静态重量区间供管理端提示。
type CafeRosterFish struct {
	FishKey string `json:"fish_key"`
	NameZh  string `json:"name_zh"`
	MinG    int64  `json:"min_g"`
	MaxG    int64  `json:"max_g"`
}

// ListCafeBountyWaters 返回所有已启用覆盖水域的版本信息。
func (d *DB) ListCafeBountyWaters(ctx context.Context) ([]CafeBountyWater, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT level_key, version, updated_by, updated_ts
		FROM cafe_bounty_water WHERE active=1 ORDER BY level_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CafeBountyWater, 0, 32)
	for rows.Next() {
		var w CafeBountyWater
		if err := rows.Scan(&w.LevelKey, &w.Version, &w.UpdatedBy, &w.UpdatedTs); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetCafeBountyState 用一条 SELECT 读出覆盖槽位、版本、启用状态与刷单锚点。
// 内置水域没有 cafe_bounty_water 行，但刷单后会有 cafe_bounty_refresh 行，
// 所以以派生表为左表，左右都允许缺失。单语句保证读到的是同一次快照。
func (d *DB) GetCafeBountyState(ctx context.Context, level string) (CafeBountyState, error) {
	level = strings.TrimSpace(level)
	if level == "" {
		return CafeBountyState{}, ErrCafeBountyInvalid
	}
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT COALESCE(w.version, 0), COALESCE(w.active, 0),
		       COALESCE(r.refreshed_at, 0), COALESCE(r.refresh_seq, 0),
		       COALESCE(s.slot, -1), COALESCE(s.species, ''),
		       COALESCE(s.min_weight_g, 0), COALESCE(s.quantity, 0),
		       COALESCE(s.reward_cents, 0), COALESCE(s.period_seconds, 0)
		FROM (SELECT ? AS level_key) k
		LEFT JOIN cafe_bounty_water w ON w.level_key = k.level_key
		LEFT JOIN cafe_bounty_refresh r ON r.level_key = k.level_key
		LEFT JOIN cafe_bounty_slot s ON s.level_key = k.level_key
		ORDER BY s.slot`, level)
	if err != nil {
		return CafeBountyState{}, err
	}
	defer rows.Close()
	st := CafeBountyState{Slots: make([]CafeBountySlot, 0, CafeBountySlotCount)}
	for rows.Next() {
		var slot int
		var s CafeBountySlot
		if err := rows.Scan(&st.Version, &st.Active, &st.RefreshedAt, &st.RefreshSeq,
			&slot, &s.Species, &s.MinWeightG, &s.Quantity, &s.RewardCents, &s.PeriodSeconds); err != nil {
			return CafeBountyState{}, err
		}
		if slot < 0 {
			continue
		}
		s.Slot = slot
		st.Slots = append(st.Slots, s)
	}
	if err := rows.Err(); err != nil {
		return CafeBountyState{}, err
	}
	return st, nil
}

// GetCafeBountyWater 只读覆盖槽位与版本；未启用时返回空槽位与 0。
func (d *DB) GetCafeBountyWater(ctx context.Context, level string) ([]CafeBountySlot, int64, error) {
	st, err := d.GetCafeBountyState(ctx, level)
	if err != nil {
		return nil, 0, err
	}
	if !st.Active {
		return nil, 0, nil
	}
	return st.Slots, st.Version, nil
}

// SaveCafeBountyWater 在一个事务里替换整水域的槽位并递增版本号。
// 版本号参与订单键，递增后下一次进图就会生成新的订单行；内容完全相同时不递增，
// 避免管理员重复点保存把当前一轮已完成的订单重置成未完成。
// 版本跨重置单调递增（重置只停用、不删行），避免「恢复内置 → 再保存」从 1 重来。
func (d *DB) SaveCafeBountyWater(ctx context.Context, level string, slots []CafeBountySlot, by string) (int64, bool, error) {
	level = strings.TrimSpace(level)
	if err := validateCafeBountySlots(level, slots); err != nil {
		return 0, false, err
	}
	by = strings.TrimSpace(by)
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	existing, current, active, err := loadCafeBountyTx(ctx, tx, level)
	if err != nil {
		return 0, false, err
	}
	if active && cafeBountySlotsEqual(existing, slots) {
		if err := tx.Commit(); err != nil {
			return 0, false, err
		}
		return current, false, nil
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO cafe_bounty_water(level_key, version, active, updated_by, updated_ts)
		VALUES(?, 1, 1, ?, ?)
		ON CONFLICT(level_key) DO UPDATE SET
			version=cafe_bounty_water.version+1,
			active=1,
			updated_by=excluded.updated_by,
			updated_ts=excluded.updated_ts`, level, by, float64(time.Now().Unix())); err != nil {
		return 0, false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM cafe_bounty_slot WHERE level_key=?`, level); err != nil {
		return 0, false, err
	}
	for _, s := range slots {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO cafe_bounty_slot(level_key, slot, species, min_weight_g, quantity, reward_cents, period_seconds)
			VALUES(?,?,?,?,?,?,?)`,
			level, s.Slot, strings.TrimSpace(s.Species), s.MinWeightG, s.Quantity, s.RewardCents, s.PeriodSeconds); err != nil {
			return 0, false, err
		}
	}
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT version FROM cafe_bounty_water WHERE level_key=?`, level).Scan(&version); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return version, true, nil
}

// RefreshCafeBountyWater 记录「从现在重新计时」的锚点，并让刷单序号单调递增。
// 已有启用覆盖时同时递增版本；没有覆盖（内置报价）时只递增序号与锚点，
// 由生成侧用序号区分每一轮，不需要先保存覆盖。
// 锚点始终取当前时间，不向未来取整：生成侧只接受不晚于当前时刻的锚点。
func (d *DB) RefreshCafeBountyWater(ctx context.Context, level, by string) (int64, int64, int64, error) {
	level = strings.TrimSpace(level)
	if level == "" {
		return 0, 0, 0, ErrCafeBountyInvalid
	}
	by = strings.TrimSpace(by)
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO cafe_bounty_refresh(level_key, refresh_seq, refreshed_at, refreshed_by, refreshed_ts)
		VALUES(?, 1, ?, ?, ?)
		ON CONFLICT(level_key) DO UPDATE SET
			refresh_seq=cafe_bounty_refresh.refresh_seq+1,
			refreshed_at=excluded.refreshed_at,
			refreshed_by=excluded.refreshed_by,
			refreshed_ts=excluded.refreshed_ts`, level, now, by, float64(now)); err != nil {
		return 0, 0, 0, err
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `SELECT refresh_seq FROM cafe_bounty_refresh WHERE level_key=?`, level).Scan(&seq); err != nil {
		return 0, 0, 0, err
	}
	var version int64
	err = tx.QueryRowContext(ctx, `SELECT version FROM cafe_bounty_water WHERE level_key=? AND active=1`, level).Scan(&version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, err
	}
	if err == nil {
		if _, err := tx.ExecContext(ctx, `
			UPDATE cafe_bounty_water SET version=version+1, updated_by=?, updated_ts=?
			WHERE level_key=?`, by, float64(now), level); err != nil {
			return 0, 0, 0, err
		}
		version++
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, err
	}
	return version, seq, now, nil
}

// ResetCafeBountyWater 停用水域的覆盖并清除刷单锚点，使其回到内置报价。
// 版本行只置 active=0 保留计数；刷单行只把 refreshed_at 清零、保留 refresh_seq，
// 保证「刷单 → 恢复内置 → 再刷单」的版本号继续单调，不会命中旧订单行。
func (d *DB) ResetCafeBountyWater(ctx context.Context, level string) (bool, error) {
	level = strings.TrimSpace(level)
	if level == "" {
		return false, ErrCafeBountyInvalid
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var wasActive bool
	var wasRefreshed int64
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE((SELECT active FROM cafe_bounty_water WHERE level_key=?), 0),
		       COALESCE((SELECT refreshed_at FROM cafe_bounty_refresh WHERE level_key=?), 0)`,
		level, level).Scan(&wasActive, &wasRefreshed); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM cafe_bounty_slot WHERE level_key=?`, level); err != nil {
		return false, err
	}
	if wasRefreshed > 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE cafe_bounty_refresh SET refreshed_at=0, refreshed_by='', refreshed_ts=?
			WHERE level_key=?`, float64(time.Now().Unix()), level); err != nil {
			return false, err
		}
	}
	if wasActive {
		if _, err := tx.ExecContext(ctx, `UPDATE cafe_bounty_water SET active=0 WHERE level_key=? AND active=1`, level); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return wasActive || wasRefreshed > 0, nil
}

// GetCafeBountyAnchor 只读立即刷单锚点与序号；没有记录时返回 0。
func (d *DB) GetCafeBountyAnchor(ctx context.Context, level string) (int64, int64, error) {
	level = strings.TrimSpace(level)
	if level == "" {
		return 0, 0, ErrCafeBountyInvalid
	}
	var at, seq int64
	err := d.SQL.QueryRowContext(ctx, `SELECT refreshed_at, refresh_seq FROM cafe_bounty_refresh WHERE level_key=?`, level).Scan(&at, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return at, seq, nil
}

// CafeWaters 返回有鱼种名册的水域，供后台选择。
func (d *DB) CafeWaters(ctx context.Context) ([]CafeWaterOption, error) {
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT a.alias, a.loc
		FROM loc_alias a
		JOIN loc_wiki_fish w ON w.loc = a.loc
		WHERE a.alias LIKE 'level_%'
		GROUP BY a.alias, a.loc
		ORDER BY a.alias`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CafeWaterOption, 0, 32)
	for rows.Next() {
		var w CafeWaterOption
		if err := rows.Scan(&w.Level, &w.Name); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// CafeRoster 返回该水域可下单的鱼种（含中文名与静态重量区间）。
// 中文名先取 loc_fish.name_zh，缺失时回退 loc_wiki_fish.fish_zh：
// 静态库里约 178 个鱼种只有后者，只查前者会让前端显示成原始 key。
func (d *DB) CafeRoster(ctx context.Context, level string) ([]CafeRosterFish, error) {
	loc := d.ResolveStatLoc(ctx, level)
	if loc == "" {
		return nil, nil
	}
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT w.fish_key,
		       COALESCE(MAX(NULLIF(l.name_zh,'')), MAX(NULLIF(w.fish_zh,'')), w.fish_key),
		       COALESCE(MAX(sw.min_g), 0),
		       COALESCE(MAX(sw.max_g), 0)
		FROM loc_wiki_fish w
		LEFT JOIN loc_fish l ON l.loc = w.loc AND l.fish_key = w.fish_key
		LEFT JOIN species_weight sw ON sw.fish_key = w.fish_key
		WHERE w.loc = ?
		GROUP BY w.fish_key
		ORDER BY w.fish_key`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CafeRosterFish, 0, 64)
	for rows.Next() {
		var f CafeRosterFish
		if err := rows.Scan(&f.FishKey, &f.NameZh, &f.MinG, &f.MaxG); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func loadCafeBountyTx(ctx context.Context, tx *sql.Tx, level string) ([]CafeBountySlot, int64, bool, error) {
	var version int64
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT version, active FROM cafe_bounty_water WHERE level_key=?`, level).Scan(&version, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT slot, species, min_weight_g, quantity, reward_cents, period_seconds
		FROM cafe_bounty_slot WHERE level_key=? ORDER BY slot`, level)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	out := make([]CafeBountySlot, 0, CafeBountySlotCount)
	for rows.Next() {
		var s CafeBountySlot
		if err := rows.Scan(&s.Slot, &s.Species, &s.MinWeightG, &s.Quantity, &s.RewardCents, &s.PeriodSeconds); err != nil {
			return nil, 0, false, err
		}
		out = append(out, s)
	}
	return out, version, active, rows.Err()
}

// cafeBountySlotsEqual 判断两份配置是否完全一致（按槽位排序、鱼种去空白后比较）。
func cafeBountySlotsEqual(a, b []CafeBountySlot) bool {
	if len(a) != len(b) {
		return false
	}
	left := append([]CafeBountySlot(nil), a...)
	right := append([]CafeBountySlot(nil), b...)
	sort.Slice(left, func(i, j int) bool { return left[i].Slot < left[j].Slot })
	sort.Slice(right, func(i, j int) bool { return right[i].Slot < right[j].Slot })
	for i := range left {
		if left[i].Slot != right[i].Slot ||
			strings.TrimSpace(left[i].Species) != strings.TrimSpace(right[i].Species) ||
			left[i].MinWeightG != right[i].MinWeightG || left[i].Quantity != right[i].Quantity ||
			left[i].RewardCents != right[i].RewardCents || left[i].PeriodSeconds != right[i].PeriodSeconds {
			return false
		}
	}
	return true
}

func validateCafeBountySlots(level string, slots []CafeBountySlot) error {
	if level == "" || len(slots) != CafeBountySlotCount {
		return fmt.Errorf("%w: 必须提交 %d 个槽位", ErrCafeBountyInvalid, CafeBountySlotCount)
	}
	seen := make(map[int]bool, len(slots))
	for _, s := range slots {
		species := strings.TrimSpace(s.Species)
		if s.Slot < 0 || s.Slot >= CafeBountySlotCount || seen[s.Slot] {
			return fmt.Errorf("%w: 槽位序号必须为 0–%d 且不重复", ErrCafeBountyInvalid, CafeBountySlotCount-1)
		}
		seen[s.Slot] = true
		if species == "" || len(species) > 64 {
			return fmt.Errorf("%w: 槽位 %d 鱼种为空或过长", ErrCafeBountyInvalid, s.Slot)
		}
		if s.MinWeightG < CafeBountyMinWeightG || s.MinWeightG > CafeBountyMaxWeightG {
			return fmt.Errorf("%w: 槽位 %d 最低重量超出范围", ErrCafeBountyInvalid, s.Slot)
		}
		if s.Quantity < 1 || s.Quantity > CafeBountyMaxQuantity {
			return fmt.Errorf("%w: 槽位 %d 条数超出范围", ErrCafeBountyInvalid, s.Slot)
		}
		if s.RewardCents < CafeBountyMinRewardCents || s.RewardCents > CafeBountyMaxRewardCents {
			return fmt.Errorf("%w: 槽位 %d 悬赏超出范围", ErrCafeBountyInvalid, s.Slot)
		}
		if s.PeriodSeconds < CafeBountyMinPeriodSeconds || s.PeriodSeconds > CafeBountyMaxPeriodSeconds {
			return fmt.Errorf("%w: 槽位 %d 周期超出范围", ErrCafeBountyInvalid, s.Slot)
		}
	}
	return nil
}
