# 管理后台与控制面板新增俄文

Status: done

## Problem Statement

管理后台（8080 的 `/admin/`）和控制面板（9500）目前只支持中文和英文。
俄语玩家和运维在俄文浏览器里打开时，`Accept-Language: ru-RU` 不被识别，
页面回落到中文——两种语言都不是他要的。俄语区玩家多、语言切换控件也没有入口，
现在只能手动改 `?lang=` 且没有 ru 可选。

## Solution

打开页面时多一个 `?lang=ru` / RU 按钮；俄文浏览器首次访问自动选俄文；
整站（侧栏、各页面、弹窗、提示、动态拼出来的句子）都显示俄文；
找不到译文的极少数条目回落到英文，再回落到中文原文，不出现空白或 key。

## User Stories

1. 作为俄语管理员，我希望浏览器语言是 ru 时自动得到俄文界面，以便不用每次手动切。
2. 作为中文管理员，我希望现有中文页面逐字不变，以便既有习惯不被打断。
3. 作为英文管理员，我希望英文页面继续零中文（包括 aria-label、tab 标题、切换控件），以便截图和录屏可直接对外。
4. 边界：cookie 里存着已下线的语言值时按非法值处理并回落；`Accept-Language` 里 ru 权重低于 en 时按浏览器给的顺序取第一个可识别的。
5. 边界：俄文缺失的条目回落到英文，英文也缺则回落中文原文。

## Implementation Decisions

- **语言表驱动**：`internal/admin/lang_page.go` 的 `langSpecs` 与 `internal/panelui/panelui.go` 的 `langs` 各是一张表（code / htmlLang / title / native / aria / accept）。
  加语言只加一行 + 一份字典，判定、协商、切换控件、页面壳四处同时生效；不再写 `if lang == "en"`。
- **字典与生成**：`internal/admin/web/app/locales/{zh,en,ru}.json`（键集必须相等）；
  `tools/gen_admin_i18n.py` 的 `LANGS = ["en", "ru"]` 与 `TEMPLATES` 三列（zh 正则 / en / ru），
  生成 `locales.data.js` 的 `ZH/EN/RU/TEMPLATES` 四个导出。
- **前端回退链**：`internal/admin/web/app/i18n.js` 的 `LANGS = ['zh','en','ru']` 即回退顺序，
  `pick(key)` 沿链取值；`tr()`/`translateDom()` 对所有非 zh 语言生效（原来是 `LANG !== 'en'` 直接返回）。
- **控制面板**：`tools/panel_ru.py` 提供 `RU_BY_ZH`（与 `panel_en.EN_BY_ZH` 同键集）与 `RU_RULES`（按正则对齐）；
  `tools/gen_panel_i18n.py` 生成「按语言分组的地图 + 回退链」引擎，仍注入 `panel.html` 的 `RF4-I18N` 标记块。
- **不做的事**：不碰协议、不改表结构、不改服务端返回的玩家数据/日志正文（它们本来就不在字典里）。
- **回滚**：删除 `locales/ru.json`、`tools/panel_ru.py`，把两处语言表的 ru 行去掉即可回到两语言；生成物重新生成。

## Testing Decisions

- **Go 单元**（`internal/admin/lang_page_test.go`、`internal/panelui/panelui_test.go`）：
  - `?lang=ru` / cookie ru / `Accept-Language: ru-RU` 三种入口都能选中 ru；
  - ru 页面壳 `<html lang="ru">`、`<title>`、`window.__LANG__="ru"`、切换控件零 CJK；
  - 既有的 zh/en 断言逐条保留（回归：改语言表不能让旧行为松动）；
  - 语言表与前端 `LANGS` 的一致性：Go 侧导出码集合，Node 侧读 `i18n.js` 比对。
- **前端数据层**（`internal/admin/i18n_ui_test.cjs`，`node --test`）：
  - zh/en/ru 键集三者相等；
  - ru 字典零 CJK、零空值；
  - `tr()` 在 ru 下能把既有中文整句翻成俄文，缺 ru 的 key 回落 en；
  - 模板三列对齐、正则仍以 `$` 结尾。
- **回滚后变红的测试**：上面每一条都依赖新增的 ru 字典或语言表行，删掉即红。
- **实机**：`?lang=ru` 打开两个端口各一次，肉眼确认侧栏与页面无中文残留（记录在 PR 描述）。

## Out of Scope

- 服务端日志、玩家昵称、服务器报错原文不翻译（既有口径：这些是数据不是 UI）。
- 游戏客户端内的语言（不在本仓库）。
- 不为俄文新增字体（沿用 system-ui 回落）。

## Further Notes

- [事实] `internal/admin/lang_page.go` 原 `isLang` 只认 `zh|en`；`internal/panelui/panelui.go` 同。
- [事实] `i18n.js` 原 `tr()` 与 `translateDom()` 都是 `LANG !== 'en'` 提前返回，加第三语言会静默不翻。
- [事实] `tools/gen_admin_i18n.py` 原 `render()` 只输出 `ZH/EN` 两个导出，`TEMPLATES` 只有两列。
- [事实] `internal/admin/i18n_ui_test.cjs` 断言 zh/en 键集相等，加 ru 后该断言必须扩成三语言。
