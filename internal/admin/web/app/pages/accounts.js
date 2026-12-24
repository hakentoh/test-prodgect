// 玩家账号管理组件与弹窗（已融合到「玩家管理」工作台）。
//
// 职责：
//   1. 导出美化后的「新增玩家账号」「重设密码」弹窗与停用/删除操作，供玩家管理页多入口复用；
//   2. 导出 accountsTab()，在玩家管理页的「玩家账号」二级页签中渲染账号列表与操作指南；
//   3. 默认导出保留 #accounts 路由兼容，自动跳转到 #players/accounts。
import { t, LANG } from '../i18n.js';
import {
  h, apiList, post, icon, toast, errText, work, ib, h2s, hint, bullets, callout,
  badge, empty, btn, searchBox, confirmDialog, dialog, relTime, timeText, replaceHash, render, navigate,
} from '../core.js';

const USERNAME_RE = /^[A-Za-z0-9_]{3,20}$/;

// 表格里的时间只用「短」形式：7 天内用相对时间，更早的只留日期（完整时间放 title 气泡）。
// 直接用 relTime 会在旧账号上返回完整年月日时分秒，把本来就不宽的时间列撑开。
function whenShort(ts) {
  const n = Number(ts) > 1e12 ? Number(ts) / 1000 : Number(ts);
  if (!n) return '—';
  const diff = (Date.now() - n * 1000) / 1000;
  if (diff < 86400 * 7) return relTime(ts);
  return new Date(n * 1000).toLocaleDateString(LANG, { year: 'numeric', month: 'numeric', day: 'numeric' });
}
const STATUS_NAME = () => ({
  active: t('admin.accounts.status_active'),
  disabled: t('admin.accounts.status_disabled'),
});
const STATUS_KIND = { active: 'ok', disabled: 'bad' };

// 生成易读且强度足够的随机密码（避开易混淆字符 0/O/1/l/I）。
function generatePassword(len = 12) {
  const upper = 'ABCDEFGHJKLMNPQRSTUVWXYZ';
  const lower = 'abcdefghijkmnpqrstuvwxyz';
  const digits = '23456789';
  const all = upper + lower + digits;
  const pick = (pool) => {
    if (typeof crypto !== 'undefined' && crypto.getRandomValues) {
      const buf = new Uint32Array(1);
      crypto.getRandomValues(buf);
      return pool[buf[0] % pool.length];
    }
    return pool[Math.floor(Math.random() * pool.length)];
  };
  const chars = [pick(upper), pick(lower), pick(digits)];
  while (chars.length < len) chars.push(pick(all));
  for (let i = chars.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [chars[i], chars[j]] = [chars[j], chars[i]];
  }
  return chars.join('');
}

function passwordScore(pw) {
  if (!pw || pw.length < 6) return 0;
  let score = 1;
  if (pw.length >= 8) score++;
  if (/[A-Z]/.test(pw) && /[a-z]/.test(pw) && /\d/.test(pw)) score++;
  else if (pw.length >= 12 || /[^A-Za-z0-9]/.test(pw)) score++;
  return Math.min(score, 3);
}

// 输入壳：左侧图标 + 输入框 + 可选尾部控件；整行只描一圈边，聚焦/报错都画在壳上，
// 这样「图标 + 输入 + 眼睛按钮」是一件东西，而不是三个各自带框的控件。
function inputShell({ iconName, input, trailing, className = '' }) {
  return h('div', { class: ('acct-shell ' + className).trim() },
    h('span', { class: 'acct-shell-lead', 'aria-hidden': 'true' }, icon(iconName, 16)),
    input,
    trailing || null);
}

