package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	baitfirst "rf4server/internal/ecology/baitfirst"
)

const (
	autoFishActiveBoostPrefix = "fish_config_all"
	autoFishActiveBoostSource = "fish_config_all_20261202_tier6_8_15"
)

// FishActiveBoost 是一条 (水域,鱼种) 的活跃倍率配置：按权重稀有度分档，
// 基础值 6/8/15 再除该鱼昼夜曲线四项和，结果作为固定值落库。作为判鱼/生成活跃区
// 的持久真源，与 3 天重掷的 temp_weight 快照解耦。
type FishActiveBoost struct {
	Loc            string
	FishKey        string
	Boost          float64
	BoostBase      float64
	RarityClass    int64
	RarityOverride int64 // 0=按权重自动分档；1/2/4=编辑器手动指定的稀有度（只改标记不改权重）
}

// FishActiveBoostsFor 读取某水域全部鱼种的活跃倍率；找不到时由调用方回退全局 boost。
func (d *DB) FishActiveBoostsFor(ctx context.Context, loc string) (map[string]FishActiveBoost, error) {
	rows, err := d.SQL.QueryContext(ctx,
		`SELECT loc,fish_key,boost,COALESCE(boost_base,0),rarity_class,COALESCE(rarity_override,0)
		   FROM fish_active_boost WHERE loc=?`, loc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]FishActiveBoost)
	for rows.Next() {
		var b FishActiveBoost
		if err := rows.Scan(&b.Loc, &b.FishKey, &b.Boost, &b.BoostBase, &b.RarityClass, &b.RarityOverride); err != nil {
			return nil, err
		}
		if b.RarityOverride == 1 || b.RarityOverride == 2 || b.RarityOverride == 4 {
			b.RarityClass = b.RarityOverride
		}
		out[b.FishKey] = b
	}
	return out, rows.Err()
}

// FishActiveBoostInfoFor 读取单条倍率的来源分档，供生态编辑器区分「默认分档」与
// 「手动改过」：没有热点区时默认显示倍率 1，但手改过的值要照常显示、照常计算。
func (d *DB) FishActiveBoostInfoFor(ctx context.Context, loc, fishKey string) (boost float64, rarityClass int64, source string, found bool) {
	var override int64
	err := d.SQL.QueryRowContext(ctx,
		`SELECT boost,rarity_class,source,COALESCE(rarity_override,0) FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).
		Scan(&boost, &rarityClass, &source, &override)
	if err == nil {
		if override == 1 || override == 2 || override == 4 {
			// 手动档位优先：只改稀有度标记不改权重，展示标签跟随手动档。
			rarityClass = override
		} else if strings.HasPrefix(source, "fish_config_all") {
			if weight, ok := d.fishWeightForBoost(ctx, loc, fishKey); ok {
				boost, rarityClass = d.defaultFishActiveBoost(ctx, loc, fishKey, weight)
			}
		}
		return boost, rarityClass, source, true
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, "", false
	}
	weight, ok := d.fishWeightForBoost(ctx, loc, fishKey)
	if !ok {
		return 0, 0, "", false
	}
	boost, rarityClass = d.defaultFishActiveBoost(ctx, loc, fishKey, weight)
	return boost, rarityClass, autoFishActiveBoostSource, true
}

// SetFishActiveBoost 写入/更新单条 (水域,鱼种) 的活跃倍率，供后台生态编辑器逐鱼编辑。
func (d *DB) SetFishActiveBoost(ctx context.Context, loc, fishKey string, boost float64, rarityClass int64, source string) error {
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		 VALUES(?,?,?,?,?,strftime('%s','now'))
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   boost=excluded.boost, rarity_class=excluded.rarity_class,
		   source=excluded.source, updated_ts=excluded.updated_ts`,
		loc, fishKey, boost, rarityClass, source)
	return err
}

// FishActiveBoostFor 读取单条 (水域,鱼种) 的聚团强度；不存在时 found=false。
func (d *DB) FishActiveBoostFor(ctx context.Context, loc, fishKey string) (float64, bool) {
	boost, _, _, found := d.FishActiveBoostInfoFor(ctx, loc, fishKey)
	return boost, found
}

