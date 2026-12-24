package paint

// 生态编辑器配置的本地 JSON 导入/导出：把一张地图的完整配置写成文件，
// 放在与纸地图贴图（ref/paper_maps/）同级的 ref/fish_paint/ 与
// ref/water_paint/ 下，便于玩家之间传递地图配置。
//
// 本文件只依赖 Deps 接口，不碰 rf4server 的 DB/配置。

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	FishBundleFormat  = "rf4-fish-paint"
	WaterBundleFormat = "rf4-water-paint"
	BundleVersion     = 1
	maxBundleRows     = 2000
)

// FishBundle 是一张地图的全部鱼群设置信息。
// 热区在每行的 zone_fixed_points / zone_shared_points 中，活动区由 zone_depth_bands 表达。
// v1/v2 老包里的 cells / zone_cells / zone_points / global_zone / active_zones
// 字段未知，读入时由 encoding/json 直接忽略，不再写回。
type FishBundle struct {
	Format     string               `json:"format"`
	Version    int                  `json:"version"`
	Loc        string               `json:"loc"`
	ExportedAt string               `json:"exported_at"`
	Rows       []FishPaint          `json:"rows"`
	Boosts     map[string]FishBoost `json:"boosts,omitempty"`
}

// WaterBundle 是一张地图的全部水域标记。
type WaterBundle struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	Loc        string      `json:"loc"`
	ExportedAt string      `json:"exported_at"`
	Cells      []WaterCell `json:"cells"`
}

// bundleRootDir 解析 ref/ 目录：与 admin 的 findPaperMap 同源序
// （工作目录→上级→可执行文件目录→上级），找到实际部署的 ref/paper_maps/
// 后取其父目录。都没有时退回工作目录下的 ref/，由调用方创建文件夹。
func bundleRootDir() (string, error) {
	type candidate struct {
		dir  string
		path string
	}
	seen := map[string]bool{}
	var candidates []candidate
	add := func(dir string) {
		if dir == "" {
			return
		}
		root := filepath.Clean(filepath.Join(dir, "ref"))
		if seen[root] {
			return
		}
		seen[root] = true
		candidates = append(candidates, candidate{dir: root, path: filepath.Join(root, "paper_maps")})
	}
	if cwd, err := os.Getwd(); err == nil {
		add(cwd)
		add(filepath.Dir(cwd))
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		add(dir)
		add(filepath.Dir(dir))
	}
	for _, c := range candidates {
		if info, err := os.Stat(c.path); err == nil && info.IsDir() {
			return c.dir, nil
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		return filepath.Clean(filepath.Join(cwd, "ref")), nil
	}
	return "", bad("无法确定地图资源目录")
}

// bundleFileName 把 loc 收敛成安全文件名：只保留字母数字/汉字/_/-，
// 其余一律替换为 _，去掉首尾点与下划线，避免路径穿越和非法文件名。
func bundleFileName(loc string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(loc) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	name := strings.Trim(b.String(), "_.")
	if name == "" {
		name = "unknown"
	}
	runes := []rune(name)
	if len(runes) > 80 {
		name = string(runes[:80])
	}
	return name + ".json"
}

func writeBundle(dir, name string, v any) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", failed(err)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", failed(err)
	}
	b = append(b, '\n')
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return "", failed(err)
	}
	return path, nil
}

// ExportFishBundle 导出整图鱼群配置并返回落盘路径。
func (sv *Service) ExportFishBundle(ctx context.Context, loc string) (map[string]any, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	list, err := sv.ListPaint(ctx, loc)
	if err != nil {
		return nil, err
	}
	rows, _ := list["rows"].([]FishPaint)
	// 热区几何和深度带都在每行里，旧格式的 active_zones / global_zone 不再导出。
	bundle := &FishBundle{
		Format:     FishBundleFormat,
		Version:    BundleVersion,
		Loc:        loc,
		ExportedAt: time.Now().Format(time.RFC3339),
		Rows:       rows,
		Boosts:     map[string]FishBoost{},
	}
	for i, p := range rows {
		bundle.Rows[i].FixedPoints = p.persistedFixedPoints()
		boost, source, ok := sv.Deps.FishBoostFor(ctx, loc, p.FishKey)
		if ok && boost > 0 && !math.IsNaN(boost) && !math.IsInf(boost, 0) {
			bundle.Boosts[p.FishKey] = FishBoost{Boost: boost, Source: source}
		}
	}
	root, err := bundleRootDir()
	if err != nil {
		return nil, err
	}
	name := bundleFileName(loc)
	path, err := writeBundle(filepath.Join(root, "fish_paint"), name, bundle)
	if err != nil {
		return nil, err
	}
	hotspots := 0
	for _, p := range rows {
		hotspots += len(p.EffectiveHotspots())
	}
	return map[string]any{
		"ok": true, "file": name, "path": path,
		"rows": len(rows), "hotspots": hotspots,
	}, nil
}

// ExportWaterBundle 导出整图水域标记并返回落盘路径。
func (sv *Service) ExportWaterBundle(ctx context.Context, loc string) (map[string]any, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	list, err := sv.ListWater(ctx, loc)
	if err != nil {
		return nil, err
	}
	rows, _ := list["rows"].([]WaterCell)
	bundle := &WaterBundle{
		Format:     WaterBundleFormat,
		Version:    BundleVersion,
		Loc:        loc,
		ExportedAt: time.Now().Format(time.RFC3339),
		Cells:      rows,
	}
	root, err := bundleRootDir()
	if err != nil {
		return nil, err
	}
	name := bundleFileName(loc)
	path, err := writeBundle(filepath.Join(root, "water_paint"), name, bundle)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "file": name, "path": path, "cells": len(rows)}, nil
}

