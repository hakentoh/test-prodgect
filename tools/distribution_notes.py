"""Render the same player guide for automatic and GitHub web releases."""
from pathlib import Path
import re
import sys

START = "<!-- rf4ss-downloads -->"
END = "<!-- /rf4ss-downloads -->"


def guide(tag, game, commit, channel):
    label = "预览版" if channel == "preview" else "正式版"
    return f"""{START}
## 下载哪个文件？

只选一个 ZIP。首次使用建议下载**纯净整合版**。联机时请和房主选择相同版本。

| 我想做什么 | 下载文件 |
| --- | --- |
| 单机、开服或加入朋友的纯净房间 | **纯净整合版** `RF4SS-Hub-{tag}-win-x64.zip` |
| 使用 OFCM Mod，或和使用 Mod 的朋友一起玩 | **Mod 整合版** `RF4SS-Hub-Mod-{tag}-win-x64.zip` |
| 自己维护 Hosts、证书、配置和服务进程 | **Core** `RF4SS-Core-{tag}-game-{game}-{commit}.zip` |

整合版请完整解压，打开 `RF4-Hub/RF4Hub.exe`，选择已有的 RF4 {game} 游戏目录。保留 components 文件夹，无需另下 Core。Mod 整合版已带客户端运行环境、预编译增强服务端和 interop，联机双方仍需安装相同的可信 Mod。

本次使用 Hub 和 OFCM 的{label}。Core 不带图形启动器。[手动部署与常见问题](https://github.com/OpenFisherCommunity/rf4_server_simulator/blob/{commit}/docs/release-distributions.md)。更新前请备份存档。
{END}"""


def merge(body, section):
    if START in body or END in body:
        if body.count(START) != 1 or body.count(END) != 1 or body.index(START) > body.index(END):
            raise ValueError("Malformed download guide markers")
        return re.sub(re.escape(START) + ".*?" + re.escape(END), lambda _: section, body, flags=re.S)
    return section + "\n\n" + body


if __name__ == "__main__":
    if sys.argv[1] == "--web":
        body = Path(sys.argv[2]).read_text(encoding="utf-8")
        auto = Path(sys.argv[3]).read_text(encoding="utf-8")
        print(merge(body, auto[auto.index(START):auto.index(END) + len(END)]), end="")
    else:
        print(guide(*sys.argv[1:]))
