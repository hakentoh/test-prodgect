// Package paint 是「鱼群设置 / 水域标记」编辑器的自包含实现。
//
// 本包不依赖 rf4server、不碰数据库、不读 tunables：只定义领域类型、纯算法、
// 编辑器服务与 HTTP handler。服务端原生代码只需实现 Deps 接口并注册路由，
// 以及把 store 的旧类型别名到本包类型即可。
package paint

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// WaterDepthMaxM 是编辑器水域刻度上限（米制，float64 精度到厘米）。
// 不是 ×100 厘米刻度，也不是真实水深（真源只有图一毫米网格）。
const WaterDepthMaxM = 255.0

// FishPaint 是一条鱼在某水域的鱼群设置。
// mode: global 全域 / deep 深水 / area 深度带区域。
// PR-4 起活动区只由 DepthBands 表达，热区只由 FixedPoints 几何表达；
// 活动区与热区只由上述新字段表达。
type FishPaint struct {
	Loc         string  `json:"loc"`
	FishKey     string  `json:"fish_key"`
	Mode        string  `json:"mode"`
	Weight      int     `json:"weight"`
	Color       string  `json:"color"`
	Enabled     bool    `json:"enabled"`
	UpdatedTs   float64 `json:"updated_ts,omitempty"`
	UpdatedBy   string  `json:"updated_by,omitempty"`
	Group       string  `json:"group"`        // 同组鱼共享临时热点；空=独立
	ZoneEnabled bool    `json:"zone_enabled"` // 每条鱼热点区总开关；关掉后不参与聚团

	// 四个隐形列不带 omitempty：导出整图时即使为空也必须写出 []/0，让导入侧
	// UnmarshalJSON 能按「键出现与否」区分「明确清空」与「老包没有这列」。
	// 老包（v1）无这些键 → Provided=false → 回填旧值保护历史数据；新包有键
	// （含空数组/0）→ Provided=true → 尊重包的清空意图。见 UnmarshalJSON。
	// FixedPoints 是这条鱼自己的热点几何：圆心 X/Z、半径 Radius、形状 Shape 与休眠 Dormant。
	FixedPoints []FixedPoint `json:"zone_fixed_points"`
	// SharedPoints 是同科其它鱼同步过来的临时热点；水深带/权重/自身几何不跨鱼复制。
	SharedPoints []FixedPoint `json:"zone_shared_points"`
	// DepthBands 是这条鱼适合的水深区间 [[min,max],...]（米，闭区间，可多段）。
	DepthBands [][2]float64 `json:"zone_depth_bands"`
	// PrefDepth 是这条鱼在这张图上的最爱水深（米）；0 = 未设置。
	PrefDepth float64 `json:"zone_pref_depth"`

	// 四个 Provided 标记本次请求是否显式携带了对应字段（即使为空数组/0）。
	// json:"-" 不序列化。见 FishPaint.UnmarshalJSON：整行保存 decode 时按 key
	// 出现与否置位；store 的 reconcileInvisibleCols 只回填「未携带」的列，
	// 显式空数组/0 就是清空意图，不被库内旧值顶回。老前端不带 key 时保持
	// false 走回填保护历史数据。一次覆盖四列，避免下一轮冒出深度带回填第四条。
	FixedPointsProvided  bool `json:"-"`
	SharedPointsProvided bool `json:"-"`
	DepthBandsProvided   bool `json:"-"`
	PrefDepthProvided    bool `json:"-"`
}

// UnmarshalJSON 在常规解析之外记录四个「隐形列」是否出现在本请求的 JSON 里。
// 空数组/0 是合法的清空意图，不能因为 len==0 被 store 回填；老前端不带这些
// 键时仍要回填保护（见 reconcileInvisibleCols）。alias 类型避免递归；
// FixedPoint 自身的 UnmarshalJSON 仍会正常调用。
func (p *FishPaint) UnmarshalJSON(data []byte) error {
	type plain FishPaint
	var out plain
	if err := json.Unmarshal(data, &out); err != nil {
		return err
	}
	*p = FishPaint(out)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	_, p.FixedPointsProvided = fields["zone_fixed_points"]
	_, p.SharedPointsProvided = fields["zone_shared_points"]
	_, p.DepthBandsProvided = fields["zone_depth_bands"]
	_, p.PrefDepthProvided = fields["zone_pref_depth"]
	return nil
}

