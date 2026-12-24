# 打包与部署规范文档（完整包落点、发布红线、AI 打包约束）

Status: done

<!-- 文档与评审修正已完成，Status 置 done。遗留：真实出包（build-release.sh
     需要 OFCL 包 + OFCL_RELEASE_TOKEN）尚未跑，自检清单待一次真实 Release/Preview
     核对；这是未验证项，不阻塞本文档交付。 -->

## Problem Statement

「完整 Windows 包怎么打包、怎么部署、哪些文件不能碰」在仓库里没有唯一归属：

- `docs/deploy.md` 讲部署与端口，但混着源码构建、容器、客户端接入；
- `docs/release.md` 讲 CI 怎么拼包，面向维护者，不是给打包/部署的人看的；
- 玩家侧的 `快速开始.txt` 只在发布包里，仓库里看不到。

真实发生过的事故（运维视角）：

1. 开发者在自己的目录里跑过 `join.exe` 后再打包分发，收包人登录进了开发者的账号。
2. 升级时把旧版 `server_data/` 搬进新版，新版启动即失败。
3. 先启动新版再复制旧 `data/`，报 `database disk image is malformed`。

证据等级：三条均为 `[事实]` 级的用户反馈与复现记录；其中事故 3 的报错文案与
WAL 旁路文件的因果关系为 `[推断]`（依据是 `data/rf4server.db-wal` 的合并语义，
未逐台机器验证）。

现有机制挡不住：这些都是「文件该放哪、什么不能转发」的口径问题，代码和 CI
都不检查，`docs/deploy.md` 又没有覆盖打包分发的职责边界（OFCL 侧 3 个工具、
`bin/join.json`、`certs/` 由谁生成）。

## Solution

新增一份面向「打包/部署的人或 AI」的权威文档 `docs/packaging-and-deploy.md`：

- 明确唯一合法打包链路（OFCL Release → rf4ss 流水线嵌入），列出两仓库职责边界；
- 给出完整包文件落点图，并把文件分三类：**发布必需生成物**、**运行时生成**、
  **本机凭据**；
- 7 条红线，每条附真实后果；
- 给 AI 的硬性约束（必须做 / 禁止做 / 三问判断法）；
- 出包前自检清单。

`CLAUDE.md` 事实入口表加一行指向它，`docs/README.md` 索引加一行登记。

## User Stories

1. 作为打包的人，我希望照文档核对包内文件，以便不会因为「顺手删掉 config.yaml
   和 certs/」发出一个起不来的包。
2. 作为部署的 AI，我希望知道哪些操作会让他人的数据或凭据离开本机，以便在动手前
   停下来问人。
3. 作为维护者，我希望红线的依据能追溯到一份 spec，以便有人想放宽时评审有据可依。
4. 边界：官方流水线产物可以整包转发；自己跑过、改过密钥或配置的目录一律不转发。

## Implementation Decisions

- 文档归属：完整包落点、发布红线、AI 打包约束 → `docs/packaging-and-deploy.md`；
  发布流水线实现与 secret → `docs/release.md`；部署、端口、源码构建 →
  `docs/deploy.md`；OFCL 客户端工具自己的打包规则 → OFCL 仓库 `docs/` 下的
  `packaging.md`。
  同一结论只写一处，其余给路径。
- 红线只写**能指到文件/脚本的禁令**，并区分「发布包必须有」与「转发时必须排除」。
  首版把两者混为一谈（要求包内没有 `config.yaml`、`certs/`），与
  `.github/scripts/build-release.sh` 实际行为冲突：该脚本从 `config.example.yaml`
  派生 `config.yaml`、用 openssl 生成 `certs/server.crt|key`，
  `tools/stage_ofcl_package.py` 再生成 `certs/join-config.key` 与 `bin/join.json`。
  已改为按「发布必需 / 运行时生成 / 本机凭据」分类列。
- `seed.exe` 禁令限定为「完整包 + `启动服务器.cmd`/`launcher.exe`」路径，
  不覆盖 `docs/deploy.md`「初始化数据」的源码手动流程（那里要求先跑
  `bin\seed.exe -config config.yaml`）。
- `join.exe` 凭据落点按 OFCL PR #31 合入后的行为写：登录令牌与证书只走
  `secretCacheCandidates`，候选里不含 `exe/.rf4-join`；启动时由
  `purgeExeLocalSecrets` 清理旧版本残留在可执行文件目录里的凭据。PR #32 的
  `tools/package-launcher.ps1` 还会在打包前后清理 `.rf4-join`。
- 数据迁移保护按 OFCL PR #31 合入后的行为写：launcher 冷启动调用 `seed.exe`
  前先备份整份 `data/` 到 `data/backups/data-<UTC时间>/`；备份失败中止迁移；
  仅在迁移明确报数据库镜像损坏时才清理 `-wal`/`-shm` 并重试一次，仍失败则回滚。
- 玩家侧 `快速开始.txt` 生成模板（`.github/scripts/stage-windows-quickstart.sh`）
  同步同一口径：原「不要分享 config.yaml、certs\\」改为
  「发布包必须自带的别删 / 自己跑过改过的别再转发」，并把两仓库职责边界
  与「不要分享 data」拆成独立红线，避免用户在删掉必需文件与转发私钥之间二选一。
  升级章节不再教用户手工删 `-wal`/`-shm`，改为说明 launcher 的自动快照、重试与回滚。