// UpdateFishActiveBoostValue 只改倍率值，保留已有 rarity_class 分档标签。
// 生态化热点区里倍率是聚团强度，后台生态编辑器逐鱼手改时调用：既有行保留分档，
// 缺失行按默认分档 4 落库。避免手改倍率把稀有度分档冲成错误值。
func (d *DB) UpdateFishActiveBoostValue(ctx context.Context, loc, fishKey string, boost float64, source string) error {
	rarityClass := int64(4)
	if _, rarity, _, found := d.FishActiveBoostInfoFor(ctx, loc, fishKey); found {
		rarityClass = rarity
	}
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		 VALUES(?,?,?,?,?,strftime('%s','now'))
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   boost=excluded.boost,
		   rarity_class=CASE
		       WHEN fish_active_boost.source LIKE 'fish_config_all%' THEN excluded.rarity_class
		       ELSE fish_active_boost.rarity_class
		   END,
		   source=excluded.source, updated_ts=excluded.updated_ts`,
		loc, fishKey, boost, rarityClass, source)
	return err
}

func (d *DB) fishWeightForBoost(ctx context.Context, loc, fishKey string) (float64, bool) {
	var weight float64
	err := d.SQL.QueryRowContext(ctx,
		`SELECT CAST(weight AS REAL) FROM fish_paint WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&weight)
	if errors.Is(err, sql.ErrNoRows) {
		err = d.SQL.QueryRowContext(ctx,
			`SELECT weight FROM brush_weight_preset WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&weight)
	}
	return weight, err == nil && weight > 0
}

// fishDielCurveForBoost 按鱼种读昼夜曲线；查不到返回空串，由 DielCurveSum 回落到四项和 4。
func (d *DB) fishDielCurveForBoost(ctx context.Context, fishKey string) string {
	var raw string
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(diel_curve,'') FROM fish_ecology WHERE fish_key=?`, fishKey).Scan(&raw); err != nil {
		return ""
	}
	return raw
}

// defaultFishActiveBoost 在非事务连接上算一条自动倍率，供只读展示路径使用。
// 注意：本函数不读 rarity_override，档位只按权重自动分；调用方 FishActiveBoostInfoFor
// 在进入本函数前已判过 override（非 0 时直接采用手动档），所以此处无需再读。
// 与事务内的 defaultBoostTx 不是同一实现，两者差异见 defaultBoostTx 的注释。
func (d *DB) defaultFishActiveBoost(ctx context.Context, loc, fishKey string, weight float64) (boost float64, rarityClass int64) {
	rarityClass = baitfirst.RarityClassForWeight(weight)
	base := d.fishBoostBaseFor(ctx, loc, fishKey, rarityClass)
	boost = baitfirst.DefaultHotspotBoost(base, baitfirst.DielCurveSum(d.fishDielCurveForBoost(ctx, fishKey)))
	return boost, rarityClass
}

// defaultBoostTx 在事务内算一条自动倍率，全部查询走同一个 tx，
// 避免单连接库（MaxOpenConns(1)）上 d.SQL 与公司事务抢唯一连接造成死锁。
// 与普通连接上的 defaultFishActiveBoost 有两处已知差异，不是同一实现，勿当等价函数：
//  1. 本函数额外读 rarity_override 并让手动档优先（保存重算必须尊重手改档位），
//     defaultFishActiveBoost 只读权重自动档（其调用方在外层判 override）。
//  2. 本函数自己在 tx 内解析 tunable fish_hotspot_boost_base 与逐鱼 boost_base，
//     defaultFishActiveBoost 走 fishBoostBaseFor 普通连接读取；两者取值口径相同。
//
// 公共部分：档位基础值 6/8/15 ÷ 昼夜四项和，两位小数收敛。
func (d *DB) defaultBoostTx(ctx context.Context, tx *sql.Tx, loc, fishKey string, weight float64) (boost float64, rarityClass int64) {
	rarityClass = baitfirst.RarityClassForWeight(weight)
	var override int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(rarity_override,0) FROM fish_active_boost WHERE loc=? AND fish_key=?`,
		loc, fishKey).Scan(&override); err == nil && (override == 1 || override == 2 || override == 4) {
		rarityClass = override
	}
	var base float64
	var manual int64
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(boost_base,0),COALESCE(boost_base_manual,0) FROM fish_active_boost WHERE loc=? AND fish_key=?`,
		loc, fishKey).Scan(&base, &manual); err != nil || manual != 1 || base <= 0 || math.IsNaN(base) || math.IsInf(base, 0) {
		// 逐鱼没显式设过：普通档取 tunable，6/8 两档固定。
		v := float64(baitfirst.DefaultBoostBase)
		var raw string
		if err := tx.QueryRowContext(ctx,
			`SELECT value FROM tunables WHERE key='fish_hotspot_boost_base'`).Scan(&raw); err == nil {
			if parsed, e := strconv.ParseFloat(strings.TrimSpace(raw), 64); e == nil &&
				parsed > 0 && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
				v = parsed
			}
		}
		base = baitfirst.BoostBaseForRarity(rarityClass, v)
	}
	var curve string
	_ = tx.QueryRowContext(ctx,
		`SELECT COALESCE(diel_curve,'') FROM fish_ecology WHERE fish_key=?`, fishKey).Scan(&curve)
	return baitfirst.DefaultHotspotBoost(base, baitfirst.DielCurveSum(curve)), rarityClass
}