// FixedPoint 是一个固定点（热点区的代表落点），同时承载热点几何。
// Active 表示「现在是否生效」——热点开关打开、未休眠且半径有效时为真。
type FixedPoint struct {
	GX     int    `json:"gx"`
	GZ     int    `json:"gz"`
	Active bool   `json:"active"`
	Source string `json:"source,omitempty"`
	// Radius 是热点半径（米，0=未设，按钓法规则现算）。路亚方块用它当该点的半宽。
	Radius float64 `json:"radius,omitempty"`
	// Shape 是该点位自己的形状：lure=路亚方块，round=圆。
	// 空串由 area.go 的几何函数按圆处理；需要路亚方块语义时，调用方必须
	// 按鱼的钓法/食性显式解析为 lure 后再调用，几何函数不依赖鱼种上下文。
	Shape string `json:"shape,omitempty"`
	// X/Z 是点的真实世界坐标（米，带小数）；GX/GZ 是派生值（floor(X/8)）。
	// 不用 omitempty：0 是合法世界坐标，省掉会让读取方拿到 undefined 误回退格中心。
	X float64 `json:"x"`
	Z float64 `json:"z"`
	// XPresent/ZPresent 记录原始 JSON 里是否带非空的 x/z 数值，用于区分
	// 「显式写的 0」与「旧数据缺坐标」。不参与序列化、不落库。
	XPresent bool `json:"-"`
	ZPresent bool `json:"-"`
	// 渔获证据使用记录时的原始落点。X/Z 仍按生产热点的 0.1 米精度归一。
	catchXZ *[2]float64
	// PX/PZ 是算出这个落饵点的玩家站位（世界米），缺省时省略。
	PX float64 `json:"px,omitempty"`
	PZ float64 `json:"pz,omitempty"`
	// Hidden 只在编辑器里隐藏这个热点，不影响服务端判鱼。
	Hidden bool `json:"hidden,omitempty"`
	// Dormant 是热点休眠开关：休眠的热点不参与聚团。
	Dormant bool `json:"dormant,omitempty"`
}

