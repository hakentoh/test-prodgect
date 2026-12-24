# 管理后台、服务端聊天与配置警告增加葡萄牙语

Status: done

## Problem Statement

官方客户端 4.0.25034 已有巴西葡萄牙语界面，但本仓库的管理后台、服务端聊天、鱼/物品名称和配置警告仍只有中文、英语、俄语等既有语言。浏览器语言为 `pt-BR` 时后台会落到中文；玩家把客户端切到葡萄牙语后，服务端通知仍是另一种语言。

## Solution

后台增加 `?lang=pt` 与「Português」入口；`Accept-Language` 为 `pt`/`pt-BR` 时自动选葡萄牙语。聊天、装备助手、鱼口查询、鱼/物品名和配置警告增加 `pt` 目录。客户端 `-region` 保持原值；聊天语言可由 `PT`/`BR` 区域或可选的 `gateway.language` 决定。游戏本体只需在客户端设置里选 `pt-BR`。

## User Stories

1. 作为使用葡萄牙语的管理员，我希望用 `pt-BR` 浏览器打开后台时看到葡萄牙语，而不是中文。
2. 作为把客户端设为葡萄牙语的玩家，我希望服务端通知、鱼/物品名和装备助手也是葡萄牙语。
3. 作为现有语言的用户，我希望原有行为保持不变。
4. 边界：缺译文时回退到英语，再回退到原文，不露出裸 key，也不出现空白页。
5. 边界：非中文页面的界面字典不含 CJK。

## Implementation Decisions

- 后台：按现有 `fr` 的方式扩展 `langSpecs`、`i18n.js`、`locales/pt.json`、生成脚本和测试。语言码 `pt`，`htmlLang` 为 `pt-BR`，回退链 `pt→en→zh`。
- 实体名：继续使用 `window.__ENTITY_NAMES__` 以及 `fishLabel` / `itemLabel` / `baitTerm`。`pt` 下名称来自 `i18n.FishNames("pt")`、官方物品目录 `admin_items.pt.json` 和饵料分类 `baits.pt.json`。
- 聊天：增加 `chat.pt.json`、`fish.pt.json`、`items.pt.json`。区域 `PT`/`BR` 选择 `pt`。可选 `gateway.language` 覆盖区域推断，但不改变发给客户端的 `-region`。
- 警告：增加 `warnings.pt.json`。
- README 增加葡萄牙语版本，并在其他语言版本加入入口。
- 不改协议、表结构或经济结算。

## Testing Decisions

- `lang_page` 测试覆盖 query/cookie/`Accept-Language` 的 `pt`。
- Node 测试核对各语言键集一致，且 `pt` 字典值零 CJK。
- 聊天测试覆盖区域 `PT` 和 `pt` 目录。
- `go test ./...`、`go vet ./...`、`go build ./...`。
- 删除 `pt.json` 或语言表中的 `pt` 应使上述测试变红。

## Out of Scope

- 翻译 OFCL launcher（独立仓库）。
- 翻译账号门户（`internal/portal`）、服务端日志、玩家名。
- 翻译技术文档 `docs/`。
- 修改客户端二进制；游戏内葡萄牙语已由官方客户端提供。
- 葡萄牙本土变体（`pt-PT`）。

## Further Notes

- [事实] 客户端 4.0.25034 列出 `pt-BR` / `Português (Brasil)`，并带有 `localeId: pt_BR` 目录。
- [事实] 改动前管理后台 `LANGS = ['zh','en','ru','ja','fr']`。
- [事实] 改动前聊天语言只按 `gateway.region`（`CN`/`RU`/`EN`/`US`）选择。
