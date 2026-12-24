import { fishLabel, itemLabel, matchesFish, t, tr } from '../app/i18n.js';
// 生态编辑器：在纸地图上维护每条鱼的权重、水深活动带、热点落饵点与水域。
// 基础权重上限 100（服务器静态原值，输入框直接填数）；热点倍率 = 基础权重 × 生效倍率，只读展示，
// 已有热点时按「热点外折算后不低于 1」动态封顶。
// 坐标换算与 zones.js 同源：图像像素 = (世界-原点)*scale+offset，Z 轴翻转。
import { h, api, post, toast, errText, btn, svg, callout, badge, segmented, tabs, dialog, webURL, getToken } from '../app/core.js';

// 会话过期时 core.api 默认会清 token 并强制关闭侧页（leaveSidePages(true)），
// 编辑器带未保存草稿不能走那条路：所有只读请求改用 apiRead，带 preserveSession
// 让 core 只抛 401、不清 token；统一在这里触发编辑器自己的过期横幅 + 重新登录入口。
// 401 回调由 render 注入（横幅/DOM 都在那一层），避免模块顶层持有失效闭包。
let session401Handler = null;
const apiRead = async (path, opt) => {
  try {
    return await api(path, { ...(opt || {}), preserveSession: true });
  } catch (e) {
    if (e && e.status === 401 && session401Handler) session401Handler();
    throw e;
  }
};

// 离开守卫/页面清理的注册方式在两版 core 不同：
//   - 官方 v0.1.12：由 render() 的 scope 提供 scope.setLeaveGuard / scope.setPageCleanup（不是顶层导出）；
//   - 1.11 分支：core.js 顶层导出 setLeaveGuard / setPageCleanup。
// 静态 import 顶层名字会在 v0.1.12 触发 "does not provide an export named" 使整个模块加载失败，
// 所以这里改为动态解析：优先用调用方传入的 scope，缺省时再动态探测顶层导出（兼容 1.11）。
let _coreHooks = null;
async function coreHooks(scope) {
  if (scope && (scope.setLeaveGuard || scope.setPageCleanup)) {
    return {
      setLeaveGuard: scope.setLeaveGuard || (() => {}),
      setPageCleanup: scope.setPageCleanup || (() => {}),
    };
  }
  if (!_coreHooks) {
    const core = await import('../app/core.js');
    _coreHooks = {
      setLeaveGuard: core.setLeaveGuard || (() => {}),
      setPageCleanup: core.setPageCleanup || (() => {}),
    };
  }
  return _coreHooks;
}

const CELL = 8;             // 8 米细格
// 格坐标绝对护栏（±8192 格 = ±65536 米），与后端 store.FishCellAbsMax 一致。
// 纸地图原点可为负（如 Kirzah River -500,-500），大图跨度可达 3000 米，
// 地图边界按地图实际尺寸算，不拿固定格数当边界。
const CELL_ABS_MAX = 8192;
const SIZE = 2048;
const PALETTE = ['#ff6b6b', '#ff9f43', '#ffd93d', '#6bcB77', '#4d96ff', '#9b59b6', '#00d2d3', '#f368e0', '#a3e635', '#fd7e14', '#20c997', '#e83e8c'];
const PALETTE_LABEL = [t('admin.ecology.text_000'), t('admin.ecology.text_001'), t('admin.ecology.text_002'), t('admin.ecology.text_003'), t('admin.ecology.text_004'), t('admin.ecology.text_005'), t('admin.ecology.text_006'), t('admin.ecology.text_007'), t('admin.ecology.text_008'), t('admin.ecology.text_009'), t('admin.ecology.text_010'), t('admin.ecology.text_011')];
// 模式名仅 global/area：深水模式及其阈值字段已随 PR-4 旧模型删除
// （Validate 只接受 global/area，00116 迁移把旧深水行归一为 global）。
const MODE_NAME = { global: t('admin.ecology.text_012'), area: t('admin.ecology.text_014') };
// 水域渲染：蓝的深浅 = 编辑器米制刻度（1–255，float64 精度到厘米），不按 kind 分色。
// 这是编辑器刻度、不是真实水深（真源只有图一毫米网格）；归一分母固定用常量，禁止写死 /255。
const WATER_DEPTH_MAX = 255;
// 水域页固定半透明，保留地图底图可见；鱼群页作为叠加层再压低一档。
// alpha 与深度无关：深度只决定蓝的深浅，避免透明度和颜色两套刻度互相干扰。
const WATER_ALPHA = 0.58;
const WATER_OVERLAY_ALPHA = 0.4;
function waterColor(depth) {          // 浅蓝 → 深蓝，返回 rgb(...)
  const t2 = Math.max(0, Math.min(1, (Number(depth) || 0) / WATER_DEPTH_MAX));
  const lo = [186, 226, 249], hi = [18, 92, 168];
  return 'rgb(' + Math.round(lo[0] + (hi[0] - lo[0]) * t2) + ',' + Math.round(lo[1] + (hi[1] - lo[1]) * t2) + ',' + Math.round(lo[2] + (hi[2] - lo[2]) * t2) + ')';
}
const SVG = {
  pan: '<path d="M18 11V6a2 2 0 0 0-4 0v5M14 10V4a2 2 0 0 0-4 0v6M10 10.5V6a2 2 0 0 0-4 0v8"/>',
  hotspot: '<path d="M12 2s6 7 6 11a6 6 0 0 1-12 0c0-4 6-11 6-11z"/><path d="M12 8v8M8 12h8"/>',
  pin: '<path d="M12 21s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12z"/><circle cx="12" cy="9" r="2.5"/>',
  plus: '<path d="M12 5v14M5 12h14"/>',
  minus: '<path d="M5 12h14"/>',
  fit: '<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>',
  trash: '<path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/>',
  eye: '<path d="M1 12s4-7 11-7 11 7 11 7-4 7-11 7S1 12 1 12z"/><circle cx="12" cy="12" r="3"/>',
  inspect: '<circle cx="10.5" cy="10.5" r="6.5"/><path d="M15.5 15.5 21 21M10.5 7.5v6M7.5 10.5h6"/>',
  // 查询/点击工具（工具名 select）：toolBtn('select') 用 SVG['select'] 取图标，键名必须与工具名一致，
  // 键名必须在 SVG 表里存在，否则 svg(undefined) 会画出空按钮。
  // 实心箭头：svg() 统一 fill=none，这里显式 fill，保证小尺寸下清晰可见。
  select: '<path d="M4.5 2.5 4.5 19.5 9.1 15.1 12.4 21.6 15.4 20.2 12.1 13.9 18.5 13.9Z" fill="currentColor" stroke="currentColor" stroke-width="1.6"/>',
  cursor: '<path d="M4.5 2.5 4.5 19.5 9.1 15.1 12.4 21.6 15.4 20.2 12.1 13.9 18.5 13.9Z" fill="currentColor" stroke="currentColor" stroke-width="1.6"/>',
  close: '<path d="M6 6l12 12M18 6 6 18"/>',
  water: '<path d="M12 2s6 7 6 11a6 6 0 0 1-12 0c0-4 6-11 6-11z"/>',
  // 活动区＝一条描边的鱼；热点区＝两条重叠的描边的鱼。与工具栏其它图标同尺寸。
  fishSingle: '<path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M17.4 10.9v.02"/><path d="M6.6 12 3 9v6l3.6-3Z"/>',
  fishDouble: '<g transform="translate(-2.2,2.2)"><path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M6.6 12 3 9v6l3.6-3Z"/></g><g transform="translate(2,-2.2)"><path d="M6.6 12c1.2-3.3 4.3-5.5 7.5-5.5 3.4 0 5.9 2.4 6.9 5.5-1 3.1-3.5 5.5-6.9 5.5-3.2 0-6.3-2.2-7.5-5.5Z"/><path d="M6.6 12 3 9v6l3.6-3Z"/></g>',
  bait: '<path d="M12 3c3 4 5.5 7.4 5.5 10a5.5 5.5 0 0 1-11 0C6.5 10.4 9 7 12 3Z"/><path d="M10 14.3c.6.9 1.7 1.3 2.7 1.1"/>',
};

// 稳定配色：鱼 key 哈希到调色板，保证每种鱼颜色始终一致
function autoColor(key) {
  let hash = 0;
  for (let i = 0; i < key.length; i++) hash = (hash * 31 + key.charCodeAt(i)) >>> 0;
  return PALETTE[hash % PALETTE.length];
}
// 颜色解析结果缓存：水域上万格时每格都要用，重复 parseInt 是纯浪费。
const hexRgbCache = new Map();
const hexToRgb = (hex) => {
  const key = hex || '#888';
  const hit = hexRgbCache.get(key);
  if (hit) return hit;
  const n = parseInt(key.slice(1), 16);
  const v = [(n >> 16) & 255, (n >> 8) & 255, n & 255];
  hexRgbCache.set(key, v);
  return v;
};
// 基础权重上限 100（服务器静态原值）；热点倍率按「热点外权重 ≥1」动态封顶，预设只决定新配置初值。
const W_MAX = 100;
const clampW = (w) => Math.max(1, Math.min(W_MAX, Math.round(Number(w) || 1)));
// 热点倍率 = 该鱼稀有度档位基础值 ÷ 该鱼昼夜四项系数和。
// 极其罕见(权重<=5) 固定 6、罕见(权重<=12) 固定 8、普通(权重>12) 默认 15
// （tunable fish_hotspot_boost_base 可调，只影响普通鱼）；逐鱼倍率由后端算好只读展示。
const BOOST_BASE_DEFAULT = 15;
const RARITY_BASE_1 = 6;
const RARITY_BASE_2 = 8;
const rarityClassOf = (w) => { const v = clampW(w); return v <= 5 ? 1 : v <= 12 ? 2 : 4; };
// 选中鱼自己的倍率基础值：手动档位覆盖优先，其次按权重自动分档。
// 点到哪条鱼就显示哪条鱼自己的基础值（6/8/15）。
// 这三个函数在模块顶层，不能引用 paintEditor 闭包里的 S；倍率真源与可调基础值
// 必须由调用方显式传入。曾经直接读 S 导致 ReferenceError，渲染链中途抛断，
// 表现为热点点位与深度活动带全部不画（看起来像「数据丢了」）。
const rarityOverrideOf = (boosts, key) => Math.max(0, Number((((boosts || {})[key]) || {}).rarity_override) || 0);
const effectiveRarityOf = (boosts, key, w) => {
  const ov = rarityOverrideOf(boosts, key);
  return ov > 0 ? ov : rarityClassOf(w);
};
const boostBaseOf = (boosts, boostBase, w, key) => {
  const r = effectiveRarityOf(boosts, key, w);
  return r === 1 ? RARITY_BASE_1 : r === 2 ? RARITY_BASE_2 : boostBase;
};
const RARITY_RANGE = { 1: '1–5', 2: '6–12', 4: '13–100' };
const RARITY_LABEL_KEY = { 1: 'admin.ecology.text_343', 2: 'admin.ecology.text_344', 4: 'admin.ecology.text_345' };
// fish_active_boost.source 的默认导入前缀；无热点区时对默认行显示倍率 1，
// 后台手改过（source 不是默认前缀）的值照常显示、照常参与热点权重计算。
const AUTO_BOOST_SOURCE = 'fish_config_all';
// alpha 从 21 起，到上限时 150；不同地图上限不同但视觉刻度一致。
const alphaOf = (w) => Math.round(21 + (clampW(w) - 1) / Math.max(1, W_MAX - 1) * 129);
const r2n = (v) => Math.round((Number(v) || 0) * 100) / 100;
// 与后端 baitfirst.ClusterMaxBoost 同一口径：保证非热点区折算后权重 >=1 的最大倍率。
// needCold 先向上取两位，倍率再向下取两位，避免浮点误差把非热点区压到 1 以下。
function hotspotCap(total, hotSum, minCold) {
  if (!(total > 0) || !(hotSum > 0) || !(hotSum < total) || !(minCold > 0)) return Infinity;
  const needCold = Math.ceil((1 / minCold) * 100) / 100;
  const cap = Math.floor(((total - needCold * (total - hotSum)) / hotSum) * 100 + 1e-6) / 100;
  return Math.max(1, cap);
}

