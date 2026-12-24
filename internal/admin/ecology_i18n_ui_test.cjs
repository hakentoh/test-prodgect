const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');
const { languages, catalog, assertLocalizedUI } = require('./i18n_test_helpers.cjs');

const web = path.join(__dirname, 'web');
const loc = catalog('zh')['admin.waters.t1312'];
const calibration = { origin_x: 0, origin_z: 0, size: 400, paper: { offset_x: 0, offset_z: 0, scale: 5.12, width: 2048, height: 2048 } };
const fish = { fish_key: 'fixture_fish', name_zh: '原始鱼名', weight: 20, enabled: true };
const settings = { bite_probability: 1, bite_delay_fixed: 0, bite_delay_scale: 1, bite_delay_max: 20, bite_delay_lure_max: 6 };
const baitName = '原始饵名', groupName = '玩家原始分组';
const rawText = [fish.name_zh, baitName, groupName];

async function open(browser, language, t, paintRows, unauthorizedRead) {
  const context = await browser.newContext({ viewport: { width: 1600, height: 1100 }, reducedMotion: 'reduce' });
  t.after(() => context.close());
  const page = await context.newPage(), writes = [], errors = [], queries = [], pointQueries = [], unexpected = [];
  page.setDefaultTimeout(7000);
  page.on('pageerror', e => errors.push(e.message));
  t.after(() => { assert.deepEqual(errors, []); assert.deepEqual(unexpected, []); });
  await page.addInitScript(language => {
    window.__LANG__ = language;
    localStorage.setItem('rf4_admin_token', 'fixture-token');
  }, language);
  await page.route('**/*', async route => {
    const request = route.request(), url = new URL(request.url()), name = url.pathname;
    if (name === '/') return route.fulfill({ path: path.join(web, 'index.html') });
    if (name.startsWith('/app/')) return route.fulfill({ path: path.join(web, name.slice(1)) });
    if (name.startsWith('/paint-assets/')) return route.fulfill({ path: path.join(__dirname, '../ecology/paint/web', path.basename(name)) });
    if (name.startsWith('/maps/')) return route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="2048" height="2048"><rect width="2048" height="2048" fill="#234"/></svg>' });
    if (name.startsWith('/icons/')) return route.fulfill({ status: 404, body: '' });
    if (request.method() === 'POST' && ['/api/fish/paint', '/api/fish/water'].includes(name)) {
      writes.push({ path: name, body: request.postDataJSON() });
      return route.fulfill({ json: { ok: true, cells: 0, slept: [], warnings: [], points: [] } });
    }
    if (name === '/api/fixture-error') return route.fulfill({ status: 400, json: { error: '热点倍率上限 4.25：再高会让非热点格权重低于 1，请减少热点格或扩大活动区' } });
    if (unauthorizedRead && name === unauthorizedRead) return route.fulfill({ status: 401, json: { error_key: 'admin.api.session_expired' } });
    if (name.startsWith('/api/fish/') && url.searchParams.has('loc')) {
      queries.push(url.searchParams.get('loc'));
      if (['/api/fish/bait-drop-weights', '/api/fish/fish-bait-ranks', '/api/fish/hotspot-catch-expect'].includes(name)) {
        pointQueries.push({ name, wx: url.searchParams.get('wx'), wz: url.searchParams.get('wz'),
          gx: url.searchParams.get('gx'), gz: url.searchParams.get('gz') });
      }
    }
    const data = {
      '/api/me': { username: 'fixture-admin' }, '/api/dashboard': {}, '/api/tunables': {},
      '/api/fish/areas': [{ loc, fish_count: 1, map_kind: 'grid', calibration, texture: 'maps/fixture.svg' }],
      '/api/fish/config': { area: loc, fish: [fish], setting: settings },
      '/api/fish/paint': { rows: paintRows || [{ loc, fish_key: fish.fish_key, mode: 'area', weight: 20, color: '#ff6b6b', zone_depth_bands: [[1, 20]], zone_pref_depth: 8, zone_fixed_points: [{ x: 20, z: 20, gx: 0, gz: 0, radius: 8, shape: 'round', active: true }], zone_enabled: true, group: groupName }] },
      '/api/fish/paint/boosts': { rows: {} },
      // 鱼情查询会拒绝非水域格；测试点击地图中心，覆盖整张图避免落点漂移导致浮框打不开。
      '/api/fish/water': { rows: Array.from({ length: 80 * 80 }, (_, i) => ({ gx: i % 80, gz: Math.floor(i / 80), kind: 'pond', depth: 137 })) },
      '/api/fish/hotspots': { rows: [] }, '/api/bait/prefs': { rows: [] },
      '/api/fish/paint/group': { ok: true }, '/api/fish/paint/rarity': { ok: true },
      '/api/fish/paint/boost': { boost: 1, source: 'manual' },
      '/api/bait/categories': { categories: [{ key: 27, label: '饵料', label_key: 'admin.catalog.bait', count: 1, children: [{ sub: 1, label: '蠕虫', label_key: 'admin.bait_type.1', count: 1 }] }] },
      '/api/bait/items': { rows: [{ item_id: 'fixture_bait', name_zh: baitName, category: 27, category_name: '饵料', sub: 1, sub_label: '蠕虫' }] },
      '/api/fish/fish-bait-ranks': { fish_name: fish.name_zh, rows: [{ item_id: 'fixture_bait', name_zh: baitName, category_name: '饵料', sub_label: '蠕虫', tier: 0, evidence_tier: 1, official_pct: 50, strength: 1, diet_strength: 0.8, diet_label: '蠕虫', reason: '规则允许', weight: 20, share: 100 }], total: 1, denom: 20, present_weight: 20, point_weight: 20 },
      '/api/fish/hotspot-catch-expect': { ok: true, cell: [1, 1], fish_key: fish.fish_key, fish_name: fish.name_zh, bait: 'fixture_bait', bait_name: baitName, cell_in_hotspot: false, method: '浮钓/底钓', rods: 1, diel: [], day: { hours: 12, target: 3, share_pct: 50 }, night: { hours: 12, target: 2, share_pct: 50 }, note: '这条鱼没有好饵，按现有最适口饵估算。' },
    };
    if (name in data) return route.fulfill({ json: data[name] });
    if (name.startsWith('/api/')) unexpected.push(`${request.method()} ${name}`);
    return route.fulfill({ status: 404, json: { error: 'Unexpected fixture request' } });
  });
  await page.goto(`http://ecology.test/#waters/${encodeURIComponent(loc)}/eco`);
  await page.locator('.eco-zmap').waitFor();
  await page.waitForFunction(() => document.querySelector('.zmap-stage img')?.naturalWidth > 0);
  return { page, writes, queries, pointQueries };
}