// UnmarshalJSON 通过指针区分合法的零坐标与缺失、null。别名类型避免递归。
func (fp *FixedPoint) UnmarshalJSON(data []byte) error {
	type plain FixedPoint
	var p struct {
		plain
		X *float64 `json:"x"`
		Z *float64 `json:"z"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	*fp = FixedPoint(p.plain)
	if p.X != nil {
		fp.X, fp.XPresent = *p.X, true
	}
	if p.Z != nil {
		fp.Z, fp.ZPresent = *p.Z, true
	}
	return nil
}

// CatchPosition 只返回有明确数值的渔获落点，不把回推的格心当作实测坐标。
func (fp FixedPoint) CatchPosition() (x, z float64, ok bool) {
	if fp.Source != "catch_table" || !fp.XPresent || !fp.ZPresent {
		return 0, 0, false
	}
	if fp.catchXZ != nil {
		return fp.catchXZ[0], fp.catchXZ[1], true
	}
	return fp.X, fp.Z, true
}

// FishBoost 是随鱼群配置导出的单鱼热点倍率。
type FishBoost struct {
	Boost  float64 `json:"boost"`
	Source string  `json:"source,omitempty"`
}

// WaterCell 是生态编辑器手动标出的一个 8m 水域细格。
// Kind: river / sea / pond / dead；Depth 是编辑器米制刻度 0~255（float64，精度到厘米），
// 不是真实水深（真源只有图一毫米网格），也不是 ×100 厘米刻度。
type WaterCell struct {
	GX    int     `json:"gx"`
	GZ    int     `json:"gz"`
	Kind  string  `json:"kind"`
	Depth float64 `json:"depth"`
}

// 细格与护栏常量。前端 paint.js 的 CELL/CELL_ABS_MAX 与本值同源。
const (
	CellM          = 8.0
	FishCellAbsMax = 8192
	// FishWorldAbsMaxM 是 FixedPoint.X/Z 的世界坐标上限（米）。
	// 8192 是格坐标上限（见 FishCellAbsMax），米数必须乘 CellM，不能混用。
	FishWorldAbsMaxM = float64(FishCellAbsMax) * CellM
)

const (
	MaxCells = 20000
	// MaxHotspots 防误粘贴/恶意请求打满单连接库：与格子数上限同族，
	// 只约束一次写入的固定点数量，不影响人工在宿主半径内逐个输入。
	// 999 是审核收紧后的口径（原 2000）：三处引用（handler/service/Validate）同判自动生效。
	MaxHotspots = 999
	// PaintWeightCap 是生态编辑器基础权重输入框与格子权重的统一上限。
	// 取服务器静态原值 100（int），不是生态编辑器测试期临时放大的 199。
	// 仍保留 AbsMaxWeight 作为结构体反序列化的粗安全网，业务写入以本上限为准。
	PaintWeightCap = 100
	AbsMaxWeight   = 5000
)

// Validate 校验鱼群设置结构，并就地归一化空白值与水深缺省值。
func (p *FishPaint) Validate() error {
	p.Loc = strings.TrimSpace(p.Loc)
	p.FishKey = strings.TrimSpace(p.FishKey)
	p.Group = strings.TrimSpace(p.Group)
	if len([]rune(p.Group)) > 32 {
		return fmt.Errorf("分组名不能超过 32 字")
	}
	if p.Loc == "" || p.FishKey == "" {
		return fmt.Errorf("水域和鱼种不能为空")
	}
	switch p.Mode {
	case "global", "area":
	default:
		return fmt.Errorf("分布模式只能是 global 或 area")
	}
	if p.Weight < 1 || p.Weight > AbsMaxWeight {
		return fmt.Errorf("权重需在 1–%d 之间", AbsMaxWeight)
	}
	if len(p.Color) > 32 {
		return fmt.Errorf("颜色值过长")
	}
	// 区域鱼的活动区只由深度带表达；旧涂格与深水模式字段已删除。
	if p.Mode == "area" && len(p.DepthBands) == 0 {
		return fmt.Errorf("区域模式必须配置水深活动带")
	}
	// 固定点校验前先归一：现网库有历史脏点（少数点缺 x/z），归一会把它们回推成
	// 合法世界坐标；不先归一会让「读→存」把历史数据误判为超范围而拒绝保存。
	// NormalizeFixedPoints 幂等，store 两条写路径已在 Validate 前调用，这里重复无副作用。
	p.NormalizeFixedPoints()
	return p.ValidateFixedPoints()
}

// ===== 以下为本 PR 新增的热点/水深计算方法：纯新增，当前无调用方 =====

// NormalizeFixedPoints 补齐旧数据缺失的世界坐标并归一化热点几何（精度/夹取/派生格号等）。
// 只归一、不删点；去重由 DedupFixedPoints 单独负责。
func (p *FishPaint) NormalizeFixedPoints() {
	if len(p.FixedPoints) == 0 {
		return
	}
	out := make([]FixedPoint, len(p.FixedPoints))
	copy(out, p.FixedPoints)
	for i := range out {
		fp := &out[i]
		fp.Source = strings.TrimSpace(fp.Source)
		if fp.Source == "catch_table" && fp.catchXZ == nil && fp.XPresent && fp.ZPresent {
			fp.catchXZ = &[2]float64{fp.X, fp.Z}
		}
		normalizePointGeometry(fp)
	}
	p.FixedPoints = out
}

// normalizePointGeometry 只修改输出副本的几何字段，来源由各自的调用方处理。
func normalizePointGeometry(fp *FixedPoint) {
	// 只在字段确实缺失时逐轴回推，0 是合法坐标不能被搬走。
	if !fp.XPresent && fp.X == 0 {
		fp.X = (float64(fp.GX) + 0.5) * CellM
	}
	if !fp.ZPresent && fp.Z == 0 {
		fp.Z = (float64(fp.GZ) + 0.5) * CellM
	}
	fp.X = roundCoord(fp.X)
	fp.Z = roundCoord(fp.Z)
	// X/Z 是世界米数，上限是格上限 × CellM，不能直接用 FishCellAbsMax 夹取。
	fp.X = math.Max(-FishWorldAbsMaxM, math.Min(FishWorldAbsMaxM, fp.X))
	fp.Z = math.Max(-FishWorldAbsMaxM, math.Min(FishWorldAbsMaxM, fp.Z))
	fp.GX = int(math.Floor(fp.X / CellM))
	fp.GZ = int(math.Floor(fp.Z / CellM))
	if fp.Shape != "lure" && fp.Shape != "round" {
		fp.Shape = ""
	}
	if fp.Radius < 0 {
		fp.Radius = 0
	}
	// 半径上限按地图半宽在 Service 写入链注入（Deps.MapHalfWidthM）；
	// store 读/写侧没有 loc 上下文，只做非负与精度归一，不再硬夹固定米数
	// （大图 ladoga_02 半宽 1500、海图 2695，固定 200 会误夹合法热点）。
	fp.Radius = roundCoord(fp.Radius)
}

// FixedPointGeomKey 是热点的几何/来源键：保存时 Active 会被重算、休眠/隐藏也会变，
// 保留历史重复名额时不能带这些易变状态。
func FixedPointGeomKey(fp FixedPoint) string {
	return fmt.Sprintf("%.1f/%.1f/%.1f/%s/%s",
		roundCoord(fp.X), roundCoord(fp.Z), roundCoord(fp.Radius), fp.Shape, fp.Source)
}

// FixedPointDedupKey 是热点去重键：只认几何/状态完全一样的点，
// 同坐标但半径或形状不同的两个点是两个独立热点。
func FixedPointDedupKey(fp FixedPoint) string {
	return fmt.Sprintf("%s/%.1f/%.1f/%t/%t/%t",
		FixedPointGeomKey(fp), fp.PX, fp.PZ, fp.Active, fp.Hidden, fp.Dormant)
}

// DedupFixedPoints 去掉完全相同的重复点，只保留第一个。
// preserve 可选：为库里已经存在的重复点保留原有名额。当前无调用方。
func (p *FishPaint) DedupFixedPoints(preserve ...map[string]int) {
	if len(p.FixedPoints) == 0 {
		return
	}
	var quota map[string]int
	if len(preserve) > 0 {
		quota = preserve[0]
	}
	seen := map[string]int{}
	out := make([]FixedPoint, 0, len(p.FixedPoints))
	for _, fp := range p.FixedPoints {
		k := FixedPointDedupKey(fp)
		allow := 1
		if n, ok := quota[FixedPointGeomKey(fp)]; ok && n > allow {
			allow = n
		}
		if seen[k] >= allow {
			continue
		}
		seen[k]++
		out = append(out, fp)
	}
	p.FixedPoints = out
}

// persistedFixedPoints 给数据库和整图文件还原渔获原值，不改变编辑器及生产热点几何。
func (p FishPaint) persistedFixedPoints() []FixedPoint {
	points := append([]FixedPoint{}, p.FixedPoints...)
	for i := range points {
		fp := &points[i]
		if x, z, ok := fp.CatchPosition(); ok && roundCoord(x) == roundCoord(fp.X) && roundCoord(z) == roundCoord(fp.Z) {
			fp.X, fp.Z = x, z
		} else if fp.Source == "catch_table" {
			fp.Source = "manual" // 缺轴的历史点在归一后也不能成为新证据
		}
	}
	return points
}

// FixedPointsJSON 供落库使用；空返回 "[]" 以便读侧区分「没存过」与「明确为空」。
func (p FishPaint) FixedPointsJSON() string {
	b, _ := json.Marshal(p.persistedFixedPoints())
	return string(b)
}

// SharedPointsJSON 供落库使用；同科临时热点整体替换，空返回 "[]"。
func (p FishPaint) SharedPointsJSON() string {
	if len(p.SharedPoints) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(p.SharedPoints)
	return string(b)
}

// EffectiveHotspots 返回本鱼实际生效的全部热点几何：自身热点 + 同科临时热点。
// 重复几何只保留一份；半径<=0 或休眠的点不算生效。当前无调用方。
func (p FishPaint) EffectiveHotspots() []FixedPoint {
	all := make([]FixedPoint, 0, len(p.FixedPoints)+len(p.SharedPoints))
	seen := make(map[string]bool, cap(all))
	add := func(fp FixedPoint) {
		if fp.Radius <= 0 || fp.Dormant {
			return
		}
		k := strconv.FormatFloat(roundCoord(fp.X), 'f', 1, 64) + "," +
			strconv.FormatFloat(roundCoord(fp.Z), 'f', 1, 64) + "," +
			strconv.FormatFloat(roundCoord(fp.Radius), 'f', 1, 64) + "," + fp.Shape
		if seen[k] {
			return
		}
		seen[k] = true
		all = append(all, fp)
	}
	for _, fp := range p.FixedPoints {
		add(fp)
	}
	for _, fp := range p.SharedPoints {
		add(fp)
	}
	return all
}

func roundCoord(v float64) float64 { return math.Round(v*10) / 10 }

// NormalizeSharedPoints 归一化同科临时热点：坐标/半径精度与自身热点一致，
// Source 统一标记为 group_shared。只归一、不删点。
func (p *FishPaint) NormalizeSharedPoints() {
	if len(p.SharedPoints) == 0 {
		p.SharedPoints = nil
		return
	}
	out := make([]FixedPoint, len(p.SharedPoints))
	copy(out, p.SharedPoints)
	for i := range out {
		fp := &out[i]
		normalizePointGeometry(fp)
		fp.Source = "group_shared"
	}
	p.SharedPoints = out
}

// DedupSharedPoints 同科临时热点写入前去重：完全相同的点只留一条，半径<=0 的点剔除。
// preserve 与 DedupFixedPoints 同口径。当前无调用方。
func (p *FishPaint) DedupSharedPoints(preserve ...map[string]int) {
	if len(p.SharedPoints) == 0 {
		return
	}
	var quota map[string]int
	if len(preserve) > 0 {
		quota = preserve[0]
	}
	out := make([]FixedPoint, 0, len(p.SharedPoints))
	seen := map[string]int{}
	for _, fp := range p.SharedPoints {
		if fp.Radius <= 0 {
			continue
		}
		k := FixedPointDedupKey(fp)
		allow := 1
		if n, ok := quota[FixedPointGeomKey(fp)]; ok && n > allow {
			allow = n
		}
		if seen[k] >= allow {
			continue
		}
		seen[k]++
		out = append(out, fp)
	}
	p.SharedPoints = out
}

// ValidateFixedPoints 校验固定点数量与坐标范围：X/Z 是权威世界坐标（米），GX/GZ 是派生格号。
// 只查派生物会把 X=1e9 这类脏数据放过，因此两者都要查。
func (p FishPaint) ValidateFixedPoints() error {
	if len(p.FixedPoints) > MaxHotspots {
		return fmt.Errorf("固定点数超过上限 %d", MaxHotspots)
	}
	for _, fp := range p.FixedPoints {
		if fp.X < -FishWorldAbsMaxM || fp.X > FishWorldAbsMaxM ||
			fp.Z < -FishWorldAbsMaxM || fp.Z > FishWorldAbsMaxM {
			return fmt.Errorf("固定点世界坐标超出合理范围（±%.0f 米）", FishWorldAbsMaxM)
		}
		if fp.GX < -FishCellAbsMax || fp.GX > FishCellAbsMax || fp.GZ < -FishCellAbsMax || fp.GZ > FishCellAbsMax {
			return fmt.Errorf("固定点格坐标超出合理范围（±%d）", FishCellAbsMax)
		}
	}
	return nil
}

// NormalizeDepthBands 去掉非法/反向区间，按 min 排序并合并重叠段；数值四舍五入到厘米。
func (p *FishPaint) NormalizeDepthBands() {
	if len(p.DepthBands) == 0 {
		p.DepthBands = nil
		return
	}
	type span struct{ lo, hi float64 }
	spans := make([]span, 0, len(p.DepthBands))
	for _, b := range p.DepthBands {
		lo, hi := b[0], b[1]
		if lo > hi {
			lo, hi = hi, lo
		}
		if hi <= 0 || lo > 500 {
			continue
		}
		if lo < 0 {
			lo = 0
		}
		if hi > 500 {
			hi = 500
		}
		lo, hi = roundDepth(lo), roundDepth(hi)
		if hi-lo < 0.01 {
			continue
		}
		spans = append(spans, span{lo, hi})
	}
	if len(spans) == 0 {
		p.DepthBands = nil
		return
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].lo < spans[j].lo })
	out := make([][2]float64, 0, len(spans))
	for _, s := range spans {
		if n := len(out); n > 0 && s.lo <= out[n-1][1]+0.005 {
			if s.hi > out[n-1][1] {
				out[n-1][1] = s.hi
			}
			continue
		}
		out = append(out, [2]float64{s.lo, s.hi})
	}
	p.DepthBands = out
}

// roundDepth 把米数四舍五入到厘米。
func roundDepth(v float64) float64 {
	return math.Round(v*100) / 100
}

// DepthBandsJSON 供落库使用；空返回 "[]"。
func (p FishPaint) DepthBandsJSON() string {
	if len(p.DepthBands) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(p.DepthBands)
	return string(b)
}

// NormalizePrefDepth 把最爱水深夹到 0~500 米并四舍五入到厘米；0 = 未设置。
func (p *FishPaint) NormalizePrefDepth() {
	if p.PrefDepth < 0 {
		p.PrefDepth = 0
	}
	if p.PrefDepth > 500 {
		p.PrefDepth = 500
	}
	p.PrefDepth = roundDepth(p.PrefDepth)
}

// InDepthBand 判断某个水深（米，浮点）是否在这条鱼的活动带内；无带 = 不限制。
// 深度带边界是厘米精度的浮点（如 0.05~5.0），必须直接按浮点比较，
// 不能取整——否则 bream/c_barbel 这类浅水带鱼在浅水处会被误判为带外。
// 反向区间交换两端后比较，避免历史脏数据整段失效；与判鱼 WeightAt 同口径。
func (p FishPaint) InDepthBand(depthM float64) bool {
	if len(p.DepthBands) == 0 {
		return true
	}
	for _, b := range p.DepthBands {
		lo, hi := b[0], b[1]
		if lo > hi {
			lo, hi = hi, lo
		}
		if depthM >= lo && depthM <= hi {
			return true
		}
	}
	return false
}