// refreshAutoFishActiveBoostTx 按当前鱼群设置权重和昼夜曲线刷新一条自动倍率。
// 后台手改过的行 source 不是 fish_config_all*，必须保持原值。
func (d *DB) refreshAutoFishActiveBoostTx(ctx context.Context, tx *sql.Tx, loc, fishKey string, weight float64) error {
	// 与启动时全量重算、逐鱼重算同一口径：普通档基础值取 tunable/逐鱼 boost_base，
	// 不能写死缺省基础值，否则保存一条鱼会把 administrator 设过的
	// 逐鱼基础值打回 15。全部查询走 tx，避免单连接库上跨连接死锁。
	boost, rarityClass := d.defaultBoostTx(ctx, tx, loc, fishKey, weight)
	_, err := tx.ExecContext(ctx, `
		INSERT INTO fish_active_boost(loc,fish_key,boost,rarity_class,source,updated_ts)
		VALUES(?,?,?,?,?,strftime('%s','now'))
		ON CONFLICT(loc,fish_key) DO UPDATE SET
			boost=excluded.boost,
			rarity_class=excluded.rarity_class,
			source=excluded.source,
			updated_ts=excluded.updated_ts
		WHERE fish_active_boost.source LIKE ?`,
		loc, fishKey, boost, rarityClass, autoFishActiveBoostSource, autoFishActiveBoostPrefix+"%")
	return err
}

// RecomputeAutoFishActiveBoosts 在生态档案初始化或升级后重算系统自动倍率。
// 新库迁移发生在 fish_ecology 种子之前，因此启动阶段必须再执行一次。
// 执行 assets 下的启动重算脚本（非迁移）而不是已应用的 00105：脚本按当前口径直接
// 相加昼夜四项，基础值优先逐鱼 boost_base/tunable，并跳过手设基础值与手动稀有度的行。
func (d *DB) RecomputeAutoFishActiveBoosts(ctx context.Context) error {
	_, err := d.SQL.ExecContext(ctx, recomputeFishActiveBoostSQL)
	return err
}

// isDefaultBoostSource 判断是否为系统自动倍率行（默认前缀 fish_config_all）。
func isDefaultBoostSource(source string) bool {
	return strings.HasPrefix(source, autoFishActiveBoostPrefix)
}

// boostBase 读「普通鱼」可调基础值 tunable，非法/缺值回落到 15；不影响 6/8 两档。
func (d *DB) boostBase(ctx context.Context) float64 {
	v := d.tunableFloat(ctx, "fish_hotspot_boost_base", baitfirst.DefaultBoostBase)
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return baitfirst.DefaultBoostBase
	}
	return v
}

