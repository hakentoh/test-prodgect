// 玩家管理与玩家账号融合 + 新增账号交互 UI 美化回归测试：
//   1) 左栏已合并为 12 项导航，#accounts 自动跳转到 #players/accounts；
//   2) 新增玩家账号弹窗在深色/浅色下具备全宽输入行、主按钮暖金高亮、随机密码生成、
//      Enter 提交、表单校验、新增成功凭证回执以及「管理玩家档案」跳转；
//   3) 账号列表展示关联档案并支持删除账号（提示连带清空档案）；
//   4) 玩家详情右栏展示关联登录账号卡片及快捷操作，零页面错误。
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');

const webRoot = path.join(__dirname, 'web');

async function openMockAdmin(browser, { theme = 'dark', hash = '#players/accounts' } = {}) {
  const page = await browser.newPage({ viewport: { width: 1280, height: 860 }, reducedMotion: 'reduce' });
  page.setDefaultTimeout(5000);
  const errors = [];
  const writes = [];
  page.on('pageerror', (e) => errors.push(e.message));

  let accounts = [
    {
      userid: 1001001, account_instance: 'acc-1', profile_instance: 'save-1001001',
      username: 'existing_user',
      status: 'active',
      note: '老玩家',
      created_by: 'admin',
      created_ts: 1700000000,
      has_profile: true,
      profile_name: '老渔夫',
      profile_level: 12,
    },
  ];
  let players = [
    {
      uid: 1001001,
      name: '老渔夫',
      level: 12,
      xp: 4200,
      silver: 15000,
      gold: 200,
      bank: 0,
      banned: false,
      online: false,
      online_known: true,
      account_username: 'existing_user',
      account_status: 'active',
    },
    {
      uid: 1000001, name: '湖边老张', level: 31, xp: 12500, silver: 87500, gold: 20,
      bank: 0, banned: false, online: false, online_known: true,
    },
  ];

  await page.addInitScript(({ theme }) => {
    localStorage.setItem('rf4_admin_token', 'fixture-token');
    localStorage.setItem('rf4.theme', theme);
  }, { theme });

  await page.route('**/*', async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const p = url.pathname;
    if (p === '/' || p.startsWith('/app/')) {
      const file = path.join(webRoot, p === '/' ? 'index.html' : p.slice(1));
      return fs.existsSync(file) ? route.fulfill({ path: file }) : route.fulfill({ status: 404, body: '' });
    }
    if (p === '/api/me') return route.fulfill({ json: { username: 'admin' } });
    if (p === '/api/dashboard') return route.fulfill({ json: { sessions: 0, players: players.length, tunables: 12 } });
    if (p === '/api/accounts' && req.method() === 'GET') {
      return route.fulfill({ json: accounts });
    }
    if (p === '/api/accounts' && req.method() === 'POST') {
      const body = req.postDataJSON();
      writes.push([p, body]);
      const created = {
        userid: 1001002, account_instance: 'acc-2', profile_instance: 'save-1001002',
        username: body.username,
        status: 'active',
        note: body.note || '',
        created_by: 'admin',
        created_ts: Math.floor(Date.now() / 1000),
        has_profile: true,
        profile_name: body.nickname || body.username,
        profile_level: 1,
      };
      accounts = [...accounts, created];
      players = [...players, {
        uid: created.userid,
        name: created.profile_name,
        level: 1,
        xp: 0,
        silver: 5000,
        gold: 0,
        bank: 0,
        banned: false,
        online: false,
        online_known: true,
        account_username: created.username,
        account_status: 'active',
      }];
      return route.fulfill({ json: created });
    }
    if (p === '/api/accounts/bind' && req.method() === 'POST') {
      const body = req.postDataJSON();
      writes.push([p, body]);
      if (body.profile_instance !== 'save-' + body.userid) {
        return route.fulfill({ status: 409, json: { error_key: 'admin.accounts.profile_changed' } });
      }
      if (accounts.some((a) => a.username === body.username)) {
        return route.fulfill({ status: 409, json: { error_key: 'admin.accounts.username_taken' } });
      }
      const pl = players.find((item) => item.uid === body.userid);
      const linked = {
        userid: pl.uid, account_instance: 'linked', profile_instance: body.profile_instance, username: body.username, status: 'active', has_profile: true,
        profile_name: pl.name, profile_level: pl.level,
      };
      accounts.push(linked);
      pl.account_username = body.username;
      pl.account_status = linked.status;
      return route.fulfill({ json: linked });
    }
    if (p === '/api/accounts/delete') {
      const body = req.postDataJSON();
      writes.push([p, body]);
      accounts = accounts.filter((a) => a.userid !== body.userid);
      players = players.filter((pl) => pl.uid !== body.userid);
      return route.fulfill({ json: { deleted: true, userid: body.userid, profile_deleted: true } });
    }
    if (p === '/api/players') {
      return route.fulfill({ json: players });
    }
    if (p === '/api/players/detail') {
      const uid = Number(url.searchParams.get('uid'));
      const pl = players.find((item) => item.uid === uid) || players[0];
      const acc = accounts.find((item) => item.userid === pl?.uid) || null;
      return route.fulfill({
        json: {
          ...pl,
          profile_instance: 'save-' + pl.uid,
          membership: 0,
          membership_exp: 0,
          membership_active: false,
          stars: 0,
          email: '',
          role: 0,
          item_count: 0,
          keepnet_count: 0,
          mail_count: 0,
          items: [],
          keepnet: [],
          mails: [],
          skills: [],
          skill_total: 0,
          skill_spent: 0,
          skill_bonus: 0,
          available_points: 0,
          happy_hour: {},
          account: acc,
        },
      });
    }
    return route.fulfill({ json: {} });
  });

  await page.goto(`http://accounts-merge.test/${hash}`);
  return { page, errors, writes };
}

