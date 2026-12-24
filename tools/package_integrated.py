"""Produce player distributions from the same keyless Core and verified releases."""
from __future__ import annotations

import hashlib
import json
from pathlib import Path
import re
import stat
import sys
import tempfile
import zipfile

from fetch_ofcm_release import (CLIENT, CONTRACT, OVERLAY, SERVER, TAGS, asset,
                                interop_name, sha, verify_file)
from package_core import FILES, STATIC_FILES, host_contract

ROOT = "RF4-Hub/"
MARKER = "catalog/rf4ss-distribution.json"
HUB_TOOLS = {"RF4Hub.exe", "compatibility/bin/launcher.exe",
             "compatibility/bin/join.exe", "compatibility/bin/join-config-key.exe"}
BINARIES = {"LICENSE-OFCM", "LICENSE-RF4SS",
            *(f"bin/{cmd}.exe" for cmd in ("admin", "gateway", "gameserver", "seed"))}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def files(archive):
    names, result = set(), set()
    entries = archive.infolist()
    require(0 < len(entries) <= 5000 and sum(i.file_size for i in entries) <= 1 << 30,
            "Archive exceeds distribution limits")
    for entry in entries:
        name = entry.filename
        parts = name.rstrip("/").split("/")
        require(name == entry.orig_filename and not any(c in name for c in '\\:<>?"|*')
                and all(p and not p.endswith((".", " ")) and all(ord(c) >= 32 for c in p)
                        and not re.fullmatch(r"(?i)(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\..*)?", p)
                        for p in parts)
                and not stat.S_ISLNK(entry.external_attr >> 16)
                and not entry.external_attr & 0x400 and not entry.flag_bits & 1
                and name.rstrip("/").casefold() not in names, "Unsafe or duplicate archive entry: " + name)
        names.add(name.rstrip("/").casefold())
        if not entry.is_dir():
            result.add(name)
    return result


def read_json(archive, name, limit=65536):
    require(0 < archive.getinfo(name).file_size <= limit, "Invalid manifest size: " + name)
    return json.loads(archive.read(name))


def verify_inventory(archive, listing, inventory, manifest):
    require(listing == set(inventory) | {manifest}, "Unexpected contents: " + manifest)
    for name, digest in inventory.items():
        with archive.open(name) as stream:
            require(hashlib.file_digest(stream, "sha256").hexdigest() == digest,
                    "Incorrect file hash: " + name)


def core_info(server, tag, game, channel):
    with zipfile.ZipFile(server) as z:
        listing = files(z)
        manifest = read_json(z, "rf4ss-core.json")
        identity = read_json(z, "rf4ss-build.json")
        commit = identity["commit"]
        host = host_contract()
        require(manifest["schema"] == 1 and manifest["layout"] == "hub-core-v1"
                and manifest["platform"] == "windows-amd64"
                and sorted(manifest["requires"]) == ["hub-supervisor", "local-identity"]
                and set(manifest["files"]) == set(FILES), "Unexpected Core layout")
        verify_inventory(z, listing, manifest["files"], "rf4ss-core.json")
        require(re.fullmatch("[0-9a-f]{40}", commit)
                and re.fullmatch(TAGS["stable"] if channel == "stable" else
                                 r"preview-\d{8}T\d{6}Z-" + commit[:7], tag)
                and identity["schema"] == 1 and identity["component"] == "rf4ss"
                and identity["version"] == tag and identity["channel"] == channel
                and identity["game"] == game == host["gameVersion"]
                and identity["host_api"] == host["hostApi"]
                and identity["capabilities"] == host["capabilities"]
                and identity["resources"] == {n: manifest["files"][n] for n in STATIC_FILES}
                and read_json(z, "version.json")[channel]["version"] == tag
                and server.name == f"RF4SS-Core-{tag}-game-{game}-{commit}.zip",
                "Core build identity mismatch")
    return dict(tag=tag, name=server.name, bytes=server.stat().st_size, sha256=sha(server),
                commit=commit), identity


