const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require('playwright');

async function openPlayer(t, legacy = false, overrides = {}) {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const page = await browser.newPage({ timezoneId: 'Asia/Hong_Kong' });
  page.setDefaultTimeout(5000);
  await page.addInitScript(() => localStorage.setItem('rf4_admin_token', 'fixture'));
  const p = { uid: 42, name: '测试玩家', level: 3, banned: false, items: [], keepnet: [], mails: [], skills: [], ...overrides };
  const writes = [];
  await page.route('**/*', route => {
    const req = route.request();
    const url = new URL(req.url()).pathname;
    if (url === '/' || url.startsWith('/app/')) {
      return route.fulfill({ path: path.join(__dirname, 'web', url === '/' ? (legacy ? 'legacy.html' : 'index.html') : url.slice(1)) });
    }
    if (url === '/api/players/ban') {
      const body = req.postDataJSON();
      writes.push(body);
      Object.assign(p, body);
      return route.fulfill({ json: { ok: true } });
    }
    return route.fulfill({ json: ({ '/api/me': { username: 'test' }, '/api/players': [p], '/api/players/detail': p })[url] || {} });
  });
  await page.goto('http://ban.test/' + (legacy ? '#players' : '#players/42/profile'));
  return { page, writes, player: p };
}

for (const filtered of [true, false]) {
  test((filtered ? '搜索排除当前玩家' : '当前玩家在前 100 条之外') + '时仍刷新封禁到期状态并保留草稿', async t => {
    const { page, writes, player } = await openPlayer(t, false, { profile_instance: 'current', banned: true, ban_until: 4070908805, ban_reason: '限时理由' });
    await page.clock.install({ time: new Date('2099-01-01T00:00:00Z') });
    const others = Array.from({ length: filtered ? 1 : 100 }, (_, i) => ({ uid: 1000 + i, name: '其他玩家' + i, level: 1 }));
    await page.route(url => url.pathname === '/api/players', route => {
      const q = new URL(route.request().url()).searchParams.get('q');
      return route.fulfill({ json: filtered && !q ? [player] : others });
    });
    await page.reload();
    const button = name => page.getByRole('button', { name, exact: true });
    await button('修改封禁').waitFor();
    const nickname = page.locator('#view label').filter({ has: page.getByText('昵称', { exact: true }) }).locator('input');
    await nickname.fill('未保存的昵称');
    const search = page.locator('.roster-toolbar input[type=search]');
    if (filtered) {
      await search.fill('其他玩家');
      await page.clock.fastForward(300);
    }
    await page.locator('.whorow').getByText('其他玩家0', { exact: true }).waitFor();
    // 浏览器时间已过期时，仍以服务端匹配当前档案的结果为准。
    const checks = [];
    await page.route(url => url.pathname === '/api/players/detail', route => {
      const query = new URL(route.request().url()).searchParams;
      checks.push([query.get('uid'), query.get('ban_only')]);
      const { uid, profile_instance, banned, ban_until, ban_reason } = player;
      return route.fulfill({ json: { uid, profile_instance, banned, ban_until, ban_reason } });
    });
    Object.assign(player, { banned: false, ban_until: 0, ban_reason: '' });
    await page.clock.fastForward(8100);
    await button('封禁').waitFor();
    assert.deepEqual(checks, [['42', '1']]);
    assert.equal(await button('解除封禁').count(), 0);
    assert.equal(await button('修改封禁').count(), 0);
    assert.equal(await page.getByText('限时理由', { exact: true }).isVisible(), false);
    assert.equal(await nickname.inputValue(), '未保存的昵称');
    assert.equal(await search.inputValue(), filtered ? '其他玩家' : '');
    assert.deepEqual(writes, []);
  });
}

test('旧版玩家页可设置解封时间和理由', async t => {
  const { page, writes } = await openPlayer(t, true);
  await page.getByRole('button', { name: '封禁玩家', exact: true }).click();
  await page.locator('#banUntil').fill('2099-01-01T08:00');
  await page.locator('#banReason').fill('聊天违规 <test>');
  await page.locator('#saveBan').click();
  await page.locator('#playerDetail p').filter({ hasText: '聊天违规 <test>' }).waitFor();
  assert.deepEqual(writes, [{ uid: 42, banned: true, ban_until: 4070908800, ban_reason: '聊天违规 <test>' }]);
});