test('#accounts 重定向到 #players/accounts，且左侧导航只保留 13 项合并入口', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, errors } = await openMockAdmin(browser, { hash: '#accounts' });

  await page.waitForFunction(() => location.hash === '#players/accounts');
  await page.getByRole('heading', { name: '账号列表', exact: true }).waitFor();
  const navLinks = page.locator('#rail a');
  assert.equal(await navLinks.count(), 13);
  assert.equal(await page.locator('#rail a[href="#accounts"]').count(), 0);
  assert.equal(await page.locator('#rail a[href="#players"]').getAttribute('aria-current'), 'page');
  assert.deepEqual(errors, []);
});

test('新增玩家账号弹窗美观布局、全宽输入行、暖金主按钮与凭证回执联动档案', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, errors, writes } = await openMockAdmin(browser, { theme: 'dark', hash: '#players/accounts' });

  await page.getByRole('button', { name: '新增账号' }).click();
  const dlg = page.getByRole('dialog', { name: '新增玩家账号' });
  await dlg.waitFor();

  // 检查弹窗类与输入行宽度、主按钮配色（不能在暗色下变成刺眼纯白或窄输入框），
  // 以及「随机生成」/「眼睛」两个附属控件没被全站裸 button 规则吃成白块。
  const metrics = await dlg.evaluate((el) => {
    const bodyRect = el.querySelector('.dialog-body').getBoundingClientRect();
    const userInput = el.querySelector('input[maxlength="20"]');
    const userRect = userInput.getBoundingClientRect();
    const shellRect = userInput.closest('.acct-shell').getBoundingClientRect();
    const primaryBtn = el.querySelector('.dialog-foot .btn.primary');
    const primaryBg = getComputedStyle(primaryBtn).backgroundColor;
    const genBtn = el.querySelector('.acct-gen-btn');
    const genBg = getComputedStyle(genBtn).backgroundColor;
    const eyeBtn = el.querySelector('.acct-icon-btn');
    const eyeBg = getComputedStyle(eyeBtn).backgroundColor;
    const swatch = document.createElement('span');
    el.append(swatch);
    swatch.style.backgroundColor = 'var(--accent)';
    const accentBg = getComputedStyle(swatch).backgroundColor;
    swatch.remove();
    return {
      hasAccountClass: el.classList.contains('account-dialog'),
      bodyW: bodyRect.width,
      inputW: userRect.width,
      shellW: shellRect.width,
      ratio: userRect.width / bodyRect.width,
      primaryBg,
      accentBg,
      genBg,
      eyeBg,
      genPadding: getComputedStyle(genBtn).padding,
    };
  });
  assert.equal(metrics.hasAccountClass, true);
  assert.ok(metrics.ratio > 0.6, `输入框应占满输入行（图标 + 尾部按钮之外）: ${JSON.stringify(metrics)}`);
  assert.ok(metrics.shellW / metrics.bodyW > 0.85, `输入行应占满内容宽度: ${JSON.stringify(metrics)}`);
  assert.equal(metrics.primaryBg, metrics.accentBg, `主按钮应使用主题强调色: ${JSON.stringify(metrics)}`);
  // 附属控件是透明/半透明胶囊，不能是「深墨实底」或暗色下的纯白实底。
  assert.ok(!/rgb\(233, 239, 230\)/.test(metrics.genBg), `随机生成按钮不应为暗色下纯白实底: ${metrics.genBg}`);
  assert.ok(!/rgb\(233, 239, 230\)/.test(metrics.eyeBg), `眼睛按钮不应为暗色下纯白实底: ${metrics.eyeBg}`);
  assert.ok(metrics.genPadding.startsWith('0px 10px'), `随机生成按钮应为小胶囊: ${metrics.genPadding}`);

  // 校验拦截：短密码不能提交。
  await dlg.locator('input[maxlength="20"]').fill('new_angler');
  await dlg.locator('input[maxlength="64"]').fill('123');
  await dlg.getByRole('button', { name: '新增账号', exact: true }).click();
  await dlg.getByRole('alert').getByText('至少需要 6 位字符').waitFor();
  assert.deepEqual(writes, []);

  // 随机生成密码并填入初始昵称与备注。
  await dlg.getByRole('button', { name: '随机生成' }).click();
  const generatedPw = await dlg.locator('input[maxlength="64"]').inputValue();
  assert.ok(generatedPw.length >= 12, '随机密码长度应 >= 12');
  await dlg.locator('input[maxlength="24"]').fill('新锐钓手');
  await dlg.locator('input[maxlength="80"]').fill('测试建号');

  await dlg.getByRole('button', { name: '新增账号', exact: true }).click();
  await dlg.getByRole('heading', { name: '玩家账号已新增' }).waitFor();
  // 回执里 UID / 用户名 / 档案都可见，密码默认隐藏、点眼睛才显示。
  await dlg.getByText('1001002', { exact: true }).waitFor();
  await dlg.getByText('new_angler', { exact: true }).waitFor();
  assert.equal(await dlg.getByText(generatedPw, { exact: true }).count(), 0, '回执默认不应明文显示密码');
  await dlg.locator('.acct-cred-card button.acct-icon-btn').click();
  await dlg.getByText(generatedPw, { exact: true }).waitFor();
  assert.equal(writes.length, 1);
  assert.deepEqual(writes[0], ['/api/accounts', {
    username: 'new_angler',
    password: generatedPw,
    nickname: '新锐钓手',
    note: '测试建号',
  }]);

  // 点击「管理玩家档案」应跳到新玩家的档案详情页，并展示关联账号卡片。
  await dlg.getByRole('button', { name: '管理玩家档案' }).click();
  await page.waitForFunction(() => location.hash === '#players/1001002/profile');
  await page.getByRole('heading', { name: '新锐钓手（UID 1001002）', exact: true }).waitFor();
  await page.getByRole('heading', { name: '登录账号', exact: true }).waitFor();
  assert.ok(await page.locator('aside').getByText('new_angler', { exact: true }).isVisible());
  assert.deepEqual(errors, []);
});