def hub_info(hub, channel, game):
    meta = json.loads(hub.with_name("rf4hub-release.json").read_bytes())
    tag, name = meta["release_tag"], meta["asset_name"]
    candidates = {f"RF4-Hub-{tag}-win-x64.zip"}
    if channel == "stable":
        candidates.add(f"RF4-Hub-Desktop-{tag}-win-x64.zip")
    require(meta["schema"] == 1 and meta["channel"] == channel and re.fullmatch(TAGS[channel], tag)
            and name in candidates and sha(hub) == meta["sha256"], "Hub release identity mismatch")
    return dict(tag=tag, name=name, bytes=hub.stat().st_size, sha256=meta["sha256"])


def copy_hub(z, target, game):
    listing = files(z)
    require({ROOT + name for name in HUB_TOOLS | {MARKER}} <= listing,
            "Hub does not support integrated distributions")
    marker = read_json(z, ROOT + MARKER)
    require(marker == {"schema": 1, "gameVersion": game, "flavors": ["hub", "hub-mod"]},
            "Unsupported Hub distribution contract")
    for name in sorted(listing):
        relative = name.removeprefix(ROOT)
        require(name.startswith(ROOT) and (relative in HUB_TOOLS or relative in {"LICENSE", "README.md"} or
                re.fullmatch(r"web/[a-z0-9/_-]+\.(?:svg|webp|js|html|css)|catalog/[a-z0-9/_.-]+\.json|"
                             r"catalog/themes/[a-z0-9-]+\.rf4theme|docs/[\w-]+\.md|notices/[\w.-]+\.(?:txt|md)|"
                             r"compatibility/(?:docs/[\w-]+\.md|README\.md|LICENSE|rf4hub-compatibility\.json|"
                             r"快速开始\.txt|发布说明\.md)", relative)),
                "Unexpected Hub file: " + name)
        target.writestr(name, z.read(name))


def accepts(expression, api):
    terms = expression.split(" ")
    if not 0 < len(terms) <= 8 or not re.fullmatch(r"[1-9]\d{0,5}", api):
        return False
    actual = int(api)
    for term in terms:
        match = re.fullmatch(r"(>=|<=|>|<|=)?([1-9]\d{0,5})", term)
        if not match:
            return False
        op, n = match[1] or "=", int(match[2])
        if not {"=": actual == n, ">": actual > n, "<": actual < n,
                ">=": actual >= n, "<=": actual <= n}[op]:
            return False
    return True


def player_package(path, game, target, manifest):
    with zipfile.ZipFile(path) as z:
        listing = files(z)
        data = read_json(z, manifest, 2 << 20)
        require(data["schema"] == 1 and data["target"] == target and data["gameVersion"] == game
                and data["platform"] == "win-x64" and data["component"] ==
                ("ofcm" if target == "Client" else "ofcm-interop"), "Invalid " + target + " identity")
        inventory = {x["path"]: x["sha256"] for x in data["files"]}
        require(len(inventory) == len(data["files"]) and all(
            z.getinfo(x["path"]).file_size == x["bytes"] for x in data["files"]),
            "Invalid file table: " + manifest)
        verify_inventory(z, listing, inventory, manifest)
        if target == "Interop":
            required = data["requiredInterop"]
            require("Assembly-CSharp.dll" in required and len(required) == len(set(required))
                    and all(re.fullmatch(r"[^/\\]+\.dll", n) for n in required)
                    and set(inventory) == {"LICENSE", *("BepInEx/interop/" + n for n in required)},
                    "Incomplete interop runtime")
        return data