async function clickMap(page) {
  const stage = page.locator('.zmap-stage');
  await stage.scrollIntoViewIfNeeded();
  const box = await stage.boundingBox();
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
}

test('ecology views and diagnostics translate every locale while retaining external names', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  for (const language of languages) await t.test(language, async st => {
    const { page, writes, queries, pointQueries } = await open(browser, language, st);
    const text = catalog(language);
    await assertLocalizedUI(page, rawText);
    await page.locator('button.map-pick').click();
    await page.locator('.map-pick-search').fill(text['admin.waters.t1312']);
    assert.equal(await page.locator('.map-pick-opt:visible').count(), 1);
    assert.equal(await page.locator('.map-pick-opt').getAttribute('data-loc'), loc);
    await assertLocalizedUI(page, rawText);
    await page.keyboard.press('Escape');

    await page.locator('.zmap-left .list-item.clickable').filter({ hasText: fish.name_zh }).click();
    for (const key of ['admin.ecology.text_248', 'admin.ecology.text_242']) {
      await page.locator('.zmap-viewbar').getByRole('button', { name: text[key], exact: true }).click();
      await assertLocalizedUI(page, rawText);
    }
    // 水域只读：鱼群设置/保存不出现，工具栏不留 null 文本，读数只取服务端 depth=137。
    assert.equal(await page.locator('.zmap-brush').isVisible(), false);
    assert.equal(await page.locator('.zmap-actions').count(), 0);
    assert.equal(await page.locator('.zmap-viewbar').getByRole('button', { name: text['admin.bait.save_5'], exact: true }).isVisible(), false);
    assert.equal(await page.locator('.zmap-tools').getByText('null', { exact: true }).count(), 0);
    const waterStage = page.locator('.zmap-stage');
    await waterStage.scrollIntoViewIfNeeded();
    const waterBox = await waterStage.boundingBox();
    await page.mouse.move(waterBox.x + waterBox.width / 2, waterBox.y + waterBox.height / 2);
    assert.match(await page.locator('.zmap-info-float').innerText(), /137/);
    assert.doesNotMatch(await page.locator('.zmap-info-float').innerText(), /20\s*m/i);
    assert.match(await page.locator('.zmap-left').innerText(), /137/);
    await page.locator('.zmap-viewbar').getByRole('button', { name: text['admin.ecology.text_248'], exact: true }).click();
    await page.locator('.zmap-tools').getByRole('button', { name: text['admin.shop.t1032'], exact: true }).click();
    await clickMap(page);
    await page.locator('.zmap-float').getByText(baitName, { exact: false }).first().waitFor();
    await assertLocalizedUI(page, rawText);
    // 回归：鱼情三个接口必须带真实落点 wx/wz，不能再拿格中心当热点命中点。
    assert.ok(pointQueries.length >= 2, `应有鱼情诊断请求（权重/鱼获预期），实际 ${pointQueries.length}`);
    for (const q of pointQueries) {
      assert.ok(Number.isFinite(Number(q.wx)) && Number.isFinite(Number(q.wz)), `${q.name} 必须传真实落点 wx/wz`);
      const centerX = (Number(q.gx) + 0.5) * 8, centerZ = (Number(q.gz) + 0.5) * 8;
      assert.ok(Math.abs(Number(q.wx) - centerX) > 0.01 || Math.abs(Number(q.wz) - centerZ) > 0.01,
        `${q.name} 落点不应退化成格中心 (${centerX},${centerZ})`);
    }
    assert.ok(/\([\d.]+, [\d.]+\)/.test(await page.locator('.zmap-float').innerText()), '浮框应显示真实落饵点坐标');
    // 回归：一昼夜鱼获块必须在长列表上方完整可见，不能被 flex 压成一条缝后被 overflow 裁掉。
    const expectFold = await page.evaluate((label) => {
      const box = document.querySelector('.zmap-float');
      const d = [...box.querySelectorAll('details.zmap-note')].find((x) => (x.querySelector('summary')?.textContent || '').includes(label));
      if (!d) return null;
      const br = box.getBoundingClientRect(), dr = d.getBoundingClientRect();
      const body = d.querySelector('.zmap-note-body');
      return { open: d.open, index: [...box.children].indexOf(d), h: dr.height,
        bodyH: body ? body.getBoundingClientRect().height : 0,
        top: dr.top, bottom: dr.bottom, boxTop: br.top, boxBottom: br.bottom };
    }, text['admin.ecology.text_112']);
    assert.ok(expectFold, '一昼夜鱼获块应存在');
    assert.equal(expectFold.open, true, '一昼夜鱼获块应默认展开');
    assert.equal(expectFold.index, 3, '一昼夜鱼获块应固定在列表上方');
    assert.ok(expectFold.h >= expectFold.bodyH - 1, `鱼获块高度 ${expectFold.h} 应容纳正文 ${expectFold.bodyH}`);
    assert.ok(expectFold.top >= expectFold.boxTop - 1 && expectFold.bottom <= expectFold.boxBottom + 1,
      `鱼获块 ${expectFold.top}-${expectFold.bottom} 应落在浮框 ${expectFold.boxTop}-${expectFold.boxBottom} 内`);
    // 列表收纳按钮与四角尺寸拖动。
    const floatBox = page.locator('.zmap-float');
    const beforeResize = await floatBox.boundingBox();
    await floatBox.getByRole('button', { name: text['admin.ecology.text_321'], exact: true }).click();
    assert.equal(await floatBox.locator('.list-item').count(), 0, '收纳后不应再列鱼/饵条目');
    await floatBox.getByRole('button', { name: text['admin.ecology.text_322'], exact: true }).click();
    assert.ok(await floatBox.locator('.list-item').count() > 0, '展开后应恢复条目');
    // 浮框默认贴右边缘，se 向右会被视口宽度截断；用 sw 角向左下拖才能验证双向放大。
    const corner = await floatBox.locator('.zmap-resize-handle[data-dir="sw"]').boundingBox();
    await page.mouse.move(corner.x + corner.width / 2, corner.y + corner.height / 2);
    await page.mouse.down();
    await page.mouse.move(corner.x - 60, corner.y + 40, { steps: 5 });
    await page.mouse.up();
    const afterResize = await floatBox.boundingBox();
    assert.ok(afterResize.width > beforeResize.width + 20 && afterResize.height > beforeResize.height + 20,
      `右下角拖动应放大浮框：${JSON.stringify(beforeResize)} → ${JSON.stringify(afterResize)}`);
    await page.locator('.zmap-float').getByRole('button', { name: text['admin.ecology.text_094'], exact: true }).click();
    await page.locator('.zmap-right-tabs').getByRole('tab', { name: text['admin.ecology.text_270'], exact: true }).click();
    await page.locator('.zmap-side').getByText(baitName, { exact: true }).waitFor();
    await assertLocalizedUI(page, rawText);

    const message = await page.evaluate(async () => {
      try { await (await import('/app/core.js')).api('/api/fixture-error'); } catch (error) { return error.message; }
    });
    assert.equal(message, text['admin.ecology.server_061'].replace('{v0}', '4.25'));
    assert.ok(queries.length > 3 && queries.every(value => value === loc));
    assert.deepEqual(writes, []);
  });
});