function buildPasswordControl({ placeholder, autocomplete = 'new-password', onInput }) {
  const input = h('input', {
    class: 'input acct-input',
    type: 'password',
    maxlength: '64',
    placeholder,
    autocomplete,
  });
  let visible = false;
  const toggleBtn = h('button', {
    type: 'button',
    class: 'acct-icon-btn',
    title: t('admin.accounts.show_password'),
    'aria-label': t('admin.accounts.show_password'),
    'aria-pressed': 'false',
    onclick: () => {
      visible = !visible;
      input.type = visible ? 'text' : 'password';
      const label = visible ? t('admin.accounts.hide_password') : t('admin.accounts.show_password');
      toggleBtn.title = label;
      toggleBtn.setAttribute('aria-label', label);
      toggleBtn.setAttribute('aria-pressed', String(visible));
      toggleBtn.replaceChildren(icon(visible ? 'eyeOff' : 'eye', 16));
    },
  }, icon('eye', 16));

  const bars = [h('span'), h('span'), h('span')];
  const strengthText = h('span', { class: 'acct-strength-text' });
  const strengthWrap = h('div', { class: 'acct-strength-row', dataset: { level: '0' } },
    h('div', { class: 'acct-strength', dataset: { level: '0' } }, ...bars),
    strengthText);

  // 空值时整行不占位：密码规则已经写在 placeholder 上，再挂一条灰色说明只是重复。
  const syncStrength = () => {
    const val = input.value;
    const score = passwordScore(val);
    strengthWrap.dataset.level = val ? '1' : '0';
    strengthWrap.firstChild.dataset.level = String(score);
    if (!val) {
      strengthText.textContent = '';
      strengthText.dataset.state = '';
    } else if (score === 0) {
      strengthText.textContent = t('admin.accounts.rule_password_short');
      strengthText.dataset.state = 'bad';
    } else if (score < 3) {
      strengthText.textContent = t('admin.accounts.rule_password_ok');
      strengthText.dataset.state = 'ok';
    } else {
      strengthText.textContent = t('admin.accounts.rule_password_strong');
      strengthText.dataset.state = 'strong';
    }
    onInput?.(val);
  };
  input.addEventListener('input', syncStrength);

  const reveal = () => {
    if (!visible) toggleBtn.click();
    syncStrength();
  };

  const genBtn = h('button', {
    type: 'button',
    class: 'acct-gen-btn',
    onclick: () => {
      input.value = generatePassword(12);
      reveal();
      input.removeAttribute('aria-invalid');
    },
  }, icon('refresh', 13), h('span', { text: t('admin.accounts.generate_password') }));

  const shell = inputShell({ iconName: 'key', input, trailing: toggleBtn, className: 'mono' });

  return {
    input,
    genBtn,
    shell,
    strengthWrap,
    // 密码整块：输入行 + 强度条，两个字段共用同一套间距。
    field: h('div', { class: 'acct-control' }, shell, strengthWrap),
    syncStrength,
    reveal,
  };
}

// 字段标题行：左「名称 + 必填/可选」，右可放状态或快捷操作。
function fieldLabel(name, { required = false, trailing } = {}) {
  return h('div', { class: 'acct-label-row' },
    h('span', { class: 'acct-label' }, name,
      h('span', { class: 'acct-tag' + (required ? '' : ' opt'), text: t(required ? 'admin.accounts.required' : 'admin.accounts.optional') })),
    trailing || null);
}

// 表格行内操作：图标按钮 + 原生 title 气泡，避免四个文字按钮把操作列撑成半行。
function iconBtn(iconName, label, onClick, kind = '') {
  return h('button', {
    type: 'button',
    class: 'acct-rowbtn' + (kind ? ' ' + kind : ''),
    title: label,
    'aria-label': label,
    onclick: onClick,
  }, icon(iconName, 15));
}

async function copyText(text) {
  if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    await navigator.clipboard.writeText(text);
    return;
  }
  const ta = h('textarea', {
    style: { position: 'fixed', left: '-9999px', top: '0', opacity: '0' },
  });
  ta.value = text;
  document.body.append(ta);
  ta.select();
  const ok = document.execCommand && document.execCommand('copy');
  ta.remove();
  if (!ok) throw new Error('copy failed');
}

function attachHeadIcon(box, iconName, extraClass = '') {
  const head = box?.querySelector('.dialog-head');
  if (!head) return null;
  let badgeIcon = head.querySelector('.acct-head-icon');
  if (!badgeIcon) {
    badgeIcon = h('div', { class: 'acct-head-icon ' + extraClass, 'aria-hidden': 'true' }, icon(iconName, 20));
    head.prepend(badgeIcon);
  } else {
    badgeIcon.className = 'acct-head-icon ' + extraClass;
    badgeIcon.replaceChildren(icon(iconName, 20));
  }
  return badgeIcon;
}

