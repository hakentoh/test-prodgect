# 部署

本指南介绍 `rf4server` 的本地部署方式。协议格式面向 RF4 客户端 **4.0.25034**。

## 使用 Windows 发布包

只想本地游玩时，无需安装 Go 或自行编译：

1. 下载[正式版](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases/latest)中的 Windows x64 ZIP 并保留原始文件，不要选择 `Source code`。若需体验最新合入的功能，可在[全部发布](https://github.com/OpenFisherCommunity/rf4_server_simulator/releases)中选择 Preview；预览版的功能和风险以该版发布说明为准。玩家建议同时使用 [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest)，由 Hub 管理服务包、登录和环境。
2. 阅读包内 `快速开始.txt`，或直接在 RF4 Hub 打开「新手与联机指引」。Hub 是玩家唯一推荐入口，无需手动运行内部程序。
3. 在 RF4 Hub 导入游戏和服务包，点击「启动游戏」。Hub 会等待自动初始化与健康检查完成，再打开登录窗口。管理后台可从「服务状态」进入。服务端、日志、证书、Hosts、账号和局域网连接都由 Hub 串联。
4. 本地游玩使用 `127.0.0.1:443`。账号优先用管理后台「玩家账号」里建的那个；账号库未命中时，`gateway.login_account` / `login_password`（模板默认 `player` / `player123`）作为旧部署兼容账号仍可登录，**开放到局域网前必须改掉**。局域网联机填写服主提供的地址。首次未自动找到客户端时按提示选择 `rf4_x64.exe`。不要把 `certs/server.key` 发给其他人。
5. 从控制中心进入管理后台。Windows 发布包默认管理员为 `admin` / `admin123`；自行从模板部署时以 `admin.username` 和 `admin.password` 为准。修改默认账号、密码或端口后，需要重启服务端。

普通玩家使用 RF4 Hub 登录窗口 时不需要手工安装证书或编辑 hosts。若你改用控制中心直接启动游戏，或需要排查安全软件拦截、自定义端口/域名等问题，仍可按[客户端接入](#客户端接入)手动配置；手动添加的 hosts 条目需要手动恢复，不要删除其他程序维护的行。

launcher 的托盘用绿、黄、红分别表示全部运行、部分运行、全部停止，可打开控制中心、进入管理后台、启停服务或退出。控制中心还提供单进程启停与重启、实时日志和构建版本信息；服务崩溃后会按指数退避自动重启。日志同时落盘到仓库根 `logs/`（`gameserver.log`、`gateway.log`、`launcher.log`），面板显示的是内存环形日志，进程退出后只有落盘文件还在。落盘日志按大小轮转，单份 8 MiB、保留 3 份。

## 容器部署

Windows、macOS 和 Linux 可使用 [Docker Compose](../docker/README.md) 多服务方式部署，也可使用根目录 Dockerfile 的 [Docker 单容器部署](../DOCKER.md)。两种方式二选一，不要同时占用相同宿主机端口。

## 组件与端口

| 进程 | 默认端口 | 用途 |
| --- | ---: | --- |
| `gateway` | 443/TCP | HTTPS 登录端点。 |
| `gateway` | 9341/TCP | 游戏客户端实时连接。 |
| `gameserver` | 9401/TCP | 网关到游戏服务器的内部隧道。仅绑定到可信网络接口。 |
| `launcher`（RF4 Hub） | 9500/TCP | 随 rf4ss 发布包嵌入的本地控制中心，同时代理管理后台 `/admin/`。 |
| `gateway` | 9501/TCP | 健康检查、就绪检查、指标和性能分析。 |
| `gameserver` | 9502/TCP | 健康检查、就绪检查、指标和性能分析。 |

观测端点提供 `/healthz`、`/readyz`、`/buildinfo`、`/metrics` 和 `/debug/pprof`。

Hub 在原有观测端口读取 `GET /buildinfo`，用 `process` 和 `pid` 确认进程。JSON 中的 `version`、`commit`、`buildts` 属于 RF4SS。增强构建可通过 `-ldflags -X` 注入 `rf4server/internal/buildinfo.OverlayCommit` 和 `OverlayAPI`，对应可选的 `overlay_commit` 和 `overlay_api`。标准版省略这两项。服务可用性仍以 `/readyz` 为准。

## 前置条件

- 从源码构建时，需要 Go 1.27.3 或更高版本。
- 完整 Windows 发布包会自动嵌入 RF4 Hub 的 `launcher.exe`、`join.exe` 和 `join-config-key.exe`；服务端命令可在 Go 支持的其他平台上构建。
- 具备绑定 443 端口的权限。
- 配置的端口没有被其他进程占用。

## 构建与配置

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
Copy-Item config.example.yaml config.yaml
```

也可使用 `make build`。源码构建只生成 rf4ss 服务端二进制，产物默认位于 `bin/`。正式版/预览版工作流会额外下载最新 RF4 Hub 包并嵌入客户端程序；本地如果要从源码组装完整包，请使用 GitHub Actions 产物或自行取得 [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB) 的最新标准包。依赖为纯 Go 实现，SQLite 驱动使用 `modernc.org/sqlite`，无需 CGO。开发验证命令见[贡献指南](../CONTRIBUTING.md)；协议语料回环可运行 `make corpus`，本地没有语料文件时会自动跳过。

### 从两份源码组装可运行目录

只 clone 本仓库时没有 `launcher.exe`/`join.exe`（它们在 RF4 Hub 仓库），只 clone RF4 Hub 时没有服务端，两者都无法单独跑起来。把 RF4 Hub 检出放在本仓库同级目录后运行：

```powershell
pwsh -NoProfile -File .\tools\run-local.ps1
```

脚本走的是发布工作流同一条装配路径（`package-server.ps1 -RF4HubZip` → `stage_rf4hub_compatibility.py`），产出 `dist\rf4hub-local\`：服务端四个程序和 RF4 Hub 的 `launcher.exe`/`join.exe` 都在 `bin\`，`certs\join-config.key` 与 `bin\join.json` 已按本机登录端口生成并配对，`config.yaml` 由模板派生并替换了三个占位密钥，`seed` 已跑过一次。之后双击 `dist\rf4hub-local\bin\launcher.exe`，需要联机客户端时运行同目录的 `join.exe`。

常用参数：

- `-RF4HubRepo <目录>`：RF4 Hub 检出不在同级目录时指定。
- `-OutDir <目录>`：换输出目录，必须位于本仓库 `dist\` 之下（脚本会先清空它，见下方说明）。
- `-PortOffset 2000`：整套监听端口平移 2000（443→2443、9500→11500 …），用来和已运行实例并存；此时控制中心要用 `bin\launcher.exe -panel-addr 127.0.0.1:11500` 启动。
- `-NoBuild`：完全不编译。复用本仓库 `bin\` 的服务端程序和已有的 `dist\RF4Hub-Compatibility-Latest.zip`，因此不要求 Go 工具链，也不会重新打包 RF4 Hub；缺任一项会直接报错，而不是退回旧产物。
- `-Run`：装完直接拉起控制中心。

需要 Python 3（`tools/stage_rf4hub_compatibility.py`）生成并配对 `certs\join-config.key` 与 `bin\join.json`；不需要 OpenSSL，本机没有 `openssl` 时会用内置实现生成 Ed25519 密钥。装配出的 `build-manifest.json` 里 `build_mode` 为 `reuse-bin` 时，说明服务端程序来自 `bin\`（`reused_bin` 记录来源目录），不是本次源码编译的产物。

`-OutDir` 只允许落在本仓库 `dist\` 之下：脚本装配前会递归清空输出目录，限制范围是为了避免路径误填删掉仓库、RF4 Hub 检出或用户数据。确实要输出到别处时，直接调用 `tools\package-server.ps1` 并不要加 `-Clean`。

`join.json` 的 `config_url` 跟随 `gateway.login_addr` 的端口，`config_key` 取自 `certs/join-config.key`；两者必须配对，否则 join 会报「签名密钥标识与信任公钥不匹配」。改过端口或密钥后重新跑一次脚本即可。

启动前编辑 `config.yaml`：

- 将 `gateway.advertise_host` 设置为客户端可用于实时连接的地址。
- 将 `gateway.login_domain` 设置为主登录主机名。生成的证书会覆盖该名称、`localhost` 和 `127.0.0.1`。
- 为 `gateway.tunnel.psk` 和 `game.tunnel.psk` 设置相同的非空值。
- 在将服务开放到任何网络之前，替换 `admin.jwt_secret`、`admin.password` 和隧道 PSK；管理后台凭据或密钥未替换时启动日志和管理后台总览会给出告警，隧道 PSK 需自行确认已替换。
- 保持 `sqlite.static_path` 指向随附的 `server_data/static.sqlite3`。
- `gateway.max_conns` 是 realtime 最大并发连接数，允许 1..100000；不配置时使用默认值 512，0、负数或超上限会在启动时报错。

`config.yaml` 已被 `.gitignore` 排除。配置加载器支持 `config.example.yaml` 中说明的 `RF4_*` 覆盖项。

常用配置入口：

- `config.example.yaml` 是入库模板；实际使用 `config.yaml`，不得提交运行配置。
- `sqlite.path` 指向玩家库；`sqlite.static_path` 指向运行期只读的静态目录。
- `launcher.game_path` 保存客户端路径，`launcher.game_region` 默认为 `CN`。
- 环境变量如 `RF4_SQLITE_PATH`、`RF4_SQLITE_STATIC_PATH`、`RF4_LOG_LEVEL`、`RF4_GAME_CLIENT_PATH` 可覆盖对应设置，完整列表见[配置模板](../config.example.yaml)。

YAML 文件中的管理员用户名和密码会在启动时应用。账户不存在时会创建账户；已有账户的密码不同时会重置为配置中的密码。

### 按账号记住游戏语言

网关和 RF4 Hub 登录器都支持此功能时，玩家在「加入服务器」窗口选择语言，再点击启动游戏。第一次升级后请在菜单里明确选一次。以后在同一服务器使用同一账号，即使更换电脑或使用缓存登录，也会恢复该账号的游戏地区。更换语言同样在菜单选择后启动游戏。登录器界面仍沿用本机设置。

登录器在启动前同步玩家的选择。手动指定的地区参数优先于语言选项。共用电脑时不要给所有人设置同一条语言或地区覆盖参数。没有账号偏好时，游戏登录按客户端上报的有效地区、语言对应的地区、续登时的上次地区、`gateway.region` 依次回退。旧登录器不上传账号偏好。

网关只能返回地区，不能添加客户端缺少的语言资源，也不能凭地区区分同区的简繁中文。[服务端聊天语言](chat-localization.md)仍由服主统一设置。

## 初始化数据

在启动服务器进程前，先运行一次 `seed`。重复运行是安全的。

```powershell
bin\seed.exe -config config.yaml
```

初始化会执行数据库迁移、导入静态目录、创建配置的默认玩家档案，并创建或对齐管理员账户。重复运行不会删除玩家数据。

## 启动

### 启动器（由 RF4 Hub 提供）

```text
bin\launcher.exe
```

`launcher.exe` 由 RF4 Hub 构建并随 rf4ss 发布包嵌入。首次使用时，launcher 会运行 `seed.exe` 初始化数据库，启动 `gameserver`、`gateway` 和 `admin.exe`，执行健康检查，并重启已退出的进程。统一入口为 `http://127.0.0.1:9500`，管理后台通过 `/admin/` 代理。

### 从控制中心启动游戏

这是备用入口。第一次使用、还没有可信登录会话时，请优先使用 RF4 Hub 的登录窗口，由登录器准备证书、hosts 和 `Session.dat`。

需要直接启动已有客户端时，在统一控制中心的“运行控制”页填写 `rf4_x64.exe` 的绝对路径并保存。路径会写入当前 `config.yaml` 的：

```yaml
launcher:
  game_path: 'D:\Games\RF4EN\Game\rf4_x64.exe'
  game_region: "CN"
```

点击“启动游戏”后，launcher 直接执行：

```text
D:\Games\RF4EN\Game\rf4_x64.exe -region CN
```

只接受本机同源页面调用，路径必须是存在的绝对路径，且文件名为 `rf4_x64.exe`。

### 登录与联机

单机由 Hub 绑定本机地址并校验配置。房主选纯净环境，点击「局域网联机 → 开启局域网服务」，在管理后台建号并复制局域网邀请。客人打开 Hub 的「新手与联机指引 → 加入朋友」并粘贴邀请。端口为 TCP 443 和 9341。登录窗口处理证书、hosts 与会话，遇到问题请打开「连接诊断」。

### 手动启动

在独立终端中分别启动以下命令：

```powershell
bin\gameserver.exe -config config.yaml
bin\gateway.exe -config config.yaml
```

手动运行这两个进程不会启动管理控制台；管理控制台随 `launcher` 的 9500 统一入口提供。

Windows 发布包默认本地开发凭据为管理员 `admin` / `admin123`；玩家账号优先用后台创建，`gateway.login_account` / `login_password`（模板默认 `player` / `player123`）只是账号库未命中时的兼容回退，须在开服前改掉；源码部署使用配置中的账号和密码。默认凭据与默认 `admin.jwt_secret` 只适用于本机：独立管理后台的 `admin.http_addr` 默认绑定 `127.0.0.1:8080`，确需局域网访问时才显式改成 `:8080`。对于任何未与本地计算机隔离的环境，请在 `config.yaml` 中替换凭据和密钥。

## 部署后自证版本

`bin/` 下的可执行文件会被任何一次 `build.ps1` / `tools/build.ps1` / `make build` 覆盖，而这几个脚本都按**执行时的检出目录**编译。本仓常同时存在多个 worktree，覆盖之后进程还在跑旧代码，从 `/healthz`、托盘、启动日志都看不出来，于是「明明部署了却没生效」。

部署完必须核对「运行中的进程」而不是「磁盘上的文件」：

```powershell
# 直接问进程：这是哪个构建、从哪个目录构建的
curl.exe -s http://127.0.0.1:9502/metrics | Select-String rf4_build_info

# 经 launcher 看：running_build 是子进程自报，exe_changed 表示磁盘已被替换
curl.exe -s http://127.0.0.1:9500/api/status
```

正常输出形如：

```text
rf4_build_info{process="gameserver",version="20260101090000",buildts="20260101010000",commit="abc1234",source="<检出目录>"} 1
```

要点：

- `source` 是构建时的**检出目录**（正斜杠），`commit` 是对应提交的短 SHA，`buildts` 是 UTC 构建时间。`bin/gameserver.exe` 的 `source` 必须是你期望的那个 worktree——不一致说明被别的检出覆盖过。五个构建入口（`build.ps1` / `tools/build.ps1` / `make build` / `.github/scripts/build-preview.sh` / `build-release.sh`）都会自动注入这四个标签，不需要手填；CI 制品的 `commit` 取触发构建的 `$GITHUB_SHA` 短码。
- `procs[].running_build` 缺失或面板显示「未知」表示观测端口不通或跑的是不带这些标签的老构建，不能当成「版本正常」。
- `procs[].exe_changed` 为真表示磁盘上的 exe 已换但进程没重启（面板同时显示提示条，launcher 日志出现 `WARN ... 已被替换`）。此时新构建**尚未生效**，重启对应进程才会切换。
- `/api/status` 的 `current_version` 是 **launcher 自己**的版本；子进程版本看 `procs[].running_build.version`，两者混读会得出错误结论。

手工做验证性部署时请显式带语义化版本号，便于事后追溯：

```powershell
go build -trimpath -ldflags "-s -w -X 'rf4server/internal/buildinfo.Version=<语义化标签>' -X 'rf4server/internal/buildinfo.BuildTs=<UTC 时间戳>' -X 'rf4server/internal/buildinfo.GitCommit=<提交短 SHA>' -X 'rf4server/internal/buildinfo.SourceDir=<检出目录>'".Replace('\','/') -o .deploy/gameserver.exe ./cmd/gameserver
```

设计与取舍见 [deploy-self-verify](../specs/changes/deploy-self-verify/spec.md)。

## 客户端接入

客户端必须将登录主机名解析到网关，并信任生成的 HTTPS 证书。对于使用默认登录主机的客户端，请在 hosts 文件中添加以下条目：

```text
127.0.0.1 api.rf4game.ru
```

如果客户端还会请求其他登录主机名，也需要将其映射到网关，并提供覆盖该主机名的证书。

先启动一次网关以生成 `certs/server.crt` 和 `certs/server.key`，然后仅在本地测试环境中信任 `certs/server.crt`。该证书为自签名证书；不得重新分发私钥。

`gateway.advertise_host` 和 `gateway.advertise_port` 会包含在登录响应中。客户端使用这两个值建立实时连接。

## 数据

使用 RF4 Hub 时，先停服、备份并保留旧目录。在「本地服务」检查对应通道，导入原始服务 ZIP 并创建环境。导入 ZIP 不会读取另行解压目录中的 `data/`。外部旧服先在「外部环境」登记并选择「迁移进度」。受管存档或备份可在「存档与备份 → 存档迁移」核对来源和目标。仅在 Hub 确认兼容时迁移，验证进度前保留原档和备份，不要手动删除 `-wal` 或 `-shm`。预览版需主动「检查预览版」，请另建测试档。

主数据库是一个 SQLite 文件，通常为 `data/rf4server.db`，由 gameserver、gateway 和管理后台进程共享使用，并启用 WAL 模式。

静态目录存储在 `server_data/static.sqlite3` 中，运行时以只读方式挂载。隔离模型详见 [static_runtime_isolation.md](static_runtime_isolation.md)。

更新发布包前，先退出 launcher 并确认所有服务已经停止，再备份 `data/`、`config.yaml` 和 `certs/`。保留原发布包，以便需要时配合升级前的数据备份恢复；不要用新版本初始化出的空数据库覆盖现有存档。不要上传或分享这些运行数据和密钥。

`seed` 会将静态表导入主数据库，作为迁移和兼容副本。运行时会将对存储层所列静态表的读取重定向到只读的 `static` schema。

### 限时封禁版本回退

回退到不认识 `ban_login_notice` 的旧版时，旧 `seed` 会拒绝含该表的玩家库。可直接恢复与旧版本匹配的升级前备份，这会丢失备份后的进度。若要保留当前进度，请在启动旧版前完成以下步骤。

1. 退出启动器，停止所有读写玩家库的进程或容器。完整备份当前 `data/`（含 WAL 文件）、配置和证书。核对 `sqlite.path` 或 `RF4_SQLITE_PATH` 指向的玩家库，记录仍在生效的限时封禁和解封时间。
2. 从本版源码根目录执行[回退脚本](../internal/store/assets/rollback_timed_ban.sql)。以下为默认路径，使用 SQLite 3.38 或以上版本。第一条列出需手动解封的玩家，第二条只打开已有的玩家库。

```sh
sqlite3 -readonly data/rf4server.db "SELECT uid,datetime(ban_until,'unixepoch') AS until_utc FROM profile WHERE banned<>0 AND ban_until>unixepoch();"
sqlite3 -bail "file:data/rf4server.db?mode=rw" ".read internal/store/assets/rollback_timed_ban.sql" "PRAGMA integrity_check;"
```

Docker 命名卷可在宿主机用临时容器执行同一脚本。下面使用单容器默认卷名，Compose 请先用 `docker volume ls` 确认实际的 `player-data` 卷名并替换。不要删除数据卷。

```sh
docker run --rm -v rf4-player-data:/data -v "$PWD/internal/store/assets/rollback_timed_ban.sql:/rollback.sql:ro" python:3.13-alpine python -c '
import sqlite3
db = sqlite3.connect("file:/data/rf4server.db?mode=rw", uri=True)
print("UID, ban_until (Unix seconds)", db.execute("SELECT uid,ban_until FROM profile WHERE banned<>0 AND ban_until>unixepoch()").fetchall())
db.executescript(open("/rollback.sql", encoding="utf-8").read())
print(db.execute("PRAGMA integrity_check").fetchone()[0])
db.close()'
```

3. 仅在命令成功且完整性检查输出 `ok` 后启动旧版并确认 `seed` 成功。失败时保持停服，检查库路径、权限和备份。脚本在同一事务中清除已到期标记，删除提示摘要表及对应迁移登记，保留档案附加列和有效封禁。旧版只读 `banned`，须按记录手动解封。
4. 再次升级时运行新版 `seed`，迁移 `00123` 会重建空表。原登录凭据仍然失效，已清理的拒绝提示摘要无法恢复。核对回退期间改动过的封禁期限和理由。

## 安全与协议约束

- 网关登录流程不会认证游戏账户。它会为配置的用户 ID 签发 token，而实时连接会接受结构有效、但未在当前 token 存储中注册的 token。请将网络访问边界视为信任边界，不要将服务暴露到公网。
- 完整的登录 token 就是 RC4 密钥。输入和输出 RC4 流会跨帧连续。帧分配、加密和套接字写入必须通过会话写入器保持有序。
- 在处理客户端帧之前先发送 ACK。改变这一顺序会破坏客户端协议。
- 服务器到客户端的推送必须使用预期的顶层 value 结构，并通过响应契约检查。无效推送会被拒绝，而不会发送。
- 世界时钟 keepalive 间隔必须小于客户端连接超时时间。默认为 5 秒；客户端在没有下行数据约 10 秒后断开连接。世界时钟使用 UTC。
- 将 launcher、隧道和观测端口绑定到可信网络接口。替换所有默认凭据和密钥。

## 智能体辅助部署 prompt

以下 prompt 可按本机实际路径调整后，直接交给 Codex、Dsh、豆包、WorkBuddy 等智能体：

```text
请帮我在这台 Windows 电脑上部署并启动 <项目目录> 里的 rf4_server_simulator。

请先检查：
- Windows 版本，以及当前是否以管理员权限运行；
- Go 是否已安装，版本是否不低于 1.27.3；
- 443、9341、9401、9500-9502 端口是否可用。

然后完成以下工作：
1. 阅读 README.md、config.yaml 和 docs/deploy.md，说明你将执行的操作。
2. 构建项目，确认 bin 下生成 gateway.exe、gameserver.exe、admin.exe 和 seed.exe；完整发布包还应包含 RF4 Hub 的 launcher.exe、join.exe、join-config-key.exe 与 join.json。
3. 检查 config.yaml 中 gateway.tunnel.psk 与 game.tunnel.psk 一致，sqlite.static_path 指向 server_data/static.sqlite3。
4. 启动 bin\launcher.exe，检查 http://127.0.0.1:9500、http://127.0.0.1:9500/#admin 以及各服务健康检查。
5. 使用 RF4 Hub 的登录窗口 完成证书、hosts、登录会话和游戏启动；只有该路径失败或我明确要求手动配置时，才备份 hosts、生成并信任证书。
6. 只做构建和运行配置修复，不改变业务逻辑。每一步告诉我执行内容、结果和失败原因；需要管理员权限时先停下让我确认。
```
