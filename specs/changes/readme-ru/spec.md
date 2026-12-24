# README 增加俄语版本

Status: done

## Problem Statement

仓库根目录的 README 只有中文（`README.md`）和英文（`README.en.md`）两份，
语言切换行里也只有彼此。俄语用户点进项目主页只能看到中文或英文，
而管理后台与控制面板已经支持俄文，项目对外入口却仍是两种语言——
「支持俄语」这个说法在 README 这一层不成立。

## Solution

新增 `README.ru.md`，与中文、英文两份结构完全对齐；
三份 README 的语言切换行互相指全（每份都指向另外两份），
任何一份都能一步切到其他语言。

## User Stories

1. 作为俄语用户，我希望项目主页有完整俄语说明，以便不依赖中文或英文就能判断项目是否适合我。
2. 作为中文或英文用户，我希望原有 README 正文一字不改，只在顶部多一个俄语入口。
3. 边界：俄语版里的代码块、命令、路径、URL、QQ 群号、客户端版本号必须与原文一致，不能被翻译。
4. 边界：正文里指向 `docs/` 的中文文档链接保留原路径（那些文档没有俄语版），并在俄语版里显式说明这一点。

## Implementation Decisions

- 新增 `README.ru.md`，按 `README.md` 的章节顺序与表格行数逐段对应翻译：
  简介、可以玩什么（8 行功能表）、快速开始（Windows / Docker 两条路径）、
  当前进展、交流社区（6 行渠道表）、文档导航、Star History、许可与项目定位。
- 语言切换行同步改三处：`README.md`、`README.en.md`、`README.ru.md` 各加一项。
- **不修改** 任何既有正文、表格、代码块与 `docs/` 下文档。
- 不引入生成脚本：三份 README 是人读文档，结构和语气需要人工把握；
  生成器会把「翻译」变成「机器产物」，反而难以评审（与 `locales.data.js`
  那种机器消费的字典不同）。

## Testing Decisions

- **结构对齐**：三份 README 的标题序列必须完全相同（10 个标题、层级一致），
  表格行数相同（18 行），防止漏译整节。
- **链接有效性**：`README.ru.md` 中每个相对链接的目标文件必须真实存在；
  页内锚点必须与俄语标题实际生成的 slug 一致（`#быстрый-старт`、`#сообщество`）。
- **切换对称性**：三份文件各自都能链接到另外两份，缺一个就是入口断了。
- **不译内容核对**：`快速开始.txt`、`启动服务器.cmd`、`bin\launcher.exe`、
  `rf4_x64.exe`、QQ 群号、`4.0.25034` 等按原文保留。
- **门禁**：`go build ./...`、`go vet ./...`、`go test ./...`、`go run ./tools/doccheck`。
- **回滚后变红**：删掉 `README.ru.md` 会让切换对称性检查与结构对齐检查同时失败。

## Out of Scope

- `docs/` 下的技术文档不翻译（体量大，且面向中文维护者；俄语版 README 已注明）。
- 不新增 README 的多语言生成器或 CI 检查；如后续要加，单独开改动。
- 不改 `CONTRIBUTING.md`、`CLAUDE.md`。

## Further Notes

- [事实] `internal/doccheck` 的 `collectFiles` 只扫描 `docs/`、`specs/` 与
  `CLAUDE.md`/`CONTEXT.md`/`CONTRIBUTING.md`，根目录 README 不在扫描范围；
  因此新增 README 不会触发 doccheck 的链接/引用规则，但链接仍需人工核验（本 spec 的测试项）。
- [事实] `docs/deploy.md` 里 `## 使用 Windows 发布包` 与 `## 数据` 两个锚点被引用，
  俄语版保留中文锚点（目标文档是中文的，锚点必须与目标文档一致）。
- [推断] 后续若 `docs/` 增加俄语版，可把这些中文锚点一并替换，届时需要同步改三份 README。
