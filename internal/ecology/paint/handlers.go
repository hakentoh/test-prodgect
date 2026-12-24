package paint

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"
)

// 本文件给出全部 HTTP handler。原生侧只需 auth(paint.XxxHandler(svc)) 注册路由，
// 不需要再写任何鱼群设置相关业务逻辑。

func handlerCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 5*time.Second)
}

// 导入整图配置可能写几百条鱼，单独放宽超时；普通读写仍走 5 秒。
func longHandlerCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), 60*time.Second)
}

func writeErr(w http.ResponseWriter, err error) {
	var ae *APIError
	if errors.As(err, &ae) {
		writeJSONStatus(w, ae.Code, map[string]any{"error": ae.Msg})
		return
	}
	writeJSONStatus(w, 500, map[string]any{"error": err.Error()})
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeOK(w http.ResponseWriter, v any) {
	writeJSONStatus(w, 200, v)
}

// 响应数组字段始终回传 [] 而不是 null：前端按数组消费（length/迭代），
// nil 切片 JSON 编码成 null 会让部分前端实现报错。无内容时给空数组。
func nonNilSlept(v []SleptPoint) []SleptPoint {
	if v == nil {
		return []SleptPoint{}
	}
	return v
}

func nonNilWarnings(v []SaveWarning) []SaveWarning {
	if v == nil {
		return []SaveWarning{}
	}
	return v
}

func nonNilFixedPoints(v []FixedPoint) []FixedPoint {
	if v == nil {
		return []FixedPoint{}
	}
	return v
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	return dec.Decode(v)
}

// FishPaintListHandler GET /api/fish/paint?loc=
func FishPaintListHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		out, err := sv.ListPaint(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishPaintSaveHandler POST /api/fish/paint
func FishPaintSaveHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var p FishPaint
		if err := decode(r, &p); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		slept, warnings, err := sv.SavePaint(ctx, &p, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true, "slept": nonNilSlept(slept), "warnings": nonNilWarnings(warnings)})
	}
}

// FishPaintGroupHandler POST /api/fish/paint/group
// 加入/退出同科。加入时按自身面积权重校验并自动休眠超额热点；退出时清空该鱼全部
// 同科临时热点并更新热点表。返回被自动休眠的点供前端提示。
func FishPaintGroupHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string `json:"loc"`
			FishKey string `json:"fish_key"`
			Group   string `json:"group"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		slept, err := sv.SetGroup(ctx, req.Loc, req.FishKey, req.Group, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true, "slept": nonNilSlept(slept)})
	}
}

// FishFixedPointsHandler GET /api/fish/paint/fixed-points?loc=
// 读本水域所有鱼的热点（自身 + 同科临时热点），Active 读取时现算。
func FishFixedPointsHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		rows, err := sv.ListFixedPoints(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true, "rows": rows})
	}
}

// FishFixedPointsSaveHandler POST /api/fish/paint/fixed-points
// 整体替换一条鱼的热点，points 每项可为 {gx,gz,x?,z?} 或 [gx,gz]。
func FishFixedPointsSaveHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string            `json:"loc"`
			FishKey string            `json:"fish_key"`
			Points  []json.RawMessage `json:"points"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		// 与服务层/ValidateFixedPoints 同一上限，超长请求在解析逐点前就拒，
		// 防止误粘贴或恶意请求打满单连接库。
		if len(req.Points) > MaxHotspots {
			writeErr(w, bad("固定点数超过上限 "+strconv.Itoa(MaxHotspots)))
			return
		}
		points := make([]FixedPoint, 0, len(req.Points))
		for _, raw := range req.Points {
			var pair [2]int
			if err := json.Unmarshal(raw, &pair); err == nil {
				points = append(points, FixedPoint{GX: pair[0], GZ: pair[1], Source: "manual"})
				continue
			}
			var fp FixedPoint
			if err := json.Unmarshal(raw, &fp); err != nil {
				writeErr(w, bad("points 每项需为 {gx,gz,x?,z?} 或 [gx,gz]"))
				return
			}
			points = append(points, fp)
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		saved, slept, err := sv.SetFixedPoints(ctx, req.Loc, req.FishKey, points, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true, "points": nonNilFixedPoints(saved), "slept": nonNilSlept(slept)})
	}
}