test('档案标题中的账号入口在明暗主题下可用，窄屏操作按钮成对排列', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, errors, writes } = await openMockAdmin(browser, { hash: '#players/1000001/profile' });
  const chip = page.locator('.player-heading').getByRole('button', { name: '未设置账号' });
  await chip.waitFor();
  await page.evaluate(() => document.fonts.ready);
  for (const [theme, width] of [['light', 1920], ['dark', 320]]) {
    await page.setViewportSize({ width, height: 860 });
    await page.evaluate(value => { document.documentElement.dataset.theme = value; }, theme);
    const layout = await chip.evaluate(button => {
      const card = button.closest('.player-overview');
      const bounds = card.getBoundingClientRect();
      const actions = [...card.querySelectorAll('.player-actions button')];
      const fits = [button, ...actions].every(el => {
        const rect = el.getBoundingClientRect();
        return rect.left >= bounds.left && rect.right <= bounds.right + 1 && el.scrollWidth <= el.clientWidth + 1;
      });
      return {
        rounded: parseFloat(getComputedStyle(button).borderRadius) >= button.offsetHeight / 2,
        fits: fits && bounds.right <= innerWidth + 1,
        rows: actions.map(el => el.offsetTop),
        height: Math.min(...actions.map(el => el.offsetHeight)),
      };
    });
    assert.ok(layout.rounded && layout.fits, JSON.stringify(layout));
    assert.equal(layout.rows.length, 4);
    assert.equal(layout.rows[0], layout.rows[1]);
    assert.equal(layout.rows[2], layout.rows[3]);
    assert.equal(new Set(layout.rows).size, width === 320 ? 2 : 1);
    assert.ok(layout.height >= (width === 320 ? 44 : 36));
  }
  await chip.press('Enter');
  const dlg = page.getByRole('dialog', { name: '设置账号密码' });
  await dlg.getByRole('button', { name: '取消', exact: true }).click();
  assert.deepEqual(writes, []);
  assert.deepEqual(errors, []);
});