test('ecology edits preserve canonical identities and user group names in another locale', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, writes } = await open(browser, 'ru', t);
  const text = catalog('ru');
  await page.locator('.zmap-left .list-item.clickable').filter({ hasText: fish.name_zh }).click();
  const saved = page.waitForRequest(request => request.method() === 'POST' && new URL(request.url()).pathname === '/api/fish/paint' && request.postDataJSON().weight === 25);
  const weight = page.locator('.zmap-left').getByText(text['admin.ecology.text_199'], { exact: true }).locator('..').getByRole('spinbutton');
  await weight.fill('25');
  await weight.press('Tab');
  const body = (await saved).postDataJSON();
  assert.equal(body.loc, loc);
  assert.equal(body.fish_key, fish.fish_key);
  assert.equal(body.group, groupName);
  assert.equal(body.mode, 'area');
  assert.equal('cells' in body, false);
  assert.equal('zone_cells' in body, false);
  assert.equal(body.zone_pref_depth, 8);
  assert.deepEqual(body.zone_depth_bands, [[1, 20]]);
  assert.equal(body.zone_fixed_points.length, 1);
  assert.equal(body.zone_fixed_points[0].x, 20);
  assert.equal(body.zone_fixed_points[0].radius, 8);

  await page.locator('.zmap-viewbar').getByRole('button', { name: text['admin.ecology.text_242'], exact: true }).click();
  assert.equal(await page.locator('.zmap-brush').isVisible(), false);
  assert.equal(await page.locator('.zmap-actions').count(), 0);
  assert.equal(await page.locator('.zmap-tools').getByText('null', { exact: true }).count(), 0);
  await clickMap(page);
  assert.equal(writes.filter((w) => w.path === '/api/fish/water').length, 0);
  await assertLocalizedUI(page, rawText);
});