// ImportFishBundle 用导出的 JSON 覆盖当前地图的鱼群配置。
// 目标恒为调用方传入的地图。仅同图、同鱼种的已有渔获可以保留来源。
func (sv *Service) ImportFishBundle(ctx context.Context, b *FishBundle, loc, actor string) (map[string]any, error) {
	if b == nil {
		return nil, bad("参数错误：空配置")
	}
	if b.Format != FishBundleFormat {
		return nil, bad("这不是鱼群设置导出的 JSON（format 不匹配）")
	}
	if b.Version != BundleVersion {
		return nil, bad("不支持的配置版本: " + strconv.Itoa(b.Version))
	}
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	if len(b.Rows) > maxBundleRows {
		return nil, bad("鱼种条目超过上限 " + strconv.Itoa(maxBundleRows))
	}
	old := make(map[string][]FixedPoint)
	if strings.TrimSpace(b.Loc) == loc {
		rows, err := sv.Deps.ListFishPaint(ctx, loc)
		if err != nil {
			return nil, failed(err)
		}
		for _, row := range rows {
			old[row.FishKey] = row.FixedPoints
		}
	}
	limit := PaintWeightCap
	seen := make(map[string]bool, len(b.Rows))
	for i := range b.Rows {
		p := &b.Rows[i]
		previous := old[strings.TrimSpace(p.FishKey)]
		if source := strings.TrimSpace(p.Loc); source != "" && source != loc {
			previous = nil
		}
		reconcileCatchPositions(p.FixedPoints, previous)
		p.Loc = loc
		p.Enabled = true
		p.NormalizeFixedPoints()
		// 半径按目标地图半宽夹取：导入包可能来自更大/更小的图，落库前统一到本图尺度。
		sv.clampRadiusToMap(ctx, p)
		if err := p.Validate(); err != nil {
			return nil, bad("第 " + strconv.Itoa(i+1) + " 条鱼 " + p.FishKey + "：" + err.Error())
		}
		for _, msg := range sv.warnHotspotWater(ctx, p) {
			_ = sv.Deps.Audit(ctx, actor, "fish_paint_import_warning", loc, p.FishKey+": "+msg)
		}
		// 老导出包可能来自测试期 199 上限；导入时截断到服务器静态上限，不阻断整图导入。
		if p.Weight > limit {
			p.Weight = limit
		}
		if seen[p.FishKey] {
			return nil, bad("鱼种重复: " + p.FishKey)
		}
		seen[p.FishKey] = true
		exists, err := sv.Deps.FishExists(ctx, p.FishKey)
		if err != nil {
			return nil, failed(err)
		}
		if !exists {
			return nil, bad("未知鱼种: " + p.FishKey)
		}
	}
	for fishKey, boost := range b.Boosts {
		if !seen[fishKey] {
			return nil, bad("热点倍率包含未导入鱼种: " + fishKey)
		}
		if boost.Boost <= 0 || math.IsNaN(boost.Boost) || math.IsInf(boost.Boost, 0) {
			return nil, bad(fishKey + " 热点倍率必须是大于 0 的有限数值")
		}
	}

	// 整图替换必须由数据层在一个事务中完成；失败时保留导入前的配置。
	if err := sv.Deps.ReplaceFishPaintLoc(ctx, loc, b.Rows, b.Boosts, actor); err != nil {
		return nil, failed(err)
	}
	hotspots := 0
	for _, p := range b.Rows {
		hotspots += len(p.EffectiveHotspots())
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_paint_import", loc,
		fmt.Sprintf("rows=%d hotspots=%d from=%s", len(b.Rows), hotspots, b.Loc))
	payload, _ := json.Marshal(map[string]any{"op": "invalidate_fish_paint", "loc": loc})
	_ = sv.Deps.QueuePush(ctx, string(payload))
	return map[string]any{"ok": true, "rows": len(b.Rows), "hotspots": hotspots}, nil
}

// ImportWaterBundle 用导出的 JSON 整图替换水域标记；校验走 SaveWater 同一套护栏。
func (sv *Service) ImportWaterBundle(ctx context.Context, b *WaterBundle, loc, actor string) (map[string]any, error) {
	if b == nil {
		return nil, bad("参数错误：空配置")
	}
	if b.Format != WaterBundleFormat {
		return nil, bad("这不是水域标记导出的 JSON（format 不匹配）")
	}
	if b.Version != BundleVersion {
		return nil, bad("不支持的配置版本: " + strconv.Itoa(b.Version))
	}
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return nil, bad("参数错误：缺少水域")
	}
	n, trimCells, err := sv.SaveWater(ctx, loc, b.Cells, actor)
	if err != nil {
		return nil, err
	}
	_ = sv.Deps.Audit(ctx, actor, "fish_water_import", loc,
		fmt.Sprintf("cells=%d trim_cells=%d from=%s", n, trimCells, b.Loc))
	return map[string]any{"ok": true, "cells": n, "trim_cells": trimCells}, nil
}
