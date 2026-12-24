"""Resolve one published OFCM build and the independent, reviewed game resource."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from package_core import host_contract

CLIENT = "OFCM-Client-win-x64.zip"
SERVER = "OFCM-Server-win-x64.zip"
OVERLAY = "OFCM-ServerOverlay.zip"
CONTRACT = "ofcm-compatibility.json"
REPO = "OpenFisherCommunity/OFCM"
TAGS = {"stable": r"v\d+\.\d+\.\d+", "preview": r"preview-[a-f0-9]{12}"}


def sha(path: Path) -> str:
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def interop_name(game):
    return f"ofcm-interop-win-x64-{game}.zip"


def asset(row, name):
    matches = [a for a in row["assets"] if a["name"].casefold() == name.casefold()]
    if len(matches) != 1 or matches[0]["name"] != name:
        raise ValueError(f"Expected one {name} in {row['tag_name']}")
    item = matches[0]
    limit = 65536 if name == CONTRACT else 256 << 20
    if (item["state"] != "uploaded" or type(item["id"]) is not int or item["id"] <= 0
            or type(item["size"]) is not int or not 0 < item["size"] <= limit
            or not re.fullmatch(r"sha256:[a-f0-9]{64}", item.get("digest") or "")):
        raise ValueError("Missing or invalid GitHub metadata for " + name)
    return {key: item[key] for key in ("id", "name", "state", "size", "digest")}


def select(rows, channel, game, fixed):
    # Select the latest code publication first. Never hide a broken release by
    # quietly falling back to an older build, another channel or /latest.
    candidates = [row for row in rows if row["draft"] is False
                  and row["prerelease"] is (channel == "preview")
                  and re.fullmatch(TAGS[channel], row["tag_name"]) and row.get("published_at")]
    if not candidates:
        raise ValueError(f"No published OFCM {channel} code release")
    row = max(candidates, key=lambda r: (r["published_at"], r["id"]))
    if (fixed["tag_name"] != "interop-" + game or fixed["draft"] is not False
            or fixed["prerelease"] is not False or len(fixed["assets"]) != 1):
        raise ValueError("Expected the fixed public interop release for " + game)
    source = asset(fixed, f"OFCM-Interop-{game}-win-x64.zip")
    names = (CLIENT, SERVER, OVERLAY, CONTRACT, interop_name(game))
    assets = [asset(row, name) for name in names]
    if len({a["id"] for a in assets}) != len(assets):
        raise ValueError("Duplicate OFCM asset id")
    if any(assets[-1][key] != source[key] for key in ("size", "digest")):
        raise ValueError("Release interop differs from the fixed game resource")
    release = {key: row[key] for key in ("tag_name", "target_commitish", "published_at", "prerelease", "draft")}
    return dict(release, assets=assets), dict(source, tag=fixed["tag_name"])


def verify_file(path: Path, item):
    if path.stat().st_size != item["size"] or "sha256:" + sha(path) != item["digest"]:
        raise ValueError("Release asset size or digest mismatch: " + item["name"])


def fetch(channel, out: Path, game, get):
    fixed = get("releases/tags/interop-" + game)
    rows = []
    for page in range(1, 51):
        batch = get(f"releases?per_page=100&page={page}")
        rows.extend(batch)
        if len(batch) < 100:
            break
    release, resource = select(rows, channel, game, fixed)
    out.mkdir(parents=True, exist_ok=True)
    for item in release["assets"]:
        if item["name"] == OVERLAY:
            continue  # Keep the release identity. Players use the precompiled server.
        remote = resource if item["name"] == interop_name(game) else item
        path = out / item["name"]
        get("releases/assets/" + str(remote["id"]), path)
        verify_file(path, item)
    contract = json.loads((out / CONTRACT).read_text(encoding="utf-8"))
    commit = contract["commit"]
    target = release["target_commitish"]
    if (not re.fullmatch("[0-9a-f]{40}", commit) or contract["gameVersion"] != game
            or (channel == "preview" and release["tag_name"] != "preview-" + commit[:12])
            or (re.fullmatch("[0-9a-f]{40}", target) and target != commit)):
        raise ValueError("OFCM compatibility identity does not match the selected release")
    # GitHub web releases may store a branch in target_commitish. The verified
    # compatibility asset records the actual immutable binary identity.
    release["target_commitish"] = commit
    data = {"channel": channel, "release": release, "resource": resource}
    (out / "ofcm-release.json").write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    return release["tag_name"]


def github(endpoint, output=None):
    # Construct the URL from a fixed repository and a numeric ID. curl drops
    # authorization on cross-origin redirects to the asset store.
    token = os.environ.get("OFCM_COMPATIBILITY_TOKEN") or os.environ.get("GH_TOKEN")
    auth = f'header = "Authorization: Bearer {token}"\n' if token else ""
    media = "application/octet-stream" if output else "application/vnd.github+json"
    args = ["curl", "-q", "--config", "-", "--fail", "--silent", "--show-error",
            "--location", "--retry", "3", "--proto", "=https", "--max-time", "300",
            "-H", "Accept: " + media, "https://api.github.com/repos/" + REPO + "/" + endpoint]
    if output:
        args.extend(["--output", str(output)])
    result = subprocess.run(args, input=auth.encode(), stdout=subprocess.PIPE, check=True)
    if not output:
        return json.loads(result.stdout)


if __name__ == "__main__":
    if len(sys.argv) != 3 or sys.argv[1] not in TAGS:
        raise SystemExit("usage: fetch_ofcm_release.py stable|preview output-directory")
    channel, out = sys.argv[1], Path(sys.argv[2]).resolve()
    tag = fetch(channel, out, host_contract()["gameVersion"], github)
    print(f"OFCM {channel}: {tag}")
    if os.environ.get("GITHUB_OUTPUT"):
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as stream:
            print(f"release_dir={out}\nrelease_tag={tag}", file=stream)