function bindEnterSubmit(container, fn) {
  container.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' && e.keyCode !== 13) return;
    if (e.isComposing || e.keyCode === 229) return;
    if (e.target && e.target.tagName === 'BUTTON') return;
    e.preventDefault();
    e.stopPropagation();
    fn();
  });
}

// 从已有角色打开时只提交该 UID 和登录凭据，不能走新建档案的接口。
export function openCreateAccountDialog({ profile, onCreated, onManageProfile } = {}) {
  const action = profile ? t('admin.accounts.save') : t('admin.accounts.create');
  const errText_ = h('span');
  const errBox = h('div', { class: 'acct-error', role: 'alert', hidden: true },
    h('span', { class: 'acct-error-ic', 'aria-hidden': 'true' }, icon('alert', 15)), errText_);
  const clearError = () => { errBox.hidden = true; errText_.textContent = ''; };
  const showError = (msg) => { errBox.hidden = false; errText_.textContent = msg; };

  const userStatus = h('span', { class: 'acct-status', text: t('admin.accounts.rule_username') });
  const username = h('input', {
    class: 'input acct-input',
    maxlength: '20',
    placeholder: t('admin.accounts.username_placeholder'),
    autocomplete: 'off',
  });
  username.addEventListener('input', () => {
    clearError();
    const val = username.value.trim();
    if (!val) {
      userStatus.textContent = t('admin.accounts.rule_username');
      userStatus.dataset.state = '';
      username.removeAttribute('aria-invalid');
    } else if (USERNAME_RE.test(val)) {
      userStatus.textContent = t('admin.accounts.rule_username_ok');
      userStatus.dataset.state = 'ok';
      username.setAttribute('aria-invalid', 'false');
    } else {
      userStatus.textContent = t('admin.accounts.rule_username');
      userStatus.dataset.state = 'bad';
      username.setAttribute('aria-invalid', 'true');
    }
  });

  const pwCtrl = buildPasswordControl({
    placeholder: t('admin.accounts.password_placeholder'),
    onInput: () => {
      clearError();
      pwCtrl.input.removeAttribute('aria-invalid');
    },
  });
  pwCtrl.genBtn.addEventListener('click', clearError);
  const genBtn = pwCtrl.genBtn;

  const nickname = profile ? null : h('input', {
    class: 'input acct-input',
    maxlength: '24',
    placeholder: t('admin.accounts.nickname_placeholder'),
    autocomplete: 'off',
  });
  const noteInput = profile ? null : h('input', {
    class: 'input acct-input',
    maxlength: '80',
    placeholder: t('admin.accounts.note_placeholder'),
    autocomplete: 'off',
  });

  const formEl = h('div', { class: 'acct-form' },
    errBox,
    // 第一组：玩家登录用的凭证。必填项集中在一处，生成/校验状态都贴在对应行上。
    h('div', { class: 'acct-group' },
      h('div', { class: 'acct-field' },
        fieldLabel(t('admin.accounts.username'), { required: true, trailing: userStatus }),
        inputShell({ iconName: 'users', input: username })),
      h('div', { class: 'acct-field' },
        fieldLabel(t('admin.accounts.password'), { required: true, trailing: genBtn }),
        pwCtrl.field)),
    profile ? null : h('div', { class: 'acct-group' },
      h('div', { class: 'acct-two' },
        h('div', { class: 'acct-field' },
          fieldLabel(t('admin.accounts.nickname')),
          inputShell({ iconName: 'userPlus', input: nickname })),
        h('div', { class: 'acct-field' },
          fieldLabel(t('admin.accounts.note')),
          inputShell({ iconName: 'edit', input: noteInput })))),
    h('div', { class: 'acct-link-note' }, icon('info', 16),
      h('span', { text: profile ? t('admin.accounts.bind_hint') : t('admin.accounts.link_note') })));

  let ref = null;
  let busy = false;
  const submit = async () => {
    if (busy) return true;
    clearError();
    const uname = username.value.trim();
    const pw = pwCtrl.input.value;

    if (!USERNAME_RE.test(uname)) {
      username.setAttribute('aria-invalid', 'true');
      showError(t('admin.accounts.rule_username'));
      username.focus();
      return true;
    }
    if (pw.length < 6 || pw.length > 64) {
      pwCtrl.input.setAttribute('aria-invalid', 'true');
      showError(t('admin.accounts.rule_password_short'));
      pwCtrl.input.focus();
      return true;
    }

    busy = true;
    const footBtn = ref?.box?.querySelector('.dialog-foot .btn.primary');
    if (footBtn) {
      footBtn.disabled = true;
      footBtn.classList.add('is-loading');
      footBtn.setAttribute('aria-busy', 'true');
      footBtn.textContent = profile ? t('admin.accounts.saving') : t('admin.accounts.creating');
    }
    try {
      const credentials = { username: uname, password: pw };
      const created = profile
        ? await post('/api/accounts/bind', { userid: profile.uid, profile_instance: profile.profile_instance, ...credentials })
        : await post('/api/accounts', { ...credentials, nickname: nickname.value.trim(), note: noteInput.value.trim() });
      toast(profile ? t('admin.accounts.bound') : t('admin.accounts.created', { name: created.username, uid: created.userid }));
      onCreated?.(created);
      showSuccessReceipt(created, pw);
    } catch (e) {
      showError(errText(e));
    } finally {
      busy = false;
      if (footBtn && footBtn.isConnected) {
        footBtn.disabled = false;
        footBtn.classList.remove('is-loading');
        footBtn.removeAttribute('aria-busy');
        footBtn.textContent = action;
      }
    }
    return true;
  };

  function showSuccessReceipt(created, plainPassword) {
    if (!ref?.box) return;
    ref.box.dataset.state = 'done';
    attachHeadIcon(ref.box, 'check', 'ok');
    const h3 = ref.box.querySelector('.dialog-head h3');
    const desc = ref.box.querySelector('.dialog-head p');
    if (h3) h3.textContent = profile ? t('admin.accounts.bound') : t('admin.accounts.success_title');
    if (desc) desc.textContent = profile ? t('admin.accounts.bind_success') : t('admin.accounts.success_desc');

    let shown = false;
    const pwVal = h('code', { class: 'mono', text: '••••••••' });
    const eyeToggle = h('button', {
      type: 'button',
      class: 'acct-icon-btn inline',
      title: t('admin.accounts.show_password'),
      'aria-label': t('admin.accounts.show_password'),
      'aria-pressed': 'false',
      onclick: () => {
        shown = !shown;
        pwVal.textContent = shown ? plainPassword : '••••••••';
        eyeToggle.replaceChildren(icon(shown ? 'eyeOff' : 'eye', 14));
        eyeToggle.setAttribute('aria-pressed', String(shown));
        const label = shown ? t('admin.accounts.hide_password') : t('admin.accounts.show_password');
        eyeToggle.title = label;
        eyeToggle.setAttribute('aria-label', label);
      },
    }, icon('eye', 14));

    const profileText = created.has_profile
      ? t('admin.accounts.profile_level', { name: created.profile_name || created.username, level: created.profile_level || 1 })
      : t('admin.accounts.profile_missing');

    const credRow = (label, value, extra) => h('div', { class: 'acct-cred-row' },
      h('span', { class: 'acct-cred-key', text: label }),
      h('span', { class: 'acct-cred-val' }, value, extra || null));

    const bodyEl = ref.box.querySelector('.dialog-body');
    if (bodyEl) {
      // 头部图标已经变成绿色对勾，正文不再重复一个大图标，直接给凭证卡片。
      bodyEl.replaceChildren(h('div', { class: 'acct-success' },
        h('div', { class: 'acct-cred-card' },
          credRow(t('admin.accounts.uid'), h('code', { class: 'mono acct-cred-uid', text: String(created.userid) })),
          credRow(t('admin.accounts.username'), h('code', { class: 'mono', text: created.username })),
          credRow(t('admin.accounts.password'), pwVal, eyeToggle),
          h('div', { class: 'acct-cred-row' },
            h('span', { class: 'acct-cred-key', text: t('admin.accounts.profile') }),
            h('span', { class: 'acct-cred-val' }, badge(profileText, created.has_profile ? 'ok' : 'warn'))))));
    }

    const footEl = ref.box.querySelector('.dialog-foot');
    if (footEl) {
      const copyBtn = h('button', {
        type: 'button',
        class: 'btn ghost acct-copy-btn',
        onclick: async () => {
          const payload = `${t('admin.accounts.uid')}: ${created.userid}\n${t('admin.accounts.username')}: ${created.username}\n${t('admin.accounts.password')}: ${plainPassword}`;
          try {
            await copyText(payload);
            copyBtn.replaceChildren(icon('check', 15), t('admin.accounts.copied'));
            toast(t('admin.accounts.copied'));
          } catch (e) {
            toast(t('admin.accounts.copy_failed'), 'bad');
          }
        },
      }, icon('copy', 15), t('admin.accounts.copy_credentials'));
      const doneBtn = btn(t('admin.accounts.done'), () => ref.close(), profile ? 'primary' : 'ghost');
      if (profile) {
        // 已在目标档案中，重新导航会丢失尚未保存的编辑。
        footEl.replaceChildren(copyBtn, doneBtn);
        return;
      }
      const manageBtn = btn(t('admin.accounts.manage_profile'), () => {
        ref.close();
        if (onManageProfile) onManageProfile(created);
        else navigate('players', created.userid, 'profile');
      }, 'primary', { icon: 'users' });
      footEl.replaceChildren(copyBtn, doneBtn, manageBtn);
    }
  }

  bindEnterSubmit(formEl, () => {
    const primary = ref?.box?.querySelector('.dialog-foot .btn.primary');
    if (primary && !primary.disabled) primary.click();
    else submit();
  });

  ref = dialog({
    title: profile ? t('admin.accounts.bind') : t('admin.accounts.create_title'),
    desc: profile ? t('admin.common.name_uid', profile) + ' · Lv.' + profile.level : t('admin.accounts.create_hint'),
    size: 'account-dialog',
    body: formEl,
    actions: [
      { label: t('admin.shell.cancel'), kind: 'ghost' },
      { label: action, kind: 'primary', onClick: () => submit() },
    ],
  });
  attachHeadIcon(ref.box, profile ? 'key' : 'userPlus');
  return ref;
}

