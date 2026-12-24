package admin

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"rf4server/internal/gameserver"
	"rf4server/internal/store"
)

// cafeBountySlotView 是后台编辑的一行悬赏槽位。
type cafeBountySlotView struct {
	Slot          int    `json:"slot"`
	Species       string `json:"species"`
	MinWeightG    int64  `json:"min_weight_g"`
	Quantity      int64  `json:"quantity"`
	RewardCents   int64  `json:"reward_cents"`
	PeriodSeconds int64  `json:"period_seconds"`
}

type cafeBountyWaterView struct {
	Level      string `json:"level"`
	Name       string `json:"name"`
	Overridden bool   `json:"overridden"`
	Version    int64  `json:"version"`
}

// handleCafeBounties 返回水域列表、该水域名册和当前槽位。
// 未覆盖的水域用内置报价的当前一轮作为编辑起点；没有内置报价的水域
// has_builtin=false，页面据此提示需要手动配置。
func (s *Server) handleCafeBounties(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	waters, err := s.db.CafeWaters(ctx)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	overrides, err := s.db.ListCafeBountyWaters(ctx)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	versionByLevel := make(map[string]int64, len(overrides))
	for _, o := range overrides {
		versionByLevel[o.LevelKey] = o.Version
	}
	views := make([]cafeBountyWaterView, 0, len(waters))
	for _, water := range waters {
		views = append(views, cafeBountyWaterView{Level: water.Level, Name: water.Name, Overridden: versionByLevel[water.Level] > 0, Version: versionByLevel[water.Level]})
	}
	level := strings.TrimSpace(r.URL.Query().Get("water"))
	if level == "" && len(waters) > 0 {
		level = waters[0].Level
	}
	name := ""
	for _, water := range waters {
		if water.Level == level {
			name = water.Name
			break
		}
	}
	if level == "" {
		writeJSON(w, map[string]any{"waters": views, "water": "", "name": "", "overridden": false, "version": 0, "refreshed_at": 0, "has_builtin": false, "slots": []cafeBountySlotView{}, "species": []store.CafeRosterFish{}})
		return
	}
	if name == "" {
		httpError(w, 400, apiMessage("admin.api.cafe_water_unknown", map[string]any{"v0": level}))
		return
	}
	roster, err := s.db.CafeRoster(ctx, level)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	st, err := s.db.GetCafeBountyState(ctx, level)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	overridden := st.Active && len(st.Slots) > 0
	slots := st.Slots
	version := int64(0)
	if overridden {
		version = st.Version
	}
	// has_builtin 只看编译期资产，与是否已保存覆盖无关；否则覆盖水域会被误报为无内置报价。
	hasBuiltin := gameserver.CafeHasBuiltin(level)
	if !overridden {
		// 编辑起点与玩家实际看到的订单板一致：沿用同一个 tunable 缩放和刷单锚点。
		defaults, err := gameserver.CafeDefaultTemplates(ctx, s.db, level, time.Now().Unix(), s.cafeTimeScale(ctx), st.RefreshedAt, st.RefreshSeq)
		if err != nil {
			// 内置资产缺该水域时编辑起点为空；不能让整页读失败。
			s.log.l.Warn("咖啡厅内置报价读取失败", "water", level, "err", err)
		}
		defaults = clampCafePeriods(defaults)
		slots = make([]store.CafeBountySlot, 0, len(defaults))
		for i, d := range defaults {
			slots = append(slots, store.CafeBountySlot{
				Slot: i, Species: d.Species, MinWeightG: d.MinWeightG,
				Quantity: d.Quantity, RewardCents: d.RewardCents, PeriodSeconds: d.PeriodSeconds,
			})
		}
	}
	rows := make([]cafeBountySlotView, 0, len(slots))
	for _, slot := range slots {
		rows = append(rows, cafeBountySlotView{
			Slot: slot.Slot, Species: slot.Species, MinWeightG: slot.MinWeightG,
			Quantity: slot.Quantity, RewardCents: slot.RewardCents, PeriodSeconds: slot.PeriodSeconds,
		})
	}
	writeJSON(w, map[string]any{
		"waters": views, "water": level, "name": name,
		"overridden": overridden, "version": version, "refreshed_at": st.RefreshedAt,
		"has_builtin": hasBuiltin, "slots": rows, "species": roster,
	})
}