test('同一 UID 删档重建后提示刷新，保留输入和原页面草稿', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, errors, writes } = await openMockAdmin(browser, { hash: '#players/1000001/profile' });
  const nickname = page.locator('.player-profile-form input').first();
  await nickname.fill('尚未保存的昵称');
  await page.getByRole('button', { name: '设置账号密码', exact: true }).click();
  const dlg = page.getByRole('dialog', { name: '设置账号密码' });
  const name = dlg.locator('input[maxlength="20"]');
  await name.fill('lake_angler');
  await dlg.locator('input[type="password"]').fill('sample123');
  await page.route('**/api/accounts/bind', (route) => route.fulfill({
    status: 409, json: { error_key: 'admin.accounts.profile_changed' },
  }));
  await dlg.getByRole('button', { name: '保存', exact: true }).click();
  await dlg.getByText('原档案已变更，请刷新页面并重新核对角色。').waitFor();
  assert.equal(await name.inputValue(), 'lake_angler');
  await dlg.getByRole('button', { name: '取消', exact: true }).click();
  assert.equal(await nickname.inputValue(), '尚未保存的昵称');
  assert.deepEqual(writes, []);
  assert.deepEqual(errors, []);
});

test('旧角色直接设置账号密码，重名可更正，保存后仍是原档案', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, errors, writes } = await openMockAdmin(browser, { hash: '#players/1000001/profile' });
  const setLogin = page.getByRole('button', { name: '设置账号密码', exact: true });
  const nickname = page.locator('.player-profile-form input').first();
  await nickname.fill('尚未保存的昵称');
  await setLogin.click();
  const dlg = page.getByRole('dialog', { name: '设置账号密码' });
  await dlg.getByText('湖边老张（UID 1000001） · Lv.31', { exact: true }).waitFor();
  assert.equal(await dlg.locator('input').count(), 2);
  const name = dlg.locator('input[maxlength="20"]');
  const password = dlg.locator('input[type="password"]');
  await name.fill('existing_user');
  await password.fill('sample123');
  await dlg.getByRole('button', { name: '保存', exact: true }).click();
  await dlg.getByText('该用户名已被使用，请换一个。').waitFor();
  await name.fill('lake_angler');
  await password.press('Enter');
  await dlg.getByRole('heading', { name: '账号密码已设置' }).waitFor();
  await dlg.getByText('湖边老张 · Lv.31', { exact: true }).waitFor();
  assert.equal(await dlg.getByRole('button', { name: '管理玩家档案' }).count(), 0);
  await dlg.getByRole('button', { name: '完成' }).click();
  await page.locator('aside').getByText('lake_angler', { exact: true }).waitFor();
  await page.locator('.player-heading').getByRole('link', { name: '@lake_angler' }).waitFor();
  await page.getByRole('button', { name: '改密', exact: true }).waitFor();
  assert.equal(await setLogin.count(), 0);
  assert.equal(await nickname.inputValue(), '尚未保存的昵称');
  assert.equal(new URL(page.url()).hash, '#players/1000001/profile');
  assert.deepEqual(writes, ['existing_user', 'lake_angler'].map((username) => [
    '/api/accounts/bind', { userid: 1000001, profile_instance: 'save-1000001', username, password: 'sample123' },
  ]));
  assert.deepEqual(errors, []);
});