- 契约测试 `.github/scripts/test-stage-windows-quickstart.sh` 随文案更新断言；
  同时把 CRLF 断言从 `awk 'sub(/\r$/, "")'` 换成 `tr -cd '\r'` 计数——
  awk 以文本模式读文件时会在记录分隔处吞掉 CR，`sub(/\r$/)` 永不命中
  （`sub(/r$/)` 反而会命中以 r 结尾的行），该断言在 Windows 本地恒为假红，
  而 Linux CI 不复现。
- 玩家侧文案的「默认账号」口径必须与配置回退实现一致：账号库未命中时
  `passwordCredentialsValid` 仍接受 `gateway.login_account`/`login_password`
  （模板默认 `player`/`player123`）。首版文案写成「玩家只能用后台创建的账号」
  会让服主以为默认账号已失效、不去改 `login_password`，而局域网内任何人仍能用
  该兼容账号登录并落到按 IP 分配的存档。现改为「后台账号优先，未建号时配置
  兼容账号仍可登录，上线前必须改掉」，并同步 `docs/deploy.md` 的默认账号说明。
- 不改代码、不改协议、不改表结构；本轮只动文档与发布文案/契约测试。

## Testing Decisions

- 测哪一层：文档层，用仓库既有的 `internal/doccheck`（`go run ./tools/doccheck`）。
  它负责本改动的四类可机械判定的失败：
  - `doc-index`：`docs/packaging-and-deploy.md` 必须在 `docs/README.md` 中登记；
  - `link`：文档内所有相对链接（含指向 `../specs/changes/.../spec.md`、
    `release.md`、`deploy.md`）必须存在；
  - `ref`：正文里出现的 `docs/*.md`、`specs/*.md` 路径必须存在；
  - `spec-status`：本 spec 的 `Status:` 必须是五态枚举之一。
- 期望值来源：`doccheck` 的规则与阈值由 `internal/doccheck` 的既有测试钉住，
  不依赖人工「看起来对」。回滚本改动（删文档、删索引行、删 spec）会让
  `doc-index` 或 `ref`/`link` 变红，不会静默通过。
- 人工复核项（doccheck 管不到，必须靠评审）：红线内容与
  `.github/scripts/build-release.sh`、`tools/stage_ofcl_package.py`、
  `docs/deploy.md` 的实际行为一致；自检清单里没有「要求删掉发布必需文件」的条目。
- 玩家文案契约：`bash .github/scripts/test-stage-windows-quickstart.sh` 断言
  stable/preview 两种通道下 `快速开始.txt` 都包含新红线口径、`启动服务器.cmd`
  全 CRLF，并正向锁住自动快照、重试、回滚和“不要手工删 WAL”的口径。
  本地实测该脚本通过（`stage-windows-quickstart: stable/preview ok`）。
- 实机验证：本轮未做真实出包（未跑 `build-release.sh`，它需要 OFCL 包与
  `OFCL_RELEASE_TOKEN`）。自检清单待一次真实 Release/Preview 出包核对。

## Out of Scope

- 不重写 `docs/release.md`、`docs/deploy.md` 的既有内容。唯一例外是修正其中
  **与代码行为不符**的默认账号说明（`deploy.md` 的「默认玩家账号」一行），
  因为旧文案会让服主误以为默认账号已失效而漏改 `login_password`。
- 不把 OFCL 侧的打包规则复制进本仓库（会漂移），只给路径与边界。
- 不改 `.github/scripts/*` 的流水线行为。
- 不新增自动化校验（如「自检清单项与脚本行为一致性」的测试）——需要解析 shell 脚本，
  超出本轮范围；先靠评审，若再出事故再建 spec。

## Further Notes

- 证据等级：
  - `[事实]` `build-release.sh` 生成 `config.yaml` 与 `certs/server.{crt,key}`：
    该脚本内有对应 `sed` / `openssl` 调用。
  - `[事实]` `certs/join-config.key` 与 `bin/join.json` 由
    `tools/stage_ofcl_package.py` 成对生成。
  - `[事实]` `build-release.sh` 出包前拒绝 `rf4server.db` / `*.db-wal` / `*.db-shm`。
  - `[事实]` OFCL PR #31 的 `secretCacheCandidates` 不含 `exe/.rf4-join`，
    且 `purgeExeLocalSecrets` 会清理旧版凭据残留。
  - `[事实]` OFCL PR #31 的 launcher 在 `prepareServer` 中迁移前备份 `data/`；
    数据库损坏时清理旁路并重试一次，失败后回滚快照。
  - `[事实]` OFCL PR #32 新增仓库内打包规范 `packaging.md`，并将快速开始正文统一到
    `tools/quickstart.txt`。
  - `[推断]` 事故 1（收包人登进打包者账号）的成因即凭据随 exe 目录分发；
    与 OFCL 侧 `secret_purge` 提交的诊断一致。
- 跨仓顺序：本文按 OFCL PR #31/#32 合入后的行为编写；后续完整包必须使用已包含
  这两个 PR 的 OFCL 版本，避免 rf4ss 文案先于客户端工具生效。
- 未验证：真实局域网多机部署与一次完整出包，仍是未验证项。
