#!/usr/bin/env python3
"""Select the newest RF4HUB release and Windows asset for one packaging channel."""

import json
import re
import sys

ASSET_RE = re.compile(
    r"^RF4-Hub-(?:v\d+\.\d+\.\d+|preview-[0-9A-Za-zT-]+)-win-x64\.zip$"
)


def select(releases, channel):
    if isinstance(releases, dict):
        releases = [releases]
    eligible = []
    for release in releases:
        if release.get("draft"):
            continue
        tag = str(release.get("tag_name") or "")
        prerelease = bool(release.get("prerelease"))
        if channel == "stable":
            if prerelease or not re.fullmatch(r"v\d+\.\d+\.\d+", tag):
                continue
        elif channel == "preview":
            if not prerelease or not tag.startswith("preview-"):
                continue
        else:
            raise ValueError("channel must be stable or preview")
        assets = [a for a in release.get("assets", [])
                  if ASSET_RE.match(str(a.get("name") or ""))
                  and a["name"] == f"RF4-Hub-{tag}-win-x64.zip"]
        # New stable releases ship a separate bundle for pre-integration
        # updaters. Only the Desktop asset exposes the server tools directly.
        if channel == "stable" and re.fullmatch(r"v\d+\.\d+\.\d+", tag):
            desktop = [a for a in release.get("assets", [])
                       if a.get("name") == f"RF4-Hub-Desktop-{tag}-win-x64.zip"]
            if desktop:
                assets = desktop
        item = dict(release)
        item["asset"] = assets[0] if len(assets) == 1 else None
        eligible.append(item)
    eligible.sort(
        key=lambda r: (
            str(r.get("published_at") or r.get("created_at") or ""),
            int(r.get("id") or 0),
        ),
        reverse=True,
    )
    if not eligible:
        raise ValueError(f"no RF4HUB {channel} release with a Windows package")
    release = eligible[0]
    asset = release["asset"]
    if asset is None:
        raise ValueError(f"no RF4HUB {channel} release package for latest tag {release['tag_name']}")
    return {
        "channel": channel,
        "release_tag": release.get("tag_name"),
        "published_at": release.get("published_at"),
        "asset_name": asset.get("name"),
        "digest": asset.get("digest"),
        "asset_api_url": asset.get("url"),
        "browser_download_url": asset.get("browser_download_url"),
    }


def main(argv):
    if len(argv) != 3:
        print("usage: select_rf4hub_release.py <stable|preview> <releases.json>", file=sys.stderr)
        return 2
    channel, path = argv[1:3]
    with open(path, encoding="utf-8") as f:
        data = json.load(f)
    try:
        selected = select(data, channel)
    except ValueError as exc:
        print(str(exc), file=sys.stderr)
        return 1
    json.dump(selected, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