// effectiveBoostRarity 手动档位优先，否则按权重自动分档；只用于该鱼自己的倍率。
func (d *DB) effectiveBoostRarity(ctx context.Context, loc, fishKey string) int64 {
	if ov := d.FishRarityOverrideFor(ctx, loc, fishKey); ov == 1 || ov == 2 || ov == 4 {
		return ov
	}
	if w, ok := d.fishWeightForBoost(ctx, loc, fishKey); ok {
		return baitfirst.RarityClassForWeight(w)
	}
	return 4
}

// fishBoostBaseFor 只有该鱼显式设过基础值（boost_base_manual=1）才用落库值，
// 否则按当前档位默认值算：权重/档位变动时默认基础值会跟随，手设值则保留。
func (d *DB) fishBoostBaseFor(ctx context.Context, loc, fishKey string, rarity int64) float64 {
	var base float64
	var manual int64
	err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(boost_base,0),COALESCE(boost_base_manual,0) FROM fish_active_boost WHERE loc=? AND fish_key=?`,
		loc, fishKey).Scan(&base, &manual)
	if err == nil && manual == 1 && base > 0 && !math.IsNaN(base) && !math.IsInf(base, 0) {
		return base
	}
	return baitfirst.BoostBaseForRarity(rarity, d.boostBase(ctx))
}

// FishBoostBaseFor 读取该鱼当前的倍率基础值（逐鱼真源，未设过则按档位默认）。
func (d *DB) FishBoostBaseFor(ctx context.Context, loc, fishKey string) float64 {
	return d.fishBoostBaseFor(ctx, loc, fishKey, d.effectiveBoostRarity(ctx, loc, fishKey))
}

// PreviewFishBoost 只读预览「按候选 base/rarity 写入后」该鱼的最终倍率，不落库。
// 供服务层倍率写入口做冷格下限校验：先预览目标倍率，再与封顶/当前值比较。
// 口径必须与 SetFishBoostBase / SetFishActiveBoostRarity 的真实写入完全一致，
// 否则 preview 判过、store 落库用另一套 base 会让校验失真。
//
// 参数语义：
//   - baseOverride > 0：模拟 SetFishBoostBase(baseOverride)，档位取当前 effectiveBoostRarity；
//     <= 0：基础值走库内现状（逐鱼显式值优先，否则按档位默认）。
//   - rarityOverride 为 1/2/4：模拟 SetFishActiveBoostRarity 手动档（base 取库内显式值，
//     没设过则跟新档位默认）；为 0：模拟取消覆盖、回权重自动档；为 -1：不改档位。
func (d *DB) PreviewFishBoost(ctx context.Context, loc, fishKey string, baseOverride float64, rarityOverride int64) float64 {
	rarity := d.effectiveBoostRarity(ctx, loc, fishKey)
	if rarityOverride == 0 || rarityOverride == 1 || rarityOverride == 2 || rarityOverride == 4 {
		rarity = rarityOverride
		if rarityOverride == 0 {
			if w, ok := d.fishWeightForBoost(ctx, loc, fishKey); ok {
				rarity = baitfirst.RarityClassForWeight(w)
			} else {
				rarity = 4
			}
		}
	}
	base := d.fishBoostBaseFor(ctx, loc, fishKey, rarity)
	if baseOverride > 0 && !math.IsNaN(baseOverride) && !math.IsInf(baseOverride, 0) {
		base = baseOverride
	}
	return baitfirst.DefaultHotspotBoost(base, baitfirst.DielCurveSum(d.fishDielCurveForBoost(ctx, fishKey)))
}

// SetFishBoostBase 只改一条鱼的基础值并按该鱼昼夜曲线重算它的倍率。
// 不写 tunable、不刷其它鱼，罕见/极其罕见档同样可改。
// actor 为接口一致性保留：fish_active_boost 表没有操作人列，当前不记录调用者。
func (d *DB) SetFishBoostBase(ctx context.Context, loc, fishKey string, base float64, actor string) error {
	if base <= 0 || math.IsNaN(base) || math.IsInf(base, 0) {
		return fmt.Errorf("倍率基础值需为大于 0 的有限数值")
	}
	rarity := d.effectiveBoostRarity(ctx, loc, fishKey)
	boost := baitfirst.DefaultHotspotBoost(base, baitfirst.DielCurveSum(d.fishDielCurveForBoost(ctx, fishKey)))
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_active_boost(loc,fish_key,boost,boost_base,boost_base_manual,rarity_class,source,updated_ts)
		 VALUES(?,?,?,?,1,?,?,strftime('%s','now'))
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   boost=excluded.boost, boost_base=excluded.boost_base,
		   boost_base_manual=1, rarity_class=excluded.rarity_class,
		   source=excluded.source, updated_ts=excluded.updated_ts`,
		loc, fishKey, boost, base, rarity, autoFishActiveBoostSource)
	_ = actor
	return err
}

