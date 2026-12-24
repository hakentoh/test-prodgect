# 后台鱼种与饵料译名（#797）

Status: done

## Problem Statement

英俄文后台的鱼种、饵料仍显示中文，用译名搜索也找不到。规则保存和重置使用中文鱼名及原始饵词，直接替换数据会改变匹配结果。

## Solution

后台按界面语言显示鱼种和已收录饵料，保留原名、ID 搜索。中文沿用原文，日法文按现有回退顺序借用英文，未知实体保留原值。

## User Stories

1. 管理员可用译名查询鱼和饵，在鱼饵偏好、水域、生态编辑器等页面看到一致的译名。
2. 跨语言编辑、保存和恢复默认时，鱼种、轮换组和规则词与原数据一致。仅有文字的歧义规则不猜具体商品。

## Implementation Decisions

- 后台页面壳注入当前语言的只读显示词典。复用 internal/i18n 的鱼种资源，按 item_id 整理 #797 附件并保留规格，后台饵料词典独立于聊天资源。
- 扩展 /api/bait/prefs、/api/bait/items、/api/fish/pool、/api/catalog/items、/api/stores/items 的只读搜索，在截断前合并译名命中，保留分类、水域和权限过滤。响应字段和写入语义不变。
- 无协议、表结构、静态库或旧档变更。回滚代码即可。

## Testing Decisions

- Go 测试对照只读静态库校验 ID 和规格，验证页面壳、俄文大小写搜索、过滤和原始字段。
- 浏览器测试核对译名、未收录原文及保存和重置请求。移除译名映射或改为提交译名时测试应失败。

## Out of Scope

不改判鱼、掉落、结算、物品分类和聊天译名。附件未提供完整拟饵型号表，不推测其商品名。

## Further Notes

[事实] [OpenFisherCommunity/rf4_server_simulator#797](https://github.com/OpenFisherCommunity/rf4_server_simulator/issues/797) 由 nokia6303i 提供三语饵料表。品牌、品类和尺寸根据 server_data/static.sqlite3 中的目录核对。

按本次静态库统计，后台使用 252 个鱼种、842 个饵料和 50 个小药的英俄译名。另有 103 个 Zig 泡沫商品沿用目录中的英文原名。新增商品在 internal/admin/bait_names.json 按物品 ID 维护，历史别名和重名商品的通用规则词在 internal/admin/bait_terms.json 维护。
