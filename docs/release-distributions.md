# RF4SS 分发包选择

RF4SS 每次正式版和预览版都提供三种用途不同的包。三种包都只面向离线模拟器、私服或联机测试环境。

| 包 | 内容 | 适合谁 |
| --- | --- | --- |
| `RF4SS-Core-*` | RF4SS 服务端核心，不带 RF4HUB 或 OFCM | 能自行维护 Hosts、证书和服务进程的高级用户 |
| `RF4SS-Hub-*` | RF4SS 核心、RF4HUB 纯净环境和兼容启动组件 | 普通单机、纯净开服、加入纯净联机服 |
| `RF4SS-Hub-Mod-*` | RF4SS、RF4HUB、OFCM 客户端运行包、服务端支持包和固定 interop | 要加载 OFCM Mod，或加入带 Mod 的联机服 |

## 版本规则

- RF4SS Preview 只使用 RF4HUB 和 OFCM 最新的 Preview。
- RF4SS 正式版只使用 RF4HUB 和 OFCM 最新的正式版。
- `RF4SS-Hub-Mod-*` 中的 `ofcm-interop-win-x64-4.0.25034.zip` 来自 OFCM 的固定资源 Release，和框架代码版本分开维护。
- 每个整合包都有 `RF4-Hub/rf4ss-distribution.json`，记录通道、组件版本、文件名和 SHA-256。

普通玩家直接下载 `RF4SS-Hub-*`。需要 Mod 时下载 `RF4SS-Hub-Mod-*`。只有需要自己改 Hosts 或调试服务端时才选择 `RF4SS-Core-*`。

下载后解压到新的英文路径，先打开 `RF4-Hub/RF4Hub.exe`。不要把 `data`、`logs` 或个人配置从其他版本覆盖进来。使用 Preview 前先备份存档。