// RecomputeFishBoost 按当前权重档位与昼夜曲线重算一条鱼的实际倍率并物化写库，
// 供权重/档位/昼夜因子/可调基础值变化时使用。手改行不覆盖。
func (d *DB) RecomputeFishBoost(ctx context.Context, loc, fishKey string) error {
	weight, ok := d.fishWeightForBoost(ctx, loc, fishKey)
	if !ok {
		return nil
	}
	var source string
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(source,'') FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&source); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if source != "" && !isDefaultBoostSource(source) {
		return nil // 手改值优先，不被重算覆盖
	}
	rarity := d.FishRarityOverrideFor(ctx, loc, fishKey)
	if rarity != 1 && rarity != 2 && rarity != 4 {
		rarity = baitfirst.RarityClassForWeight(weight)
	}
	base := d.fishBoostBaseFor(ctx, loc, fishKey, rarity)
	boost := baitfirst.DefaultHotspotBoost(base, baitfirst.DielCurveSum(d.fishDielCurveForBoost(ctx, fishKey)))
	return d.SetFishActiveBoost(ctx, loc, fishKey, boost, rarity, autoFishActiveBoostSource)
}

// FishRarityOverrideFor 读手动档位覆盖；0 表示按权重自动分档。
func (d *DB) FishRarityOverrideFor(ctx context.Context, loc, fishKey string) int64 {
	var v int64
	if err := d.SQL.QueryRowContext(ctx,
		`SELECT COALESCE(rarity_override,0) FROM fish_active_boost WHERE loc=? AND fish_key=?`, loc, fishKey).Scan(&v); err != nil {
		return 0
	}
	return v
}

// SetFishActiveBoostRarity 手动指定稀有度标记（1/2/4）或取消覆盖（0），
// 只改标记不改权重；改完按手动档位重算该鱼倍率。base 用该鱼自己的显式基础值，
// 没设过就跟新档位的默认值走。actor 仅为接口一致性保留，本表不记录操作人。
func (d *DB) SetFishActiveBoostRarity(ctx context.Context, loc, fishKey string, rarity int64, actor string) error {
	if rarity != 0 && rarity != 1 && rarity != 2 && rarity != 4 {
		return fmt.Errorf("稀有度只能是 1/2/4 或 0")
	}
	effective := rarity
	if effective == 0 {
		if w, ok := d.fishWeightForBoost(ctx, loc, fishKey); ok {
			effective = baitfirst.RarityClassForWeight(w)
		} else {
			effective = 4
		}
	}
	base := d.fishBoostBaseFor(ctx, loc, fishKey, effective)
	boost := baitfirst.DefaultHotspotBoost(base, baitfirst.DielCurveSum(d.fishDielCurveForBoost(ctx, fishKey)))
	source := autoFishActiveBoostSource
	if rarity > 0 {
		source = "fish_config_all_rarity_override"
	}
	_, err := d.SQL.ExecContext(ctx,
		`INSERT INTO fish_active_boost(loc,fish_key,boost,boost_base,rarity_class,rarity_override,source,updated_ts)
		 VALUES(?,?,?,?,?,?,?,strftime('%s','now'))
		 ON CONFLICT(loc,fish_key) DO UPDATE SET
		   boost=excluded.boost, rarity_class=excluded.rarity_class,
		   boost_base=CASE WHEN fish_active_boost.boost_base_manual=1
		                   THEN fish_active_boost.boost_base ELSE excluded.boost_base END,
		   rarity_override=excluded.rarity_override, source=excluded.source,
		   updated_ts=excluded.updated_ts`,
		loc, fishKey, boost, base, effective, rarity, source)
	_ = actor
	return err
}
