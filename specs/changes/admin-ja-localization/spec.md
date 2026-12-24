# 管理后台与控制面板新增日文（并新增 README 日文版）

Status: done

## Problem Statement

管理后台（8080 的 `/admin/`）与控制面板（9500）目前支持中文、英文、俄文三种语言，
语言表 `langSpecs` / `langs` 里没有日文，前端 `LANGS` 也只有三档。
日语用户打开页面时 `Accept-Language: ja-JP` 不被识别，回落到中文；
切换控件里没有日语入口，只能靠 `?lang=` 手改——而且也没有 `ja` 可选。
项目 README 同样只有中文、英文、俄文三份，日文用户在仓库主页也没有入口。

## Solution

页面打开时多一个 `?lang=ja` / 日本語 按钮；日文浏览器首次访问自动选日文；
整站（侧栏、页面、弹窗、提示、动态拼句）显示日文；缺译条目回退英文，再回退中文原文。
README 增加日文版，四份 README 互相链接。

## User Stories

1. 作为日语管理员，我希望浏览器语言是 ja 时自动得到日文界面，以便不用每次手动切。
2. 作为中文/英文/俄文用户，我希望现有页面逐字不变，以便既有习惯不被打断。
3. 作为日语用户，我希望日文页里不出现简体中文（汉字是日文的一部分，但简体字形不是）。
4. 边界：cookie 里存着已下线的语言值时按非法值处理并回落。
5. 边界：日文缺失的条目回退英文，英文也缺则回退中文原文，不出现空白或 key。
6. 边界：日文页的 `<title>`、`aria-label`、切换控件同样不得含简体字形。

## Implementation Decisions

- **语言表驱动**：`internal/admin/lang_page.go` 的 `langSpecs` 与 `internal/panelui/panelui.go` 的 `langs`
  各加一行 `ja`（code / htmlLang / title / native / aria / accept）。
  判定、协商、切换控件、页面壳四处同时生效，不写 `if lang == "ja"`。
- **前端回退链**：`LANGS` 只是切换控件的展示顺序，**回退用显式的 `FALLBACK` 表**：
  `en→zh`、`ru→en→zh`、`ja→en→zh`。早期版本按 `LANGS` 反推成 `ja→ru→en→zh`，
  日文缺译会先借俄文——日文用户读不懂西里尔字母，等于把「没翻译」换成「看不懂的另一种外语」。
  `BY_LANG` 增加 `ja: JA`；`locales.data.js` 由 `tools/gen_admin_i18n.py` 生成，
  其 `LANGS = ["en","ru","ja"]` 与 `TEMPLATES` 四列（zh 正则 / en / ru / ja）。
- **字典**：新增 `internal/admin/web/app/locales/ja.json`，键集与 zh 完全相同（1613 键）；
  生成器校验键集相等，不等就退出码 1。
- **控制面板**：新增 `tools/panel_ja.py`（`JA_BY_ZH` 与 `panel_en.EN_BY_ZH` 同键集、
  `JA_RULES` 与 `panel_en.RULES` 逐条同正则同顺序）；`tools/gen_panel_i18n.py` 增加
  `LANG_TABLES["ja"]`，回退表 `LANG_CHAIN` 由线性数组改为按语言分列
  （`{"en":["en","zh"],"ru":["ru","en","zh"],"ja":["ja","en","zh"]}`），与前端 `FALLBACK` 同口径。
- **测试判据换轴**：日文写汉字，原有「非 zh 页零 CJK」在 ja 上会误伤合法译文。
  新增 `simplifiedRE` / `SIMPLIFIED` 抽样集（只收本仓库 UI 真实出现的简体字），
  ja 页判据改为「零简体字形」；zh/en/ru 的既有判据逐条保留。
- **不动的事**：不碰协议、不改表结构、不改服务端返回的玩家数据/日志正文（它们本来就不在字典里）。
- **回滚**：删除 `locales/ja.json`、`tools/panel_ja.py`，把两处语言表与两处生成器的 ja 项去掉、
  `i18n.js` 的 `LANGS` 去掉 `ja`，重新生成两个生成物即可回到三语言。

## Testing Decisions

- **Go 单元**（`internal/admin/lang_page_test.go`、`internal/panelui/panelui_test.go`）：
  - `?lang=ja` / cookie ja / `Accept-Language: ja-JP` 三种入口都能选中 ja；
  - ja 页面壳 `<html lang="ja">`、`<title>`、`window.__LANG__="ja"`、切换控件四入口齐全且零简体字形；
  - 既有的 zh/en/ru 断言逐条保留（回归：改语言表不能让旧行为松动）。
- **前端数据层**（`internal/admin/i18n_ui_test.cjs`，`node --test`）：
  - zh/en/ru/ja 四语言键集相等；
  - ja 字典零简体字形、零空值；ru 仍零 CJK；
  - `tr()` 在 ja 下能把既有中文整句翻成日文；模板四列对齐、正则仍以 `$` 结尾。
- **生成器一致性**：`python tools/gen_admin_i18n.py --check` 与
  `python tools/gen_panel_i18n.py --check` 都必须退出码 0。
- **回滚后变红的测试**：上面每一条都依赖新增的 ja 字典或语言表行，删掉即红。
- **门禁**：`go build ./...`、`go vet ./...`、`go test ./...`、`go run ./tools/doccheck`。

## Out of Scope

- 服务端日志、玩家昵称、服务器报错原文不翻译（既有口径：这些是数据不是 UI）。
- 游戏客户端内的语言（不在本仓库）。
- `docs/` 下的技术文档不新增日文版（面向中文维护者，README 已注明）。
- 不为日文新增字体（沿用 system-ui 回落）。

## Further Notes

- [事实] `internal/admin/lang_page.go` 与 `internal/panelui/panelui.go` 原语言表只有 zh/en/ru；
  `langCodes()` 由表推导，加行即扩展。
- [事实] `internal/admin/web/app/i18n.js` 的 `tr()` 与 `translateDom()` 按 `LANG !== 'zh'` 生效，
  加第四语言不需要改这段判定，但 `BY_LANG` 必须补 `ja`，否则 `pick()` 取不到值会回落 zh 原文。
- [事实] `tools/gen_admin_i18n.py` 的 `render()` 按 `LANGS` 循环导出，`TEMPLATES` 列数由 `len(LANGS)` 校验；
  只加 `LANGS` 不加模板列会被 `模板列数与 LANGS 不一致` 拦下。
- [事实] `tools/gen_panel_i18n.py` 的 `rules_align()` 强制各语言规则与 `panel_en.RULES` 逐条同正则；
  `panel_ja.py` 的 `JA_RULES` 必须严格对齐，否则生成器退出码 2。
- [假设] 简体字形抽样集是「宁漏不误伤」的近似，不做完整简繁映射；
  代价是若干简体字漏检，收益是不会把合法日文判红。
