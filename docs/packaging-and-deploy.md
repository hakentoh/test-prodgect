# 打包与部署规范（打包/部署前必读）

> 这份文档给**打包/部署的人或 AI** 看。看完你应该知道：文件在哪、哪些是发布必需的、
> 哪些一碰就出事。红线后的后果分两类：已发生的事故，以及按现有实现必然导致的风险。
>
> 本文只描述**现状**与**禁止项**；为什么这么定，见
> [specs/changes/packaging-and-deploy-doc/spec.md](../specs/changes/packaging-and-deploy-doc/spec.md)。

---

## 一、包是怎么来的（不要自己拼）

发布用的**完整包**只有一条合法链路：

```text
RF4 Hub 仓库 Release/Preview
        │  产出 RF4-Hub-<version>-win-x64.zip
        │  （仅读取 compatibility/ 下的组件，见 RF4_HUB/compatibility/docs/packaging.md）
        ↓
rf4ss 的 build-release.sh / build-preview.sh
        │  按对应通道（私有仓库使用 RF4HUB_COMPATIBILITY_TOKEN） 下载上面的包
        │  解压并把 bin/launcher.exe、bin/join.exe、bin/join-config-key.exe
        │  嵌进服务端 stage
        ↓
rf4_server_simulator-<version>-windows-amd64.zip   ← 用户下载这个
```

**Hub 服务核心包**　同一流水线先通过 `tools/package_core.py` 按白名单生成
`RF4SS-Core-<标签>-game-<游戏版本>-<提交>.zip`，独立保存 Actions 制品，再取 Hub 并装配完整包。
核心只供新版 Hub 安装，包含 `rf4ss-build.json` 和 `rf4ss-core.json`，不含登录器、部署配置、密钥或存档。
本地仅构建核心时给上述 build 脚本设置 `RF4SS_CORE_ONLY=1`，无需 Hub。正常发布保留原完整包和新核心包。
Hub 必须先核对发行附件摘要，再检查内部清单，并在本机生成身份。

### 扩展兼容性

[host.json](../internal/buildinfo/host.json) 是源码、二进制和发布清单共同使用的契约。Host API 是正整数，破坏已公布的扩展接口时升代。新增能力使用新名字，普通修复无需改变代号。`host-lifecycle` 覆盖 `gamehost` 和 `gatewayhost` 的生命周期，`gateway-admission` 覆盖登录准入，`item-catalog` 覆盖物品目录和来源。OFCM 还需核对请求、会话、事件及共享隧道能力。补丁应用、编译和测试由 OFCM 验证。

正式版与预览版在发布页及独立服完整包提供 `rf4ss-compatibility.json`，记录通道、版本、40 位提交、游戏版本、Host API、能力及两份静态资源的 SHA-256。Core v1 保持原来的 15 项，在已有的 `rf4ss-build.json` 中携带同一数据，沿用 `game`、`host_api` 字段。三个常驻进程在已有的 `/buildinfo` 返回 `game_version`、`host_api`、`capabilities`。这些字段描述服务端提供的接口，不能代替文件摘要、进程归属或就绪检查。复用旧程序的 `-NoBuild` 不推测接口版本。

