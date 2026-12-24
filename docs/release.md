# Windows 服务包与 RF4 Hub

玩家只需打开 RF4Hub.exe，在 Hub 中下载匹配的服务包或导入已收录的原始 ZIP。服务包没有启动命令文件。客户端、服务和登录窗口的操作顺序见包内《快速开始》。

## 发布流程

先发布支持双通道收录的 Hub，服务包不含桌面程序。正式版标签为 `vX.Y.Z`，预发布为 `preview-YYYYMMDDTHHMMSSZ-七位小写提交号`。两个通道均须在正文单独写明「支持客户端版本：4.0.25034」。网页发布时由维护者填写，工作流上传前校验。预览版须在 Hub 的「本地服务」主动检查。用各自的新标签验证发现、下载和原始 ZIP 导入。

1. 先在 OpenFisherCommunity/RF4_HUB 发布包含 compatibility/ 的桌面包。正式通道用 v* 正式版，预览通道用 preview-* 预发布版。仅有旧版桌面包时无法完成首次切换。
2. fetch-rf4hub-release.sh 下载相应通道的 RF4-Hub-<版本>-win-x64.zip。公开仓库允许匿名读取，私有仓库配置只读 RF4HUB_COMPATIBILITY_TOKEN。
3. stage_rf4hub_compatibility.py 核对下载摘要、ZIP 和 Hub 组件清单（schema 2，process_injection 为 false），拒绝旧登录器，仅从同标签桌面包的 `RF4-Hub/compatibility/bin/` 提取 launcher.exe、join.exe、join-config-key.exe，保留许可证，生成 rf4hub-compatibility.json、certs/join-config.key 和 bin/join.json。只有公钥可用于邀请。
4. stage-windows-quickstart.sh 生成唯一的快速开始文档。开发启动脚本不进入玩家包。发布后检查 Hub 下载、首次开服、局域网邀请及存档迁移。

## 本地联调

在同级检出 RF4_HUB 和 rf4_server_simulator，使用 PowerShell 7.2 或以上运行 tools/run-local.ps1。也可用 tools/package-server.ps1 -RF4HubZip 指定桌面包或 Hub 在本地生成的组件 ZIP。详见[部署指南](deploy.md)。