test('玩家详情支持限时封禁、改为永久和提前解封', async t => {
  const { page, writes } = await openPlayer(t);
  const button = (name, root = page) => root.getByRole('button', { name, exact: true });
  const dialog = page.getByRole('dialog');
  await button('封禁').click();
  await button('封禁', dialog).click();
  await page.getByText('请选择未来的解封时间', { exact: true }).waitFor();
  assert.equal(writes.length, 0);
  await dialog.locator('input[type=datetime-local]').fill('2099-01-01T08:00');
  await dialog.getByLabel('封禁理由').fill('聊天违规 <test>');
  await button('封禁', dialog).click();
  await page.getByText('聊天违规 <test>', { exact: true }).waitFor();
  assert.deepEqual(writes[0], { uid: 42, banned: true, ban_until: 4070908800, ban_reason: '聊天违规 <test>' });
  assert.equal(await page.locator('.player-actions button').count(), 4);
  await button('修改封禁').click();
  assert.equal(await dialog.locator('input[type=datetime-local]').inputValue(), '2099-01-01T08:00');
  await dialog.locator('select').selectOption('permanent');
  assert.equal(await dialog.locator('input[type=datetime-local]').isVisible(), false);
  await button('保存修改', dialog).click();
  await page.getByText('永久封禁', { exact: true }).waitFor();
  assert.equal(writes[1].ban_until, 0);
  await button('解除封禁').click();
  await button('解除封禁', dialog).click();
  await button('封禁').waitFor();
  assert.deepEqual(writes[2], { uid: 42, banned: false });
});

for (const legacy of [false, true]) {
  test((legacy ? '旧版' : '新版') + '只修改封禁理由保留解封秒数，修改时间仍按新值保存', async t => {
    const { page, writes } = await openPlayer(t, legacy, { banned: true, ban_until: 4070908845, ban_reason: '原理由' });
    const edit = page.getByRole('button', { name: '修改封禁', exact: true });
    const root = legacy ? page : page.getByRole('dialog');
    const save = legacy ? page.locator('#saveBan') : root.getByRole('button', { name: '保存修改', exact: true });
    await edit.click();
    await root.locator(legacy ? '#banReason' : 'textarea').fill('新理由');
    await save.click();
    await (legacy ? page.locator('#playerDetail p').filter({ hasText: '新理由' }) : page.getByText('新理由', { exact: true })).waitFor();
    assert.deepEqual(writes[0], { uid: 42, banned: true, ban_until: 4070908845, ban_reason: '新理由' });
    await edit.click();
    await root.locator(legacy ? '#banUntil' : 'input[type=datetime-local]').fill('2099-01-01T08:02');
    await save.click();
    await save.waitFor({ state: 'hidden' });
    assert.equal(writes[1].ban_until, 4070908920);
  });

  test((legacy ? '旧版' : '新版') + '理由编辑器保留分段、字符和标记，超长禁止提交', async t => {
    const { page, writes } = await openPlayer(t, legacy);
    const click = name => page.getByRole('button', { name, exact: true }).click();
    await click(legacy ? '封禁玩家' : '封禁');
    const root = legacy ? page : page.getByRole('dialog');
    const reason = root.locator(legacy ? '#banReason' : 'textarea');
    await root.locator(legacy ? '#banMode' : 'select').selectOption('permanent');
    const submit = legacy ? page.locator('#saveBan') : root.getByRole('button', { name: '封禁', exact: true });
    const text = '第一段 🐟\n\n  第二段 </textarea><b>文本</b>\n' + '字'.repeat(160);
    await reason.fill('🐟'.repeat(601));
    await submit.click();
    assert.equal(writes.length, 0);
    await reason.fill(text);
    await root.getByText([...text].length + ' / 600', { exact: true }).waitFor();
    await submit.click();
    await click('修改封禁');
    assert.equal(writes[0].ban_reason, text);
    assert.equal(await reason.inputValue(), text);
    assert.equal(await root.locator('b').filter({ hasText: '文本' }).count(), 0);
  });
}

test('封禁理由与期限控件在深浅主题下保持一致，聚焦时文字可读', async t => {
  const { page } = await openPlayer(t);
  await page.getByRole('button', { name: '封禁', exact: true }).click();
  const dialog = page.getByRole('dialog');
  const reason = dialog.getByLabel('封禁理由');
  const mode = dialog.locator('select');
  const colors = el => el.evaluate(node => {
    const css = getComputedStyle(node);
    return { background: css.backgroundColor, color: css.color, border: css.borderTopColor };
  });
  const text = '违反聊天规则\n请遵守社区规范。';
  await reason.fill(text);
  for (const theme of ['dark', 'light']) {
    await page.emulateMedia({ colorScheme: theme });
    await page.locator('html[data-theme=' + theme + ']').waitFor();
    await mode.focus();
    const idle = await colors(reason);
    assert.equal(idle.background, (await colors(mode)).background, theme);
    await reason.focus();
    const active = await colors(reason);
    assert.notEqual(active.border, idle.border);
    for (const state of [idle, active]) {
      const red = rgb => Number(rgb.match(/\d+/)[0]);
      assert.equal(red(state.background) < 128, theme === 'dark', JSON.stringify(state));
      assert.equal(red(state.color) > 128, theme === 'dark', JSON.stringify(state));
    }
    assert.equal(await reason.inputValue(), text);
  }
});