**例外（不算「自己拼」）**：本地开发用 `tools/run-local.ps1` 从**同级的 RF4 Hub 检出**
装配可运行目录。它走的是发布工作流同一条装配路径
（`tools/package-server.ps1 -RF4HubZip` → `tools/stage_rf4hub_compatibility.py`），
产物在 `dist\rf4hub-local\`，只用于本机开发与联调，**不作为发布物分发**
（见 [部署指南](deploy.md) 的「从两份源码组装可运行目录」与
[打包与 RF4 Hub 嵌入](release.md)）。发布仍然只能走上面那条流水线。

**禁止的反向操作**：不要从 rf4ss 里反向拼 RF4 Hub 包，不要把 RF4 Hub 源码复制进
rf4ss 仓库，不要手工把两个仓库的文件混在一个目录里发出去。

原因：两边各有自己的构建脚本和发布工作流；手工拼接会造出一个
版本号、构建信息、信任配置都说不清楚的包，出问题时无法定位。

两个仓库的职责边界：

| 事项 | RF4 Hub | rf4ss |
| --- | --- | --- |
| `launcher.exe` / `join.exe` / `join-config-key.exe` | 构建 | 只嵌入 |
| 服务端程序（`seed`/`gameserver`/`gateway`/`admin`） | 不构建 | 构建 |
| `bin/join.json` 与 `certs/join-config.key` 的生成 | 不生成 | 生成 |
| 数据迁移保护 | 冷启动前备份 `data/`，库损坏时清理旁路、重试并回滚；调用 `seed.exe` 执行迁移 | 实现迁移与静态导入 |
| `快速开始.txt` | 不生成 | 生成 |
| 完整 Windows 包 | 不产出 | 产出 |

---

## 二、完整包的文件落点（照这个核对，不要随意挪）

下面是**发布流水线实际产出的主要文件**（`dist/release/<version>/<包名>/`）。
完整包还会带上仓库的 `README.md`、`LICENSE`、`docs/*.md`、`发布说明.md`，
以及 `version.json` 记录的通道信息。

```text
rf4_server_simulator-<version>-windows-amd64/
├── 快速开始.txt                ← 面向用户的操作指引（含红线）
├── 发布说明.md                 ← 本版本的发布说明
├── config.yaml                 ← 发布流水线由 config.example.yaml 派生（发布必需）
├── config.example.yaml         ← 配置模板
├── version.json                ← 发布通道与版本信息
├── rf4hub-compatibility.json           ← RF4 Hub 包清单：release tag、包名、sha256、入口
├── README.md / LICENSE         ← 仓库根文档
├── LICENSE-RF4HUB                ← RF4 Hub 自带的 LICENSE（嵌入时改名，仅当 RF4 Hub 包内有）
├── docs/
│   ├── ...                     ← 仓库文档副本（docs/*.md）
│   └── RF4Hub-Compatibility-join-exe.md        ← RF4 Hub 的 join 说明（嵌入时改名，可能不存在）
├── bin/
│   ├── seed.exe                ← 建库/迁移；launcher 自动调用（手动流程见红线 6）
│   ├── gameserver.exe          ← 游戏逻辑
│   ├── gateway.exe             ← 登录 + 实时连接（443 / 9341）
│   ├── admin.exe               ← 管理后台
│   ├── launcher.exe            ← RF4 Hub：进程监督 + 控制中心(9500)
│   ├── join.exe                ← RF4 Hub：登录并启动游戏
│   ├── join-config-key.exe     ← RF4 Hub：从私钥导出配置公钥
│   └── join.json               ← 本机服务端可信配置（发布时生成，不要改）
├── certs/
│   ├── server.crt              ← HTTPS 证书（发布流水线生成，发布必需）
│   ├── server.key              ← HTTPS 私钥（发布流水线生成，发布必需）
│   └── join-config.key         ← 配置签名私钥 Ed25519（发布流水线生成，发布必需）
└── server_data/
    ├── static.sqlite3          ← 只读静态资料，随版本更新
    └── compat_parts.json
```

**`data/` 与 `logs/` 都不在发布包里**，它们是运行时才出现的目录：

- `data/`：由 `seed`/各进程在首次启动后生成（`rf4server.db` 主库、`-wal`/`-shm`
  旁路文件）。本仓库会写 `data/backups/records/`（渔获记录备份，
  `internal/store/record_restore.go`）；RF4 Hub launcher 还会在冷启动迁移前写
  `data/backups/data-<UTC时间>/` 迁移快照与 `manifest.json`，保留最近 3 份。
- `logs/`：各进程启动后自行创建，用于排查问题。

`build-release.sh` 出包前会检查并拒绝 `rf4server.db`、`*.db-wal`、`*.db-shm`；
这是脚本的**真实口径**，它并不检查 `data/backups/` 或整个 `data/` 目录存在与否。
判断包是否干净仍要按下面的对照表人工核对。

### 三类文件：发布必需 / 运行时生成 / 本机凭据

这是本文最容易看错的一节。`config.yaml` 和 `certs/` **不是**「不该出现在包里」的
东西——发布流水线必须生成它们，否则包起不来。

| 文件 | 谁生成 | 官方发布包里 | 转发「自己跑过/改过的目录」时 |
| --- | --- | --- | --- |
| `config.yaml` | `build-release.sh` / `build-preview.sh` 用 `config.example.yaml` 派生并替换 3 个占位密钥 | **必须有** | **禁止**（可能已换成你的密码、端口、PSK） |
| `certs/server.crt`、`certs/server.key` | 同上，openssl 自签名 | **必须有** | **禁止**（可能已被你重新生成） |
| `certs/join-config.key` | `tools/stage_rf4hub_compatibility.py` | **必须有** | **禁止** |
| `bin/join.json` | `tools/stage_rf4hub_compatibility.py`（由上面私钥推出公钥） | **必须有** | **禁止** |
| `data/` 及 `-wal`/`-shm`、`data/backups/` | `seed`、各进程与 launcher 数据保护 | **不能有**（脚本只拒 `rf4server.db`/`*.db-wal`/`*.db-shm`，`backups/` 需人工确认） | **禁止**（玩家存档、账号与迁移快照） |
| `logs/` | 各进程启动后自建 | **不能有**（脚本不检查，人工确认） | **禁止**（含本机路径与报错细节） |
| `bin/.rf4-join/` | `join.exe` 运行时缓存 | **不能有** | **禁止** |
| `%LOCALAPPDATA%\rf4-join\` | `join.exe` 登录凭据（`login.bin`、证书缓存） | 不在包内 | 与本机用户绑定，不随包 |

一句话：**官方流水线产物可以整包转发；你自己启动过、改过任何配置或密钥的目录，
只能自己留着。**

---

## 三、红线（一碰就出事）

### 红线 1：不要把跑过的整个目录打包分发

**后果**：收包人会用上你的登录凭证和服务器配置。

正确做法是分发官方 Release 产物，不要分发自己跑过的目录——**这是唯一可靠的防线**。

`join.exe` 的登录令牌与证书只写本机用户缓存（主落点为
`%LOCALAPPDATA%\rf4-join\`），凭据目录候选**不包含** `exe/.rf4-join`。启动时会
清理旧版残留在可执行文件目录里的登录凭据，RF4 Hub 打包脚本也会在打包前后清
`.rf4-join`。这层防护降低误分发风险，但不改变下面的红线：运行过的完整目录仍然
包含本机配置、证书或存档，不能整包转发。

### 红线 2：不要转发改动过的 `config.yaml`、`certs/`、`data/`

**后果**：私钥泄漏 = 服务器被完全接管；存档泄漏 = 玩家数据外流。

明确两件事，别搞反：

- 官方发布包**自带** `config.yaml` 与 `certs/server.crt`、`server.key`、
  `join-config.key`。这些是发布必需生成物，**不要删**。
- 但你自己部署后改过密码/端口/PSK，或重新生成过证书，那份目录就**不要再转发**
  （哪怕对方是「一起玩的朋友」）。要给配置就发 `config.example.yaml` 让对方自己填。
- `data/` 永远不转发。

### 红线 3：不要把 `server_data/` 从旧版本搬到新版本

**后果**：新版读到缺表/缺列的旧静态资料，启动直接失败。

`server_data/static.sqlite3` 是**只读静态资料**，必须用新版自带的。
手工部署换版本只搬 `data/`。

### 红线 4：按部署方式迁移进度

使用 RF4 Hub 时，先停服、备份并保留旧目录。在「本地服务」检查对应通道，导入原始服务 ZIP 并创建环境。导入 ZIP 不会读取另行解压目录中的 `data/`。外部旧服先在「外部环境」登记并选择「迁移进度」。受管存档或备份可在「存档与备份 → 存档迁移」核对来源和目标。仅在 Hub 确认兼容时迁移，验证进度前保留原档和备份，不要手动删除 `-wal` 或 `-shm`。预览版需主动「检查预览版」，请另建测试档。

**以下仅限手工部署，必须先复制、再启动。**

**后果**：`database disk image is malformed`，服务起不来。

正确顺序（详见 RF4 Hub 仓库的「跨版本升级与数据迁移」）：

```text
1. 完全退出旧版
2. 解压新版，先不要启动
3. 把旧版 data/ 复制进新版目录
4. 不要手工删 data/ 里的 rf4server.db-wal / -shm
5. 启动，等它自动迁移
```

原因：新版启动过一次就会留下 WAL 旁路文件；Windows 复制文件夹是合并语义，
不会清理它们，旧主库配新旁路文件可能崩。

launcher 冷启动迁移前会把整份 `data/` 备份到 `data/backups/data-<UTC时间>/`
（含 `manifest.json`，保留最近 3 份）；备份失败会中止迁移。只有 `seed` 明确报
数据库镜像损坏时，才清理 `rf4server.db-wal`/`-shm` 并自动重试一次；仍失败则用
快照回滚。正常重启不会重复备份，也不会无条件删 WAL。

迁移失败时如果检测到外部服务端仍在运行，launcher 不会自动回滚，以免覆盖正在写入
的库；快照会保留在 `data/backups/`，确认服务端全部退出后再人工恢复。

### 红线 5：不要改 `bin/join.json`

**后果**：客户端无法验证服务端配置签名，登录直接失败。

它由 `tools/stage_rf4hub_compatibility.py` 在打包时用本机 `certs/join-config.key`
推导出公钥生成，是**每台服务端唯一**的信任锚。

### 红线 6：走完整包 + launcher 流程时，不要手工跑 `seed.exe`

**后果**：与 launcher 的监督流程抢同一次初始化，可能两个进程同时迁移、
留下不一致状态。

这条只约束**完整 Windows 包 + RF4 Hub** 的路径：
`seed.exe` 由 launcher 在启动时自动调用（`prepareServer`），需要重新初始化就用
控制中心的重启。

**不覆盖**源码部署或手动启动流程：[部署指南](deploy.md) 的「初始化数据」要求在
启动 `gameserver`/`gateway` 前先运行一次 `bin\seed.exe -config config.yaml`
（重复运行安全），那里照旧执行，不受本条限制。

### 红线 7：不要同时跑多个 launcher / join

**后果**：端口占用、进程互相踩、反复重启。

统一从 `RF4Hub.exe` 一个入口进。

---

## 四、给 AI 的硬性约束

如果你是被要求「部署一下 / 打个包」的 AI，先读这节：

### 必须做

1. **先确认版本与通道**：stable 还是 preview，对应哪个 git tag。
2. **对外交付或发布时，只从 GitHub Release 取产物**，不要用本地拼装目录；
   本地联调可以用 `tools/run-local.ps1`（见第一节的例外）。
3. 改配置前先备份 `config.yaml`。
4. 升级前确认磁盘空间足够；launcher 冷启动迁移会自动快照 `data/`，备份失败会中止迁移。
5. 部署后验证：`http://127.0.0.1:9500/admin/` 可打开、三个组件都 running。
6. 报告里写明：版本号、commit、配置文件路径、data 备份位置。

### 禁止做

1. **禁止**把 `certs/`、`data/`、`config.yaml` 的**内容**打印到日志或对话里。
2. **禁止**删除官方发布包自带的 `config.yaml`、`certs/*`、`bin/join.json`
   ——缺任意一项，服务端起不来或玩家登录失败。
3. **禁止**在没有备份的情况下删除或覆盖 `data/`。
4. **禁止**手工拼接两个仓库的文件。
5. **禁止**为了「先跑通」跳过证书校验、配置签名校验或账号校验。
6. **禁止**修改 `bin/join.json`、`certs/join-config.key`。
7. **禁止**把 `server_data/` 从旧版本复制过来。
8. **禁止**删掉 `data/backups/`。其中 `data-<UTC时间>/` 是迁移前快照，
   `records/` 是渔获记录备份；两者都是故障恢复依据。
9. **禁止**在没有明确授权时把服务器暴露到公网（443/9341 会直接对外）。

### 判断「这算不算合规操作」

问三句：

- 这个操作会不会让**他人的**数据或凭据离开本机？
- 出事后能不能**回到操作前**（有没有备份）？
- 失败时的报错会不会把**密钥内容**暴露出来？

任一条是「会」，先停下来问人。

---

## 五、文档该写在哪

| 要说明什么 | 写在哪 | 不要写在哪 |
| --- | --- | --- |
| 用户怎么用、注意事项 | `快速开始.txt`（由 `.github/scripts/stage-windows-quickstart.sh` 生成） | README 里塞操作步骤 |
| 完整包文件落点、发布红线、AI 打包约束 | 本文件 | `快速开始.txt`（太长没人看） |
| 玩家侧红线 | `快速开始.txt` 第四节 | 本文件（编号与玩家侧不同，交叉引用请带文件与节名） |
| 发布流水线的实现与 secret | [打包与 RF4 Hub 嵌入](release.md) | 各处零散注释 |
| RF4 Hub 客户端工具自己的打包规则 | RF4 Hub 仓库 `docs/` 下的 `packaging.md` | 本文件（会漂移） |
| 升级顺序与故障修复 | RF4 Hub 仓库的「跨版本升级与数据迁移」 | 各处零散注释 |
| 协议与玩法契约 | `specs/capabilities/` | 代码注释里 |
| 为什么这么决定 | `docs/adr/` 或 `specs/changes/<slug>/spec.md` | 提交信息里 |

---

## 六、自检清单（出包前逐条过）

```text
[ ] config.yaml 存在，且不是从某个已部署目录抄来的（由模板派生）
[ ] certs/ 下 server.crt、server.key、join-config.key 三件齐全
[ ] bin/join.json 有且只有一份，config_key 与 join-config.key 配对
[ ] 包内没有 data/（含 backups/）、没有 logs/、没有 bin/.rf4-join/
[ ] 包内没有 rf4server.db / *.db-wal / *.db-shm（脚本会拒，但有则先查为什么）
[ ] bin/ 下服务端程序（seed/gameserver/gateway/admin）齐全
[ ] 包内没有 RF4 Hub 的 launcher.exe/join.exe/join-config-key.exe 之外多余的客户端工具
[ ] 快速开始.txt 存在且包含红线章节
[ ] server_data/static.sqlite3 是本版本自带的
[ ] version.json 的版本与 git tag / 通道一致
[ ] rf4hub-compatibility.json 的 source_release_tag 与 RF4 Hub 侧一致，
    source_asset_sha256 与所用 RF4 Hub zip 一致
[ ] README.md、LICENSE、docs/、发布说明.md 都在（stage_preview.py 与 release 脚本负责）
```

> 本文档随代码演进；改红线或流程要走 spec 并需维护者评审，不要由 AI 自行放宽。
> 本轮改动的依据与测试接缝见
> [RF4 Hub 兼容组件来源](../specs/changes/rf4hub-compatibility-source/spec.md)。

### Hub 整合后的正式附件

同一正式标签如有 RF4-Hub-Desktop-vX.Y.Z-win-x64.zip，服务端只使用这一份桌面包，旧式更新附件由 Hub v0.4.4 使用。单附件历史版本仍按原约定识别。预览通道不变。核对 GitHub 资产摘要后再装配。发布目录的 rf4ss-build.json 仅记录服务端自身构建，运行版本由进程指标确认。先验收新版 Hub 正式包，再发布服务端正式版。

可信局域网只在 Hub 开房期间启用邀请。房主通过本机管理认证发给指定玩家一次性邀请，十分钟失效。新邀请替代旧邀请，撤销不影响已经建立的会话。需要终止现有会话时使用账号管理。旧版仍支持玩家账号登录。
