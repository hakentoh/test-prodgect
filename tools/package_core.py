"""Produce a keyless RF4SS package for Hub, before standalone assembly."""
import hashlib
import json
from pathlib import Path
import re
import sys
import zipfile

from stage_preview import PORTAL_CSS, STATIC_FILES

FILES = sorted({
    "LICENSE", "config.example.yaml", "version.json", "rf4ss-build.json",
    *(f"bin/{cmd}.exe" for cmd in ("admin", "gateway", "gameserver", "seed")),
    *(f"internal/portal/web/{css}" for css in PORTAL_CSS),
    *STATIC_FILES,
})


def host_contract():
    return json.loads((Path(__file__).resolve().parents[1] / "internal/buildinfo/host.json").read_text(encoding="utf-8"))


def metadata(stage, tag, commit, channel):
    host = host_contract()
    resources = {name: hashlib.sha256((stage / name).read_bytes()).hexdigest() for name in sorted(STATIC_FILES)}
    contract = dict(host, version=tag, commit=commit, channel=channel, resources=resources)
    # The v1 Core has an exact allowlist in earlier Hub releases. Embed these
    # fields in its existing authenticated identity instead of adding a ZIP entry.
    identity = dict(contract)
    identity["game"] = identity.pop("gameVersion")
    identity["host_api"] = identity.pop("hostApi")
    return {"rf4ss-build.json": identity, "rf4ss-compatibility.json": contract}


def stage_metadata(stage, tag, commit, channel):
    for name, value in metadata(stage, tag, commit, channel).items():
        (stage / name).write_text(json.dumps(value, indent=2) + "\n", encoding="utf-8")


def package(stage, tag, commit, channel):
    root = stage.resolve(strict=True)
    identity = json.loads((root / "rf4ss-build.json").read_text(encoding="utf-8"))
    compatibility = json.loads((root / "rf4ss-compatibility.json").read_text(encoding="utf-8"))
    game = identity["game"]
    if not (identity["schema"] == 1 and identity["component"] == "rf4ss"
            and identity["version"] == tag and identity["commit"] == commit
            and identity["channel"] == channel and re.fullmatch(r"4[.]\d+[.]\d{4,6}", game)
            and re.fullmatch(r"[0-9a-f]{40}", commit)
            and (channel == "stable" and re.fullmatch(r"v\d+[.]\d+[.]\d+", tag)
                 or channel == "preview" and re.fullmatch(r"preview-\d{8}T\d{6}Z-" + commit[:7], tag))
            and json.loads((root / "version.json").read_text(encoding="utf-8"))[channel]["version"] == tag):
        raise ValueError("Unexpected core build identity")
    expected = metadata(root, tag, commit, channel)
    if compatibility != expected["rf4ss-compatibility.json"] or identity != expected["rf4ss-build.json"]:
        raise ValueError("Unexpected RF4SS compatibility metadata")
    dest = root.parent / f"RF4SS-Core-{tag}-game-{game}-{commit}.zip"
    files = {}
    with zipfile.ZipFile(dest, "x", zipfile.ZIP_DEFLATED, compresslevel=6) as archive:
        for name in FILES:
            path = root / name
            if path.resolve(strict=True) != path or not path.is_file() or not path.stat().st_size:
                raise ValueError("Invalid core input: " + name)
            data = path.read_bytes()
            files[name] = hashlib.sha256(data).hexdigest()
            archive.writestr(name, data)
        manifest = dict(schema=1, platform="windows-amd64", layout="hub-core-v1",
                        requires=["local-identity", "hub-supervisor"], files=files)
        archive.writestr("rf4ss-core.json", json.dumps(manifest, indent=2) + "\n")
    return dest


if __name__ == "__main__":
    if sys.argv[1] == "--metadata":
        stage_metadata(Path(sys.argv[2]), *sys.argv[3:])
    else:
        print(package(Path(sys.argv[1]), *sys.argv[2:]))
