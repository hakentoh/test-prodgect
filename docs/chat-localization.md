# Server chat localization

Server notifications and the gear assistant support Chinese, Russian, English, and Portuguese.

## Language settings

| Setting | Purpose | Environment override |
| --- | --- | --- |
| `gateway.region` | Client region. When `language` is empty, it also selects chat: `CN` = Chinese (default), `RU` = Russian, `EN` / `US` = English, `PT` / `BR` = Portuguese; other values use Chinese | `RF4_GATEWAY_REGION` |
| `gateway.language` | Chat and entity-name language (`zh` / `en` / `ru` / `pt`). Empty follows `region`. Does not change the client `-region` value | `RF4_GATEWAY_LANGUAGE` |
| `launcher.game_region` | Client `-region` and its own localized templates | `RF4_GAME_CLIENT_REGION` |

These settings control server chat and the control center's launch defaults.
With an updated RF4 Hub login tool and gateway, choose a language in the join
window and start the game once. The gateway remembers the game region per
account, including on reconnect. This does not change the language of server
notifications or install additional language resources in the client.

The official 4.0.25034 client already has a Portuguese (Brazil) interface.
Choose **Português (Brasil)** in the game settings. To keep region `CN` and
still send server chat in Portuguese, set `gateway.language: pt` and restart
the server processes.

Use `CN` for both region settings for Chinese, `RU` for Russian, or `EN` for English.
Matching regions avoid mixed languages. Restart the server processes after
changing their region; when using the launcher, exit it fully and start it again.
For containers, set `gateway.region` or `gateway.language` in the YAML read by
gateway and gameserver, or explicitly pass `RF4_GATEWAY_REGION` /
`RF4_GATEWAY_LANGUAGE` to both. The bundled Compose file does not forward these
variables automatically. An unset variable leaves YAML in effect.

## Gear assistant

Open the menu, then select `1` (gear protection), `2` (fish stamina), or
`3` (alcohol effects). Common command aliases are:

| Command | Chinese | Russian | English | Portuguese |
| --- | --- | --- | --- | --- |
| Menu | `帮助`, `菜单` | `помощь`, `меню` | `help`, `menu` | `ajuda`, `menu` |
| Features 1 / 2 / 3 | `过载` / `耐力` / `酒兴` | `защита` / `выносливость` / `алкоголь` | `overload` / `stamina` / `drink` | `proteção` / `stamina` / `álcool` |
| Enable / disable | `开` / `关` | `вкл` / `выкл` | `on` / `off` | `ligar` / `desligar` |
| Status | `状态` | `статус` | `status` | `status`, `estado` |
| Description | `说明` | `описание` | `info` | `info` |
| Back | `返回` | `назад` | `back` | `voltar` |

Commands are case-insensitive; `y` / `n` / `h` / `b` are action shortcuts.
For example, `过载 开`, `защита вкл`, `overload on`, and `proteção ligar` enable gear protection.
Single actions apply to the selected feature; from the main menu they refer to
gear protection, while `назад` returns to the main menu.

## Coverage and resources

Fish-escape messages include the reason and available fish details.
`fish_escape_taunt=0` uses the client’s official reason templates. Keepnet-entry chat stays
disabled. Keepnet/release, gear-break, and card-album errors in these interactions
are localized. With `gateway.language: pt`, the fish query assistant also replies
in Portuguese; map names may stay in the source text. Other errors may still use Chinese.

Resources are embedded from `internal/gameserver/locales/chat.*.json` (stable IDs
in `chat_ids.go`) and `internal/i18n/locales/fish.*.json` / `items.*.json`.
They cover all 252 wiki fish and the chat item catalog, including starter gifts and trophies.
Portuguese fish and item names use the official client catalog when the ID exists.
On the admin panel, `admin_items.pt.json` fills official shop names and `baits.pt.json`
translates bait categories. Missing translations fall back to Chinese or the source
name, then the ID. Chinese requests preserve supplied names. Player messages and
explicit loot-box names stay unchanged; unnamed loot boxes use a localized generic name.