// 只提交管理员看到的身份，确认时不能按 UID 重新取目标。
function accountTarget({ userid, account_instance, profile_instance }) {
  return { userid, account_instance, profile_instance };
}

// 美化后的「重设密码」弹窗。
export function openResetPasswordDialog(account, { onUpdated } = {}) {
  const errText_ = h('span');
  const errBox = h('div', { class: 'acct-error', role: 'alert', hidden: true },
    h('span', { class: 'acct-error-ic', 'aria-hidden': 'true' }, icon('alert', 15)), errText_);
  const clearError = () => { errBox.hidden = true; errText_.textContent = ''; };
  const showError = (msg) => { errBox.hidden = false; errText_.textContent = msg; };

  const pwCtrl = buildPasswordControl({
    placeholder: t('admin.accounts.new_password_placeholder'),
    onInput: () => {
      clearError();
      pwCtrl.input.removeAttribute('aria-invalid');
    },
  });
  pwCtrl.genBtn.addEventListener('click', clearError);

  const formEl = h('div', { class: 'acct-form' },
    errBox,
    h('div', { class: 'acct-field' },
      fieldLabel(t('admin.accounts.password'), { required: true, trailing: pwCtrl.genBtn }),
      pwCtrl.field));

  let ref = null;
  let busy = false;
  const submit = async () => {
    if (busy) return true;
    clearError();
    const pw = pwCtrl.input.value;
    if (pw.length < 6 || pw.length > 64) {
      pwCtrl.input.setAttribute('aria-invalid', 'true');
      showError(t('admin.accounts.rule_password_short'));
      pwCtrl.input.focus();
      return true;
    }
    busy = true;
    const footBtn = ref?.box?.querySelector('.dialog-foot .btn.primary');
    const origText = footBtn ? footBtn.textContent : t('admin.accounts.save');
    if (footBtn) {
      footBtn.disabled = true;
      footBtn.classList.add('is-loading');
      footBtn.setAttribute('aria-busy', 'true');
      footBtn.textContent = t('admin.accounts.saving');
    }
    try {
      const updated = await post('/api/accounts/update', { ...accountTarget(account), password: pw });
      toast(t('admin.accounts.reset_done', { name: account.username }));
      onUpdated?.(updated);
      ref?.close();
    } catch (e) {
      showError(errText(e));
    } finally {
      busy = false;
      if (footBtn && footBtn.isConnected) {
        footBtn.disabled = false;
        footBtn.classList.remove('is-loading');
        footBtn.removeAttribute('aria-busy');
        footBtn.textContent = origText;
      }
    }
    return true;
  };

  bindEnterSubmit(formEl, () => {
    const primary = ref?.box?.querySelector('.dialog-foot .btn.primary');
    if (primary && !primary.disabled) primary.click();
    else submit();
  });

  ref = dialog({
    title: t('admin.accounts.reset_title', { name: account.username }),
    desc: t('admin.accounts.reset_hint'),
    size: 'account-dialog',
    body: formEl,
    actions: [
      { label: t('admin.shell.cancel'), kind: 'ghost' },
      { label: t('admin.accounts.save'), kind: 'primary', onClick: () => submit() },
    ],
  });
  attachHeadIcon(ref.box, 'key');
  return ref;
}