test('账号列表把时间压成一行、操作收成图标按钮且不溢出容器', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, errors } = await openMockAdmin(browser, { theme: 'dark', hash: '#players/accounts' });
  await page.getByRole('heading', { name: '账号列表', exact: true }).waitFor();

  const info = await page.evaluate(() => {
    const tbl = document.querySelector('#work .tbl.acct-tbl');
    const table = tbl.querySelector('table');
    const row = table.querySelector('tbody tr');
    const actsCell = row.querySelector('td.acct-col-acts');
    const actsBox = actsCell.querySelector('.acct-rowacts');
    const uname = row.querySelector('.acct-uname');
    // 时间列必须只有一层（相对/短时间 + 创建者并排），不能退回「相对时间/完整时间/创建者」三行。
    const when = row.querySelector('.acct-when');
    const whenLines = when ? Math.round(when.getBoundingClientRect().height / parseFloat(getComputedStyle(when.firstChild).lineHeight || '16')) : 0;
    // 档案链接是全站「裸 button = 深墨实底」规则的例外：内边距必须为 0，
    // 否则 9px 18px 的内边距会吃掉整列宽度，档案名被压成 0 宽只剩等级胶囊。
    const profileLink = row.querySelector('.acct-profile-link');
    const profileName = row.querySelector('.acct-profile-name');
    // 表头与数据统一水平/垂直居中：逐列读取计算样式，并量一次操作组中心与单元格中心的偏差。
    const ths = [...table.querySelectorAll('thead th')];
    const cells = [...row.children];
    const actButtons = [...actsBox.querySelectorAll('button')].map((b) => b.getBoundingClientRect());
    const actsCellRect = actsCell.getBoundingClientRect();
    const groupCenter = (Math.min(...actButtons.map((b) => b.left)) + Math.max(...actButtons.map((b) => b.right))) / 2;
    const actsCenter = (actsCellRect.left + actsCellRect.right) / 2;
    return {
      hasTblClass: tbl.classList.contains('acct-tbl'),
      overflowX: tbl.scrollWidth > tbl.clientWidth,
      actsRight: Math.round(actsBox.getBoundingClientRect().right),
      cellRight: Math.round(actsCell.getBoundingClientRect().right),
      actsCount: actsBox.children.length,
      whenLines,
      whenHeight: Math.round(when.getBoundingClientRect().height),
      profilePadLeft: profileLink ? getComputedStyle(profileLink).paddingLeft : '',
      profileNameW: profileName ? Math.round(profileName.getBoundingClientRect().width) : 0,
      profileNameText: profileName ? profileName.textContent : '',
      headerAlign: ths.map((th) => getComputedStyle(th).textAlign),
      bodyAlign: cells.map((td) => getComputedStyle(td).textAlign),
      headerVAlign: ths.map((th) => getComputedStyle(th).verticalAlign),
      bodyVAlign: cells.map((td) => getComputedStyle(td).verticalAlign),
      actsCenterDelta: Math.round(Math.abs(groupCenter - actsCenter) * 10) / 10,
      // 行内操作必须是 28px 的图标按钮，不是文字按钮
      btnWidths: [...actsBox.querySelectorAll('button')].map((b) => Math.round(b.getBoundingClientRect().width)),
      btnHasSvg: [...actsBox.querySelectorAll('button')].every((b) => b.querySelector('svg')),
      unameText: uname.textContent,
      unameTitle: uname.title,
    };
  });

  assert.equal(info.hasTblClass, true);
  assert.equal(info.overflowX, false, '表格不应横向溢出（操作列被挤出容器）');
  assert.ok(info.actsRight <= info.cellRight, `操作按钮组应落在单元格内: ${JSON.stringify(info)}`);
  assert.deepEqual(info.headerAlign, Array(6).fill('center'), `表头应全部水平居中: ${JSON.stringify(info)}`);
  assert.deepEqual(info.bodyAlign, Array(6).fill('center'), `数据单元格应全部水平居中: ${JSON.stringify(info)}`);
  assert.ok(info.headerVAlign.every((v) => v === 'middle'), `表头应垂直居中: ${JSON.stringify(info)}`);
  assert.ok(info.bodyVAlign.every((v) => v === 'middle'), `数据单元格应垂直居中: ${JSON.stringify(info)}`);
  assert.ok(info.actsCenterDelta <= 1.5, `操作图标组应与列中心对齐: ${JSON.stringify(info)}`);
  assert.equal(info.profilePadLeft, '0px', `档案链接不应继承全局按钮内边距: ${JSON.stringify(info)}`);
  assert.ok(info.profileNameW >= 10, `档案名应有可见宽度: ${JSON.stringify(info)}`);
  assert.ok(info.profileNameText.length > 0);
  // 有档案的行：查看档案 / 改密 / 停用 / 删除 = 4 个
  assert.equal(info.actsCount, 4, '有档案的行应有 4 个行内操作');
  assert.deepEqual(info.btnWidths, [28, 28, 28, 28], '行内操作应是 28px 图标按钮');
  assert.equal(info.btnHasSvg, true, '行内操作应使用图标而非文字');
  assert.ok(info.whenHeight < 30, `时间列应压成一行: ${JSON.stringify(info)}`);
  assert.equal(info.unameTitle, info.unameText, `用户名 tooltip 应保留完整值: ${JSON.stringify(info)}`);

  // 图标按钮的无障碍名称要在（只有图标时靠 aria-label 才能被读出）。
  for (const name of ['查看档案', '改密', '停用', '删除']) {
    assert.ok(await page.locator('#work .acct-rowacts button', { has: page.locator('svg') }).count() > 0);
    assert.ok(await page.getByRole('button', { name, exact: true }).count() > 0, `缺少行内操作: ${name}`);
  }
  assert.deepEqual(errors, []);
});