export async function paintEditor({ area, roster, mode = 'fish', view, scope }) {
  // 先拦未登录：生态数据接口全要鉴权，直接渲染只会得到满屏「未配置/权重默认」，
  // 和「本图没数据」无法区分。登录后 onAuth 会让上层重渲染，届时再正常进入编辑器。
  if (!getToken()) {
    return callout('warn', h('div', { class: 'zmap-login-required' },
      h('b', { text: t('admin.shell.login_8') }),
      h('span', { text: t('admin.ecology.text_352') })));
  }
  const { setLeaveGuard, setPageCleanup } = await coreHooks(scope);
  const loc = area.loc;
  // 生态编辑器：活动区 / 热点区 / 水域 三种工作视图。
  // mode = water 进水域编辑，其余进鱼群编辑；view 可显式指定。
  const initialView = view === 'water' || view === 'hotspot' || view === 'activity'
    ? view : (mode === 'water' ? 'water' : 'activity');
  const kind = area.map_kind || 'none';
  const cal = area.calibration && area.calibration.paper ? area.calibration : null;
  const canDraw = kind === 'grid' && !!cal && !!area.texture;
  const P = cal ? cal.paper : null;
  const fishName = new Map((roster || []).map((f) => [f.fish_key, fishLabel(f.fish_key, f.name_zh)]));
  // 预设初值来自后台下发的权重表（reload 时填入）。
  const fishPresetW = new Map();

  // cfg: fish_key -> { mode, weight, color, zoneEnabled, depthBands, prefDepth,
  //                    hotspots: [{wx,wz,radius,shape,dormant,hidden}] }
  // cfg.hotspots = 固定热点（落饵点 + 半径 + 形状），热点判定唯一来源。
  const S = {
    cfg: new Map(), sel: new Set(), active: null, dirty: false,
    // 每条鱼的热点倍率真源（fish_active_boost），用于编辑热点圆/方块、改倍率时即时算下限。
    boosts: {}, boostBase: BOOST_BASE_DEFAULT, lastFloorToast: -Infinity,
    showZones: true,
    // 顶部只有两个状态：编辑鱼群（默认）/ 显示并编辑水域。
    // 水域只用于判定落饵点是否有效；鱼的分布按水深活动带。
    waterEdit: initialView === 'water',
    water: new Map(),
    // 与后端下发的名义全域格数同源（paint / water 接口）；水域格只读自服务端。
    // 本图最深处（米）：深度计的底端刻度，来自 /api/fish/water 的 max_depth。
    mapMaxDepth: 0,
    // 钓法真源：鱼获表的钓组统计（float/bottom/lure/other），热点形状按它定。
    spotMethod: new Map(),
    // 热点编辑：hotspotEdit=正在编辑的 fish_key；editPoints=该鱼的可写热点；editRing=卡米距离环。
    hotspotEdit: null,
    editPoints: [],
    editRing: null,
    hoverPt: null,
    editForm: { x: '', y: '', kami: '5', shape: '' },
    blink: false,
    mode: initialView === 'water' ? 'water' : 'fish', tool: 'select',
    view: { tx: 0, ty: 0, k: 1 }, fitted: false, imgOk: false,
    stroke: null, filter: '', pointListOpen: false,
    // 说明收纳块的展开状态：编辑器内所有说明文本统一可折叠，状态按 key 记忆。
    noteOpen: {},
    // 右侧栏页签：鱼种 / 鱼饵。鱼饵页筛选后可拖到地图或点选后点格子查询。
    rightTab: 'fish',
    habitLayer: new Map(),
    lureOk: new Map(),
    // 路亚是否是该鱼的**主攻钓法**（最大食性项）：只有它为真才画方块。
    lureMain: new Map(),
    baitPage: { cat: 0, sub: 0, q: '', items: [], categories: [], loading: false, selected: null },
    // 鱼情浮框：view=cell 点位全部鱼 / bait 该饵的鱼 / fish 该鱼的适口饵排名。
    // wx/wz 是鼠标落饵点的真实世界坐标（米），判鱼热点命中用它们；gx/gz 只用于水深查询。
    inspect: { open: false, gx: 0, gz: 0, wx: null, wz: null, view: 'cell', bait: '', baitName: '', fishKey: '', fishName: '',
      cat: 0, sub: 0, rows: [], loading: false, hour: 0, denomFloor: 0, denom: 0, denomBase: 0,
      presentWeight: 0, totalWeight: 0, pointWeight: 0, total: 0, active: false,
      expect: null, expectSeq: 0, expectError: '', expectOpen: true, helpOpen: false,
      listCollapsed: false, pos: null, drag: null },
  };
  setLeaveGuard(() => S.dirty);

  // 参数联动：编辑器里任何改动都自动写库并让落饵详情重算，
  // 「保存」降级为离开页面时的最终兜底。用 debounce 聚合连续编辑，
  // 避免每次交互都触发一次写库。
  let autoSaveTimer = null;
  let autoSaving = false;
  let autoSaveAgain = false;
  const AUTO_SAVE_MS = 700;
  // 若落饵详情视图正开着，任何写库/参数变化后都重算当前格权重。
  function refreshInspectIfOpen() {
    const ins = S.inspect;
    if (!ins.open) return;
    if (ins.view === 'bait' && !ins.bait) return;
    if (ins.view === 'fish' && !ins.fishKey) return;
    fetchInspectWeights();
  }
  function markDirty() {
    S.changeSeq = (S.changeSeq || 0) + 1;
    S.dirty = true;
    if (autoSaveTimer) clearTimeout(autoSaveTimer);
    autoSaveTimer = setTimeout(() => { autoSaveTimer = null; flushAutoSave(); }, AUTO_SAVE_MS);
  }
  const splitCK = (ck) => ck.split(',').map(Number);
  // 热点点位落库精度：0.1 m（比 8 m 格细得多，拖到哪就是哪）。
  const round1 = (v) => Math.round(v * 10) / 10;
  function cfgBody(key, cfg) {
    return { loc, fish_key: key, mode: cfg.mode, weight: cfg.weight, color: cfg.color,
      enabled: true, group: cfg.group || '', zone_enabled: cfg.zoneEnabled !== false,
      // 水深活动带：生态编辑页现在也负责显示/调整，必须原样回传，否则保存会把带子抹掉。
      zone_depth_bands: cfg.depthBands || [],
      // 最爱水层（米，0=未设置）：深度计上那根白色高亮横条拖出来的值。
      zone_pref_depth: cfg.prefDepth || 0,
      // 可写热点（固定点 + 半径）：编辑器里拖动/新建/改半径后写这里。
      // active 是后端读取时按「热点开关 + 未休眠 + 半径有效」现算的只读字段：
      // 存 false 只会让库里的 JSON 看起来像全部休眠，实际状态以服务端现算为准。
      // 所以这里恒写 true，休眠用 dormant、隐藏用 hidden 表达。
      // shape 空值按钓法补齐：路亚鱼的空形状点在新建时半径已按方块口径算，
      // 若落库仍为空，后端 HotspotHit/HotspotArea 会按圆判，出现「画方块、判圆」错配。
      // 后端不会按钓法推断空 shape（见 paint/area.go），必须由这个写入口显式解析。
      zone_fixed_points: (cfg.hotspots || []).map((p) => ({ x: round1(p.wx), z: round1(p.wz), px: round1(p.px || 0), pz: round1(p.pz || 0), gx: Math.floor(p.wx / CELL), gz: Math.floor(p.wz / CELL), radius: p.radius || 0, shape: p.shape || (isLureFish(key) ? 'lure' : ''), active: true, source: p.source || 'manual', hidden: !!p.hidden, dormant: !!p.dormant })) };
  }
  // 后端按「热点面积×倍率 > 活动区面积×基础权重」自动休眠后，把结果同步进
  // 本地 cfg/编辑态并明确提示，否则下次保存会把
  // dormant=false 又写回去，界面也看不到哪些点被休眠了。
  function applySleptNotice(slept) {
    if (!Array.isArray(slept) || !slept.length) return;
    const groups = new Map();
    for (const s of slept) {
      const cfg = S.cfg.get(s.fish_key);
      if (!cfg) continue;
      // shared=true 是同科临时热点被休眠（不写回来源鱼）；否则是本鱼自己的热点。
      const list = s.shared ? (cfg.sharedHotspots || []) : (cfg.hotspots || []);
      const hit = list.find((p) => Math.abs((p.wx || 0) - s.x) < 0.05 && Math.abs((p.wz || 0) - s.z) < 0.05);
      if (!hit || hit.dormant) continue;
      hit.dormant = true;
      groups.set(s.fish_key, (groups.get(s.fish_key) || 0) + 1);
      if (!s.shared && S.hotspotEdit === s.fish_key) {
        for (const q of S.editPoints) {
          if (Math.abs((q.wx || 0) - s.x) < 0.05 && Math.abs((q.wz || 0) - s.z) < 0.05) q.dormant = true;
        }
      }
    }
    if (!groups.size) return;
    const total = [...groups.values()].reduce((a, b) => a + b, 0);
    toast(t('admin.ecology.text_320', { v0: total, v1: [...groups.keys()].join('、') }), 'warn');
    refreshList(); refreshProps(); drawActive(); updateSideStats(); refreshInspectIfOpen();
  }
  async function flushAutoSave() {
    if (autoSaving) { autoSaveAgain = true; return; }
    const saveSeq = S.changeSeq || 0;
    const toSave = [], toDelete = [];
    for (const [key, cfg] of S.cfg) {
      if (!cfg.touched) continue;
      // 区域鱼活动区由水深带决定：没有水深带就是空配置。
      if (cfg.mode === 'area' && !(cfg.depthBands || []).length) {
        if (cfg.persisted) toDelete.push(key);
        else S.cfg.delete(key);
        continue;
      }
      toSave.push([key, cfg]);
    }
    if (!toSave.length && !toDelete.length) { S.dirty = false; return; }
    autoSaving = true;
    try {
      for (const [key, cfg] of toSave) {
        const res = await post('/api/fish/paint', cfgBody(key, cfg));
        cfg.persisted = true;
        cfg.touched = false; // 写完立刻清脏：下次编辑只回传真正改过的鱼，不连带全库
        applySleptNotice(res && res.slept);
      }
      for (const key of toDelete) {
        await post('/api/fish/paint/delete', { loc, fish_key: key });
        S.cfg.delete(key);
      }
      // 热点按圆/方块几何即时生效，配置写库即生效：落饵详情按新权重重算。
      S.dirty = saveSeq !== (S.changeSeq || 0);
      drawActive(); updateSideStats();
      refreshInspectIfOpen();
    } catch (e) {
      // 自动保存失败保留脏标记，交给「保存」兜底，不静默吞错。
      S.dirty = true;
      toast(t('admin.ecology.text_020') + errText(e), 'bad');
    } finally {
      autoSaving = false;
      if (autoSaveAgain) { autoSaveAgain = false; markDirty(); }
    }
  }

  const toImg = (wx, wz) => [(wx - cal.origin_x) * P.scale + P.offset_x, P.height - ((wz - cal.origin_z) * P.scale + P.offset_z)];
  const toWorld = (px, pz) => [cal.origin_x + (px - P.offset_x) / P.scale, cal.origin_z + ((P.height - pz) - P.offset_z) / P.scale];
  const hud = (wx, wz) => [(wx - (cal.display_origin_x ?? cal.origin_x)) / 5, (wz - (cal.display_origin_z ?? cal.origin_z)) / 5];
  const r0 = (v) => String(Math.round(v));
  const r1 = (v) => (Math.round(Number(v) * 10) / 10).toFixed(1);
  const cellKey = (gx, gz) => gx + ',' + gz;
  // 水域读数只取服务端下发的格深度：S.water 来自 GET /api/fish/water。
  const waterCellAt = (pos) => {
    const [wx, wz] = toWorld(pos[0], pos[1]);
    return S.water.get(cellKey(Math.floor(wx / CELL), Math.floor(wz / CELL)));
  };
  const waterDepthSuffix = (v) => v ? t('admin.ecology.text_059') + v.depth : '';
  const waterReadout = (pos) => t('admin.ecology.text_175', { v0: S.water.size, v1: waterDepthSuffix(waterCellAt(pos)) });

  // ---------- DOM ----------
  const cvGrid = h('canvas', { width: SIZE, height: SIZE });
  const cvWater = h('canvas', { width: SIZE, height: SIZE });
  const cvPaint = h('canvas', { width: SIZE, height: SIZE });
  const cvActive = h('canvas', { width: SIZE, height: SIZE });
  const cvTop = h('canvas', { width: SIZE, height: SIZE });
  const img = h('img', { alt: '', draggable: 'false' });
  const inner = h('div', { class: 'zmap-inner' }, img, cvWater, cvGrid, cvPaint, cvActive, cvTop);
  const stage = h('div', { class: 'zmap-stage' }, inner);
  const readout = h('span', { class: 'grow' });
  // 顶部「显示水域」开关：关闭时只编辑鱼群；打开时叠加只读水域层。
  // 无论开关状态，鼠标箭头查鱼情、鱼群参数编辑都照常可用。
  let isWater = !!S.waterEdit;
  // 左侧工具条：鱼群相关工具（箭头 / 鱼情查看）恒定可用；水域视图只读。
  const toolButtons = {};
  const toolBtn = (key, label, title, onclick) => (toolButtons[key] = h('button', { type: 'button', title, 'aria-label': label, onclick }, svg(SVG[key], 18)));
  const toolbar = h('div', { class: 'zmap-tools' });
  function renderToolbar() {
    for (const k of Object.keys(toolButtons)) delete toolButtons[k];
    // 条件按钮在水域视图下为 null；必须用 filter(Boolean) 过滤，直接传 null 会被
    // DOM 当成文本节点渲染成可见的 "null"（截图里那串 null 的来源）。
    const items = [
      toolBtn('select', t('admin.shop.t1032'), t('admin.ecology.text_022'), () => setTool('select')),
      // 水域只读：编辑类工具不挂载；鱼群页只保留查询与几何编辑。
      !isWater ? toolBtn('inspect', t('admin.ecology.text_031'), t('admin.ecology.text_032'), () => setTool('inspect')) : null,
      h('hr'),
      h('button', { type: 'button', title: t('admin.zones.t1448'), 'aria-label': t('admin.zones.t1448'), onclick: () => zoomBy(1.35) }, svg(SVG.plus, 18)),
      h('button', { type: 'button', title: t('admin.zones.t1450'), 'aria-label': t('admin.zones.t1450'), onclick: () => zoomBy(1 / 1.35) }, svg(SVG.minus, 18)),
      h('button', { type: 'button', title: t('admin.zones.t1452'), 'aria-label': t('admin.zones.t1452'), onclick: fit }, svg(SVG.fit, 18)),
    ].filter(Boolean);
    toolbar.replaceChildren(...items);
    // 当前工具在切换后可能已不存在，退回箭头。
    const usable = Object.keys(toolButtons);
    if (usable.length && !usable.includes(S.tool)) { S.tool = 'select'; }
    for (const [k, b] of Object.entries(toolButtons)) b.classList.toggle('on', k === S.tool);
    paintEditBox();
  }
  renderToolbar();
  // 工具栏悬浮在地图左上角，不占左侧列宽；
  // 左侧那一排改给「鱼群筛选 | 权重 | 鱼情 | 深度计」四个栏目。
  // 映射坐标从左上角工具栏挪走，和两视图共用的 readout 合并成右上角一个悬浮控件。
  const coordEl = h('div', { class: 'zmap-coord', title: t('admin.ecology.text_311') }, 'X – · Z –');
  const infoFloat = h('div', { class: 'zmap-info-float' }, readout, coordEl);
  const toolFloat = h('div', { class: 'zmap-toolfloat' }, toolbar);
  // 工具悬浮层上的点击不能落到地图上，否则会穿透触发选格/鱼情查询。
  ['pointerdown', 'pointermove', 'pointerup', 'click', 'wheel'].forEach((ev) =>
    toolFloat.addEventListener(ev, (e) => e.stopPropagation()));
  stage.appendChild(toolFloat);
  stage.appendChild(infoFloat);
  // 会话失效时数据接口全部回落空数组；把它显式挂到地图中央，避免「满屏未配置」被当成本图没数据。
  const sessionBanner = h('div', { class: 'zmap-session-expired' },
    h('b', { text: t('admin.api.session_expired') }),
    h('span', { text: t('admin.ecology.text_352') }),
    // 动态取 loginDialog：与 coreHooks 同理，官方 v0.1.12 的导出集不完全一致，
    // 静态 import 一个不存在的名字会让整个模块加载失败。
    h('button', { class: 'btn ghost', type: 'button', onclick: async () => {
      const core = await import('../app/core.js');
      if (typeof core.loginDialog === 'function') core.loginDialog({ onDone: () => { void reload(); } });
      else location.reload();
    } }, t('admin.shell.login')));
  sessionBanner.hidden = true;
  stage.appendChild(sessionBanner);
  // 映射坐标读数：HUD 坐标（世界米 ÷ 5），放置点位输入框用的就是这两个数。
  const setCoord = (wx, wz) => {
    const [hx, hz] = hud(wx, wz);
    coordEl.textContent = `X ${hx.toFixed(1)} · Z ${hz.toFixed(1)}`;
  };
  stage.addEventListener('pointermove', (e) => {
    const pos = stagePos(e);
    const [wx, wz] = toWorld(pos[0], pos[1]);
    setCoord(wx, wz);
  });
  stage.addEventListener('pointerleave', () => { coordEl.textContent = 'X – · Z –'; });
  // 左栏上下两块、各占一半，各自独立滚动：鱼列表上半、权重板块下半。
  const fishSlot = h('div', { class: 'zmap-fishslot', style: { flex: '1 1 0', minHeight: '0' } });
  // 权重板块挂在鱼种列表下方（同一个窄栏里）；热点列表移到右侧权重面板位，两者互换。
  const hotListSlot = h('div', { class: 'zmap-hotlist' });
  const fishCol = h('div', { class: 'zmap-fishcol', style: { overflow: 'hidden', gap: '8px' } }, fishSlot);
  const sideSlot = h('div', { class: 'zmap-sidecol' });
  const leftBar = h('div', { class: 'zmap-left' }, fishCol, sideSlot);
  const mapBox = h('div', { class: 'zmap-canvas' }, h('div', { class: 'zmap-body' }, leftBar, stage));
  // 主视图尺寸变化（栏宽/窗口缩放）后重新适配缩放，避免整张图跑出视野。

  let stageRO = null;
  if (typeof ResizeObserver === 'function') {
    stageRO = new ResizeObserver(() => { applyView(); drawAll(); });
    stageRO.observe(stage);
  }
  // 顶部只有两项：鱼群（默认编辑器视图）/ 显示水域（叠加只读水域层）。
  // 「保存」与标题同行放在最右，放大显眼；正常改动都自动写库，它只做离页兜底。
  const fishViewBtn = h('button', { type: 'button', title: t('admin.ecology.text_049'), 'aria-label': t('admin.ecology.text_248'), onclick: () => setWaterEdit(false) },
    svg(SVG.fishSingle, 16), h('span', { text: t('admin.ecology.text_248') }));
  const waterViewBtn = h('button', { type: 'button', title: t('admin.ecology.text_243'), 'aria-label': t('admin.ecology.text_242'), onclick: () => setWaterEdit(true) },
    svg(SVG.water, 16), h('span', { text: t('admin.ecology.text_242') }));
  const topSaveBtn = btn(t('admin.bait.save_5'), () => { void saveAll(); }, 'primary');
  // 与顶部两个视图按钮同高但更宽更醒目：保存是离开页面前唯一的兜底动作。
  topSaveBtn.style.cssText = 'margin-left:auto;height:41px;padding:0 34px;font-size:15px;font-weight:700;letter-spacing:.02em';
  const viewBar = h('div', { class: 'zmap-viewbar' },
    h('span', { class: 'zmap-viewbar-title', text: t('admin.ecology.text_048') }),
    fishViewBtn, waterViewBtn, topSaveBtn);
  function paintViewBar() {
    fishViewBtn.classList.toggle('on', !S.waterEdit);
    waterViewBtn.classList.toggle('on', !!S.waterEdit);
    // 水域只读：顶部保存是鱼群配置保存，不该出现在水域页。
    topSaveBtn.hidden = !!S.waterEdit;
  }
  // 鱼情弹框：左侧四列塞不下，继续用可拖动的浮框，默认停在地图右上角。
  const inspectBox = h('div', {
    class: 'card zmap-float',
    style: { display: 'none', position: 'fixed', zIndex: '9999', width: 'min(420px, calc(100vw - 32px))', maxHeight: 'min(70vh, 720px)',
      left: 'auto', right: '20px', top: '88px', boxShadow: '0 12px 36px rgba(0,0,0,.35)', overflowX: 'hidden', overflowY: 'auto' },
  });
  // 浮框四边/四角都可拖尺寸：手柄用绝对定位挂在浮框上，renderInspect 只换内容不换手柄。
  const inspectHandles = [
    ['n', 'ns-resize'], ['s', 'ns-resize'], ['w', 'ew-resize'], ['e', 'ew-resize'],
    ['nw', 'nwse-resize'], ['ne', 'nesw-resize'], ['sw', 'nesw-resize'], ['se', 'nwse-resize'],
  ].map(([dir, cursor]) => h('div', {
    class: 'zmap-resize-handle', dataset: { dir }, style: { cursor },
    onpointerdown: (e) => startInspectResize(e, dir),
  }));
  // 热点编辑面板：挂在地图工具栏下方，正常时只有一个「编辑热点」按钮，
  // 进入编辑后多出「保存热点」和放置点位输入栏（X / Y / 卡米 + 放置）。
  const editBtn = btn(t('admin.ecology.text_302'), () => setHotspotEdit(S.hotspotEdit ? null : S.active));
  const editSaveBtn = btn(t('admin.ecology.text_305'), () => saveHotspots(true), 'primary sm');
  const editXi = h('input', { class: 'input', style: { width: '62px' }, placeholder: 'X', value: S.editForm.x,
    oninput: (e) => { S.editForm.x = e.target.value; } });
  const editYi = h('input', { class: 'input', style: { width: '62px' }, placeholder: 'Y', value: S.editForm.y,
    oninput: (e) => { S.editForm.y = e.target.value; } });
  const editKi = h('input', { class: 'input', style: { width: '56px' }, placeholder: t('admin.ecology.text_307'), value: S.editForm.kami,
    oninput: (e) => { S.editForm.kami = e.target.value; } });
  const editPlaceBtn = btn(t('admin.ecology.text_304'), () => placeHotspotFromForm(), 'sm');
  // 新标点形状：路亚=方块，非路亚（底钓/浮钓）=圆。同一条鱼可以两种都有。
  const shapeLureBtn = btn(t('admin.ecology.text_312'), () => setEditShape('lure'), 'sm');
  const shapeRoundBtn = btn(t('admin.ecology.text_313'), () => setEditShape('round'), 'sm');
  function setEditShape(v) {
    S.editForm.shape = S.editForm.shape === v ? '' : v;
    shapeLureBtn.classList.toggle('on', S.editForm.shape === 'lure');
    shapeRoundBtn.classList.toggle('on', S.editForm.shape === 'round');
  }
  const editHint = h('div', { class: 'muted', style: { fontSize: '11px', lineHeight: '1.35' }, text: t('admin.ecology.text_306') });
  // 热点是否生效只看落点是否在 r 内：落在水域外或活动区外时判鱼侧直接不命中。
  const editHint2 = h('div', { class: 'muted', style: { fontSize: '11px', lineHeight: '1.35' }, text: t('admin.ecology.text_318') });
  // 本次新放的点（还没保存）：可以逐个删除，点「保存热点」后才进 cfg 与热点列表。
  const editPending = h('div', { class: 'zmap-editpending', style: { display: 'none' } });
  // 两行：① 编辑热点 / 保存热点（永远可见）  ② 站位 X Y + 卡米 + 放置 + 形状（只在编辑态显示）
  const editRow1 = h('div', { class: 'zmap-editrow' }, editBtn, editSaveBtn);
  const editRow2 = h('div', { class: 'zmap-editrow' }, editXi, editYi, editKi, editPlaceBtn, shapeLureBtn, shapeRoundBtn);
  const editBox = h('div', { class: 'zmap-editbox', style: { display: 'none' } }, editRow1, editRow2, editPending, editHint, editHint2);
  function renderPending() {
    if (!S.editBoxReady) return;
    const list = (S.editPoints || []).filter((p) => p.pending);
    if (!list.length) { editPending.replaceChildren(); editPending.style.display = 'none'; return; }
    editPending.style.display = '';
    editPending.replaceChildren(
      h('div', { class: 'muted', style: { fontSize: '11px', marginBottom: '2px' }, text: t('admin.ecology.text_315') }),
      ...list.map((p, i) => h('div', { class: 'row', style: { justifyContent: 'space-between', gap: '6px' } },
        h('span', { class: 'mono small', text: `#${i + 1}  X ${round1(p.wx)} · Z ${round1(p.wz)} · r${round1(p.radius || 0)}` }),
        h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_186'), style: { padding: '0 6px', color: '#f08a97' },
          onclick: () => { S.editPoints = S.editPoints.filter((q) => q !== p); renderPending(); drawActive(); } }, '×'))));
  }
  // 坐标已并入右上角信息浮框，编辑面板直接挂在工具栏末位。
  toolFloat.appendChild(editBox);
  S.editBoxReady = true;
  paintEditBox();
  function paintEditBox() {
    if (!S.editBoxReady) return;
    const on = !!S.hotspotEdit;
    // 热点编辑只属鱼群视图；水域只读页必须收起，避免「编辑热点」按钮残留。
    editBox.style.display = isWater ? 'none' : '';
    // 鱼群页按钮永远可见：不隐藏、不置灰（未选鱼时点了给提示）
    editBtn.disabled = false;
    editBtn.textContent = on ? t('admin.ecology.text_303') : t('admin.ecology.text_302');
    editBtn.classList.toggle('primary', on);
    editRow2.style.display = on ? '' : 'none';
    editSaveBtn.style.display = on ? '' : 'none';
    renderPending();
    shapeLureBtn.classList.toggle('on', S.editForm.shape === 'lure');
    shapeRoundBtn.classList.toggle('on', S.editForm.shape === 'round');
    editHint.style.display = on ? '' : 'none';
    editHint2.style.display = on ? '' : 'none';
  }
  // 进入/退出编辑：进入时用「库里存过的热点」，没有就按鱼获表算出来的热点播种。
  function setHotspotEdit(key) {
    if (!key) { S.hotspotEdit = null; S.editPoints = []; S.editRing = null; stopBlink(); paintEditBox(); drawAll(); return; }
    const cfg = S.cfg.get(key);
    if (!cfg) { toast(t('admin.ecology.text_308'), 'bad'); return; }
    S.hotspotEdit = key;
    S.sel.clear(); S.sel.add(key); S.active = key;
    // 固定点真源 = fish_paint.zone_fixed_points（一个点一条，保留站位）。
    // 按固定点逐条建（不按格号集合）：同一个 8 m 格内可以有多个点，Set 会去重丢点。
    if (cfg.hotspots && cfg.hotspots.length) {
      S.editPoints = cfg.hotspots.map((p) => ({ wx: p.wx, wz: p.wz, px: p.px || 0, pz: p.pz || 0,
        radius: p.radius || 0, shape: p.shape || '', active: p.active !== false, hidden: !!p.hidden, dormant: !!p.dormant,
        source: p.source || 'catch_table' }));
    } else {
      S.editPoints = [];
    }
    S.editRing = null;
    paintEditBox();
    startBlink();
    refreshList(); refreshProps(); drawAll();
  }
  function saveHotspots(notify) {
    const key = S.hotspotEdit;
    const cfg = key && S.cfg.get(key);
    if (!cfg) return;
    // 自动保存（拖完松手）只写「已提交」的点；本次新放的点（pending）要等点「保存热点」才入库。
    if (notify) for (const p of S.editPoints) delete p.pending;
    const commit = S.editPoints.filter((p) => !p.pending);
    cfg.hotspots = commit.map((p) => ({ ...p }));
    cfg.touched = true;
    markDirty();
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
    void flushAutoSave();
    renderPending();
    if (notify) toast(t('admin.ecology.text_309', { v0: cfg.hotspots.length }));
  }
  // 放置：按 HUD 坐标 + 卡米建点，并画一个半径=卡米的距离环。
  function placeHotspotFromForm() {
    const key = S.hotspotEdit;
    if (!key) return;
    const x = Number(S.editForm.x), y = Number(S.editForm.y);
    if (!Number.isFinite(x) || !Number.isFinite(y)) { toast(t('admin.ecology.text_310'), 'bad'); return; }
    const kami = Number(S.editForm.kami) > 0 ? Number(S.editForm.kami) : 5;
    const ox = cal.display_origin_x ?? cal.origin_x, oz = cal.display_origin_z ?? cal.origin_z;
    const wx = x * 5 + ox, wz = y * 5 + oz;
    const gx = Math.floor(wx / CELL), gz = Math.floor(wz / CELL);
    const shape = S.editForm.shape === 'lure' ? 'lure' : (S.editForm.shape === 'round' ? 'round' : '');
    const radius = (shape === 'lure' || (shape === '' && isLureFish(key))) ? hotspotRadius({ gx, gz, wx, wz }, true).r
      : (kami < 1 ? (kami < 0.6 ? 4 : 8) : (kami <= 20 ? 8 : 16));
    // 新点：不需要站位点（px/pz 留空），先当「待保存」，点「保存热点」才进热点列表
    S.editPoints.push({ wx, wz, px: 0, pz: 0, radius, shape, active: true, source: 'manual', pending: true });
    S.editRing = { wx, wz, r: kami };
    renderPending();
    drawAll();
  }
  // ── 热点编辑：命中测试 + 拖动 / 新建 / 改半径 ──
  let hotspotDrag = null;
  // 站位点命中测试（编辑态）：同一站位的多个点共用一个站位标记，拖一下全跟着动。
  function standHit(px, py) {
    const seen = new Set();
    for (const p of S.editPoints) {
      if (!p.px && !p.pz) continue;
      const k = p.px + ',' + p.pz;
      if (seen.has(k)) continue;
      seen.add(k);
      const [sx, sy] = toImg(p.px, p.pz);
      if (Math.hypot(px - sx, py - sy) <= 8) return { mode: 'stand', sx: p.px, sz: p.pz };
    }
    return null;
  }
  function hotspotHit(px, py) {
    const pxPerM = (cellRect(0, 0)[2] || 1) / CELL;
    const entries = editEntries();
    for (let k = entries.length - 1; k >= 0; k -= 1) {
      const e = entries[k];
      const [cx, cy] = toImg(e.wx, e.wz);
      const rad = Math.max(4, e.radiusM * pxPerM);
      const dist = Math.hypot(px - cx, py - cy);
      // 先判「点在中心」= 拖这个点；再判「贴着边框」= 改这个热点自己的大小（只改自己，不动同组其它点）
      if (dist <= Math.max(4, rad * 0.55)) return { idx: e.i, ids: [e.i], mode: 'move' };
      if (Math.abs(dist - rad) <= 6) return { idx: e.i, ids: [e.i], mode: 'resize' };
      if (dist <= rad) return { idx: e.i, ids: [e.i], mode: 'move' };
    }
    // 点在集合外框里（两个落饵点之间也算）→ 整组一起拖
    return groupHitAt(px, py);
  }
  // 采样上限只保护「算面积」这一步，不限制热点半径或数量：地图还会扩展，
  // 热点可以持续增长。包围盒格数超上限时退化为逐点求和（高估重叠、O(n) 与跨度无关），
  // 与后端 paint.ActiveHotspotArea 的 maxUnionSampleCells 同口径。
  const HOTSPOT_UNION_MAX_CELLS = 4_000_000;
  // 热点并集面积（与判鱼同口径）：路亚方块 4r²、其余圆 πr²，0.5 m 采样去重，
  // 只给「激活前会不会超额」做判断，绘制仍按各自形状画。
  function hotspotUnionArea(points) {
    const live = (points || []).filter((p) => !p.dormant && (p.radius || 0) > 0);
    if (!live.length) return 0;
    if (live.length === 1) {
      const r = live[0].radius;
      return live[0].shape === 'lure' ? 4 * r * r : Math.PI * r * r;
    }
    let minX = Infinity, minZ = Infinity, maxX = -Infinity, maxZ = -Infinity;
    for (const p of live) {
      minX = Math.min(minX, p.wx - p.radius); maxX = Math.max(maxX, p.wx + p.radius);
      minZ = Math.min(minZ, p.wz - p.radius); maxZ = Math.max(maxZ, p.wz + p.radius);
    }
    const step = 0.5;
    // 只保护采样成本，不拦半径/数量；超限走逐点求和（重叠算多次，代价与跨度无关）。
    if ((maxX - minX) * (maxZ - minZ) / (step * step) > HOTSPOT_UNION_MAX_CELLS) {
      let sum = 0;
      for (const p of live) sum += p.shape === 'lure' ? 4 * p.radius * p.radius : Math.PI * p.radius * p.radius;
      return sum;
    }
    let hits = 0;
    for (let x = minX + step / 2; x < maxX; x += step) {
      for (let z = minZ + step / 2; z < maxZ; z += step) {
        for (const p of live) {
          const dx = Math.abs(x - p.wx), dz = Math.abs(z - p.wz);
          const inside = p.shape === 'lure' ? (dx <= p.radius && dz <= p.radius) : (dx * dx + dz * dz <= p.radius * p.radius);
          if (inside) { hits++; break; }
        }
      }
    }
    return hits * step * step;
  }
  // 激活热点个数：未休眠且半径有效，与后端 paint.ActiveHotspotCount 同口径。
  function activeHotspotCount(points) {
    return (points || []).filter((p) => !p.dormant && (p.radius || 0) > 0).length;
  }
  // 同科临时热点在本鱼身上按正常热点参与面积/预算/零和；只多一个「移出科组自动清空」的属性。
  // 前端校验与上屏必须和后端一样看自身+临时热点，否则界面会误判「没有热点」。
  function effectiveHotspotsOf(cfg) {
    const seen = new Set();
    const out = [];
    for (const p of [...(cfg.hotspots || []), ...(cfg.sharedHotspots || [])]) {
      if (!p || !(p.radius > 0) || p.dormant) continue;
      const key = [round1(p.wx), round1(p.wz), round1(p.radius), p.shape || ''].join(',');
      if (seen.has(key)) continue;
      seen.add(key);
      out.push(p);
    }
    return out;
  }
  // 活动区面积（m²）：全域=全部水域格，区域=水深活动带内的格子数；
  // 与后端 ActivityArea / BuildDepthHistogram 同口径，只用于预算与倍率预览。
  function activityAreaOf(cfg) {
    const hist = new Map();
    for (const [, v] of S.water) if (v.depth > 0) hist.set(v.depth, (hist.get(v.depth) || 0) + 1);
    let cells = 0;
    if (cfg.mode === 'area') {
      for (const [d, n] of hist) {
        const f = Number(d);
        if ((cfg.depthBands || []).some((b) => f >= Math.min(b[0], b[1]) && f <= Math.max(b[0], b[1]))) cells += n;
      }
    } else {
      for (const n of hist.values()) cells += n;
    }
    return cells * CELL * CELL;
  }
  // 编辑态的点表：形状/半径补齐（新点可能没写 shape）
  function editEntries() {
    const lureFish = isLureFish(S.hotspotEdit);
    return S.editPoints.map((p, i) => ({
      ...p,
      i,
      shape: (p.shape === 'lure' || p.shape === 'round') ? p.shape : (lureFish ? 'lure' : 'round'),
      radiusM: editPointRadius(p),
    }));
  }
  // 命中整个集合：点在集合里任一热点的方块内 → 整组一起拖
  function groupHitAt(px, py) {
    for (const list of lureGroups(editEntries())) {
      for (const [x, y, w, h] of lureRects(list)) {
        if (px > x && px < x + w && py > y && py < y + h) {
          return { idx: list[0].i, ids: list.map((e) => e.i), mode: 'move' };
        }
      }
    }
    return null;
  }
  function hotspotDown(pos) {
    const stand = standHit(pos[0], pos[1]);
    if (stand) { hotspotDrag = stand; return; }
    const hit = hotspotHit(pos[0], pos[1]);
    const [wx, wz] = toWorld(pos[0], pos[1]);
    if (hit) { hotspotDrag = { ...hit }; return; }
    // 点空白水域：就地新建一个热点（方块/圆按当前形状），并直接进入拖动
    const gx = Math.floor(wx / CELL), gz = Math.floor(wz / CELL);
    const shape = S.editForm.shape === 'lure' ? 'lure' : (S.editForm.shape === 'round' ? 'round' : '');
    const r = hotspotRadius({ gx, gz, wx, wz }, shape === 'lure' || (shape === '' && isLureFish(S.hotspotEdit))).r;
    S.editPoints.push({ wx, wz, px: 0, pz: 0, radius: r, shape, active: true, source: 'manual', pending: true });
    hotspotDrag = { idx: S.editPoints.length - 1, ids: [S.editPoints.length - 1], mode: 'move' };
    renderPending();
    drawAll();
  }
  function hotspotMove(pos) {
    if (!hotspotDrag) return;
    const [wx, wz] = toWorld(pos[0], pos[1]);
    // 拖站位点：这个站位算出来的所有点一起改 px/pz
    if (hotspotDrag.mode === 'stand') {
      const nx = round1(wx), nz = round1(wz);
      for (const q of S.editPoints) {
        if (Math.abs((q.px || 0) - hotspotDrag.sx) < 0.05 && Math.abs((q.pz || 0) - hotspotDrag.sz) < 0.05) {
          q.px = nx; q.pz = nz;
        }
      }
      hotspotDrag.sx = nx; hotspotDrag.sz = nz;
      drawActive();
      return;
    }
    const p = S.editPoints[hotspotDrag.idx];
    if (!p) return;
    const ids = (hotspotDrag.ids && hotspotDrag.ids.length) ? hotspotDrag.ids : [hotspotDrag.idx];
    if (hotspotDrag.mode === 'resize') {
      // 改大小：只改被拖的这一个热点（同组其它点不动）
      p.radius = Math.max(0.5, Math.round(Math.hypot(wx - p.wx, wz - p.wz) * 2) / 2);
    } else {
      // 拖点：移动这一组（集合）里的点；单个点就是它自己
      const dx = round1(wx) - p.wx, dz = round1(wz) - p.wz;
      for (const i of ids) {
        const q = S.editPoints[i];
        if (!q) continue;
        const x = round1(q.wx + dx), z = round1(q.wz + dz);
        if (q.source === 'catch_table' && (x !== q.wx || z !== q.wz)) q.source = 'manual';
        q.wx = x; q.wz = z;
      }
    }
    drawActive();
  }
  function hotspotUp() {
    if (!hotspotDrag) return;
    hotspotDrag = null;
    saveHotspots(false);
    renderPending();
  }
  // 编辑态边框闪烁：500ms 切一次 dash，画布只重画热图层。
  let blinkTimer = null;
  function startBlink() {
    if (blinkTimer) return;
    blinkTimer = setInterval(() => { S.blink = !S.blink; drawActive(); }, 500);
  }
  function stopBlink() {
    if (!blinkTimer) return;
    clearInterval(blinkTimer);
    blinkTimer = null;
    S.blink = false;
    drawActive();
  }
  // ---------- 视图 ----------
  function applyView() {
    const v = S.view, w = stage.clientWidth || 1, hh = stage.clientHeight || 1;
    v.k = Math.min(12, Math.max(Math.min(w, hh) / SIZE, v.k));
    const sw = SIZE * v.k;
    v.tx = sw <= w ? (w - sw) / 2 : Math.min(0, Math.max(w - sw, v.tx));
    v.ty = sw <= hh ? (hh - sw) / 2 : Math.min(0, Math.max(hh - sw, v.ty));
    inner.style.transform = `translate(${v.tx}px,${v.ty}px) scale(${v.k})`;
  }
  function fit() { S.view = { tx: 0, ty: 0, k: 0 }; applyView(); }
  function zoomAt(sx, sy, f) {
    const v = S.view, px = (sx - v.tx) / v.k, py = (sy - v.ty) / v.k;
    v.k *= f; applyView(); v.tx = sx - px * v.k; v.ty = sy - py * v.k; applyView();
  }
  function zoomBy(f) { zoomAt(stage.clientWidth / 2, stage.clientHeight / 2, f); }
  const stagePos = (e) => { const r = stage.getBoundingClientRect(), v = S.view; return [(e.clientX - r.left - v.tx) / v.k, (e.clientY - r.top - v.ty) / v.k]; };
  new ResizeObserver(() => { if (!stage.clientWidth) return; if (!S.fitted) { S.fitted = true; fit(); } else applyView(); }).observe(stage);

  // ---------- 绘制 ----------
  const ctx = (cv) => { const g = cv.getContext('2d'); g.clearRect(0, 0, SIZE, SIZE); return g; };
  function cellRect(gx, gz) {
    const [ax, az] = toImg(gx * CELL, gz * CELL);
    const [bx, bz] = toImg((gx + 1) * CELL, (gz + 1) * CELL);
    return [Math.min(ax, bx), Math.min(az, bz), Math.abs(bx - ax), Math.abs(bz - az)];
  }
  function drawGridLines() {
    const g = ctx(cvGrid);
    if (!S.imgOk) return;
    const [ax, az] = toWorld(0, 0), [bx, bz] = toWorld(SIZE, SIZE);
    const gx0 = Math.floor(Math.min(ax, bx) / 40), gx1 = Math.ceil(Math.max(ax, bx) / 40);
    const gz0 = Math.floor(Math.min(az, bz) / 40), gz1 = Math.ceil(Math.max(az, bz) / 40);
    g.font = 'bold 30px Consolas,monospace';
    for (let gx = gx0; gx <= gx1; gx++) {
      const x = toImg(gx * 40, 0)[0], major = gx % 5 === 0;
      g.strokeStyle = major ? 'rgba(66,184,255,.35)' : 'rgba(66,184,255,.10)'; g.lineWidth = major ? 2 : 1;
      g.beginPath(); g.moveTo(x, 0); g.lineTo(x, SIZE); g.stroke();
      if (major) { g.fillStyle = 'rgba(170,215,245,.85)'; g.fillText(r0(hud(gx * 40, 0)[0]), Math.min(x + 6, SIZE - 80), 34); }
    }
    for (let gz = gz0; gz <= gz1; gz++) {
      const y = toImg(0, gz * 40)[1], major = gz % 5 === 0;
      g.strokeStyle = major ? 'rgba(66,184,255,.35)' : 'rgba(66,184,255,.10)'; g.lineWidth = major ? 2 : 1;
      g.beginPath(); g.moveTo(0, y); g.lineTo(SIZE, y); g.stroke();
      if (major) { g.fillStyle = 'rgba(170,215,245,.85)'; g.fillText(r0(hud(0, gz * 40)[1]), 8, Math.min(y - 6, SIZE - 8)); }
    }
  }
  // 热点只有几何上屏：地图只画落饵点热点（方块/圆）。
  function drawPaint() {
    ctx(cvPaint);           // 只清空画布，保留图层顺序
  }
  // 水域渲染：浅蓝→深蓝表示编辑器绘制刻度（非真实水深），不按 kind 分色；
  // 水域页固定半透明+固定描边，鱼群页按叠加层压低 alpha 并加斜线纹理。
  let waterHatch = null;
  function hatchOf(g) {
    if (waterHatch) return waterHatch;
    const c = document.createElement('canvas');
    c.width = c.height = 8;
    const h = c.getContext('2d');
    h.strokeStyle = 'rgba(255,255,255,.42)';
    h.lineWidth = 1.2;
    h.beginPath(); h.moveTo(-2, 6); h.lineTo(6, -2); h.moveTo(2, 10); h.lineTo(10, 2); h.stroke();
    waterHatch = g.createPattern(c, 'repeat');
    return waterHatch;
  }
  function drawWater() {
    const g = ctx(cvWater);
    if (!S.imgOk) return;
    const hatch = isWater ? null : hatchOf(g);
    for (const [ck, v] of S.water) {
      const [gx, gz] = splitCK(ck);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      // 深浅由服务端刻度归一化到蓝色梯度；alpha 固定，与深度无关。
      g.globalAlpha = isWater ? WATER_ALPHA : WATER_OVERLAY_ALPHA;
      g.fillStyle = waterColor(v.depth);
      g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1));
      g.globalAlpha = 1;
      if (hatch) { g.fillStyle = hatch; g.fillRect(x, y, Math.max(wpx, 1), Math.max(hpx, 1)); }
    }
    // 水域范围边框：只描整片水域的外轮廓，不按相邻格深度/类型变色；
    // 否则外轮廓会随深度分段断裂。鱼群页叠加时边框稍淡。
    g.lineJoin = 'round';
    for (const [ck, v] of S.water) {
      const [gx, gz] = splitCK(ck);
      const [x, y, wpx, hpx] = cellRect(gx, gz);
      const x2 = x + Math.max(wpx, 1), y2 = y + Math.max(hpx, 1);
      const edge = (dx, dz) => {
        const nk = (gx + dx) + ',' + (gz + dz), nv = S.water.get(nk);
        return !nv || (nv.kind !== v.kind && ck < nk);
      };
      g.strokeStyle = `rgba(12,64,124,${isWater ? 0.95 : 0.7})`;
      g.lineWidth = Math.max(2, Math.min(5, Math.max(wpx, 1) / 8));
      g.beginPath();
      if (edge(0, 1)) { g.moveTo(x, y); g.lineTo(x2, y); }
      if (edge(0, -1)) { g.moveTo(x, y2); g.lineTo(x2, y2); }
      if (edge(-1, 0)) { g.moveTo(x, y); g.lineTo(x, y2); }
      if (edge(1, 0)) { g.moveTo(x2, y); g.lineTo(x2, y2); }
      g.stroke();
    }
  }
  // 热点：只画落饵点几何。
  // 球形（浮钓/底钓）= 以热点为圆心、半径 r 的圆；水域部分用该鱼颜色填充+实线描边，
  // 落到陆地的弧段改成反相虚线，提醒这块不算数。路亚的条状带等路径数据就绪后接同一套画法。
  const zoneColor = (key) => (S.cfg.get(key)?.color || autoColor(key));
  // 某格是不是有效水域（服务端未下发水域数据时视为全图皆水域，与判鱼侧同口径）。
  function isWaterCell(gx, gz) {
    if (!S.water.size) return true;
    const w = S.water.get(cellKey(gx, gz));
    return !!(w && Number(w.depth) > 0);
  }
  function pxIsWater(px, py) {
    const [wx, wz] = toWorld(px, py);
    return isWaterCell(Math.floor(wx / CELL), Math.floor(wz / CELL));
  }
  // 圆周/边框描边：水域一段用鱼色实线，落到陆地的一段改成白色虚线（反相提示）。
  function strokeWaterRing(g, cx, cy, rad, r, gg, b) {
    const N = Math.max(64, Math.round(rad * 1.5));
    g.save();
    g.lineWidth = 2.4;
    for (let i = 0; i < N; i++) {
      const a0 = (i / N) * Math.PI * 2, a1 = ((i + 1) / N) * Math.PI * 2;
      const x1 = cx + Math.cos(a0) * rad, y1 = cy + Math.sin(a0) * rad;
      const x2 = cx + Math.cos(a1) * rad, y2 = cy + Math.sin(a1) * rad;
      const water = pxIsWater((x1 + x2) / 2, (y1 + y2) / 2);
      g.strokeStyle = water ? `rgba(${r},${gg},${b},0.95)` : 'rgba(255,255,255,0.9)';
      g.setLineDash(water ? [] : [6, 5]);
      g.beginPath(); g.moveTo(x1, y1); g.lineTo(x2, y2); g.stroke();
    }
    g.restore();
  }
  // 热点圆：按米画圆（半径可带小数）。
  // 圆热点并集轮廓：圆弧分段采样，落在同组其它圆内的段跳过，