def ofcm_info(folder, channel, game, core):
    meta = json.loads((folder / "ofcm-release.json").read_bytes())
    release, source = meta["release"], meta["resource"]
    commit = release["target_commitish"]
    require(meta["channel"] == channel and release["draft"] is False
            and release["prerelease"] is (channel == "preview")
            and re.fullmatch(TAGS[channel], release["tag_name"]) and re.fullmatch("[0-9a-f]{40}", commit)
            and (channel != "preview" or release["tag_name"] == "preview-" + commit[:12]),
            "OFCM release channel or commit mismatch")
    names = [CLIENT, SERVER, CONTRACT, interop_name(game)]
    selected = [asset(release, name) for name in names + [OVERLAY]]
    require(len({a["id"] for a in selected}) == len(selected) == len(release["assets"])
            and source["tag"] == "interop-" + game and source["name"] == f"OFCM-Interop-{game}-win-x64.zip"
            and all(source[k] == selected[3][k] for k in ("size", "digest")),
            "OFCM resource identity mismatch")
    for item in selected[:-1]:
        verify_file(folder / item["name"], item)
    data = json.loads((folder / CONTRACT).read_bytes())
    upstream, needs = data["upstream"], data["requires"]
    capabilities = data["capabilities"]
    require(data["schema"] == 1 and data["component"] == "ofcm" and data["platform"] == "win-x64"
            and data["commit"] == commit and re.fullmatch("[0-9a-f]{40}", upstream["commit"])
            and upstream["version"] == data["stock"] + "+" + upstream["commit"][:7]
            and upstream["component"] == "rf4ss" and upstream["schema"] == 1
            and game == data["gameVersion"] == upstream["gameVersion"] == needs["gameVersion"]
            and upstream["resources"] == core["resources"]
            and capabilities and len(capabilities) == len(set(capabilities))
            and set(capabilities) <= set(core["capabilities"]) & set(upstream["capabilities"])
            and all(accepts(needs["rf4ssHostApi"], api) for api in (core["host_api"], upstream["hostApi"])),
            "OFCM requires different game, Host API, capabilities or static resources")
    with zipfile.ZipFile(folder / SERVER) as z:
        require(set(data["files"]) == BINARIES and z.read(CONTRACT) == (folder / CONTRACT).read_bytes(),
                "OFCM server compatibility mismatch")
        verify_inventory(z, files(z), data["files"], CONTRACT)
    player = player_package(folder / CLIENT, game, "Client", "ofcm-package.json")
    interop = player_package(folder / interop_name(game), game, "Interop", "ofcm-interop.json")
    pair, runtime = player["compatibility"], player["framework"]
    require(data["apiVersion"] == player["apiVersion"] == pair["ofcmApi"]
            and pair["schema"] == 1 and pair["ofcmCommit"] == commit
            and pair["simulatorCommit"] == upstream["commit"] and pair["stock"] == data["stock"]
            and pair["rf4ssHostApi"] == needs["rf4ssHostApi"] and set(pair["capabilities"]) == set(capabilities)
            and all(runtime[k] == interop[k] for k in ("unityVersion", "bepInExVersion"))
            and set(runtime["requiredInterop"]) == set(interop["requiredInterop"]),
            "OFCM client, server and interop mismatch")
    return release, source, [folder / n for n in names]


def build(flavor, tag, game, channel, hub, server, out, ofcm_dir=None):
    require(flavor in ("hub", "hub-mod") and channel in TAGS, "Invalid flavor or channel")
    core, identity = core_info(server, tag, game, channel)
    manifest = dict(schema=1, component="rf4ss-distribution", channel=channel, flavor=flavor,
                    gameVersion=game, server=core, hub=hub_info(hub, channel, game))
    extras = []
    if flavor == "hub-mod":
        require(ofcm_dir is not None, "OFCM release directory is required")
        manifest["ofcm"], manifest["interopSource"], extras = ofcm_info(ofcm_dir, channel, game, identity)
    out.mkdir(parents=True, exist_ok=True)
    name = f"RF4SS-{'Hub-Mod' if extras else 'Hub'}-{tag}-win-x64.zip"
    target = out / name
    with tempfile.TemporaryDirectory(dir=out) as tmp:
        part = Path(tmp) / name
        with zipfile.ZipFile(part, "x", zipfile.ZIP_DEFLATED, compresslevel=6) as z:
            with zipfile.ZipFile(hub) as base:
                copy_hub(base, z, game)
            z.write(server, ROOT + "components/" + server.name, zipfile.ZIP_STORED)
            for path in extras:
                z.write(path, ROOT + "components/ofcm/" + path.name, zipfile.ZIP_STORED)
            z.writestr(ROOT + "rf4ss-distribution.json", json.dumps(manifest, indent=2) + "\n")
        part.replace(target)
    (out / (name + ".sha256")).write_text(f"{sha(target)}  {name}\n", encoding="ascii")
    return target


if __name__ == "__main__":
    if len(sys.argv) not in (8, 9):
        raise SystemExit("usage: package_integrated.py hub|hub-mod tag game channel hub.zip core.zip out [ofcm-dir]")
    print(build(*sys.argv[1:5], *map(Path, sys.argv[5:])))