test('删除账号提示连带清空档案并提交删除请求', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, errors, writes } = await openMockAdmin(browser, { theme: 'light', hash: '#players/accounts' });

  await page.getByRole('button', { name: '删除', exact: true }).click();
  const dlg = page.getByRole('dialog', { name: '删除玩家账号' });
  await dlg.waitFor();
  assert.ok((await dlg.innerText()).includes('永久清空对应的玩家档案与全部存档数据'));
  await dlg.getByRole('button', { name: '删除', exact: true }).click();
  await page.getByText('已删除账号 existing_user', { exact: true }).waitFor();
  assert.deepEqual(writes, [['/api/accounts/delete', { userid: 1001001, account_instance: 'acc-1', profile_instance: 'save-1001001' }]]);
  assert.deepEqual(errors, []);
});

test('旧页面改密、停用和删除都提交原来的账号和档案实例，冲突时提示重新确认', async (t) => {
  const browser = await chromium.launch({ executablePath: process.env.RF4_TEST_BROWSER });
  t.after(() => browser.close());
  const { page, writes, errors } = await openMockAdmin(browser, { hash: '#players/1001001/profile' });
  for (const op of ['update', 'delete']) {
    await page.route('**/api/accounts/' + op, (route) => {
      writes.push([op, route.request().postDataJSON()]);
      return route.fulfill({ status: 409, json: { error_key: 'admin.accounts.account_changed' } });
    });
  }
  const card = page.locator('.player-account-actions');
  await card.getByRole('button', { name: '改密' }).click();
  const reset = page.getByRole('dialog');
  await reset.locator('input[type="password"]').fill('sample123');
  await reset.getByRole('button', { name: '保存', exact: true }).click();
  const warning = '账号或档案已变更，请刷新页面并重新确认。';
  await reset.getByText(warning).waitFor();
  await reset.getByRole('button', { name: '取消' }).click();
  await card.getByRole('button', { name: '停用' }).click();
  await page.getByText(warning).first().waitFor();
  await card.getByRole('button', { name: /删除/ }).click();
  const del = page.getByRole('dialog', { name: '删除玩家账号' });
  await Promise.all([
    page.waitForResponse((r) => r.url().endsWith('/api/accounts/delete') && r.status() === 409),
    del.getByRole('button', { name: '删除', exact: true }).click(),
  ]);
  const target = { userid: 1001001, account_instance: 'acc-1', profile_instance: 'save-1001001' };
  assert.deepEqual(writes, [
    ['update', { ...target, password: 'sample123' }],
    ['update', { ...target, status: 'disabled' }],
    ['delete', target],
  ]);
  assert.equal(new URL(page.url()).hash, '#players/1001001/profile');
  assert.deepEqual(errors, []);
});