// FishZoneEnabledHandler POST /api/fish/paint/zone-enabled
// 单条鱼活跃区总开关；关闭后该鱼不参与任何活跃区排布。
func FishZoneEnabledHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string `json:"loc"`
			FishKey string `json:"fish_key"`
			Enabled bool   `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		slept, err := sv.SetZoneEnabled(ctx, req.Loc, req.FishKey, req.Enabled, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true, "slept": nonNilSlept(slept)})
	}
}

// FishPaintBoostsHandler GET /api/fish/paint/boosts?loc=
// 一次性返回本水域所有鱼的倍率与来源，生态编辑器用它即时校验涂热点上限。
func FishPaintBoostsHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		writeOK(w, map[string]any{"rows": sv.ListBoosts(ctx, r.URL.Query().Get("loc"))})
	}
}

// FishPaintBoostGetHandler GET /api/fish/paint/boost?loc=&fish_key=
// 生态化热点区：读一条鱼当前聚团强度（含分档真源）。
func FishPaintBoostGetHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		boost, source, ok := sv.GetBoostInfo(ctx, r.URL.Query().Get("loc"), r.URL.Query().Get("fish_key"))
		writeOK(w, map[string]any{"ok": true, "boost": boost, "source": source, "found": ok})
	}
}

// FishPaintBoostHandler POST /api/fish/paint/boost
// 生态化热点区：写一条鱼的聚团强度（fish_active_boost 真源），不影响分档标签。
func FishPaintBoostHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string  `json:"loc"`
			FishKey string  `json:"fish_key"`
			Boost   float64 `json:"boost"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		actor := sv.Deps.Actor(r)
		if err := sv.SetBoost(ctx, req.Loc, req.FishKey, req.Boost, actor); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintBoostBaseHandler POST /api/fish/paint/boost-base
// 逐鱼倍率基础值：只改这一条鱼并重算它自己的倍率，不动全局 tunable、不动其它鱼。
func FishPaintBoostBaseHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string  `json:"loc"`
			FishKey string  `json:"fish_key"`
			Base    float64 `json:"base"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		actor := sv.Deps.Actor(r)
		if err := sv.SetBoostBase(ctx, req.Loc, req.FishKey, req.Base, actor); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintRarityHandler POST /api/fish/paint/rarity
// 手动指定稀有度档位（1/2/4）或取消覆盖（0），只改标记不改权重。
func FishPaintRarityHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string `json:"loc"`
			FishKey string `json:"fish_key"`
			Rarity  int64  `json:"rarity"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		actor := sv.Deps.Actor(r)
		if err := sv.SetRarity(ctx, req.Loc, req.FishKey, req.Rarity, actor); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintDeleteHandler POST /api/fish/paint/delete
func FishPaintDeleteHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc     string `json:"loc"`
			FishKey string `json:"fish_key"`
		}
		if err := decode(r, &req); err != nil || req.Loc == "" || req.FishKey == "" {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.DeletePaint(ctx, req.Loc, req.FishKey, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishPaintClearHandler POST /api/fish/paint/clear
func FishPaintClearHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc string `json:"loc"`
		}
		if err := decode(r, &req); err != nil || req.Loc == "" {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		if err := sv.ClearPaint(ctx, req.Loc, sv.Deps.Actor(r)); err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true})
	}
}

// FishWaterListHandler GET /api/fish/water?loc=
func FishWaterListHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		out, err := sv.ListWater(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishWaterSaveHandler POST /api/fish/water
func FishWaterSaveHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc   string      `json:"loc"`
			Cells []WaterCell `json:"cells"`
		}
		if err := decode(r, &req); err != nil || req.Loc == "" {
			writeErr(w, bad("参数错误"))
			return
		}
		ctx, cancel := handlerCtx(r)
		defer cancel()
		n, trimCells, err := sv.SaveWater(ctx, req.Loc, req.Cells, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, map[string]any{"ok": true, "cells": n, "trim_cells": trimCells})
	}
}

// FishHotspotsHandler GET /api/fish/hotspots?loc=
func FishHotspotsHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := handlerCtx(r)
		defer cancel()
		out, err := sv.ListHotspots(ctx, r.URL.Query().Get("loc"), sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishPaintExportHandler GET /api/fish/paint/export?loc=
// 把整图鱼群配置写到 ref/fish_paint/<loc>.json，供玩家之间传递。
func FishPaintExportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ExportFishBundle(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishPaintImportHandler POST /api/fish/paint/import {loc,bundle}
// bundle 里的 loc 只作来源记录，实际写入目标恒为请求里的当前地图。
func FishPaintImportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc    string     `json:"loc"`
			Bundle FishBundle `json:"bundle"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 20<<20))
		if err := dec.Decode(&req); err != nil {
			writeErr(w, bad("参数错误或文件过大（上限 20MB）"))
			return
		}
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ImportFishBundle(ctx, &req.Bundle, req.Loc, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishWaterExportHandler GET /api/fish/water/export?loc=
// 把整图水域标记写到 ref/water_paint/<loc>.json。
func FishWaterExportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ExportWaterBundle(ctx, r.URL.Query().Get("loc"))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}

// FishWaterImportHandler POST /api/fish/water/import {loc,bundle}
func FishWaterImportHandler(sv *Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loc    string      `json:"loc"`
			Bundle WaterBundle `json:"bundle"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 20<<20))
		if err := dec.Decode(&req); err != nil {
			writeErr(w, bad("参数错误或文件过大（上限 20MB）"))
			return
		}
		ctx, cancel := longHandlerCtx(r)
		defer cancel()
		out, err := sv.ImportWaterBundle(ctx, &req.Bundle, req.Loc, sv.Deps.Actor(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		writeOK(w, out)
	}
}