// 重叠处只画一条外轮廓（与路亚方块 strokeUnion 同思路）。
let unionFillTmp = null;
// 并集填充：先在同一张离屏画布上用实色画满所有形状，再整层按透明度合成一次，
// 重叠区域只有一份 alpha（不会越叠越深）。
function fillUnion(g, shapes, r, gg, b) {
  const size = SIZE;
  if (!unionFillTmp) {
    unionFillTmp = document.createElement('canvas');
    unionFillTmp.width = size;
    unionFillTmp.height = size;
  }
  const f = unionFillTmp.getContext('2d');
  f.clearRect(0, 0, size, size);
  f.fillStyle = `rgb(${r},${gg},${b})`;
  for (const sp of shapes) {
    f.beginPath();
    if (sp.rect) f.rect(sp.x, sp.y, sp.w, sp.h);
    else f.arc(sp.cx, sp.cy, sp.rad, 0, Math.PI * 2);
    f.fill();
  }
  g.save();
  g.globalAlpha = 0.24;
  g.drawImage(unionFillTmp, 0, 0);
  g.restore();
}

function strokeCircleUnion(g, list, r, gg, b) {
  const pxPerM = (cellRect(0, 0)[2] || 1) / CELL;
  const SEG = 48;
  const inside = (o, wx, wz) => {
    const dx = wx - o.wx, dz = wz - o.wz;
    const rad = o.radiusM || o.radius || 0;
    return dx * dx + dz * dz <= rad * rad;
  };
  g.save();
  g.lineWidth = 2.2;
  for (const c of list) {
    const [cx, cy] = toImg(c.wx, c.wz);
    const rad = Math.max(3, (c.radiusM || c.radius || 0) * pxPerM);
    for (let i = 0; i < SEG; i += 1) {
      const a0 = (i / SEG) * Math.PI * 2, a1 = ((i + 1) / SEG) * Math.PI * 2;
      const mx = cx + Math.cos((a0 + a1) / 2) * rad, my = cy + Math.sin((a0 + a1) / 2) * rad;
      const [wx, wz] = toWorld(mx, my);
      if (list.some((o) => o !== c && inside(o, wx, wz))) continue;
      const water = pxIsWater(mx, my);
      g.strokeStyle = water ? `rgba(${r},${gg},${b},0.95)` : 'rgba(255,255,255,.9)';
      g.setLineDash(water ? [] : [6, 5]);
      g.beginPath();
      g.arc(cx, cy, rad, a0 - 0.02, a1 + 0.02);
      g.stroke();
    }
  }
  g.restore();
}