// PR-4 终态：深水模式及阈值字段已随旧涂色模型删除（Validate 只接受
// global/area，00116 迁移把旧深水行归一为 global），故 #751 的 deep round-trip
// 用例在本分支不适用；只读 401 草稿保护用例继续保留。

// P2 回归：只读接口 401 不能让 core 清 token 关掉侧页吞掉草稿；
// 编辑器应保留 DOM、显示过期横幅并提供重新登录按钮。
test('read-only 401 keeps the editor side page and shows re-login', async t => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page } = await open(browser, 'zh', t, undefined, '/api/fish/paint/boosts');
  // 编辑器整页保留（core 没清 token / 没强制跳登录页）。
  assert.equal(await page.locator('.eco-zmap').count(), 1, '编辑器 DOM 不应被 401 拆掉');
  assert.equal(await page.evaluate(() => localStorage.getItem('rf4_admin_token')), 'fixture-token', 'token 不应被只读 401 清掉');
  // 过期横幅可见，并带重新登录按钮。
  await page.locator('.zmap-session-expired').waitFor({ state: 'visible' });
  assert.match(await page.locator('.zmap-session-expired').innerText(), /登录|sign|Вход/i);
  assert.equal(await page.locator('.zmap-session-expired button').count(), 1, '横幅应提供重新登录入口');
});
