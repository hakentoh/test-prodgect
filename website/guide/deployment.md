---
title: 部署方式
description: Windows、Docker 与源码部署
---

# 部署方式

项目提供三种常见运行方式。个人游玩优先选择 Windows 完整包；需要隔离环境时使用 Docker；参与开发时使用源码构建。

## Windows 完整包

服务包包含对应通道的兼容组件，桌面应用单独下载。

1. 下载 [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB/releases/latest)，解压桌面包并打开 RF4Hub.exe。
2. 选择包含 rf4_x64.exe 的 4.0.25034 游戏目录，由 Hub 匹配服务，或导入原始服务 ZIP。
3. 新建环境并点击「启动游戏」。使用玩家账号登录，管理账号只用于后台。
4. 联机时，房主选择纯净环境，点击「局域网联机 → 开启局域网服务」，在后台建号并复制邀请。客人选择「新手与联机指引 → 加入朋友」并粘贴邀请，无需开服。

## Docker Compose

在仓库根目录启动多服务容器：

```sh
docker compose -f docker/compose.yaml up -d --build --wait
```

Docker 模式的管理后台默认为 `http://127.0.0.1:8080/`。客户端需要单独配置并启动。

详细说明见 [Docker Compose 指南](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docker/README.md)。

## 源码构建

源码构建要求 Go **1.27.3** 或更高版本：

```powershell
powershell -ExecutionPolicy Bypass -File .\build.ps1
Copy-Item config.example.yaml config.yaml
bin\seed.exe -config config.yaml
```

也可以在安装 Go 后运行 `开发启动服务端.cmd`，由脚本按依赖顺序初始化并启动服务。需要手动拆分启动时：

```powershell
bin\gameserver.exe -config config.yaml
bin\gateway.exe -config config.yaml
bin\admin.exe -config config.yaml
```

源码构建和 `开发打包服务端.cmd` 只生成服务端工具，不包含 RF4 Hub launcher/join，也不生成可供普通玩家直接使用的完整 Windows 包。需要管理后台时，另开终端运行 `bin\admin.exe`，默认地址为 `http://127.0.0.1:8080/`。完整发布包中的 launcher、join 和客户端诊断工具来自 [RF4 Hub](https://github.com/OpenFisherCommunity/RF4_HUB)。

## 默认端口

| 进程 | 端口 | 用途 |
| --- | ---: | --- |
| `gateway` | 443/TCP | HTTPS 登录 |
| `admin` | 8080/TCP | 源码或 Docker 部署的独立管理后台 |
| `gateway` | 9341/TCP | 游戏客户端 realtime 连接 |
| `gameserver` | 9401/TCP | 网关到游戏服务器的内部隧道 |
| `launcher` | 9500/TCP | 本地控制中心与 `/admin/` 代理 |
| `gateway` | 9501/TCP | 健康检查、指标和性能分析 |
| `gameserver` | 9502/TCP | 健康检查、指标和性能分析 |

## 必要配置

- `gateway.advertise_host`：客户端可访问的 realtime 地址。
- `gateway.login_domain`：主登录域名。
- `gateway.tunnel.psk` 与 `game.tunnel.psk`：必须设置为相同的非空值。
- `admin.jwt_secret`、`admin.password`：在开放到任何网络前必须替换。
- `sqlite.static_path`：应指向随项目提供的只读静态数据库。

`config.yaml` 已被 `.gitignore` 排除，不应提交运行配置或密钥。

## 数据与备份

主要运行数据包括：

- `data/rf4server.db`：玩家数据。
- `config.yaml`：本地配置。
- `certs/`：本地证书和私钥。

使用 RF4 Hub 时，先停服、备份并保留旧目录。在「本地服务」检查对应通道，导入原始服务 ZIP 并创建环境。导入 ZIP 不会读取另行解压目录中的 `data/`。外部旧服先在「外部环境」登记并选择「迁移进度」。受管存档或备份可在「存档与备份 → 存档迁移」核对来源和目标。仅在 Hub 确认兼容时迁移，验证进度前保留原档和备份，不要手动删除 `-wal` 或 `-shm`。预览版需主动「检查预览版」，请另建测试档。不要上传或分享数据库、证书私钥、token 或个人路径。

完整说明见 [部署指南](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/main/docs/deploy.md)。