function drawHotspotCircle(g, sp, r, gg, b, radiusM) {
    const [cx, cy] = toImg(sp.wx, sp.wz);
    const pxPerM = (cellRect(0, 0)[2] || 1) / CELL;
    const rad = Math.max(3, (radiusM || sp.r) * pxPerM);
    g.save();
    g.beginPath(); g.arc(cx, cy, rad, 0, Math.PI * 2);
    g.fillStyle = `rgba(${r},${gg},${b},0.24)`;
    g.fill();
    g.restore();
    strokeWaterRing(g, cx, cy, rad, r, gg, b);
  }
  function spotDepth(sp) {
    const w = S.water.get(cellKey(sp.gx, sp.gz));
    return w ? Number(w.depth) || 0 : 0;
  }
  // 离岸距离（格）：从落饵点所在格一圈圈外扩，遇到非水域格就停。
  function shoreCells(sp, maxRing) {
    if (!S.water.size) return maxRing + 1;
    for (let ring = 1; ring <= maxRing; ring += 1) {
      for (let dx = -ring; dx <= ring; dx += 1) {
        for (let dz = -ring; dz <= ring; dz += 1) {
          if (Math.max(Math.abs(dx), Math.abs(dz)) !== ring) continue;
          if (!isWaterCell(sp.gx + dx, sp.gz + dz)) return ring;
        }
      }
    }
    return maxRing + 1;
  }
  // 热点半径（严格按钓法区分，只有路亚是方块）：
  //   底钓：卡米≤20 m → 8；>20 m → 16（圆）
  //   浮子：深度 <60 cm → 4；60 cm–1 m → 8；≥1 m → 16（圆）
  //   路亚：岸边 → 8；水中 → 16（方块，按 8 m 格铺）
  // 钓法来自活跃水层同源的 fish_ecology：diet.lure≥0.3 判为路亚；浮子/底钓按该格水深分。
  function hotspotRadius(sp, lureOk) {
    const d = spotDepth(sp);
    if (lureOk) return { r: shoreCells(sp, 3) <= 1 ? 8 : 16, square: true };
    if (d < 1) return { r: d < 0.6 ? 4 : 8, square: false };
    return { r: d <= 20 ? 8 : 16, square: false };
  }
  // 路亚热点：每个落饵点是一个方块（半径自己带），**方块区域互相重叠的自动并成一个集合**。
  // 集合只影响绘制：各自半径不变、区域不变；重叠处只上一次色，边框是各自边框自然连起来的。
  function lureGroups(pts) {
    const arr = pts.filter((p) => p.shape === 'lure');
    const parent = arr.map((_, i) => i);
    const find = (i) => {
      let r = i;
      while (parent[r] !== r) r = parent[r];
      while (parent[i] !== r) { const n = parent[i]; parent[i] = r; i = n; }
      return r;
    };
    for (let i = 0; i < arr.length; i += 1) {
      for (let j = i + 1; j < arr.length; j += 1) {
        const a = arr[i], b = arr[j];
        const ra = a.radiusM || a.radius || 5, rb = b.radiusM || b.radius || 5;
        // 方块是轴对齐的：两个方块相交 = 两个轴上的间距都小于半径之和
        if (Math.abs(a.wx - b.wx) <= ra + rb && Math.abs(a.wz - b.wz) <= ra + rb) {
          const ra2 = find(i), rb2 = find(j);
          if (ra2 !== rb2) parent[rb2] = ra2;
        }
      }
    }
    const m = new Map();
    arr.forEach((p, i) => {
      const r = find(i);
      if (!m.has(r)) m.set(r, []);
      m.get(r).push(p);
    });
    return [...m.values()];
  }
  // 一组的方块（像素矩形 x,y,w,h）
  function lureRects(list) {
    const pxPerM = (cellRect(0, 0)[2] || 1) / CELL;
    return list.map((p) => {
      const [cx, cy] = toImg(p.wx, p.wz);
      const half = Math.max(3, (p.radiusM || p.radius || 5) * pxPerM);
      return [cx - half, cy - half, half * 2, half * 2];
    });
  }
  // 描并集轮廓：每个方块只描自己的边，**落在别的方块内部的那段跳过** ——
  // 不做凸包、不画飞线，边框是各自边框自然连起来的。
  function strokeUnion(g, rects, style) {
    g.save();
    for (let i = 0; i < rects.length; i += 1) {
      const [x, y, w, h] = rects[i];
      const per = (w + h) * 2;
      const at = (s) => {
        const t = ((s % per) + per) % per;
        if (t < w) return [x + t, y];
        if (t < w + h) return [x + w, y + (t - w)];
        if (t < w * 2 + h) return [x + w - (t - w - h), y + h];
        return [x, y + h - (t - w * 2 - h)];
      };
      const N = Math.max(24, Math.round(per / 4));
      for (let k = 0; k < N; k += 1) {
        const [x1, y1] = at((k / N) * per);
        const [x2, y2] = at(((k + 1) / N) * per);
        const mx = (x1 + x2) / 2, my = (y1 + y2) / 2;
        let hidden = false;
        for (let j = 0; j < rects.length; j += 1) {
          if (j === i) continue;
          const [ox, oy, ow, oh] = rects[j];
          if (mx > ox && mx < ox + ow && my > oy && my < oy + oh) { hidden = true; break; }
        }
        if (hidden) continue;
        const st = style(mx, my);
        g.strokeStyle = st.color;
        g.lineWidth = st.width;
        g.setLineDash(st.dash);
        g.beginPath(); g.moveTo(x1, y1); g.lineTo(x2, y2); g.stroke();
      }
    }
    g.restore();
  }
  // 一次填充所有方块（重叠部分只上一次色）+ 并集轮廓
  function drawLureGroup(g, list, r, gg, b) {
    const rects = lureRects(list);
    fillUnion(g, rects.map(([x, y, w, h]) => ({ rect: true, x, y, w, h })), r, gg, b);
    strokeUnion(g, rects, (mx, my) => (pxIsWater(mx, my)
      ? { color: `rgba(${r},${gg},${b},0.95)`, width: 2.2, dash: [] }
      : { color: 'rgba(255,255,255,0.9)', width: 2.2, dash: [6, 5] }));
    return rects;
  }
  // 站位 → 落饵点：白色细虚线 + 站位小空心白圈
  function drawStandMark(g, px, pz, tx, ty) {
    const [sx, sy] = toImg(px, pz);
    g.save();
    g.setLineDash([4, 4]);
    g.strokeStyle = 'rgba(255,255,255,0.75)';
    g.lineWidth = 1;
    g.beginPath(); g.moveTo(sx, sy); g.lineTo(tx, ty); g.stroke();
    g.restore();
    g.beginPath(); g.arc(sx, sy, 3.5, 0, Math.PI * 2);
    g.fillStyle = 'rgba(10,16,24,.85)'; g.fill();
    g.lineWidth = 1.5; g.strokeStyle = '#ffffff'; g.stroke();
  }
  // ── 热点编辑器：把固定点（=热点代表点）当可写数据，白色虚线+闪烁表示编辑态 ──
  const HOTSPOT_STATE = { active: '#38d67a', dormant: '#9ca3af', edit: '#ffffff' };
  // 热点钓法：优先鱼获表钓组（method），无记录时按食性（lure 是最大食性项）。
  function isLureFish(key) {
    const m = S.spotMethod.get(key);
    if (m) return m === 'lure';
    return !!S.lureMain.get(key);
  }
  // 点位形状：点上写了 shape 就用它（同一条鱼可以有路亚方块和底钓圆）；否则按钓法/食性。
  function pointShape(pt, key) {
    if (pt && (pt.shape === 'lure' || pt.shape === 'round')) return pt.shape;
    return isLureFish(key) ? 'lure' : 'round';
  }
  function editPointRadius(pt) {
    if (pt.radius > 0) return pt.radius;
    const lureMain = pointShape(pt, S.hotspotEdit) === 'lure';
    return hotspotRadius({ gx: Math.floor(pt.wx / CELL), gz: Math.floor(pt.wz / CELL), wx: pt.wx, wz: pt.wz }, lureMain).r;
  }
  function drawHotspotEdit(g) {
    const [r, gg, b] = hexToRgb(zoneColor(S.hotspotEdit));
    const dash = S.blink ? [7, 5] : [3, 9];
    const entries = editEntries();
    // 路亚：区域重叠的落饵点算一个集合 —— 只填一次；边框＝各自边框自然连（并集轮廓）
    for (const list of lureGroups(entries)) {
      const hovered = list.some((p) => S.hoverPt && S.hoverPt.wx === p.wx && S.hoverPt.wz === p.wz);
      const rects = drawLureGroup(g, list, r, gg, b);
      strokeUnion(g, rects, () => ({ color: HOTSPOT_STATE.edit, width: hovered ? 2.4 : 1.4, dash: hovered ? dash : [] }));
      for (const p of list) {
        const [cx, cy] = toImg(p.wx, p.wz);
        g.beginPath(); g.arc(cx, cy, 4, 0, Math.PI * 2);
        g.fillStyle = HOTSPOT_STATE.edit; g.fill();
        g.lineWidth = 1.4; g.strokeStyle = 'rgba(10,16,24,.9)'; g.stroke();
      }
    }
    // 底钓/浮钓：圆点逐个画
    for (const pt of entries) {
      if (pt.shape === 'lure') continue;
      const wx = pt.wx, wz = pt.wz;
      const radiusM = pt.radiusM;
      const hovered = S.hoverPt && S.hoverPt.wx === wx && S.hoverPt.wz === wz;
      drawHotspotCircle(g, { wx, wz }, r, gg, b, radiusM);
      const [cx, cy] = toImg(wx, wz);
      const pxPerM = (cellRect(0, 0)[2] || 1) / CELL;
      const rad = Math.max(4, radiusM * pxPerM);
      g.save();
      g.setLineDash(hovered ? dash : []);
      g.lineWidth = hovered ? 2.4 : 1.4;
      g.strokeStyle = HOTSPOT_STATE.edit;
      g.beginPath();
      g.arc(cx, cy, rad, 0, Math.PI * 2);
      g.stroke();
      g.restore();
      g.beginPath(); g.arc(cx, cy, 4.5, 0, Math.PI * 2);
      g.fillStyle = HOTSPOT_STATE.edit; g.fill();
      g.lineWidth = 1.5; g.strokeStyle = 'rgba(10,16,24,.9)'; g.stroke();
    }
    // 站位点：编辑态也能看到、能拖（同一站位的点共用一个）
    const stands = new Map();
    for (const pt of S.editPoints) {
      if (!pt.px && !pt.pz) continue;
      stands.set(pt.px + ',' + pt.pz, pt);
    }
    for (const pt of stands.values()) {
      const [tx, ty] = toImg(pt.wx, pt.wz);
      drawStandMark(g, pt.px, pt.pz, tx, ty);
    }
    // 放置时的卡米距离环
    if (S.editRing) {
      const [cx, cy] = toImg(S.editRing.wx, S.editRing.wz);
      const pxPerM = (cellRect(0, 0)[2] || 1) / CELL;
      g.save();
      g.setLineDash([2, 6]);
      g.strokeStyle = 'rgba(255,255,255,.75)';
      g.lineWidth = 1.5;
      g.beginPath(); g.arc(cx, cy, Math.max(3, S.editRing.r * pxPerM), 0, Math.PI * 2); g.stroke();
      g.restore();
    }
  }
  function drawActive() {
    const g = ctx(cvActive);
    // 选中鱼的热点在水域视图里也保留：水域只影响热点有效性，不该把鱼群图示藏起来。
    if (!S.imgOk || !S.showZones || !S.sel.size) return;
    // 热点只画选中的鱼：脚本算好的落饵点按鱼存，点选哪条鱼才显示哪条鱼的热点。
    // 编辑态下只有「正在编辑的那条鱼」用可写点画，其余选中鱼照常画自己的热点，
    // 否则一进编辑所有鱼就叠成同一组点了。
    const editing = S.hotspotEdit;
    for (const key of S.sel) {
      if (editing && key === editing) continue;
      // 热点区域来自鱼获表计算，和「热点开关」无关，选中鱼就应该看得见。
      const [r, gg, b] = hexToRgb(zoneColor(key));
      // 形状看鱼获表里实际用的钓组（method）；没有渔获记录的鱼才退回食性兜底。
      const lureOk = isLureFish(key);
      // 热点代表点三态：激活=绿、休眠=灰、编辑=白（编辑态留给热点编辑器）。
      const cfgK = S.cfg.get(key);
      const stateColor = cfgK && cfgK.zoneEnabled === false ? '#9ca3af' : '#38d67a';
      // 只画「点 + 半径」：底钓/浮钓=圆，路亚=方块。
      // 自身热点 + 同科临时热点：临时点在判鱼/预算/折算上就是正常热点，
      // 因此上屏也照常画（Source=group_shared，移出同科后由后端自动清空）。
      const ownPts = cfgK && Array.isArray(cfgK.hotspots) ? cfgK.hotspots : [];
      const sharedPts = cfgK && Array.isArray(cfgK.sharedHotspots) ? cfgK.sharedHotspots : [];
      // 热点列表里被「隐藏」的点不上屏（hidden 是纯展示开关；active 是后端现算的只读状态）。
      // 过滤放在 map 之前，避免对 const 数组重新赋值（曾因此抛 TypeError 把整个绘制链中断）。
      const pts = [...ownPts, ...sharedPts].filter((p) => !p.hidden).map((p) => ({ wx: p.wx, wz: p.wz, px: p.px || 0, pz: p.pz || 0,
        radius: p.radius || 0, shape: p.shape || '', dormant: !!p.dormant, shared: p.source === 'group_shared' }));
      for (const pt of pts) {
        pt.shape = (pt.shape === 'lure' || pt.shape === 'round') ? pt.shape : (lureOk ? 'lure' : 'round');
        pt.radiusM = pt.radius > 0 ? pt.radius
          : hotspotRadius({ gx: Math.floor(pt.wx / CELL), gz: Math.floor(pt.wz / CELL), wx: pt.wx, wz: pt.wz }, pt.shape === 'lure').r;
      }
      // 路亚：区域重叠的落饵点自动成一个集合 —— 重叠处只上一次色、外圈只描一条边
      for (const pt of pts) {
        if (pt.shape !== 'lure') continue;
        if (pt.px || pt.pz) {
          const [tx, ty] = toImg(pt.wx, pt.wz);
          drawStandMark(g, pt.px, pt.pz, tx, ty);
        }
      }
      const livePts = pts.filter((p) => !p.dormant);
      const sleepPts = pts.filter((p) => p.dormant);
      for (const list of lureGroups(livePts)) drawLureGroup(g, list, r, gg, b);
      const roundLive = livePts.filter((p) => p.shape !== 'lure');
      for (const pt of roundLive) {
        if (pt.px || pt.pz) {
          const [tx, ty] = toImg(pt.wx, pt.wz);
          drawStandMark(g, pt.px, pt.pz, tx, ty);
        }
      }
      // 底钓/浮钓的圆热点：先各自铺一层淡色，再整体描并集轮廓（重叠只留一条边）。
      const pxPerM = (cellRect(0, 0)[2] || 1) / CELL;
      const circleShapes = roundLive.map((pt) => {
        const [cx, cy] = toImg(pt.wx, pt.wz);
        return { cx, cy, rad: Math.max(3, (pt.radiusM || 0) * pxPerM) };
      });
      if (circleShapes.length) fillUnion(g, circleShapes, r, gg, b);
      strokeCircleUnion(g, roundLive, r, gg, b);
      for (const pt of roundLive) {
        const [cx, cy] = toImg(pt.wx, pt.wz);
        g.beginPath(); g.arc(cx, cy, 5, 0, Math.PI * 2);
        g.fillStyle = stateColor; g.fill();
        g.lineWidth = 1.5; g.strokeStyle = 'rgba(10,16,24,.9)'; g.stroke();
      }
      // 休眠点：灰色虚线圈，明确「不参与聚团」。
      for (const pt of sleepPts) {
        if (pt.px || pt.pz) {
          const [tx, ty] = toImg(pt.wx, pt.wz);
          drawStandMark(g, pt.px, pt.pz, tx, ty);
        }
        if (pt.shape === 'lure') {
          const [cx, cy] = toImg(pt.wx, pt.wz);
          const half = Math.max(2, (pt.radiusM || 0) * pxPerM);
          g.save();
          g.strokeStyle = 'rgba(156,163,175,.9)'; g.lineWidth = 2; g.setLineDash([5, 5]);
          g.strokeRect(cx - half, cy - half, half * 2, half * 2);
          g.restore();
          continue;
        }
        const [cx, cy] = toImg(pt.wx, pt.wz);
        g.save();
        g.strokeStyle = 'rgba(156,163,175,.9)'; g.lineWidth = 2; g.setLineDash([5, 5]);
        g.beginPath(); g.arc(cx, cy, Math.max(3, (pt.radiusM || 0) * pxPerM), 0, Math.PI * 2); g.stroke();
        g.restore();
      }
    }
    // 热点区只按鱼获表的落点画，
    // 再叠一层白点只会挡住地图，玩家以为是错标的坐标。
    if (editing) drawHotspotEdit(g);
  }
  function drawTop(pos) {
    const g = ctx(cvTop);
    if (!S.imgOk) return;
    // 热点列表联动：悬停某一行时在地图上画十字线（贯穿全图）+ 圈出该点
    if (S.hoverHot) {
      const [hx, hy] = toImg(S.hoverHot.wx, S.hoverHot.wz);
      const rad = Math.max(5, (S.hoverHot.r || 5) * P.scale);
      g.save();
      g.strokeStyle = '#ffe14d'; g.lineWidth = 2; g.setLineDash([5, 4]);
      g.shadowColor = '#ffe14d'; g.shadowBlur = 10;
      g.beginPath(); g.arc(hx, hy, rad, 0, Math.PI * 2); g.stroke();
      // 贯穿地图的十字线
      g.setLineDash([8, 6]); g.lineWidth = 1.4; g.shadowBlur = 0;
      g.beginPath();
      g.moveTo(0, hy); g.lineTo(SIZE, hy);
      g.moveTo(hx, 0); g.lineTo(hx, SIZE);
      g.stroke();
      g.restore();
    }
  }
  const drawAll = (pos) => { drawGridLines(); drawWater(); drawPaint(); drawActive(); drawTop(pos); };

  // ---------- 鱼群图层绘制 ----------
  // 已落库的活动区格按每条鱼自己的权重着色，供选中查看；编辑交互走右侧固定点几何面板。
  // touched=false 的配置只是选中查看属性时生成的占位，保存时会跳过。
  let refreshProps = () => {};
  let refreshList = () => {};

  // 自身热点与权重按 (loc,fish_key) 逐鱼独立；同科只共享「临时热点」用于判鱼命中，
  // 不覆盖自身几何/权重/面积预算。移出同科会清空这些临时热点并重算自身有效性。
  // 全域 / 区域 只是「活动区怎么算」的开关：全域整片水域在场，区域按水深带判定；不动热点几何。
  // 区域鱼活动区来自水深带，热点并集面积要留得住非热点区权重；后端拒绝就保持原模式并提示。
  // segmented 会先渲染新选择再回调，连点必须按鱼串行写库：旧请求若未发出直接跳过，
  // 已发出的等它返回后再发新请求，避免两笔 POST 乱序让 DB 落到先点的模式。
  const modeWriteTail = new Map(); // fish_key -> { seq, tail }
  async function applyMode(key, cfg, mode) {
    // 回滚基准必须是最后一次确认落库的值，不能是点击瞬间的 cfg.mode：
    // 连点时第二次点击看到的 cfg.mode 是第一次点击的目标，若两笔都失败，
    // 用它会把 UI 停在错误模式，而库里仍是更早的持久化模式。
    const confirmed = cfg.persistedMode || cfg.mode;
    cfg.mode = mode; cfg.touched = true;
    const state = modeWriteTail.get(key) || { seq: 0, tail: Promise.resolve() };
    const seq = ++state.seq;
    modeWriteTail.set(key, state);
    const run = state.tail.then(async () => {
      if (seq !== state.seq) return; // 期间又有新点击：过期请求不再写库
      // 请求体在真正发出时再取：等待前一笔返回期间用户可能又改了热点或水深带，
      // 若用点击瞬间的快照会把新改的配置覆盖回旧值；mode 仍锁定本次目标。
      const body = cfgBody(key, cfg);
      body.mode = mode;
      try {
        const res = await post('/api/fish/paint', body);
        if (seq !== state.seq) return; // 过期响应不弹 toast、不刷 UI
        cfg.persistedMode = mode;
        cfg.persisted = true;
        toast(mode === 'global' ? t('admin.ecology.text_285') : t('admin.ecology.text_286'));
        applySleptNotice(res && res.slept);
      } catch (e) {
        if (seq !== state.seq) return;
        cfg.mode = cfg.persistedMode || confirmed;
        toast(errText(e), 'bad');
      }
      refreshProps(); drawPaint(); drawActive(); updateSideStats(); refreshList();
      refreshInspectIfOpen();
    });
    state.tail = run.catch(() => {});
    return state.tail;
  }
  // 热点倍率预览：按热点几何并集面积 / 活动区面积算零和上限，
  // 热点外折算后权重不得低于 1；与后端 hotspotFloorMaxBoost / ClusterMaxBoost 同口径。
  function hotspotFloorInfo(cfg, boost) {
    const b = Math.max(1, Number(boost) || 1);
    const w = clampW(cfg.weight);
    const hotArea = hotspotUnionArea(effectiveHotspotsOf(cfg));
    const actArea = activityAreaOf(cfg);
    if (!(hotArea > 0) || !(actArea > hotArea)) {
      return { ok: true, set: b, cap: Infinity, eff: b, total: w * actArea, hot: w * hotArea,
        minCold: w, sampleHot: w, cold: 1, hotWeight: r2n(w * b), coldWeight: r2n(w) };
    }
    const total = w * actArea, hot = w * hotArea, minCold = w, sampleHot = w;
    const cap = hotspotCap(total, hot, minCold);
    const eff = Math.max(1, Math.min(b, cap));
    const cold = r2n(Math.max(0, (total - eff * hot) / (total - hot)));
    return { ok: b <= cap + 1e-9, set: b, cap, eff, total, hot, minCold, sampleHot, cold,
      hotWeight: r2n(sampleHot * eff), coldWeight: r2n(minCold * cold) };
  }
  // 同一笔画里可能命中多格，提示节流以免刷屏。
  function warnHotspotFloor(kind, cap) {
    const now = (typeof performance !== 'undefined' && performance.now) ? performance.now() : Date.now();
    if (now - (S.lastFloorToast || 0) < 1600) return;
    S.lastFloorToast = now;
    if (kind === 'boost') toast(t('admin.ecology.text_053', { v0: r2n(cap), v1: r2n(cap) }), 'bad');
    else toast(t('admin.ecology.text_054', { v0: r2n(cap) }), 'bad');
  }

  // 水深活动带 / 热点几何由生态脚本落库，编辑器只读展示 + 参数微调。

  function freshCfg(key) {
    const preset = fishPresetW.get(key);
    const init = preset ? preset : Math.max(1, Math.round(W_MAX / 2));
    const cfg = { mode: 'global', persistedMode: 'global', weight: clampW(init), color: autoColor(key), touched: false, persisted: false, group: '', zoneEnabled: false, depthBands: [], prefDepth: 0, hotspots: [], sharedHotspots: [] };
    // 给地图新增一条鱼：立刻按本图活跃水层 × 本图最深处换算一份水层数据带上。
    // 水层数据按 (地图,鱼) 独立存 cfg，同名鱼换到别的地图会按那张图另算一份，互不覆盖。
    const def = layerDepthDefaults(key);
    if (def) { cfg.depthBands = def.bands; cfg.prefDepth = def.pref; }
    return cfg;
  }

  // ---------- 交互 ----------
  if (canDraw) {
    stage.addEventListener('contextmenu', (e) => e.preventDefault());
    // 右侧鱼饵页的饵条目可直接拖到地图格：放开即查该饵在此格的鱼情（水域视图同样可用）。
    stage.addEventListener('dragover', (e) => e.preventDefault());
    stage.addEventListener('drop', (e) => {
      e.preventDefault();
      if (!S.imgOk) return;
      const bait = readDragBait(e);
      if (!bait) return;
      const pos = stagePos(e);
      const [wx, wz] = toWorld(pos[0], pos[1]);
      queryCell(Math.floor(wx / CELL), Math.floor(wz / CELL), bait, wx, wz);
    });
    stage.addEventListener('wheel', (e) => { e.preventDefault(); const r = stage.getBoundingClientRect(); zoomAt(e.clientX - r.left, e.clientY - r.top, Math.pow(1.0015, -e.deltaY)); }, { passive: false });
    stage.addEventListener('pointerdown', (e) => {
      if (!S.imgOk) return;
      e.preventDefault();
      try { stage.setPointerCapture(e.pointerId); } catch (err) { /* 忽略失效指针 */ }
      const pos = stagePos(e);
      // 热点编辑：只有左键放点/拖点；中键拖地图；右键不做事。
      if (S.hotspotEdit) {
        if (e.button === 1) { S.stroke = { pan: true, sx: e.clientX, sy: e.clientY, tx: S.view.tx, ty: S.view.ty }; return; }
        if (e.button !== 0) return;
        hotspotDown(pos); drawAll(); return;
      }
      if (isWater) {
        if (e.button === 1) { S.stroke = { pan: true, sx: e.clientX, sy: e.clientY, tx: S.view.tx, ty: S.view.ty }; return; }
        readout.textContent = waterReadout(pos);
        return;
      }
      if (e.button === 1 || S.tool === 'pan') { S.stroke = { pan: true, sx: e.clientX, sy: e.clientY, tx: S.view.tx, ty: S.view.ty }; return; }
      if (S.tool === 'inspect' || S.tool === 'select') {
        if (e.button === 2 || e.altKey) return;
        const [wx, wz] = toWorld(pos[0], pos[1]);
        queryCell(Math.floor(wx / CELL), Math.floor(wz / CELL), null, wx, wz);
        return;
      }
    });
    stage.addEventListener('pointermove', (e) => {
      if (!S.imgOk) return;
      const pos = stagePos(e);
      // 中键拖地图：编辑态也生效，必须先于热点逻辑处理
      const st0 = S.stroke;
      if (st0 && st0.pan) { S.view.tx = st0.tx + (e.clientX - st0.sx); S.view.ty = st0.ty + (e.clientY - st0.sy); applyView(); return; }
      if (S.hotspotEdit) {
        if (hotspotDrag) { hotspotMove(pos); return; }
        // 悬停在可拖动热点上才闪烁；离开就恢复实线。
        const hit = hotspotHit(pos[0], pos[1]);
        const pt = hit ? S.editPoints[hit.idx] : null;
        const next = pt ? { wx: pt.wx, wz: pt.wz } : null;
        const changed = (next ? next.wx !== (S.hoverPt && S.hoverPt.wx) || next.wz !== (S.hoverPt && S.hoverPt.wz) : !!S.hoverPt);
        S.hoverPt = next;
        if (changed) drawActive();
        return;
      }
      const st = S.stroke;
      if (st && st.pan) { S.view.tx = st.tx + (e.clientX - st.sx); S.view.ty = st.ty + (e.clientY - st.sy); applyView(); return; }
      drawAll(pos);
      if (isWater) {
        // 水域只读页不依赖选鱼；状态栏报服务端格数 + 当前格的服务器深度。
        readout.textContent = waterReadout(pos);
      } else {
        const [wx, wz] = toWorld(pos[0], pos[1]);
        const [hx, hz] = hud(wx, wz);
        if (S.tool === 'select' || S.tool === 'inspect') {
          const focus = S.rightTab === 'bait'
            ? (S.baitPage.selected ? t('admin.ecology.text_073', { v0: itemLabel(S.baitPage.selected.item_id, S.baitPage.selected.name_zh) }) : t('admin.ecology.text_074'))
            : (S.active ? t('admin.ecology.text_075', { v0: fishName.get(S.active) || S.active }) : t('admin.ecology.text_076'));
          readout.textContent = t('admin.ecology.text_077', { v0: r0(hx), v1: r0(hz), v2: focus });
        } else {
          readout.textContent = S.active ? t('admin.ecology.text_078', { v0: fishName.get(S.active) || S.active, v1: r0(hx), v2: r0(hz) }) : t('admin.ecology.text_079');
        }
      }
    });
    const finish = () => {
      S.stroke = null;
      if (S.hotspotEdit) hotspotUp();
      drawAll();
    };
    stage.addEventListener('pointerup', finish);
    stage.addEventListener('pointercancel', finish);
    stage.addEventListener('pointerleave', () => { if (!S.stroke) drawAll(); });
    const onKey = (e) => {
      if (document.querySelector('.overlay')) return;
      const tag = (document.activeElement && document.activeElement.tagName) || '';
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || e.ctrlKey || e.metaKey) return;
      const k = e.key.toLowerCase();
      const t = { v: 'select', i: 'inspect' }[k];
      // 水域只读：只剩选择工具。
      if (isWater && t !== 'select') return;
      if (t) { setTool(t); e.preventDefault(); }
    };
    document.addEventListener('keydown', onKey);
    // 离开页面时立即摘掉全局快捷键，避免旧实例在切页后继续改工具状态。
    setPageCleanup(() => {
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('resize', onGaugeResize);
      if (gaugeRO) { gaugeRO.disconnect(); gaugeRO = null; }
      if (stageRO) { stageRO.disconnect(); stageRO = null; }
      // 编辑态的闪烁计时器必须一起清掉，否则切页后旧实例还在重画。
      if (blinkTimer) { clearInterval(blinkTimer); blinkTimer = null; }
      // 解绑 401 回调，避免切页后旧实例的 handler 被后续请求误触发。
      if (session401Handler === markSessionExpired) session401Handler = null;
    });
    // 水域渲染走服务端 depth 蓝渐变，不再做纸图水纹分层（PR-3 只读化后该步骤已移除）。
    img.onload = () => { S.imgOk = true; drawAll(); };
    img.onerror = () => { S.imgOk = false; mapBox.replaceChildren(callout('warn', t('admin.ecology.text_080'))); };
    img.src = webURL('/' + area.texture);
  }

  function setTool(t) {
    S.tool = t;
    for (const [k, b] of Object.entries(toolButtons)) b.classList.toggle('on', k === t);
    stage.style.cursor = t === 'select' ? 'default' : t === 'pan' ? 'grab' : 'crosshair';
    drawAll();
  }

  // 显示/隐藏水域：开=叠加只读水域层并换成详情面板；关=回到鱼群编辑。
  // 两种状态共用同一份内存数据，切换不丢未保存改动。
  function setWaterEdit(on) {
    S.waterEdit = !!on;
    isWater = S.waterEdit;
    S.mode = isWater ? 'water' : 'fish';
    closeInspect();
    paintViewBar();
    renderToolbar();
    // 深度计只属于鱼群视图：水域只读视图不编辑深度带，保留它会白占地图横向空间。
    // .zmap-gauge 作者样式有 display:flex，hidden 属性会被覆盖，必须用 inline display。
    gauge.style.display = isWater ? 'none' : '';
    renderSide();
    // 默认工具：水域只读强制箭头；鱼群页新模型本来就只需箭头。
    setTool('select');
    readout.textContent = isWater ? t('admin.ecology.text_081') : '';
    updateSideStats();
    drawAll();
    refreshInspectIfOpen();
  }

  // ---------- 鱼情浮框：点位鱼 / 该饵的鱼 / 该鱼的适口饵 ----------
  const inspectTierNames = [t('admin.ecology.text_084'), t('admin.ecology.text_085'), t('admin.ecology.text_086'), t('admin.ecology.text_087'), t('admin.ecology.text_088')];
  const inspectTierColors = ['#2ecc71', '#f1c40f', '#ff9f43', '#9ca3af', '#4d96ff'];
  const fmtW = (v) => {
    const n = Number(v);
    return Number.isFinite(n) ? n.toFixed(2) : '0.00';
  };
  const n1 = (v) => (Number.isFinite(Number(v)) ? Number(v).toFixed(1) : '0.0');
  const DRAG_BAIT = 'application/x-rf4-bait';
  function readDragBait(e) {
    try {
      const raw = e.dataTransfer && e.dataTransfer.getData(DRAG_BAIT);
      if (!raw) return null;
      const o = JSON.parse(raw);
      if (!o || !o.item_id) return null;
      return o;
    } catch (_) { return null; }
  }
  let inspectCatalogPromise = null;
  function inspectCellLabel() {
    const ins = S.inspect;
    const [hx, hz] = hud(ins.wx, ins.wz);
    return t('admin.ecology.text_089', { v0: ins.gx, v1: ins.gz, v2: r0(hx), v3: r0(hz) });
  }
  function inspectDropLabel() {
    const ins = S.inspect;
    return t('admin.ecology.text_323', { v0: r1(ins.wx), v1: r1(ins.wz) });
  }
  function ensureInspectCatalog() {
    if (S.baitPage.categories.length) return Promise.resolve();
    if (!inspectCatalogPromise) {
      inspectCatalogPromise = apiRead('/api/bait/categories').then((d) => {
        S.baitPage.categories = d.categories || [];
      }).finally(() => { inspectCatalogPromise = null; });
    }
    return inspectCatalogPromise;
  }
  async function fetchInspectWeights() {
    const ins = S.inspect;
    ins.loading = true;
    // 一昼夜鱼获预期按「当前查询格」算，鱼种/鱼饵两视角都要取；序号避免切格/切视角后旧结果覆盖。
    const expectSeq = ++ins.expectSeq;
    ins.expect = null;
    ins.expectError = '';
    renderInspect();
    try {
      // 真实落点（wx/wz）才是判鱼热点命中用的坐标；gx/gz 只给水深查询，不能用来判热点。
      const q = new URLSearchParams({ loc, gx: String(ins.gx), gz: String(ins.gz), wx: String(ins.wx), wz: String(ins.wz) });
      let url = '/api/fish/bait-drop-weights?';
      const eq = new URLSearchParams({ loc, gx: String(ins.gx), gz: String(ins.gz), wx: String(ins.wx), wz: String(ins.wz) });
      if (ins.view === 'fish') {
        url = '/api/fish/fish-bait-ranks?';
        q.set('fish_key', ins.fishKey);
        eq.set('fish_key', ins.fishKey);
      } else if (ins.view === 'bait' && ins.bait) {
        q.set('bait', ins.bait);
        q.set('cat', String(ins.cat));
        q.set('sub', String(ins.sub));
        eq.set('bait', ins.bait);
      }
      if (eq.has('fish_key') || eq.has('bait')) {
        apiRead('/api/fish/hotspot-catch-expect?' + eq.toString())
          .then((d) => { if (expectSeq === ins.expectSeq) { ins.expect = d; ins.expectError = ''; renderInspect(); } })
          .catch((err) => { if (expectSeq === ins.expectSeq) { ins.expect = null; ins.expectError = errText(err); renderInspect(); } });
      }
      const d = await apiRead(url + q.toString());
      ins.rows = d.rows || [];
      ins.hour = Number(d.hour) || 0;
      ins.active = !!d.active;
      ins.denomFloor = Number(d.denom_floor) || 0;
      ins.denom = Number(d.denom) || 0;
      ins.denomBase = Number(d.denom_base) || 0;
      ins.presentWeight = Number(d.present_weight) || 0;
      ins.totalWeight = Number(d.total_weight) || 0;
      ins.pointWeight = Number(d.point_weight) || 0;
      ins.total = Number(d.total) || 0;
      if (ins.view === 'bait') ins.baitName = itemLabel(ins.bait, d.bait_name || ins.baitName);
      if (ins.view === 'fish') ins.fishName = fishLabel(ins.fishKey, d.fish_name || ins.fishName);
    } catch (e) {
      toast(errText(e), 'bad');
      ins.rows = [];
    } finally {
      ins.loading = false;
      renderInspect();
    }
  }
  // 鱼情面板已固定在左侧一列，不再悬浮，所以取消拖动：标题栏只留关闭按钮。
  // 浮框拖动：只抓标题栏，内容区照常点击/滚动。
  function startInspectDrag(e) {
    if (e.target && e.target.closest && e.target.closest('button')) return;
    const box = inspectBox, ins = S.inspect;
    const rect = box.getBoundingClientRect();
    ins.drag = { sx: e.clientX, sy: e.clientY, left: rect.left, top: rect.top };
    box.style.left = rect.left + 'px';
    box.style.top = rect.top + 'px';
    box.style.right = 'auto';
    try { box.setPointerCapture(e.pointerId); } catch (_) { /* 忽略失效指针 */ }
    const move = (ev) => {
      if (!ins.drag) return;
      const l = Math.max(0, Math.min(window.innerWidth - 80, ins.drag.left + ev.clientX - ins.drag.sx));
      const t = Math.max(0, Math.min(window.innerHeight - 60, ins.drag.top + ev.clientY - ins.drag.sy));
      box.style.left = l + 'px';
      box.style.top = t + 'px';
    };
    const up = () => {
      ins.drag = null;
      box.removeEventListener('pointermove', move);
      box.removeEventListener('pointerup', up);
      box.removeEventListener('pointercancel', up);
    };
    box.addEventListener('pointermove', move);
    box.addEventListener('pointerup', up);
    box.addEventListener('pointercancel', up);
    e.preventDefault();
  }
  // 拖边框改尺寸：n/s 改高、w/e 改宽，角上两个方向同时改；用户拖动后解除 maxHeight。
  const FLOAT_MIN_W = 300, FLOAT_MIN_H = 220;
  function startInspectResize(e, dir) {
    e.stopPropagation();
    e.preventDefault();
    const box = inspectBox;
    const rect = box.getBoundingClientRect();
    box.style.maxHeight = 'none';
    box.style.right = 'auto';
    const sx = e.clientX, sy = e.clientY;
    let left = rect.left, top = rect.top, width = rect.width, height = rect.height;
    try { box.setPointerCapture(e.pointerId); } catch (_) { /* 忽略失效指针 */ }
    const move = (ev) => {
      const dx = ev.clientX - sx, dy = ev.clientY - sy;
      let w = width, h = height, l = left, t = top;
      if (dir.includes('w')) {
        w = Math.min(window.innerWidth - 16, Math.max(FLOAT_MIN_W, width - dx));
        l = Math.max(0, rect.right - w);
      }
      if (dir.includes('e')) {
        w = Math.min(window.innerWidth - l - 8, Math.max(FLOAT_MIN_W, width + dx));
      }
      if (dir.includes('n')) {
        h = Math.min(window.innerHeight - 16, Math.max(FLOAT_MIN_H, height - dy));
        t = Math.max(0, rect.bottom - h);
      }
      if (dir.includes('s')) {
        h = Math.min(window.innerHeight - t - 8, Math.max(FLOAT_MIN_H, height + dy));
      }
      box.style.left = Math.round(l) + 'px';
      box.style.top = Math.round(t) + 'px';
      box.style.width = Math.round(w) + 'px';
      box.style.height = Math.round(h) + 'px';
    };
    const up = () => {
      box.removeEventListener('pointermove', move);
      box.removeEventListener('pointerup', up);
      box.removeEventListener('pointercancel', up);
    };
    box.addEventListener('pointermove', move);
    box.addEventListener('pointerup', up);
    box.addEventListener('pointercancel', up);
  }
  // 拖饵到浮框：直接换成该饵的鱼情，格子不变。
  inspectBox.addEventListener('dragover', (e) => e.preventDefault());
  inspectBox.addEventListener('drop', (e) => {
    e.preventDefault();
    const bait = readDragBait(e);
    if (!bait || !S.inspect.open) return;
    S.inspect.view = 'bait';
    S.inspect.bait = bait.item_id;
    S.inspect.baitName = itemLabel(bait.item_id, bait.name_zh);
    fetchInspectWeights();
    toast(t('admin.ecology.text_090', { v0: S.inspect.baitName }));
  });
  function tierHead(tier, n, unit) {
    return h('div', { style: { marginTop: tier === 0 ? '4px' : '12px' } },
      h('div', { style: { display: 'flex', justifyContent: 'space-between', alignItems: 'center' } },
        h('b', { style: { color: inspectTierColors[tier] }, text: inspectTierNames[tier] }),
        h('span', { class: 'muted small', text: `${n} ${unit}` })),
      h('div', { style: { height: '3px', background: inspectTierColors[tier], borderRadius: '2px', margin: '6px 0 8px' } }));
  }
  // 统一收纳块：编辑器内所有说明文本都用它折叠，summary 底色由 .zmap-note>summary 统一控制。
  // store 决定展开状态记在哪：鱼情浮框用 S.inspect，侧栏说明用 S.noteOpen。
  function noteBlock(title, body, key, store, openByDefault) {
    const bag = store || S.noteOpen;
    const details = h('details', {
      class: 'zmap-note',
      open: (bag[key] === undefined ? !!openByDefault : !!bag[key]) || null,
      ontoggle: (e) => { bag[key] = e.currentTarget.open; },
    });
    details.append(h('summary', {}, title));
    details.append(h('div', { class: 'zmap-note-body' }, body));
    return details;
  }
  function foldBlock(title, openKey, body) {
    return noteBlock(title, body, openKey, S.inspect, false);
  }
  // 浮框是定高 flex 列：说明块必须保留完整内容高度，不能让长列表把它压成一条缝。
  function pinFold(node) {
    if (node) node.style.flexShrink = '0';
    return node;
  }
  function renderInspect() {
    const ins = S.inspect;
    const title = ins.view === 'fish'
      ? t('admin.ecology.text_091', { v0: ins.fishName || ins.fishKey })
      : ins.view === 'bait'
        ? t('admin.ecology.text_092', { v0: ins.baitName || ins.bait })
        : t('admin.ecology.text_093');
    // 标题空白处是拖拽把手；收纳/关闭按钮不触发拖动。
    const listToggleLabel = ins.listCollapsed ? t('admin.ecology.text_322') : t('admin.ecology.text_321');
    const head = h('div', { class: 'zside-head', style: { gap: '8px', cursor: 'move', touchAction: 'none', userSelect: 'none' }, onpointerdown: startInspectDrag },
      h('b', { class: 'grow', text: title }),
      h('button', { type: 'button', class: 'btn ghost sm', title: listToggleLabel, 'aria-label': listToggleLabel, style: { padding: '0 8px', flexShrink: '0' },
        onpointerdown: (e) => e.stopPropagation(), onclick: () => { ins.listCollapsed = !ins.listCollapsed; renderInspect(); } }, listToggleLabel),
      h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_094'), 'aria-label': t('admin.ecology.text_094'), style: { padding: '0 8px', flexShrink: '0' },
        onpointerdown: (e) => e.stopPropagation(), onclick: closeInspect }, svg(SVG.close, 15)));
    // 常驻信息：格子坐标 + 真实落饵点 + 判鱼概率分母（在场鱼基础权重总和）。
    // 不再展示含热点倍率的「真实权重总和」诊断值——分母已改为纯在场鱼基础权重和。
    const info = h('div', { class: 'row', style: { gap: '6px', flexWrap: 'wrap', padding: '6px 12px', borderBottom: '1px solid var(--line)' } },
      badge(inspectCellLabel()),
      badge(inspectDropLabel()),
      badge(t('admin.ecology.text_283', { v0: fmtW(ins.denom) })),
      ins.view === 'fish' ? badge(t('admin.ecology.text_096', { v0: fmtW(ins.pointWeight) })) : null,
      badge(t('admin.ecology.text_097', { v0: ins.hour })));
    // 查询上下文：删掉鱼饵即可回到「本格全部鱼」。
    const ctxChildren = [];
    if (ins.view === 'bait') {
      ctxChildren.push(h('span', { class: 'muted small', text: t('admin.ecology.text_098') }), badge(ins.baitName || ins.bait));
    } else if (ins.view === 'fish') {
      ctxChildren.push(h('span', { class: 'muted small', text: t('admin.ecology.text_099') }), badge(ins.fishName || ins.fishKey));
      // 昼夜习性：晨/昏/夜/日四阶段系数，各用一种底色；当前时段加描边高亮。
      // 系数来自后端 ExportedFishDielWeight，与判鱼同源，不是前端另算。
      const diel = (ins.expect && ins.expect.ok && ins.expect.diel) || [];
      if (diel.length) {
        const phaseColors = { '晨': '#e0a743', '昏': '#b56cd6', '夜': '#5b8def', '日': '#d4c24a' };
        for (const ph of diel) {
          const color = phaseColors[ph.label] || 'var(--accent)';
          ctxChildren.push(h('span', {
            class: 'badge',
            title: t('admin.ecology.text_329', { v0: ph.label, v1: Number(ph.factor).toFixed(2) }),
            style: { background: color + '26', color: color, border: ph.active ? ('1px solid ' + color) : '1px solid transparent', fontWeight: ph.active ? '700' : '400' },
            text: `${ph.label} ×${Number(ph.factor).toFixed(2)}`,
          }));
        }
      }
    } else {
      ctxChildren.push(h('span', { class: 'muted small', text: t('admin.ecology.text_100') }));
    }
    if (ins.view !== 'cell') {
      ctxChildren.push(h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_101'), style: { padding: '0 8px', marginLeft: 'auto' }, onclick: () => {
        ins.view = 'cell'; ins.bait = ''; ins.baitName = ''; ins.fishKey = ''; ins.fishName = '';
        fetchInspectWeights();
      } }, t('admin.ecology.text_102')));
    }
    const ctx = h('div', { class: 'row', style: { gap: '6px', alignItems: 'center', padding: '6px 12px', flexWrap: 'wrap', background: 'var(--surface-2)' } }, ...ctxChildren);

    // 一昼夜鱼获预期默认展开并放在长列表上方，避免被列表挤出可视区。
    // 逐格独立计算，不列杂鱼；落点在热点内、热点外、活动区外会得到各自的数值。
    let expectFold = null;
    if (ins.view === 'fish' || ins.view === 'bait') {
      const isFish = ins.view === 'fish';
      const exp = ins.expect;
      if (!exp) {
        // 请求失败时不再永远是「正在估算」：给出失败原因和重试入口。
        const body = ins.expectError
          ? h('div', { class: 'muted small', style: { padding: '4px 0 0' } },
              h('div', { text: t('admin.ecology.text_320', { v0: ins.expectError }) }),
              h('button', { type: 'button', class: 'btn ghost sm', style: { marginTop: '5px' },
                onclick: () => fetchInspectWeights() }, t('admin.waters.t1334')))
          : h('div', { class: 'muted small', style: { padding: '4px 0 0' },
              text: isFish ? t('admin.ecology.text_103') : t('admin.ecology.text_104') });
        expectFold = pinFold(foldBlock(t('admin.ecology.text_112'), 'expectOpen', body));
      } else if (exp.ok) {
        const segLine = (label, seg) => h('div', { style: { flex: '1', minWidth: '126px' } },
          h('div', { class: 'muted small', text: `${label} ${seg.hours}h` }),
          h('div', { class: 'mono', text: t('admin.ecology.text_105', { v0: n1(seg.target), v1: n1(seg.share_pct) }) }));
        const targetName = isFish ? fishLabel(exp.fish_key, exp.fish_name) : itemLabel(exp.bait, exp.bait_name);
        const detail = isFish
          ? t('admin.ecology.text_106', { v0: exp.cell_in_hotspot ? t('admin.ecology.text_107', { v0: exp.effective_boost, v1: exp.cell_factor }) : t('admin.ecology.text_108'), v1: itemLabel(exp.bait, exp.bait_name) })
          : t('admin.ecology.text_109', { v0: exp.cell_in_hotspot ? t('admin.ecology.text_110', { v0: exp.hotspot_count }) : t('admin.ecology.text_111') });
        expectFold = pinFold(foldBlock(t('admin.ecology.text_112'), 'expectOpen',
          h('div', {},
            h('div', { style: { paddingTop: '6px' } },
              h('span', { class: 'muted small', text: t('admin.ecology.text_113', { v0: targetName, v1: tr(exp.method), v2: exp.rods }) })),
            h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap', marginTop: '6px' } },
              segLine(t('admin.ecology.text_114'), exp.day), segLine(t('admin.ecology.text_115'), exp.night)),
            h('div', { class: 'muted', style: { fontSize: '11px', marginTop: '5px' },
              text: t('admin.ecology.text_118', { v0: exp.cell[0], v1: exp.cell[1], v2: detail, v3: tr(exp.note || '') }) }))));
      }
    }

    const items = [];
    if (ins.loading) {
      items.push(callout('info', t('admin.ecology.text_119')));
    } else if (!ins.rows.length) {
      items.push(callout('warn', ins.view === 'fish' ? t('admin.ecology.text_120') : ins.view === 'bait' ? t('admin.ecology.text_121') : t('admin.ecology.text_122')));
    } else if (ins.view === 'fish') {
      // 鱼种视角：这条鱼会吃的全部鱼饵，按好/中/差三档排名，附饵效参数。
      if (ins.pointWeight <= 0) items.push(callout('warn', t('admin.ecology.text_123')));
      for (let tier = 0; tier < 3; tier++) {
        const group = ins.rows.filter((r) => r.tier === tier);
        if (!group.length) continue;
        items.push(tierHead(tier, group.length, t('admin.ecology.text_124')));
        for (const row of group) {
          items.push(h('div', { class: 'list-item', style: { padding: '8px 10px', gap: '10px', alignItems: 'center', borderBottom: '1px solid var(--line)' } },
            h('div', { class: 'grow', style: { minWidth: 0 } },
              h('div', { class: 'small', text: `${itemLabel(row.item_id, row.name_zh)} · ${tr(row.category_name)}${row.sub_label && row.sub_label !== '其他' ? '/' + tr(row.sub_label) : ''}` }),
              h('div', { class: 'muted', style: { fontSize: '11px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' },
                text: t('admin.ecology.text_125', { v0: row.item_id, v1: row.evidence_tier, v2: Number(row.official_pct).toFixed(1), v3: row.strength, v4: tr(row.reason || '') }) })),
            h('div', { style: { textAlign: 'right', flex: 'none' } },
              h('div', { class: 'mono small', title: t('admin.ecology.text_126'),
                text: t('admin.ecology.text_127', { v0: row.diet_strength !== undefined ? Number(row.diet_strength).toFixed(2) : '—', v1: row.diet_label ? t('admin.common.parenthesized_label', { label: tr(row.diet_label) }) : '' }) }),
              h('div', { class: 'muted small', text: t('admin.ecology.text_128', { v0: fmtW(row.real_weight !== undefined ? row.real_weight : row.weight), v1: Number(row.share).toFixed(1) }) }))));
        }
      }
      if (ins.total > ins.rows.length) items.push(callout('info', t('admin.ecology.text_129', { v0: ins.total })));
    } else {
      // 点位鱼 / 鱼饵视角：按好/中/差/不吃/在场分组列鱼。
      const tierCount = ins.view === 'bait' ? 4 : 5;
      for (let tier = 0; tier < tierCount; tier++) {
        const group = ins.rows.filter((r) => r.tier === tier);
        if (!group.length) continue;
        items.push(tierHead(tier, group.length, t('admin.ecology.text_130')));
        for (const row of group) {
          items.push(h('div', { class: 'list-item', style: { padding: '8px 10px', gap: '10px', alignItems: 'center', borderBottom: '1px solid var(--line)' } },
            h('div', { class: 'grow', style: { minWidth: 0 } },
              h('div', { class: 'small', text: `${fishLabel(row.fish_key, row.fish_name)}${row.active ? t('admin.ecology.text_131') : ''}` }),
              h('div', { class: 'muted', style: { fontSize: '11px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: `${row.fish_key} · ${tr(row.reason || '')}` })),
            h('div', { style: { textAlign: 'right', flex: 'none' } },
              h('div', { class: 'mono small', text: t('admin.ecology.text_132', { v0: fmtW(row.real_weight !== undefined ? row.real_weight : row.weight) }) }),
              // 「基础」展示纸面基础权重（不含热点倍率），不能拿热点权重冒充基础——否则会出现「基础」比「真实权重」还高的倒挂。
              h('div', { class: 'muted small', text: t('admin.ecology.text_133', { v0: Number(row.share).toFixed(1), v1: row.base_weight !== undefined && Math.abs(Number(row.base_weight) - Number(row.real_weight)) > 1e-9 ? t('admin.ecology.text_134', { v0: fmtW(row.base_weight) }) : '' }) }))));
        }
      }
    }
    const list = ins.listCollapsed
      ? h('div', { class: 'muted small', style: { padding: '8px 12px' }, text: t('admin.ecology.text_322') })
      : h('div', { style: { overflow: 'auto', flex: '1', minHeight: 0, margin: '8px 12px' } }, ...items);
    let helpText;
    if (ins.view === 'fish') {
      helpText = t('admin.ecology.text_135', { v0: fmtW(ins.denom), v1: fmtW(ins.denomBase) });
    } else if (ins.view === 'bait') {
      helpText = t('admin.ecology.text_136', { v0: fmtW(ins.denom), v1: fmtW(ins.denomBase), v2: fmtW(ins.totalWeight), v3: fmtW(ins.presentWeight) });
    } else {
      helpText = t('admin.ecology.text_137', { v0: fmtW(ins.denom), v1: fmtW(ins.denomBase), v2: ins.denomFloor > 0 ? t('admin.ecology.text_138', { v0: fmtW(ins.denomFloor) }) : t('admin.ecology.text_139'), v3: ins.rows.some((r) => r.active) ? t('admin.ecology.text_140') : '', v4: fmtW(ins.presentWeight) });
    }
    const help = pinFold(foldBlock(t('admin.ecology.text_284'), 'helpOpen', h('div', { class: 'help', text: helpText })));
    // 鱼获块固定在列表上方：即使列表很长，用户也能第一眼看到数值或失败/重试入口。
    inspectBox.replaceChildren(...[head, info, ctx, expectFold, list, help].filter(Boolean), ...inspectHandles);
  }
  // 用鼠标箭头 / 鱼情工具点格，或从右侧拖饵到地图格：打开同一个浮框。
  async function queryCell(gx, gz, baitOverride, wx, wz) {
    if (S.water.size > 0 && !S.water.has(cellKey(gx, gz))) { toast(t('admin.ecology.text_141'), 'bad'); return; }
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; await flushAutoSave(); }
    const ins = S.inspect;
    ins.gx = gx; ins.gz = gz;
    ins.wx = Number.isFinite(wx) ? wx : (gx + 0.5) * CELL;
    ins.wz = Number.isFinite(wz) ? wz : (gz + 0.5) * CELL;
    ins.open = true; ins.rows = [];
    ins.cat = S.baitPage.cat; ins.sub = S.baitPage.sub;
    if (baitOverride) {
      ins.view = 'bait'; ins.bait = baitOverride.item_id; ins.baitName = itemLabel(baitOverride.item_id, baitOverride.name_zh);
    } else if (S.rightTab === 'bait' && S.baitPage.selected) {
      const b = S.baitPage.selected;
      ins.view = 'bait'; ins.bait = b.item_id; ins.baitName = itemLabel(b.item_id, b.name_zh);
    } else if (S.rightTab === 'fish' && S.active) {
      ins.view = 'fish'; ins.fishKey = S.active; ins.fishName = fishName.get(S.active) || S.active;
    } else {
      ins.view = 'cell'; ins.bait = ''; ins.baitName = ''; ins.fishKey = ''; ins.fishName = '';
    }
    inspectBox.style.display = 'flex';
    inspectBox.style.flexDirection = 'column';
    renderInspect();
    await fetchInspectWeights();
  }
  function closeInspect() {
    S.inspect.open = false;
    inspectBox.style.display = 'none';
  }

  // ---------- 左侧权重/参数栏（原右侧栏）----------
  const side = h('div', { class: 'card zmap-side' });
  sideSlot.appendChild(side);
  let statsEl;
  let drawWaterPanel = () => {};
  // 会话过期标记：401 时 core.api 已清 token，而编辑器这个带草稿保护的侧页不会
  // 重建 DOM。若继续把空数组当正常数据渲染，满屏「未配置」/权重默认值会被误读成
  // 「本图没数据」。置位后在统计栏显式提示重新登录，避免伪装成空数据。
  let sessionExpired = false;
  function markSessionExpired() {
    sessionExpired = true;
    sessionBanner.hidden = false;
    updateSideStats();
  }
  // 只读请求拿到 401 时 core 不再清 token/关侧页；由 apiRead 统一回调这里，
  // 保留当前 DOM 与草稿，只把横幅和重新登录按钮显示出来。
  session401Handler = markSessionExpired;
  function updateSideStats() {
    if (!statsEl) return;
    if (sessionExpired) {
      statsEl.textContent = t('admin.api.session_expired');
      renderGauge();
      return;
    }
    const n = S.cfg.size;
    const zones = [...S.cfg.values()].reduce((a, c) => a + activeHotspotCount(effectiveHotspotsOf(c)), 0);
    // text_142 文案有四个占位符：{v0} 条鱼 · 活动 {v1} 格 · 热点 {v2} 格 · 水域 {v3} 格。
    // 旧调用只传三个且错位（把热点数填进「活动格」、水域格数填进「热点格」），
    // 漏掉的 v3 直接显示成字面量 {V3}。按文案顺序补齐四个参数。
    // 新模型没有逐格 cells 数组：活动格按每条鱼的深度带 × 本图水域直方图估算，
    // 与下方休眠预算的 actCells 同口径（区域鱼只数带内格，其余鱼数全部水域格）。
    const actCells = [...S.cfg.values()].reduce((sum, c) => {
      if (c.mode !== 'area') return sum + S.water.size;
      let k = 0;
      for (const v of S.water.values()) {
        const d = Number(v.depth);
        if (d > 0 && (c.depthBands || []).some((b) => d >= Math.min(b[0], b[1]) && d <= Math.max(b[0], b[1]))) k++;
      }
      return sum + k;
    }, 0);
    statsEl.textContent = t('admin.ecology.text_142', { v0: n, v1: actCells, v2: zones, v3: S.water.size });
    renderGauge();
  }

  // ── 深度计：竖排标尺 + load 条，窄条、高度顶满主视图 ──
  // 顶端 0 = 水面，底端 = 这张图自己的最深处（/api/fish/water 的 max_depth），
  // 刻度按本图水深自动取整（4 m 的河不会画成 0–255 m 的尺子）；刻度不依赖选鱼，进页面就对。
  // 高度分三档，每档各占 1/3：浅水 0–15%、中层 15–50%、深水 50–100%。
  // 这样浅水那一两米能占满三分之一屏高，刻度画得开，而不是把水深均分三份。
  // 蓝色 load 条是选中鱼的水深活动带；上/下两根横条调广度，白色高亮横条调最爱水层。
  // 没选鱼时只留空刻度盘；文字说明收进「?」浮层，展开不挤压主视图。
  const gauge = h('div', { class: 'zmap-gauge' });
  // 顶端两个重置按钮，平铺在深度计最上方（不再压在标尺上、也不再藏进 ? 浮层）：
  //   · 单鱼重置：只把当前这条鱼在本地图的活动水层恢复成静态版本，不碰同图别的鱼、不碰别的地图；
  //   · 全部重置：把当前选中的所有鱼一次性恢复成静态版本。
  // 两个按钮竖排在 88px 窄条顶部，标尺区另起一个相对定位容器，互不遮挡。
  const gaugeResetOneBtn = h('button', { type: 'button', class: 'btn ghost sm zmap-gauge-reset',
    title: t('admin.ecology.text_330'), onclick: () => resetDepthForActive() }, t('admin.ecology.text_335'));
  const gaugeResetBtn = h('button', { type: 'button', class: 'btn ghost sm zmap-gauge-reset',
    title: t('admin.ecology.text_331'), onclick: () => resetDepthToStatic() }, t('admin.ecology.text_336'));
  const gaugeTop = h('div', { class: 'zmap-gauge-top' }, gaugeResetOneBtn, gaugeResetBtn);
  // 标尺区：track/vals/ticks 都相对这个容器绝对定位（top:8 / bottom:8），
  // 于是 depthToY、GAUGE_TRACK_TOP 等换算完全不用改。
  const gaugeScale = h('div', { class: 'zmap-gauge-scale' });
  const gaugeTrack = h('div', { class: 'zmap-gauge-track' });
  // 每条选中鱼都在竖条上画自己的活动带 + 最爱线（用该鱼的设计颜色）；
  // 数字只给当前鱼，多选时不至于把刻度区糊成一片。
  const gaugeVals = h('div', { class: 'zmap-gauge-vals' });
  const gaugeTicks = h('div', { class: 'zmap-gauge-ticks' });
  const gaugeInfo = h('div', { class: 'zmap-gauge-info' });
  const gaugeHelp = h('details', { class: 'zmap-gauge-help' },
    h('summary', { title: t('admin.ecology.text_291'), 'aria-label': t('admin.ecology.text_291') }, '?'),
    h('div', { class: 'zmap-gauge-pop' }, gaugeInfo));
  gaugeScale.append(gaugeTrack, gaugeVals, gaugeTicks, gaugeHelp);
  gauge.append(gaugeTop, gaugeScale);
  // 深度计紧贴在主视图左边缘（左侧一列的最后一段）。
  leftBar.appendChild(gauge);
  // 视口高度变了要重排刻度（刻度按像素算位置）；竖条自身尺寸变化（首次布局）也要重排。
  const onGaugeResize = () => { gaugeTickKey = ''; renderGauge(); };
  window.addEventListener('resize', onGaugeResize);
  let gaugeRO = null;
  let gaugeROH = 0;
  if (typeof ResizeObserver === 'function') {
    gaugeRO = new ResizeObserver(() => {
      if (Math.abs((gaugeTrack.clientHeight || 0) - (gaugeROH || 0)) < 2) return;
      gaugeROH = gaugeTrack.clientHeight || 0;
      gaugeTickKey = '';
      renderGauge();
    });
    gaugeRO.observe(gaugeTrack);
  }

  function trackH() { return gaugeTrack.clientHeight || 240; }
  // 底端刻度 = 本图最深处，唯一来源是服务端 /api/fish/water 的 max_depth。
  // 没有真实水深时返回 0：既不能画假的 20 m 尺子（几米深的河会显示成几十米），
  // 也不能让任何换算路径用兜底值落库。renderGauge 在 0 时只显示「水深未加载」。
  function gaugeMaxDepth() { return S.mapMaxDepth > 0 ? S.mapMaxDepth : 0; }
  // 三档边界（占最大深度的比例）：浅水 / 中层 / 深水。
  const GAUGE_ZONES = [0, 0.15, 0.5, 1];
  // 竖条在容器内的上/下内缩（与 .zmap-gauge-track 的 top/bottom:8px 对应）。
  const GAUGE_TRACK_TOP = 8;
  // 水深 → 纵坐标：三档各占 1/3 高度，档内线性。
  function depthToY(d, maxD) {
    const H = trackH();
    const t = Math.max(0, Math.min(1, d / maxD));
    for (let i = 0; i < 3; i++) {
      const lo = GAUGE_ZONES[i], hi = GAUGE_ZONES[i + 1];
      if (t <= hi || i === 2) {
        const y0 = (H * i) / 3, segH = H / 3;
        return y0 + Math.max(0, Math.min(1, (t - lo) / Math.max(1e-6, hi - lo))) * segH;
      }
    }
    return H;
  }
  function yToDepth(y, maxD) {
    const H = trackH();
    const segH = H / 3;
    const i = Math.max(0, Math.min(2, Math.floor(y / segH)));
    const lo = GAUGE_ZONES[i], hi = GAUGE_ZONES[i + 1];
    const frac = Math.max(0, Math.min(1, (y - segH * i) / segH));
    return (lo + (hi - lo) * frac) * maxD;
  }
  // 刻度步长候选：从 1 cm 起，够不上再加粗。浮钓在 0.18–2 m 内几乎每厘米都不同，必须细到 cm。
  const TICK_STEPS = [0.01, 0.02, 0.025, 0.05, 0.1, 0.2, 0.25, 0.5, 1, 2, 2.5, 5, 10, 20, 25, 50, 100];
  // 在 spanM 米占 px 像素的那一档里，挑「一格至少 minPx 像素」的最小步长。
  function pickStep(spanM, px, minPx) {
    if (!(spanM > 0) || !(px > 0)) return 1;
    for (const s of TICK_STEPS) if ((s / spanM) * px >= minPx) return s;
    return TICK_STEPS[TICK_STEPS.length - 1];
  }
  let gaugeTickKey = '';
  // 刻度标签：最多两位小数、去掉多余的 0（0.18 / 0.5 / 1 / 26）。
  const fmtTick = (v) => {
    const n = Math.round(v * 100) / 100;
    if (Math.abs(n - Math.round(n)) < 1e-6) return String(Math.round(n));
    return n.toFixed(2).replace(/0+$/, '').replace(/\.$/, '');
  };
  // 活动带/最爱水层的读数：固定两位小数。
  const fmtDepth = (v) => (Math.round(v * 100) / 100).toFixed(2);
  // 刻度：三档各自算「细刻度步长」和「写数字的步长」，浅水档细到厘米；
  // 档边界永远带标签（先占位），其余刻度太挤就只画线不写字。
  function renderGaugeTicks(maxD) {
    const key = maxD + '@' + Math.round(trackH());
    if (key === gaugeTickKey) return;
    gaugeTickKey = key;
    const H = trackH();
    const items = [];
    const labelYs = [];
    // strong=画粗线（档边界与带数字的刻度）；label=写字（太挤就跳过）。
    const add = (d, strong, label) => {
      const y = depthToY(d, maxD);
      let show = !!label;
      if (show && labelYs.some((ly) => Math.abs(ly - y) < 12)) show = false;
      if (show) labelYs.push(y);
      items.push(h('div', { class: 'zmap-gauge-tick' + (strong ? ' edge' : ''), style: { top: y + 'px' } },
        h('i'), show ? h('span', { text: fmtTick(d) }) : null));
    };
    const edges = [0, GAUGE_ZONES[1] * maxD, GAUGE_ZONES[2] * maxD, maxD];
    edges.forEach((d) => add(d, true, true));
    // 2) 每档内部：细刻度只画线，带数字的粗刻度另算步长；浅水档自然细到厘米。
    for (let i = 0; i < 3; i++) {
      const dLo = GAUGE_ZONES[i] * maxD, dHi = GAUGE_ZONES[i + 1] * maxD;
      const px = H / 3;
      // 细刻度只要 1.9px 间距就画（浅水档因此能细到 1 cm），带数字的刻度要 16px。
      const minor = pickStep(dHi - dLo, px, 1.9);
      const major = Math.max(minor, pickStep(dHi - dLo, px, 16));
      for (let d = Math.ceil((dLo + minor * 0.5) / minor) * minor; d < dHi - 1e-9; d += minor) {
        const onMajor = Math.abs(d / major - Math.round(d / major)) < 1e-6;
        add(d, onMajor, onMajor);
      }
    }
    gaugeTicks.replaceChildren(...items);
  }
  function activeCfg() { return S.active ? S.cfg.get(S.active) : null; }
  // 两位小数的米数（与后端 float64 厘米精度一致）。
  const round2 = (v) => Math.round(v * 100) / 100;
  // 静态原始水层：鱼饵偏好表（/api/bait/prefs 的 layer=[min,pref,max]，0=水面 1=水底）。
  // 这是只读静态数据，编辑器的默认值与「重置深度」都以它为准，绝不回写。
  function staticLayer(key) { return S.habitLayer.get(key) || null; }
  // 本图默认水层数据（唯一换算口径）：静态活跃水层 [min,pref,max]（0~1 比例）× 本图最深处 maxD
  // → 活动带 [min×maxD, max×maxD] + 最爱水深 pref×maxD（夹在带内），全部两位小数。
  // 新增鱼预填、深度计兜底显示、「重置深度」三处共用，保证存进 cfg 的值与界面显示同一口径。
  // 返回 null 表示该鱼没有静态水层数据（调用方自己兜底）。
  function layerDepthDefaults(key) {
    const lay = staticLayer(key);
    if (!lay) return null;
    // 本图最大水深还没落库时绝不换算：历史上固定兜底 20 曾把静态比例乘成
    // [1,N] 米的浅水档并被自动保存，这是全库浅水档被批量写坏的直接原因。
    if (!(S.mapMaxDepth > 0)) return null;
    const maxD = gaugeMaxDepth();
    const lo = round2(Math.max(0.01, Math.min(maxD, lay[0] * maxD)));
    const hi = round2(Math.max(lo + 0.01, Math.min(maxD, lay[2] * maxD)));
    const pref = round2(Math.max(lo, Math.min(hi, lay[1] * maxD)));
    return { bands: [[lo, hi]], pref };
  }
  // 活动带：优先用编辑器存的值；没有就用本图默认换算；再没有给个浅水兜底。
  function gaugeBandOf(cfg, maxD, key) {
    if (cfg && cfg.depthBands && cfg.depthBands[0]) return cfg.depthBands[0];
    const def = layerDepthDefaults(key);
    if (def) return def.bands[0];
    const hi = round2(Math.max(0.5, Math.min(maxD, maxD * 0.15)));
    return [0.2, hi > 0.2 ? hi : round2(Math.min(maxD, 0.5))];
  }
  // 最爱水层：编辑器存过就用存的（夹在带内）；没存过就按静态 layer 在静态带里的相对位置
  // 映射到当前活动带。这与 layerDepthDefaults 的 pref=layer[1]×maxD 数学等价（静态带就是
  // [min×maxD,max×maxD]），区别只在 band 被手动改过、和静态原带不一致时按相对位置跟随。
  function gaugePrefOf(cfg, band, key) {
    const lo = Math.min(band[0], band[1]), hi = Math.max(band[0], band[1]);
    if (cfg && cfg.prefDepth > 0) return round2(Math.max(lo, Math.min(hi, cfg.prefDepth)));
    const lay = staticLayer(key);
    if (!lay) return round2((lo + hi) / 2);
    const span = lay[2] - lay[0];
    const rel = span > 1e-6 ? (lay[1] - lay[0]) / span : 0.5;
    return round2(lo + Math.max(0, Math.min(1, rel)) * (hi - lo));
  }
  // 选中的鱼（没选时退回当前鱼）。
  function gaugeKeys() {
    if (S.sel.size) return [...S.sel];
    return S.active ? [S.active] : [];
  }
  function renderGauge() {
    const maxD = gaugeMaxDepth();
    // 本图水深还没拿到：不画尺子、不画活动带，明确告知；绝不退回固定 20 m。
    if (!(maxD > 0)) {
      gaugeTickKey = '';
      gaugeTicks.replaceChildren();
      gaugeTrack.replaceChildren();
      gaugeVals.replaceChildren();
      gaugeInfo.replaceChildren(h('div', { text: t('admin.ecology.text_334') }));
      return;
    }
    renderGaugeTicks(maxD);
    const keys = gaugeKeys();
    const activeKey = S.active && keys.includes(S.active) ? S.active : keys[keys.length - 1];
    const bands = [];
    const vals = [];
    const info = [];
    for (const key of keys) {
      const cfg = S.cfg.get(key);
      const band = gaugeBandOf(cfg, maxD, key);
      const pref = gaugePrefOf(cfg, band, key);
      const [r, gg, b] = hexToRgb(zoneColor(key));
      const yLo = depthToY(band[0], maxD), yHi = depthToY(band[1], maxD), yP = depthToY(pref, maxD);
      const sqlid = `rgb(${r},${gg},${b})`;
      bands.push(h('div', { class: 'zmap-gauge-band', style: {
        top: yLo + 'px', height: Math.max(2, yHi - yLo) + 'px', background: `rgba(${r},${gg},${b},.42)` } }));
      bands.push(h('div', { class: 'zmap-gauge-bar lo', style: { top: yLo + 'px', background: sqlid, boxShadow: `0 0 6px rgba(${r},${gg},${b},.8)` } }));
      bands.push(h('div', { class: 'zmap-gauge-bar hi', style: { top: yHi + 'px', background: sqlid, boxShadow: `0 0 6px rgba(${r},${gg},${b},.8)` } }));
      // 最爱水层固定白色：与鱼色无关，多选也不会和活动带上下沿混淆。
      bands.push(h('div', { class: 'zmap-gauge-bar pref', style: { top: yP + 'px' } }));
      if (key === activeKey) {
        // 只给当前鱼写数字：多选时其余鱼只留颜色带，避免数字互相重叠。
        const label = (y, text, cls, color) => vals.push(h('div', { class: 'zmap-gauge-val' + (cls ? ' ' + cls : ''), style: { top: (y + GAUGE_TRACK_TOP) + 'px', color: color || sqlid }, text }));
        label(yLo, fmtDepth(band[0]));
        label(yHi, fmtDepth(band[1]));
        label(yP, fmtDepth(pref), 'pref', '#fff');
      }
      if (key === activeKey) {
        const lay = staticLayer(key);
        info.push(h('div', { style: { marginTop: '4px' }, text: t('admin.ecology.text_292', {
          v0: fmtDepth(band[0]), v1: fmtDepth(band[1]), v2: maxD }) }));
        info.push(h('div', { style: { opacity: lay ? '0.9' : '0.5', marginTop: '2px' }, text: lay
          ? t('admin.ecology.text_293', {
            v0: fmtDepth(lay[0] * maxD), v1: fmtDepth(lay[1] * maxD), v2: fmtDepth(lay[2] * maxD) })
          : t('admin.ecology.text_294') }));
      }
    }
    gaugeTrack.replaceChildren(...bands);
    gaugeVals.replaceChildren(...vals);
    gaugeInfo.replaceChildren(...(keys.length
      ? [h('div', { text: t('admin.ecology.text_291') }), ...info,
        keys.length > 1 ? h('div', { class: 'muted', style: { marginTop: '2px' }, text: t('admin.ecology.text_299', { v0: keys.length }) }) : null].filter(Boolean)
      : [h('div', { text: t('admin.ecology.text_291') })]));
  }
  // 重置深度：把选中鱼的带子/最爱水层恢复成鱼饵偏好里的静态原始值（只是一次覆盖写，不动静态表）。
  function resetDepthToStatic() {
    const keys = gaugeKeys();
    let n = 0;
    for (const key of keys) {
      const def = layerDepthDefaults(key);
      const cfg = S.cfg.get(key);
      if (!def || !cfg) continue;
      cfg.depthBands = def.bands.map((b) => [b[0], b[1]]);
      cfg.prefDepth = def.pref;
      cfg.touched = true;
      n += 1;
    }
    if (!n) { toast(t('admin.ecology.text_300'), 'bad'); return; }
    markDirty();
    renderGauge();
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
    void flushAutoSave();
    toast(t('admin.ecology.text_301', { v0: n }));
  }
  // 单鱼重置：只把当前这条鱼在本地图的活动水层恢复成静态版本。
  // 严格限定 (loc, fish_key)：不遍历选中集、不碰其它鱼、不碰别的地图、不回写静态表。
  function resetDepthForActive() {
    const key = S.active;
    if (!key) { toast(t('admin.ecology.text_332'), 'bad'); return; }
    const def = layerDepthDefaults(key);
    const cfg = S.cfg.get(key);
    if (!def || !cfg) { toast(t('admin.ecology.text_300'), 'bad'); return; }
    cfg.depthBands = def.bands.map((b) => [b[0], b[1]]);
    cfg.prefDepth = def.pref;
    cfg.touched = true;
    markDirty();
    renderGauge();
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
    void flushAutoSave();
    toast(t('admin.ecology.text_333', { v0: key }));
  }
  let gaugeDrag = null;
  // 活跃水层 + 钓法：都来自 /api/bait/prefs（layer 取自 fish_ecology 的 layer_min/pref/max，
  // lure_ok = diet.lure≥0.30）。这是静态原始数据，编辑器只读，不回写。
  async function loadHabitLayers() {
    try {
      const res = await apiRead('/api/bait/prefs?limit=2000');
      const rows = (res && (res.rows || res)) || [];
      S.habitLayer = new Map();
      S.lureOk = new Map();
      S.lureMain = new Map();
      for (const r of rows) {
        if (!r || !r.fish_key) continue;
        if (Array.isArray(r.layer) && r.layer.length === 3) {
          S.habitLayer.set(r.fish_key, r.layer.map((v) => Math.max(0, Math.min(1, Number(v) || 0))));
        }
        S.lureOk.set(r.fish_key, !!r.lure_ok);
        // 路亚是否为最大食性项：只有真才画方块。
        S.lureMain.set(r.fish_key, !!r.lure_main);
      }
      renderGauge();
    } catch (e) { /* 只影响水层提示，失败不影响编辑 */ }
  }
  // 深度计拖拽：点横条 = 拖那根条；点蓝条内部 = 整条活动带一起移；点空白 = 拖最近的一端。
  gaugeTrack.addEventListener('pointerdown', (e) => {
    const cfg = activeCfg();
    if (!cfg) return;
    // 本图最大水深还没加载时禁止拖拽：没有真实尺子就无法换算，
    // 绝不拿假刻度算进 cfg 落库，重演 [1,N] 浅水档批量写坏的事故。
    if (!(S.mapMaxDepth > 0)) { toast(t('admin.ecology.text_334'), 'bad'); return; }
    const key = S.active;
    const rect = gaugeTrack.getBoundingClientRect();
    const maxD = gaugeMaxDepth();
    const y = Math.max(0, Math.min(trackH(), e.clientY - rect.top));
    const d = yToDepth(y, maxD);
    const band = gaugeBandOf(cfg, maxD, key).map(Number);
    const pref = gaugePrefOf(cfg, band, key);
    // 命中容差按像素算（4px 折算成米），窄条也能点得准。
    const tol = Math.max(0.05, (maxD * 4) / Math.max(1, trackH()));
    if (Math.abs(d - pref) <= tol) gaugeDrag = { mode: 'pref', pref };
    else if (Math.abs(d - band[0]) <= tol) gaugeDrag = { mode: 'lo', lo: band[0], hi: band[1], pref };
    else if (Math.abs(d - band[1]) <= tol) gaugeDrag = { mode: 'hi', lo: band[0], hi: band[1], pref };
    else if (d > band[0] && d < band[1]) gaugeDrag = { mode: 'band', grab: d, lo: band[0], hi: band[1], pref };
    else gaugeDrag = { mode: Math.abs(d - band[0]) <= Math.abs(d - band[1]) ? 'lo' : 'hi', lo: band[0], hi: band[1], pref };
    gauge.setAttribute('data-drag', gaugeDrag.mode);
    gaugeTrack.setPointerCapture(e.pointerId);
    applyGaugeDrag(y);
  });
  gaugeTrack.addEventListener('pointermove', (e) => {
    if (!gaugeDrag) return;
    const rect = gaugeTrack.getBoundingClientRect();
    applyGaugeDrag(Math.max(0, Math.min(trackH(), e.clientY - rect.top)));
  });
  // 松手即落库：不再等 700ms 防抖，避免拖完关页丢改动。
  const endGaugeDrag = () => {
    const was = !!gaugeDrag;
    gaugeDrag = null;
    gauge.removeAttribute('data-drag');
    if (!was) return;
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
    void flushAutoSave();
  };
  gaugeTrack.addEventListener('pointerup', endGaugeDrag);
  gaugeTrack.addEventListener('pointercancel', endGaugeDrag);
  function applyGaugeDrag(y) {
    const cfg = activeCfg();
    if (!cfg || !gaugeDrag) return;
    if (!(S.mapMaxDepth > 0)) return; // 双保险：无真实水深绝不换算落库
    const maxD = gaugeMaxDepth();
    const d = yToDepth(y, maxD);
    const MIN_W = 0.01;   // 带子最小宽度 1 cm
    let band = gaugeBandOf(cfg, maxD, S.active).map(Number);
    // 只要改了带子，就把「当前显示的最爱水层」落成实体值再夹回带内。
    // 否则没存过 prefDepth 的鱼每次都按静态值重算，看起来就像跳到带中心/带边上。
    const materializePref = () => {
      if (!(cfg.prefDepth > 0)) cfg.prefDepth = round2(gaugeDrag.pref);
    };
    const clampPref = (b) => {
      const lo = Math.min(b[0], b[1]), hi = Math.max(b[0], b[1]);
      materializePref();
      cfg.prefDepth = round2(Math.max(lo, Math.min(hi, cfg.prefDepth)));
    };
    if (gaugeDrag.mode === 'pref') {
      // 最爱水层条：只改这一层，且只能落在活动带内部。
      const lo = Math.min(band[0], band[1]), hi = Math.max(band[0], band[1]);
      cfg.prefDepth = round2(Math.max(lo, Math.min(hi, d)));
    } else if (gaugeDrag.mode === 'band') {
      // 拖蓝条内部：整条带一起平移，宽度不变；最爱水层跟着「带子实际挪动的距离」走。
      // 基准值取按下瞬间那一根（gaugeDrag.pref），不能读当前 cfg，否则每帧都会再叠加一次 delta。
      const width = Math.max(MIN_W, round2(gaugeDrag.hi - gaugeDrag.lo));
      const delta = round2(d - gaugeDrag.grab);
      const lo = round2(Math.max(0.01, Math.min(Math.max(0.01, maxD - width), gaugeDrag.lo + delta)));
      band = [lo, round2(Math.min(maxD, lo + width))];
      // 顶到深度计上/下边界后带子不再移动，此时最爱水层也必须一起停住；
      // 用原始 delta 会让白线继续跑，最后贴到带子中心（实测过）。
      const moved = round2(lo - gaugeDrag.lo);
      cfg.prefDepth = round2(gaugeDrag.pref + moved);
      cfg.depthBands = [band];
      clampPref(band);
    } else {
      if (gaugeDrag.mode === 'lo') band[0] = Math.min(round2(d), round2(band[1] - MIN_W));
      else band[1] = Math.max(round2(d), round2(band[0] + MIN_W));
      band[0] = round2(Math.max(0.01, band[0]));
      band[1] = round2(Math.max(band[0] + MIN_W, Math.min(maxD, band[1])));
      cfg.depthBands = [band];
      clampPref(band);
    }
    cfg.touched = true;
    markDirty();
    renderGauge();
  }
  // 钓法真源：鱼获表（spot_fish）的钓组统计；热点几何由 fish_paint 下发，
  // 这里只取 method 决定热点形状，取不到按食性兜底。切图必须清空，防止旧图钓法残留。
  async function loadHotspots() {
    S.spotMethod.clear();
    try {
      const d = await apiRead('/api/fish/hotspots?loc=' + encodeURIComponent(loc));
      for (const row of (d.rows || [])) {
        if (row.method) S.spotMethod.set(row.fish_key, String(row.method));
      }
    } catch (e) { /* 钓法只是展示层，取不到不影响编辑 */ }
  }
  // 切换地图时用序号作废旧请求，避免旧图数据回填到新图上。
  let waterLoadSeq = 0;
  async function loadWater() {
    const seq = ++waterLoadSeq;
    // 切图先撤掉上一张图的尺子：请求失败时宁可显示「水深未加载」，
    // 也不能把旧图的最深值（例如挪威海 255 m）挂在新图上。
    S.mapMaxDepth = 0;
    gaugeTickKey = '';
    renderGauge();
    try {
      // 大图（挪威海约 4.8 MB / 9.4 万格）传输+解析在慢机器上可能超过默认 30s。
      const d = await apiRead('/api/fish/water?loc=' + encodeURIComponent(loc), { timeoutMs: 120000 });
      if (seq !== waterLoadSeq) return;
      S.water.clear();
      for (const c of (d.rows || [])) S.water.set(cellKey(c.gx, c.gz), { kind: c.kind, depth: c.depth, band: Number.isInteger(c.band) ? c.band : -1 });
      // 深度计底端：用服务端按已落库水域算出的本图最深值，前端不自行推算。
      S.mapMaxDepth = Number(d.max_depth) > 0 ? Number(d.max_depth) : 0;
    } catch (e) { /* 水深未加载：保持 0，尺子显示未加载，不画假刻度 */ }
    // 刻度不依赖选鱼：水域数据一回就按本图水深重画尺子。
    renderGauge();
    drawWater(); updateSideStats(); drawWaterPanel();
  }
  function renderSide() {
    // 鱼列表占满鱼种区剩余高度、自己滚动；与下方权重板块是两个独立滚动区。
    // 权重板固定 130px 自滚，鱼列表拿到剩下的高度，能一次看到多条鱼。
    const list = h('div', { class: 'list', style: { flex: '1 1 auto', minHeight: '0', overflow: 'auto' } });
    const drawList = () => {
      const q = S.filter.trim().toLowerCase();
      // 现有科组名（供每条鱼的分组下拉框选择）。
      const groups = [...new Set([...S.cfg.values()].map((c) => ((c.group || '') + '').trim()).filter(Boolean))].sort();
      // 切换科组：落盘未保存编辑 → 调后端（同科临时热点按新科组重算）→ 重新拉配置上屏。
      const changeGroup = async (key, name) => {
        try {
          await flushAutoSave();
          const res = await post('/api/fish/paint/group', { loc, fish_key: key, group: name });
          await reload();
          const d = await apiRead('/api/fish/paint/boosts?loc=' + encodeURIComponent(loc)).catch(() => ({ rows: {} }));
          S.boosts = d && d.rows ? d.rows : {};
          refreshProps(); refreshList(); refreshInspectIfOpen(); drawAll();
          applySleptNotice(res && res.slept);
          toast(t('admin.ecology.text_351', { v0: name || t('admin.ecology.text_153') }));
        } catch (err) { toast(errText(err), 'bad'); }
      };
      const rows = (roster || []).filter((f) => matchesFish(f, q));
      list.replaceChildren(...rows.map((f) => {
        const key = f.fish_key;
        const cfg = S.cfg.get(key);
        const on = S.sel.has(key);
        const g = ((cfg?.group || '') + '').trim();
        const sw = h('span', { style: { width: '12px', height: '12px', borderRadius: '3px', background: cfg ? cfg.color : autoColor(key), display: 'inline-block', flex: 'none' } });
        // 每条鱼一个分组（科组）选择框：不分组 / 现有科组 / 新建科组。
        const groupSel = h('select', {
          class: 'select', title: t('admin.ecology.text_350'),
          style: { width: '78px', fontSize: '11px', padding: '2px 4px', flex: 'none' },
          onclick: (e) => e.stopPropagation(),
          onchange: (e) => {
            const v = e.target.value;
            if (v !== '__new') { if (v !== g) changeGroup(key, v); return; }
            const name = (window.prompt(t('admin.ecology.text_350'), '') || '').trim();
            if (!name) { e.target.value = g; return; }
            changeGroup(key, name);
          },
        },
          h('option', { value: '', text: t('admin.ecology.text_153'), selected: !g }),
          ...groups.map((name) => h('option', { value: name, text: name, selected: g === name })),
          h('option', { value: '__new', text: '+ ' + t('admin.ecology.text_349'), selected: false }));
        return h('div', {
          class: 'list-item clickable' + (on ? ' on' : ''), style: { padding: '6px 9px', gap: '8px' },
          onclick: () => toggleFish(key),
        }, sw, groupSel,
          h('div', { class: 'grow', style: { minWidth: 0 } },
            h('div', { class: 'small', style: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: fishLabel(key, f.name_zh) }),
            cfg ? h('div', { class: 'muted', style: { fontSize: '11px' }, text: `${MODE_NAME[cfg.mode]} · w${cfg.weight}` }) : h('div', { class: 'muted', style: { fontSize: '11px' }, text: t('admin.ecology.text_157') })),
          h('span', { class: 'muted small', text: on ? '✓' : '' }));
      }));
    };
    const search = h('input', { class: 'input', placeholder: t('admin.ecology.text_158'), oninput: (e) => { S.filter = e.target.value; drawList(); } });

    // 鱼饵页：筛选出的饵可拖到地图格，或点选后用鼠标箭头点格子查询。
    const baitList = h('div', { class: 'list', style: { maxHeight: 'calc(100vh - 380px)', overflow: 'auto' } });
    let baitFilterEls = null;
    function drawBaitList() {
      const bp = S.baitPage;
      const cat = bp.categories.find((c) => c.key === bp.cat);
      const catSel = h('select', { class: 'select', style: { minWidth: '112px' }, onchange: async (e) => {
        bp.cat = Number(e.target.value) || 0; bp.sub = 0;
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } },
        h('option', { value: '0', text: t('admin.ecology.text_159'), selected: !bp.cat }),
        ...bp.categories.map((c) => h('option', { value: String(c.key), text: t('admin.common.label_count', { label: c.label_key ? t(c.label_key) : tr(c.label), count: c.count }), selected: bp.cat === c.key })));
      const subSel = h('select', { class: 'select', style: { minWidth: '132px' }, onchange: async (e) => {
        bp.sub = Number(e.target.value) || 0;
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } },
        h('option', { value: '0', text: t('admin.ecology.text_160'), selected: !bp.sub }),
        ...((cat && cat.children) || []).map((s) => h('option', { value: String(s.sub), text: t('admin.common.label_count', { label: s.label_key ? t(s.label_key) : tr(s.label), count: s.count }), selected: bp.sub === s.sub })));
      const qInput = h('input', { class: 'input', placeholder: t('admin.ecology.text_161'), value: bp.q, style: { width: '100%' }, onchange: async (e) => {
        bp.q = e.target.value.trim();
        try { await loadBaitItems(); } catch (err) { toast(errText(err), 'bad'); }
      } });
      baitFilterEls.replaceChildren(
        h('div', { class: 'row', style: { gap: '8px', flexWrap: 'wrap', alignItems: 'center' } }, catSel, subSel),
        qInput);
      const rows = bp.items.slice(0, 200).map((b) => {
        const on = bp.selected && bp.selected.item_id === b.item_id;
        return h('div', {
          class: 'list-item clickable' + (on ? ' on' : ''), draggable: 'true',
          title: t('admin.ecology.text_162'),
          style: { padding: '6px 9px', gap: '8px', alignItems: 'center', cursor: 'grab' },
          onclick: () => {
            bp.selected = on ? null : b;
            drawBaitList();
            toast(on ? t('admin.ecology.text_163') : t('admin.ecology.text_164', { v0: itemLabel(b.item_id, b.name_zh) }));
          },
          ondragstart: (e) => {
            e.dataTransfer.setData(DRAG_BAIT, JSON.stringify({ item_id: b.item_id, name_zh: b.name_zh || b.item_id }));
            e.dataTransfer.effectAllowed = 'copy';
            bp.selected = b;
            drawBaitList();
          },
        },
          h('span', { style: { width: '10px', height: '10px', borderRadius: '3px', background: b.category === 17 ? '#4d96ff' : '#ff9f43', display: 'inline-block', flex: 'none' } }),
          h('div', { class: 'grow', style: { minWidth: 0 } },
            h('div', { class: 'small', style: { overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }, text: itemLabel(b.item_id, b.name_zh) }),
            h('div', { class: 'muted', style: { fontSize: '11px' }, text: `${tr(b.category_name) || (b.category === 17 ? t('admin.bait.t170') : t('admin.bait.t289'))} · ${tr(b.sub_label || '')}${on ? t('admin.ecology.text_167') : ''}` })),
          h('span', { class: 'muted small', text: on ? '✓' : '⠿' }));
      });
      if (bp.loading) rows.unshift(h('div', { class: 'muted small', style: { padding: '8px' }, text: t('admin.ecology.text_168') }));
      else if (!rows.length) rows.push(h('div', { class: 'muted small', style: { padding: '8px' }, text: t('admin.ecology.text_169') }));
      if (bp.items.length > 200) rows.push(h('div', { class: 'muted small', style: { padding: '8px' }, text: t('admin.ecology.text_170', { v0: bp.items.length }) }));
      baitList.replaceChildren(...rows);
    }
    async function loadBaitItems() {
      const bp = S.baitPage;
      const q = new URLSearchParams({ limit: '500' });
      if (bp.cat) q.set('cat', String(bp.cat));
      if (bp.sub) q.set('sub', String(bp.sub));
      if (bp.q) q.set('q', bp.q);
      bp.loading = true; drawBaitList();
      try {
        const d = await apiRead('/api/bait/items?' + q.toString());
        bp.items = d.rows || [];
      } catch (e) { toast(errText(e), 'bad'); bp.items = []; }
      bp.loading = false; drawBaitList();
    }
    baitFilterEls = h('div', { class: 'zsec', style: { gap: '8px' } }, h('div', { class: 'zsec-title', text: t('admin.ecology.text_171') }));
    drawBaitList();
    ensureInspectCatalog().then(drawBaitList).catch(() => {});
    const baitPane = h('div', { class: 'zside-body', style: { display: S.rightTab === 'bait' ? '' : 'none' } },
      noteBlock(t('admin.ecology.note_label'), h('div', { class: 'help', text: t('admin.ecology.text_172') }), 'baitUsage', S.noteOpen),
      baitFilterEls,
      h('div', { class: 'card' }, baitList));

    // 水域属性：只在「水域」页显示。
    const waterPanel = h('div', { class: 'zsec' });
    // 只读面板：只保留标题、格数与说明。
    drawWaterPanel = () => {
      // 深度范围同样只从服务端下发的 S.water 统计；不读编辑滑杆的默认值。
      let dMin = Infinity, dMax = -Infinity;
      for (const v of S.water.values()) {
        const d = Number(v.depth);
        if (d < dMin) dMin = d;
        if (d > dMax) dMax = d;
      }
      const range = S.water.size ? t('admin.ecology.text_059') + dMin + '–' + dMax : '';
      waterPanel.replaceChildren(
        h('div', { class: 'zsec-title' }, t('admin.ecology.text_174'), h('span', { class: 'muted small', style: { marginLeft: '8px' }, text: t('admin.ecology.text_175', { v0: S.water.size, v1: range }) })),
        h('div', { class: 'help', text: t('admin.ecology.text_177') }));
    };

    // 当前选中鱼的属性面板
    // 权重板块占左栏一半（与鱼列表各 50%），自己滚动能看全参数。
    const props = h('div', { class: 'zsec', style: { flex: '1 1 0', minHeight: '0', overflowY: 'auto', padding: '0 6px 8px' } });
    const drawProps = () => {
      if (!S.active) { props.replaceChildren(h('div', { class: 'muted small', text: t('admin.ecology.text_180') })); hotListSlot.replaceChildren(); return; }
      const key = S.active;
      let cfg = S.cfg.get(key);
      if (!cfg) { cfg = freshCfg(key); S.cfg.set(key, cfg); }
      const modeSeg = segmented([['global', t('admin.ecology.text_012')], ['area', t('admin.ecology.text_014')]], cfg.mode, (v) => {
        // 切换只改「活动区怎么算」：不清已划的活动区、不动热点几何。
        if (v !== cfg.mode) void applyMode(key, cfg, v);
      });
      // 基础权重 × 生效倍率 = 热点权重（只读）；生效倍率会被「非热点区折算权重 ≥1」上限截断。
      const hotWeightInput = h('input', { class: 'input num', readonly: true, tabindex: -1, value: String(cfg.weight) });
      // 零和有两条上限：①热点并集面积不得超过活动区（否则不聚团，属折算上限）；
      // ②非热点权重折算后不得低于 1。休眠预算另按「面积×倍率 > 活动区面积」自动休眠。
      // 后者优先，宁可截低实际倍率也不让这条鱼在非热点区绝迹。
      const clampHelp = h('div', { class: 'help', style: { marginTop: '6px' }, text: '' });
      // 倍率基础值随选中的鱼走：极其罕见(6)/罕见(8) 固定只读，普通鱼(默认15)可改。
      // 改普通档写 tunable 推 reload_tunables，再重拉本水域倍率真源刷新显示。
      const isCommonTier = effectiveRarityOf(S.boosts, key, cfg.weight) === 4;
      const baseValInput = h('input', { class: 'input num', type: 'number', min: '1', step: '1',
        value: String(boostBaseOf(S.boosts, S.boostBase, cfg.weight, key)), readonly: !isCommonTier, tabindex: isCommonTier ? 0 : -1,
        onchange: async (e) => {
          if (!isCommonTier) return;
          const v = Math.max(1, Number(e.target.value) || BOOST_BASE_DEFAULT);
          e.target.value = String(v);
          try {
            await post('/api/tunables', { key: 'fish_hotspot_boost_base', value: String(v) });
            S.boostBase = v;
            const d = await apiRead('/api/fish/paint/boosts?loc=' + encodeURIComponent(loc)).catch(() => ({ rows: {} }));
            S.boosts = d && d.rows ? d.rows : {};
            refreshProps(); refreshInspectIfOpen();
            toast(t('admin.ecology.text_337', { v0: v }));
          } catch (err) { toast(errText(err), 'bad'); e.target.value = String(S.boostBase); }
        } });
      // 3 档自由度：手动指定稀有度标记，不改权重；之后按档位取的参数都走这个标记。
      const ovNow = rarityOverrideOf(S.boosts, key);
      const raritySel = h('select', {
        class: 'select', style: { width: '130px', fontSize: '11px', padding: '2px 4px' },
        onchange: async (e) => {
          const v = Number(e.target.value) || 0;
          try {
            await post('/api/fish/paint/rarity', { loc, fish_key: key, rarity: v });
            const d = await apiRead('/api/fish/paint/boosts?loc=' + encodeURIComponent(loc)).catch(() => ({ rows: {} }));
            S.boosts = d && d.rows ? d.rows : {};
            refreshProps(); refreshInspectIfOpen();
            toast(t('admin.ecology.text_346', { v0: v === 0 ? t('admin.ecology.text_342') : t(RARITY_LABEL_KEY[v]) }));
          } catch (err) { toast(errText(err), 'bad'); e.target.value = String(ovNow); }
        },
      },
        h('option', { value: '0', text: t('admin.ecology.text_342'), selected: ovNow === 0 }),
        h('option', { value: '1', text: t('admin.ecology.text_343'), selected: ovNow === 1 }),
        h('option', { value: '2', text: t('admin.ecology.text_344'), selected: ovNow === 2 }),
        h('option', { value: '4', text: t('admin.ecology.text_345'), selected: ovNow === 4 }));
      const clampInfo = () => hotspotFloorInfo(cfg, Math.max(1, Number(boostInput.value) || 1));
      const refreshHotWeight = () => {
        const base = clampW(Number(baseInput.value));
        const info = clampInfo();
        // 有激活热点时显示真正生效的热点权重；没有时按「基础权重×设定倍率」预览。
        hotWeightInput.value = String(info && Number.isFinite(info.cap) ? info.hotWeight : r2n(base * Math.max(1, Number(boostInput.value) || 1)));
        clampHelp.textContent = !info || !Number.isFinite(info.cap) ? ''
          : info.eff >= info.set - 1e-9
            ? t('admin.ecology.text_181', { v0: info.eff, v1: info.cap, v2: info.hotWeight, v3: info.coldWeight })
            : t('admin.ecology.text_182', { v0: info.cap, v1: info.set, v2: info.eff, v3: info.hotWeight, v4: info.sampleHot, v5: info.eff, v6: info.coldWeight, v7: info.set });
      };
      const baseInput = h('input', { class: 'input num', type: 'number', min: '1', max: String(W_MAX), step: '1', value: String(cfg.weight),
        oninput: refreshHotWeight, onchange: (e) => {
          const v = clampW(e.target.value);
          e.target.value = String(v);
          cfg.weight = v; cfg.touched = true; markDirty();
          refreshHotWeight();
          drawActive();
        } });
      // 热点倍率由后端按「该鱼稀有度档位基础值 ÷ 昼夜四项和」算好，前端只读展示。
      // 要调普通鱼基础值请改下方基础值框；6/8 两档固定，逐鱼手改值已清除（欧鳊 4 倍）。
      const boostInput = h('input', { class: 'input num', readonly: true, tabindex: -1, value: '1' });
      // 无激活热点时默认倍率显示 1；一旦有激活热点就回读真源显示真实倍率（基础值÷昼夜和）。
      const syncBoostValue = () => {
        apiRead('/api/fish/paint/boost?loc=' + encodeURIComponent(loc) + '&fish_key=' + encodeURIComponent(key))
          .then((d) => {
            let m = Number(d && d.boost);
            const src = String((d && d.source) || '');
            if (!Number.isFinite(m) || m <= 0) m = 1;
            S.boosts[key] = { boost: m, source: src };
            if (activeHotspotCount(effectiveHotspotsOf(cfg)) === 0 && src.startsWith(AUTO_BOOST_SOURCE)) m = 1;
            boostInput.value = String(Math.round(m * 100) / 100);
            refreshHotWeight();
          })
          .catch(() => { boostInput.value = '1'; refreshHotWeight(); });
      };
      syncBoostValue();
      refreshHotWeight();
      // 热点列表：把这张图上该鱼种的热点全列出来，可单独隐藏 / 删除。
      const syncEditPoints = () => {
        if (S.hotspotEdit !== key) return;
        S.editPoints = (cfg.hotspots || []).map((p) => ({ wx: p.wx, wz: p.wz, px: p.px || 0, pz: p.pz || 0,
          radius: p.radius || 0, shape: p.shape || '', active: p.active !== false, hidden: !!p.hidden, dormant: !!p.dormant,
          source: p.source || 'catch_table' }))
          .concat(S.editPoints.filter((p) => p.pending)); // 未保存的新点不能被刷掉
      };
      const afterHotEdit = () => {
        syncEditPoints();
        // 热点集合变了：悬停高亮（地图上的十字线 + 高亮圈）指向的点可能已被删除，
        // 必须清掉并重绘顶层，否则十字线会残留在图上。
        S.hoverHot = null;
        cfg.touched = true; markDirty(); drawActive(); drawTop(); refreshProps(); updateSideStats();
      };
      // 休眠 / 激活：激活前先算「并集面积×倍率」，超出活动区预算（活动水层适配的格子面积）
      // 就不允许打开，避免出现「激活了但判鱼侧因超额退化成不聚团」的错觉。
      const sleepHot = (idx) => {
        const pt = (cfg.hotspots || [])[idx];
        if (!pt) return;
        if (pt.dormant) {
          const water = [...S.water.entries()].map(([ck, v]) => {
            const [gx, gz] = splitCK(ck);
            return { gx, gz, kind: v.kind, depth: v.depth, band: Number.isInteger(v.band) ? v.band : -1 };
          });
          const hist = new Map();
          for (const c of water) if (c.depth > 0) hist.set(c.depth, (hist.get(c.depth) || 0) + 1);
          let actCells = 0;
          if (cfg.mode === 'area') {
            for (const [d, n] of hist) {
              const f = Number(d);
              if ((cfg.depthBands || []).some((b) => f >= Math.min(b[0], b[1]) && f <= Math.max(b[0], b[1]))) actCells += n;
            }
          } else {
            for (const n of hist.values()) actCells += n;
          }
          const actArea = actCells * CELL * CELL;
          const wouldBe = hotspotUnionArea([
            ...(cfg.hotspots || []).map((q, j) => (j === idx ? { ...q, dormant: false } : q)),
            ...(cfg.sharedHotspots || []), // 临时热点同样占面积预算
          ]);
          // 与后端休眠预算同口径：热点面积×倍率 > 活动区面积×基础权重（base 约掉）。
          const hotBoost = Math.max(1, Number(((S.boosts || {})[key] || {}).boost) || 1);
          if (actArea > 0 && wouldBe * hotBoost > actArea) {
            toast(t('admin.ecology.text_317'), 'bad');
            return;
          }
        }
        pt.dormant = !pt.dormant;
        afterHotEdit();
        refreshProps();
      };
      const removeHot = (idx) => {
        if (!(cfg.hotspots || [])[idx]) return;
        cfg.hotspots.splice(idx, 1);
        afterHotEdit();
        toast(t('admin.ecology.text_184'));
      };
      // 热点列表同时列出自身热点与同科临时热点：临时点按正常热点计入面积/预算/折算，
      // 因此必须可见；它的操作按钮留空，移出科组时由后端统一清除。
      const ownHot = cfg.hotspots || [];
      const hotList = [
        ...ownHot.map((p, i) => ({ p, i, shared: false })),
        ...(cfg.sharedHotspots || []).map((p, i) => ({ p, i: ownHot.length + i, shared: true })),
      ].sort((a, b) => a.p.wx - b.p.wx || a.p.wz - b.p.wz);
      const hotHover = (p, on, row) => {
        S.hoverHot = on ? { wx: p.wx, wz: p.wz, r: p.radius || 5 } : null;
        row.style.background = on ? 'var(--accent-soft)' : '';
        drawTop();
      };
      const hotRows = hotList.length
        ? hotList.map(({ p, i, shared }) => {
          const hidden = !!p.hidden;
          const label = `#${i + 1}  X ${round1(p.wx)} · Z ${round1(p.wz)} · r${p.radius ? round1(p.radius) : '-'}` + (shared ? ' · 同科' : '');
          const row = h('div', { class: 'row', style: { justifyContent: 'space-between', gap: '8px', padding: '3px 0', borderTop: '1px solid var(--line)', cursor: 'default', opacity: hidden ? '.45' : '1' } },
            h('span', { class: 'mono small', text: label }),
            h('span', { class: 'row', style: { gap: '2px' } }, ...(shared ? [] : [
              h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_316'), 'aria-label': t('admin.ecology.text_316'), style: { padding: '0 7px', opacity: p.dormant ? '.55' : '1' }, onclick: () => sleepHot(i) }, p.dormant ? '⏸' : '▶'),
              h('button', { type: 'button', class: 'btn ghost sm', title: t('admin.ecology.text_186'), 'aria-label': t('admin.ecology.text_187') + label, style: { padding: '0 7px', color: '#f08a97' }, onclick: () => removeHot(i) }, '×'),
            ])));
          row.onmouseenter = () => hotHover(p, true, row);
          row.onmouseleave = () => hotHover(p, false, row);
          return row;
        })
        : [h('div', { class: 'muted small', text: t('admin.ecology.text_188') })];
      const pointDropdown = h('details', { class: 'advanced', style: { marginTop: '8px' }, open: S.pointListOpen || null,
        ontoggle: (e) => { S.pointListOpen = e.currentTarget.open; if (!e.currentTarget.open) { S.hoverHot = null; drawTop(); } } },
        h('summary', {}, t('admin.ecology.text_189'), h('small', { text: t('admin.ecology.text_190', { v0: hotList.length }) })),
        // 热点行列表不再限高：右栏容器自身滚动，列表撑满可用高度。
        h('div', { style: { paddingTop: '6px' } }, ...hotRows));
      // 面积预算：激活热点并集面积 × 倍率 vs 活动区面积 × 基础权重（base 约掉）。
      const hotArea = hotspotUnionArea(effectiveHotspotsOf(cfg));
      const actArea = activityAreaOf(cfg);
      const hotBoost = Math.max(1, Number(((S.boosts || {})[key] || {}).boost) || 1);
      const budgetLine = h('div', {
        class: 'muted small',
        style: { marginTop: '4px', color: actArea > 0 && hotArea * hotBoost > actArea ? '#f08a97' : '' },
        text: t('admin.ecology.text_319', { v0: Math.round(hotArea), v1: Math.round(actArea) }) + ' · ×' + r2n(hotBoost),
      });
      // 热点列表移到右侧「鱼种」页签（权重板块移到左侧鱼种栏下方），两者位置互换。
      hotListSlot.replaceChildren(budgetLine, pointDropdown);
      // 权重板块只留核心参数（分布模式 / 权重三值 / 稀有度 / 倍率基础值）；
      // 说明折叠块与其他辅助控件一律不渲染。
      props.replaceChildren(
        h('div', { class: 'zsec-title', text: fishName.get(key) || key }),
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: t('admin.ecology.text_192') }), modeSeg),
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: t('admin.ecology.text_198', { v0: W_MAX }) }),
          h('div', { class: 'row', style: { gap: '6px', alignItems: 'flex-end', flexWrap: 'wrap' } },
            h('div', { style: { width: '76px' } }, h('div', { class: 'muted small', text: t('admin.ecology.text_199') }), baseInput,
              h('div', { class: 'muted small', style: { fontSize: '10px' }, text: t('admin.ecology.text_348', { v0: RARITY_RANGE[effectiveRarityOf(S.boosts, key, cfg.weight)] }) })),
            h('span', { class: 'mono', style: { paddingBottom: '6px' }, text: '×' }),
            h('div', { style: { width: '76px' } }, h('div', { class: 'muted small', text: t('admin.ecology.text_200') }), boostInput),
            h('span', { class: 'mono', style: { paddingBottom: '6px' }, text: '=' }),
            h('div', { style: { width: '92px' } }, h('div', { class: 'muted small', text: t('admin.ecology.text_201') }), hotWeightInput),
          ),
          clampHelp,
        ),
        h('div', { class: 'field', style: { marginBottom: '10px' } }, h('label', { text: t('admin.ecology.text_341') }), raritySel),
        h('div', { class: 'field', style: { marginBottom: '10px' } },
          h('label', { text: t('admin.ecology.text_338', { v0: boostBaseOf(S.boosts, S.boostBase, cfg.weight, key) }) }), baseValInput),
      );
    };

    // 热点总开关 fish_active_zone_enabled 已删除（见 00120 迁移）：热点折算现在默认生效；
    // 鱼级 zone_enabled 仍保留，编辑器不再暴露这个全局开关。

    function toggleFish(key) {
      if (S.sel.has(key)) { S.sel.delete(key); if (S.active === key) S.active = S.sel.size ? [...S.sel][S.sel.size - 1] : null; }
      else { S.sel.add(key); S.active = key; }
      // 编辑态下改选另一条鱼：编辑目标跟着切过去，不要还停在旧鱼的点上。
      if (S.hotspotEdit && S.active !== S.hotspotEdit) setHotspotEdit(S.active || null);
      drawList(); drawProps(); drawPaint(); drawActive();
      paintEditBox();
      updateSideStats();
    }

    refreshProps = drawProps;
    refreshList = drawList;
    statsEl = h('span', { class: 'muted small' });
    updateSideStats();
    drawList(); drawProps(); drawWaterPanel();

    // 水域只读：保存/清空不挂载；导入导出保留，放在水域面板内。
    const fileInput = h('input', { type: 'file', accept: '.json,application/json', style: { display: 'none' } });
    fileInput.addEventListener('change', async (e) => {
      const f = e.target.files && e.target.files[0];
      if (!f) return;
      let payload;
      try { payload = JSON.parse(await f.text()); }
      catch (err) { toast(t('admin.ecology.text_244') + errText(err), 'bad'); e.target.value = ''; return; }
      const fishFile = payload && payload.format === 'rf4-fish-paint';
      const waterFile = payload && payload.format === 'rf4-water-paint';
      if (isWater && !waterFile) { toast(t('admin.ecology.text_245'), 'bad'); e.target.value = ''; return; }
      if (!fishFile && !waterFile) { toast(t('admin.ecology.text_245'), 'bad'); e.target.value = ''; return; }
      const ok = await new Promise((resolve) => dialog({
        title: t('admin.ecology.text_246'),
        desc: t('admin.ecology.text_247', { v0: f.name, v1: fishFile ? t('admin.ecology.text_248') : t('admin.shop.waters_4'), v2: loc }),
        actions: [
          { label: t('admin.hooks.cancel'), kind: 'ghost', onClick: () => resolve(false) },
          { label: t('admin.ecology.text_249'), kind: 'danger', onClick: () => resolve(true) },
        ],
        onClose: () => resolve(false),
      }));
      e.target.value = '';
      if (!ok) return;
      try {
        const res = await post(fishFile ? '/api/fish/paint/import' : '/api/fish/water/import', { loc, bundle: payload });
        if (fishFile) {
          if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
          S.dirty = false;
          await reload();
          refreshProps(); refreshList(); drawPaint(); drawActive(); updateSideStats();
          toast(t('admin.ecology.text_250', { v0: res.rows ?? 0 }));
        } else {
          await loadWater();
          await reload();
          toast(t('admin.ecology.text_251', { v0: res.cells ?? 0, v1: Number(res.trim_cells) ? t('admin.ecology.text_252', { v0: res.trim_cells }) : '' }));
        }
        refreshInspectIfOpen();
      } catch (err) { toast(errText(err), 'bad'); }
    });
    const exportBtn = btn(t('admin.ecology.text_253'), async () => {
      try {
        const url = (isWater ? '/api/fish/water/export?loc=' : '/api/fish/paint/export?loc=') + encodeURIComponent(loc);
        const res = await apiRead(url);
        toast(t('admin.ecology.text_254', { v0: res.file, v1: res.path }));
      } catch (err) { toast(errText(err), 'bad'); }
    }, 'sm', { title: t('admin.ecology.text_255') });
    const importBtn = btn(t('admin.ecology.text_256'), () => fileInput.click(), 'sm', { title: t('admin.ecology.text_257') });
    if (isWater) {
      // 水域只读：左侧只留工具条 + 深度计，鱼群列表/权重板让位给地图。
      fishSlot.replaceChildren();
      fishCol.replaceChildren(fishSlot);
      side.replaceChildren(
        h('div', { class: 'zside-head' }, h('b', { class: 'grow', text: t('admin.ecology.text_258') }), badge(tr(loc))),
        h('div', { class: 'zside-body' }, waterPanel,
          h('div', { style: { marginTop: '8px', display: 'flex', gap: '8px' } }, exportBtn, importBtn, fileInput),
          noteBlock(t('admin.ecology.note_label'), h('div', { class: 'help', text: t('admin.ecology.text_259') }), 'waterReadonly', S.noteOpen),
          noteBlock(t('admin.ecology.note_label'), h('div', { class: 'help', text: t('admin.ecology.text_295') }), 'waterUse', S.noteOpen)));
    } else {
      // 全选：把当前筛选出的鱼种一次性选中，用来看整张图的区域图示；再点一次取消。
      const selectAllBtn = btn(t('admin.ecology.text_287'), () => {
        const q = S.filter.trim().toLowerCase();
        const keys = (roster || [])
          .filter((f) => matchesFish(f, q))
          .map((f) => f.fish_key);
        const allOn = keys.length > 0 && keys.every((k) => S.sel.has(k));
        if (allOn) {
          for (const k of keys) S.sel.delete(k);
          if (S.active && !S.sel.has(S.active)) S.active = S.sel.size ? [...S.sel][S.sel.size - 1] : null;
        } else {
          for (const k of keys) S.sel.add(k);
          if (keys.length) S.active = keys[keys.length - 1];
        }
          drawList(); drawProps(); drawPaint(); drawActive(); updateSideStats();
        paintEditBox();
      }, 'sm', { title: t('admin.ecology.text_288') });
      // 鱼类选择栏是左侧一列的第三段（工具条 | 深度计 | 鱼群列表），
      // 由 flex 行布局排位，不再绝对定位压在地图上。
      const fishListPanel = h('div', {
        style: { position: 'relative', flex: '1 1 auto', minHeight: '0', width: 'auto',
          display: 'flex', flexDirection: 'column', gap: '6px', padding: '8px',
          background: 'var(--surface-2)', border: '1px solid var(--line)', borderRadius: '8px' },
      },
      h('div', { class: 'zsec', style: { display: 'flex', flexDirection: 'column', flex: '1 1 auto', minHeight: '0' } },
        h('div', { class: 'zsec-title', text: t('admin.ecology.text_260') }, statsEl),
        h('div', { style: { display: 'flex', gap: '6px', alignItems: 'center' } }, search, selectAllBtn),
        h('div', { class: 'card', style: { display: 'flex', flex: '1 1 auto', minHeight: '0' } }, list)));
      fishSlot.replaceChildren(fishListPanel);
      // 权重板块与热点列表互换：权重板挂到左侧鱼种栏下方，热点列表挂到右侧「鱼种」页签。
      fishCol.replaceChildren(fishSlot, props);
      const fishPane = h('div', { class: 'zside-body zside-fish', style: { display: S.rightTab === 'fish' ? 'flex' : 'none', flexDirection: 'column' } },
          hotListSlot);
      // 页签直接在右侧栏顶部自绘：不依赖通用 .tabs 样式，保证「鱼饵」始终可见可点。
      const rightTabBtns = {};
      const paintRightTabs = () => {
        for (const [k, btnEl] of Object.entries(rightTabBtns)) {
          const on = k === S.rightTab;
          btnEl.classList.toggle('on', on);
          btnEl.setAttribute('aria-selected', String(on));
          btnEl.style.background = on ? 'var(--accent)' : 'var(--surface-3)';
          btnEl.style.color = on ? 'var(--accent-ink)' : 'var(--text-2)';
        }
      };
      const switchRightTab = (v) => {
        S.rightTab = v;
        fishPane.style.display = v === 'fish' ? 'flex' : 'none';
        baitPane.style.display = v === 'bait' ? '' : 'none';
        paintRightTabs();
        if (v === 'bait') loadBaitItems();
      };
      const rightTabBtn = (key, label, iconPath, title) => (rightTabBtns[key] = h('button', {
        type: 'button', role: 'tab', class: 'on', title, 'aria-selected': 'true',
        style: { flex: '1', height: '34px', display: 'flex', gap: '7px', alignItems: 'center', justifyContent: 'center',
          border: '0', borderRadius: '7px', fontWeight: '600', cursor: 'pointer' },
        onclick: () => switchRightTab(key),
      }, svg(iconPath, 16), h('span', { text: label })));
      const rightTabs = h('div', {
        class: 'zmap-right-tabs', role: 'tablist',
        style: { flex: 'none', display: 'flex', gap: '6px', padding: '8px 12px', borderBottom: '1px solid var(--line)', background: 'var(--surface-2)' },
      },
        rightTabBtn('fish', t('admin.players.fish_2'), SVG.fishSingle, t('admin.ecology.text_269')),
        rightTabBtn('bait', t('admin.ecology.text_270'), SVG.bait, t('admin.ecology.text_271')));
      paintRightTabs();
      side.replaceChildren(
        h('div', { class: 'zside-head' }, h('b', { class: 'grow', text: t('admin.players.fish_2') }), badge(tr(loc))),
        rightTabs, fishPane, baitPane);
    }
  }

  async function saveAll() {
    // 兜底保存：正常改动已由 markDirty 自动写库，这里处理自动保存尚未完成的尾部改动。
    if (autoSaveTimer) { clearTimeout(autoSaveTimer); autoSaveTimer = null; }
    const saveSeq = S.changeSeq || 0;
    // 只保存真正改过的鱼。只选中查看属性生成的占位配置（touched=false）不发；
    // 区域鱼活动区由水深带决定：没有水深带就是空配置，需跳过或改删。
    const toSave = [], toDelete = [];
    for (const [key, cfg] of S.cfg) {
      if (!cfg.touched) continue;
      if (cfg.mode === 'area' && !(cfg.depthBands || []).length) {
        // 没有水深活动带的区域鱼是空配置：已落库的删掉，未落库的只清编辑态。
        if (cfg.persisted) toDelete.push(key);
        else S.cfg.delete(key);
        continue;
      }
      toSave.push([key, cfg]);
    }
    if (!toSave.length && !toDelete.length) { toast(t('admin.ecology.text_276'), 'bad'); return; }
    try {
      for (const [key, cfg] of toSave) {
        const res = await post('/api/fish/paint', cfgBody(key, cfg));
        cfg.persisted = true;
        cfg.touched = false; // 写完立刻清脏：下次编辑只回传真正改过的鱼，不连带全库
        applySleptNotice(res && res.slept);
      }
      for (const key of toDelete) {
        await post('/api/fish/paint/delete', { loc, fish_key: key });
        S.cfg.delete(key);
      }
      if (saveSeq !== (S.changeSeq || 0)) {
        S.dirty = true;
        toast(t('admin.ecology.text_277'), 'warn');
        return;
      }
      S.dirty = false;
      refreshProps(); refreshList(); drawPaint(); drawActive(); updateSideStats();
      refreshInspectIfOpen();
      toast(t('admin.ecology.text_278', { v0: toSave.length, v1: toDelete.length ? t('admin.ecology.text_279') + toDelete.length + t('admin.ecology.text_280') : '' }));
    } catch (e) { toast(errText(e), 'bad'); }
  }

  async function reload() {
    sessionExpired = false;
    sessionBanner.hidden = true;
    const onLoadErr = (e) => {
      if (e && e.status === 401 && !sessionExpired) {
        markSessionExpired();
        toast(t('admin.api.session_expired'), 'bad');
      }
    };
    const [data, boostData, tunableData] = await Promise.all([
      apiRead('/api/fish/paint?loc=' + encodeURIComponent(loc)).catch((e) => { onLoadErr(e); return { rows: [] }; }),
      apiRead('/api/fish/paint/boosts?loc=' + encodeURIComponent(loc)).catch((e) => { onLoadErr(e); return { rows: {} }; }),
      apiRead('/api/tunables').catch(() => ({})),
    ]);
    S.boosts = boostData && boostData.rows ? boostData.rows : {};
    S.boostBase = Math.max(1, Number(tunableData && tunableData.fish_hotspot_boost_base) || BOOST_BASE_DEFAULT);
    fishPresetW.clear();
    for (const [key, w] of Object.entries(data.presets || {})) fishPresetW.set(key, Number(w));
    S.cfg.clear();
    // x/z=0 是合法的世界坐标（拉多加湖群岛有），不能用 `||` 回退到格中心，
    // 否则前端画点和保存都会把 0 漂成 (gx+0.5)*CELL。只有字段确实缺失/非数才回退。
    const axis = (v, g) => (v !== undefined && v !== null && v !== '' && Number.isFinite(Number(v)))
      ? Number(v) : (Number(g) + 0.5) * CELL;
    // 空 shape 是历史数据/老导出包的常态（路亚点半径按方块口径算、shape 却留空）。
    // 必须在读入口一次性按钓法补全：面积预览在保存前就按 shape 算（方块 4r² vs 圆 πr²），
    // 只补保存路径会让预览差 21.5%，且三处消费点各判一次迟早漏。这里补全后，
    // 面积/预算/绘制/保存全程都用同一份带 shape 的点。显式写了 lure/round 的尊重用户原值。
    const readHotspot = (f, fishKey) => ({ wx: axis(f.x, f.gx), wz: axis(f.z, f.gz),
      px: Number(f.px) || 0, pz: Number(f.pz) || 0, radius: Number(f.radius) || 0,
      shape: f.shape || (isLureFish(fishKey) ? 'lure' : ''),
      active: f.active !== false, hidden: !!f.hidden, dormant: !!f.dormant, source: f.source || 'manual',
      shared: f.source === 'group_shared' });
    for (const p of (data.rows || [])) {
      const zoneEnabled = typeof p.zone_enabled === 'boolean' ? p.zone_enabled : (p.mode === 'area');
      const depthBands = Array.isArray(p.zone_depth_bands) ? p.zone_depth_bands.map((b) => [Number(b[0]) || 0, Number(b[1]) || 0]) : [];
      S.cfg.set(p.fish_key, { mode: p.mode, persistedMode: p.mode, weight: clampW(p.weight), color: p.color || autoColor(p.fish_key),
        // 已落库的配置不是脏数据。旧版这里写 touched:true 且保存后不清，导致任何一次
        // 编辑都会把全库鱼全量回写——只改几条鱼却批量固化浅水档就是这么来的。
        touched: false, persisted: true,
        group: p.group || '', zoneEnabled, depthBands, prefDepth: Number(p.zone_pref_depth) || 0,
        // 深水模式及其阈值字段已随 PR-4 旧模型删除（00116 把旧深水行归一为
        // global），不再从后端读该字段；保留 apiRead/401 草稿保护来自 #751。
        hotspots: Array.isArray(p.zone_fixed_points) ? p.zone_fixed_points.map((f) => readHotspot(f, p.fish_key)) : [],
        // 同科临时热点：按正常热点参与面积/预算/折算，移出同科由后端自动清空。
        sharedHotspots: Array.isArray(p.zone_shared_points) ? p.zone_shared_points.map((f) => readHotspot(f, p.fish_key)) : [] });
    }
    if (S.active && !S.cfg.has(S.active)) { /* 仍可编辑新鱼 */ }
  }

  paintViewBar();
  // 先按当前状态渲染右侧配置区，再设默认工具（箭头）。
  setWaterEdit(S.waterEdit);
  // 先备齐本图最大水深与静态活跃水层，再加载配置：任何换算都要拿到真实的
  // 本地图数据，不能让兜底值参与（否则加载期就会被写成错误的浅水档）。
  await loadWater();
  await loadHabitLayers();
  // 钓法真源先于配置加载：readHotspot 读入口要按钓法补空 shape，
  // spotMethod/lureMain 未就绪会退化成食性兜底，导致面积预览口径错。
  await loadHotspots();
  await reload();
  drawPaint();
  // 首屏的列表与画布是在数据回来之前画的：鱼列表会全部显示「未配置」、画布也不会补画。
  // 数据到位后再刷一遍，否则打开编辑器看起来像这张图没有任何数据。
  refreshList(); refreshProps(); updateSideStats(); drawAll();

  let mapArea;
  if (canDraw) mapArea = h('div', { class: 'zmap-main' }, viewBar, mapBox);
  else mapArea = h('div', { class: 'zmap-main' }, viewBar,
    callout('info', kind === 'sea' ? t('admin.ecology.text_281') : t('admin.ecology.text_282')));
  // VS 官方 theme-aerial.css 把 .zmap 强制改成单列，右侧详情栏会掉到底部；
  // 用专用 eco-zmap 类配合 app.css 末尾的兼容覆盖层，保证地图+右侧详情始终两列。
  // 右侧不再有独立侧栏：鱼群列表 / 权重 / 鱼情 / 深度计都在主视图左侧一列里。
  return h('div', { class: 'zmap eco-zmap' + (canDraw ? '' : ' no-map') }, mapArea, inspectBox);
}
