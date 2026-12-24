# 生态编辑器基础权重上限收回服务器静态值 100

Status: done

## Problem Statement

生态编辑器测试期把基础权重上限临时放大到 199（`paint.PaintWeightCap=199`、前端 `W_MAX=199`），
与服务器静态权重口径不一致。服务器鱼种权重表按 `权重 / 该图最大权重 × 100` 归一，
静态上限是整数 100；编辑器保留 199 会让输入框、导入包和历史数据出现服务器不可能有的刻度，
后续把编辑器权重接到服务器权重表时也会对不上上限。

## Solution

1. `paint.PaintWeightCap` 改为 int `100`（服务器静态原值），`ListPaint.weight_limit` 随之返回 100。
2. 单条保存与整图 JSON 导入遇到旧值 >100 时直接截断到 100，不再报错阻断；
   历史库中 `fish_paint.weight` / `brush_weight_preset.weight` >100 的行由迁移
   `00130_paint_weight_cap_100.sql` 统一截断，数据类型保持整数。
3. 前端 `paint.js`：`W_MAX=100`，输入框 `max` 与稀有度参考区间同步改为 13–100；
   5 语 `text_347`、英文聚合文案与 `docs/ecology-editor.md` 一并更新。

## Verification

- `TestPaintWeightCapMatchesServerStatic100`：常量与 API `weight_limit` 均为 int 100。
- `TestPaintWeightClampedToCap`：单条保存 150、整图导入 199 都截断为 100。
- `TestPaintWebWeightCapMatchesServer`：嵌入的 `paint.js` 不再残留 199 上限。
- `go build ./...`、`go vet ./...`、`go run ./tools/doccheck`、`go test ./...` 全通过。