// cafeTimeScale 读取全局周期缩放，管理端展示与游戏服下发保持一致。
func (s *Server) cafeTimeScale(ctx context.Context) float64 {
	raw, ok, err := s.db.TunableGet(ctx, "cafe_order_time_scale")
	if err != nil || !ok {
		return 1
	}
	scale, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0.01 || scale > 100 {
		return 1
	}
	return scale
}

// clampCafePeriods 把内置周期钳到后台允许的最小值，避免缩放后出现无法保存的草稿。
func clampCafePeriods(templates []store.CafeOrderTemplate) []store.CafeOrderTemplate {
	for i := range templates {
		if templates[i].PeriodSeconds < store.CafeBountyMinPeriodSeconds {
			templates[i].PeriodSeconds = store.CafeBountyMinPeriodSeconds
		}
	}
	return templates
}

// handleCafeBountySave 保存一个水域的 10 个悬赏槽位。
func (s *Server) handleCafeBountySave(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Water string               `json:"water"`
		Slots []cafeBountySlotView `json:"slots"`
	}
	if err := readJSON(r, &req); err != nil {
		httpError(w, 400, apiMessage("admin.api.invalid_parameters"))
		return
	}
	water := strings.TrimSpace(req.Water)
	if water == "" {
		httpError(w, 400, apiMessage("admin.api.cafe_water_required"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	waters, err := s.db.CafeWaters(ctx)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	known := false
	for _, w := range waters {
		if w.Level == water {
			known = true
			break
		}
	}
	if !known {
		httpError(w, 400, apiMessage("admin.api.cafe_water_unknown", map[string]any{"v0": water}))
		return
	}
	if len(req.Slots) != store.CafeBountySlotCount {
		httpError(w, 400, apiMessage("admin.api.cafe_slots_count", map[string]any{"v0": store.CafeBountySlotCount}))
		return
	}
	roster, err := s.db.CafeRoster(ctx, water)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	if len(roster) == 0 {
		httpError(w, 400, apiMessage("admin.api.cafe_roster_empty", map[string]any{"v0": water}))
		return
	}
	fish := make(map[string]store.CafeRosterFish, len(roster))
	for _, f := range roster {
		fish[f.FishKey] = f
	}
	slots := make([]store.CafeBountySlot, 0, len(req.Slots))
	seen := make(map[int]bool, len(req.Slots))
	for _, raw := range req.Slots {
		pos := raw.Slot + 1
		if raw.Slot < 0 || raw.Slot >= store.CafeBountySlotCount || seen[raw.Slot] {
			httpError(w, 400, apiMessage("admin.api.cafe_slot_index"))
			return
		}
		seen[raw.Slot] = true
		species := strings.TrimSpace(raw.Species)
		if species == "" {
			httpError(w, 400, apiMessage("admin.api.cafe_species_empty", map[string]any{"v0": pos}))
			return
		}
		if _, ok := fish[species]; !ok {
			httpError(w, 400, apiMessage("admin.api.cafe_species_roster", map[string]any{"v0": pos, "v1": species}))
			return
		}
		if raw.MinWeightG < store.CafeBountyMinWeightG || raw.MinWeightG > store.CafeBountyMaxWeightG {
			httpError(w, 400, apiMessage("admin.api.cafe_weight_range", map[string]any{"v0": pos}))
			return
		}
		if raw.Quantity < 1 || raw.Quantity > store.CafeBountyMaxQuantity {
			httpError(w, 400, apiMessage("admin.api.cafe_quantity_range", map[string]any{"v0": pos, "v1": store.CafeBountyMaxQuantity}))
			return
		}
		if raw.RewardCents < store.CafeBountyMinRewardCents || raw.RewardCents > store.CafeBountyMaxRewardCents {
			httpError(w, 400, apiMessage("admin.api.cafe_reward_range", map[string]any{"v0": pos}))
			return
		}
		if raw.PeriodSeconds < store.CafeBountyMinPeriodSeconds || raw.PeriodSeconds > store.CafeBountyMaxPeriodSeconds {
			httpError(w, 400, apiMessage("admin.api.cafe_period_range", map[string]any{"v0": pos}))
			return
		}
		slots = append(slots, store.CafeBountySlot{
			Slot: raw.Slot, Species: species, MinWeightG: raw.MinWeightG,
			Quantity: raw.Quantity, RewardCents: raw.RewardCents, PeriodSeconds: raw.PeriodSeconds,
		})
	}
	version, changed, err := s.db.SaveCafeBountyWater(ctx, water, slots, adminOf(r))
	if err != nil {
		httpError(w, 500, err)
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	if changed {
		aw.audit("cafe_bounty_save", water, fmt.Sprintf("slots=%d version=%d", len(slots), version))
	}
	if !s.commitAdmin(ctx, w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true, "version": version, "changed": changed})
}

// handleCafeBountyReset 删除一个水域的后台配置，回到内置报价。
func (s *Server) handleCafeBountyReset(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Water string `json:"water"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Water) == "" {
		httpError(w, 400, apiMessage("admin.api.cafe_water_required"))
		return
	}
	water := strings.TrimSpace(req.Water)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	waters, err := s.db.CafeWaters(ctx)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	known := false
	for _, item := range waters {
		if item.Level == water {
			known = true
			break
		}
	}
	if !known {
		// 水域已被静态库移除时仍允许清理遗留覆盖与锚点；从未存在过的水域直接拒绝。
		st, err := s.db.GetCafeBountyState(ctx, water)
		if err != nil {
			httpError(w, 500, err)
			return
		}
		if !st.Active && st.RefreshedAt == 0 {
			httpError(w, 400, apiMessage("admin.api.cafe_water_unknown", map[string]any{"v0": water}))
			return
		}
	}
	removed, err := s.db.ResetCafeBountyWater(ctx, water)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("cafe_bounty_reset", water, fmt.Sprintf("removed=%t", removed))
	if !s.commitAdmin(ctx, w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true, "removed": removed})
}

// handleCafeBountyRefresh 立即刷单：把该水域的订单倒计时锚定到当前时刻。
// 已有后台覆盖时同时强制递增版本；没有覆盖（内置报价）时只写锚点，
// 内置订单板同样从现在重新计时。
func (s *Server) handleCafeBountyRefresh(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Water string `json:"water"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Water) == "" {
		httpError(w, 400, apiMessage("admin.api.cafe_water_required"))
		return
	}
	water := strings.TrimSpace(req.Water)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	waters, err := s.db.CafeWaters(ctx)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	known := false
	for _, item := range waters {
		if item.Level == water {
			known = true
			break
		}
	}
	if !known {
		// 刷单只对当前仍在静态库里的水域有意义；已移除的水域只允许 reset 清理。
		httpError(w, 400, apiMessage("admin.api.cafe_water_unknown", map[string]any{"v0": water}))
		return
	}
	st, err := s.db.GetCafeBountyState(ctx, water)
	if err != nil {
		httpError(w, 500, err)
		return
	}
	hasOverride := st.Active && len(st.Slots) == store.CafeBountySlotCount
	if !hasOverride && !gameserver.CafeHasBuiltin(water) {
		// 没有启用覆盖、也没有内置报价时，写锚点只会让游戏服下发空订单列表。
		httpError(w, 400, apiMessage("admin.api.cafe_refresh_no_orders", map[string]any{"v0": water}))
		return
	}
	version, seq, refreshedAt, err := s.db.RefreshCafeBountyWater(ctx, water, adminOf(r))
	if err != nil {
		httpError(w, 500, err)
		return
	}
	aw := adminWrite{admin: adminOf(r)}
	aw.markBusinessApplied()
	aw.audit("cafe_bounty_refresh", water, fmt.Sprintf("version=%d seq=%d refreshed_at=%d", version, seq, refreshedAt))
	if !s.commitAdmin(ctx, w, aw) {
		return
	}
	writeJSON(w, map[string]any{"ok": true, "version": version, "seq": seq, "refreshed_at": refreshedAt})
}