export async function toggleAccountStatus(account, { onUpdated } = {}) {
  const next = account.status === 'active' ? 'disabled' : 'active';
  try {
    const updated = await post('/api/accounts/update', { ...accountTarget(account), status: next });
    toast(next === 'disabled'
      ? t('admin.accounts.disabled_done', { name: account.username })
      : t('admin.accounts.enabled_done', { name: account.username }));
    onUpdated?.(updated);
    return updated;
  } catch (e) {
    toast(errText(e), 'bad');
    return null;
  }
}

export async function deleteAccountWithConfirm(account, { onDeleted } = {}) {
  const target = accountTarget(account);
  const confirmed = await confirmDialog({
    title: t('admin.accounts.delete_title'),
    desc: t('admin.accounts.delete_message', { name: account.username, uid: account.userid }),
    confirm: t('admin.accounts.delete'),
    danger: true,
  });
  if (!confirmed) return false;
  try {
    await post('/api/accounts/delete', target);
    toast(t('admin.accounts.deleted', { name: account.username }));
    onDeleted?.(account);
    return true;
  } catch (e) {
    toast(errText(e), 'bad');
    return false;
  }
}

// 玩家管理页内的「玩家账号」二级页签：返回 work([主栏], [侧栏])。
export async function accountsTab({ onOpenPlayer, onChanged } = {}) {
  let list = [];
  let error = '';
  let q = '';
  const load = async () => {
    try {
      list = await apiList('/api/accounts');
      error = '';
    } catch (e) {
      error = errText(e);
    }
  };
  await load();

  const tbody = h('tbody');
  const count = h('span', { class: 'muted small' });
  const refresh = async () => {
    await load();
    draw();
    onChanged?.();
  };

  const draw = () => {
    const rows = list.filter((a) => {
      if (!q) return true;
      return [a.username, a.note, a.profile_name, a.created_by, String(a.userid)]
        .filter(Boolean)
        .join(' ')
        .toLowerCase()
        .includes(q);
    });
    count.textContent = t('admin.accounts.count', { v0: rows.length });
    tbody.replaceChildren(...(rows.length ? rows.map((a) => {
      // 角色档案：有存档时是可点的「名字 + 等级」，没存档给状态徽章（长文案收进 tooltip）。
      const profileCell = a.has_profile
        ? h('button', {
            type: 'button',
            class: 'acct-profile-link',
            title: t('admin.accounts.profile_level', { name: a.profile_name || a.username, level: a.profile_level || 1 }),
            onclick: () => (onOpenPlayer ? onOpenPlayer(a.userid) : navigate('players', a.userid, 'profile')),
          },
          h('span', { class: 'acct-profile-name', text: a.profile_name || a.username }),
          h('span', { class: 'acct-profile-lv', text: 'Lv.' + (a.profile_level || 1) }))
        : (() => {
            const label = t('admin.accounts.profile_missing');
            return h('span', { class: 'acct-missing', title: label },
              h('span', { class: 'acct-missing-dot', 'aria-hidden': 'true' }),
              h('span', { class: 'acct-missing-txt', text: t('admin.accounts.profile_missing_short') }));
          })();

      // 时间列只留短时间；完整时间与创建者收进 title，避免「admin」这类次要信息常驻表格。
      const createdTitle = a.created_by ? `${timeText(a.created_ts)} · ${a.created_by}` : timeText(a.created_ts);
      const createdCell = h('div', { class: 'acct-when', title: createdTitle },
        h('span', { class: 'acct-when-rel', text: whenShort(a.created_ts) }));

      // 行内操作用图标按钮 + 悬停气泡，不再四个文字按钮并排占满一列。
      const actions = h('div', { class: 'acct-rowacts' },
        a.has_profile
          ? iconBtn('users', t('admin.accounts.view_profile'),
              () => (onOpenPlayer ? onOpenPlayer(a.userid) : navigate('players', a.userid, 'profile')))
          : null,
        iconBtn('lock', t('admin.accounts.reset_password'),
          () => openResetPasswordDialog(a, { onUpdated: refresh })),
        iconBtn(a.status === 'active' ? 'power' : 'check',
          a.status === 'active' ? t('admin.accounts.disable') : t('admin.accounts.enable'),
          () => toggleAccountStatus(a, { onUpdated: refresh })),
        iconBtn('trash', t('admin.accounts.delete'),
          () => deleteAccountWithConfirm(a, { onDeleted: refresh }), 'danger'));

      return h('tr', { dataset: { status: a.status } },
        h('td', { class: 'acct-col-uid' }, h('span', { class: 'acct-uid', text: String(a.userid), title: String(a.userid) })),
        h('td', { class: 'acct-col-user' },
          h('span', { class: 'acct-uname', text: a.username, title: a.username }),
          a.note ? h('span', { class: 'acct-note', text: a.note, title: a.note }) : null),
        h('td', { class: 'acct-col-status' },
          badge((STATUS_NAME()[a.status] || a.status), STATUS_KIND[a.status] || 'warn', true)),
        h('td', { class: 'acct-col-profile' }, profileCell),
        h('td', { class: 'acct-col-when' }, createdCell),
        h('td', { class: 'acct-col-acts' }, actions));
    }) : [h('tr', {}, h('td', { colspan: 6 }, empty(error || t('admin.accounts.none'))))]));
  };

  draw();
  const aside = [
    ib(t('admin.accounts.how_title'), null, bullets([
      t('admin.accounts.how_bind'),
      t('admin.accounts.how_1'),
      t('admin.accounts.how_2'),
      t('admin.accounts.how_3'),
    ])),
    ib(t('admin.accounts.boundary_title'), null, [
      callout('info', t('admin.accounts.boundary_text')),
      hint(t('admin.accounts.boundary_hint')),
    ]),
  ];

  return work([
    h2s(t('admin.accounts.list_title')),
    hint(t('admin.accounts.list_hint')),
    h('div', { class: 'acct-toolbar' },
      btn(t('admin.accounts.create'), () => openCreateAccountDialog({
        onCreated: refresh,
        onManageProfile: (created) => (onOpenPlayer ? onOpenPlayer(created.userid) : navigate('players', created.userid, 'profile')),
      }), 'primary', { icon: 'plus' }),
      h('div', { class: 'acct-toolbar-search' },
        searchBox(t('admin.accounts.search_placeholder'), (v) => { q = v.toLowerCase(); draw(); })),
      h('span', { class: 'spacer' }),
      count),
    h('div', { class: 'tbl acct-tbl', style: { maxHeight: 'calc(100vh - 330px)', overflow: 'auto' } }, h('table', {},
      h('thead', {}, h('tr', {},
        h('th', { class: 'acct-col-uid', text: t('admin.accounts.uid') }),
        h('th', { class: 'acct-col-user', text: t('admin.accounts.username') }),
        h('th', { class: 'acct-col-status', text: t('admin.accounts.status') }),
        h('th', { class: 'acct-col-profile', text: t('admin.accounts.profile') }),
        h('th', { class: 'acct-col-when', text: t('admin.accounts.created_at') }),
        h('th', { class: 'acct-col-acts', text: t('admin.accounts.actions') }))),
      tbody)),
  ], aside);
}

// 兼容旧书签 #accounts：重定向到玩家管理页的「玩家账号」页签。
export default async function accounts() {
  replaceHash('#players/accounts');
  render();
  return [];
}
