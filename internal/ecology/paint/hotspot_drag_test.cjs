// node --test internal/ecology/paint/hotspot_drag_test.cjs
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

// 使用编辑器实际的拖动、松手、保存与请求编码函数，只替换画布和网络边界。
const source = fs.readFileSync(path.join(__dirname, 'web/paint.js'), 'utf8');
const functions = ['hotspotMove', 'hotspotUp', 'saveHotspots', 'cfgBody'].map(name => {
  const match = source.match(new RegExp('^  function ' + name + '\\([^]*?^  }', 'm'));
  assert.ok(match, '找不到编辑器函数 ' + name);
  return match[0];
});
const script = new vm.Script([
  source.match(/^  const round1 = .*$/m)[0], ...functions,
  'hotspotMove(pos); hotspotUp(); cfgBody("carp", S.cfg.get("carp")).zone_fixed_points;',
].join('\n'));

function drag(mode, pos, ids = [0]) {
  const editPoints = [10, 30, 50].map(wx => ({
    wx, wz: 20, px: 3, pz: 4, radius: 8, shape: 'round', source: 'catch_table',
  }));
  let saves = 0;
  const points = script.runInNewContext({
    S: { editPoints, hotspotEdit: 'carp', cfg: new Map([['carp', {}]]) },
    pos, hotspotDrag: { mode, idx: 0, ids, sx: 3, sz: 4 },
    loc: 'lake', CELL: 8, autoSaveTimer: null,
    toWorld: (x, z) => [x, z], drawActive() {}, renderPending() {}, markDirty() {},
    flushAutoSave() { saves++; },
  });
  assert.equal(saves, 1);
  return Array.from(points);
}

test('单点和批量移动只改变选中热点的来源', () => {
  const one = drag('move', [11, 20]);
  assert.deepEqual(one.map(p => p.source), ['manual', 'catch_table', 'catch_table']);
  const group = drag('move', [10, 25], [0, 2]);
  assert.deepEqual(group.map(p => [p.z, p.source]), [[25, 'manual'], [20, 'catch_table'], [25, 'manual']]);
});

test('原地松手、调整半径、移动站位保留渔获来源', () => {
  const still = drag('move', [10, 20]);
  const resized = drag('resize', [22, 20]);
  const stand = drag('stand', [8, 9]);
  assert.equal(resized[0].radius, 12);
  assert.ok(stand.every(p => p.px === 8 && p.pz === 9));
  for (const points of [still, resized, stand]) {
    assert.ok(points.every(p => p.source === 'catch_table'));
    assert.deepEqual(points.map(p => [p.x, p.z]), [[10, 20], [30, 20], [50, 20]]);
  }
});
