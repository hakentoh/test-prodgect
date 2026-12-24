#!/usr/bin/env python3
"""Embed an RF4HUB client package into an rf4ss release stage."""

from pathlib import Path, PurePosixPath
import base64
import hashlib
import json
import os
import shutil
import subprocess
import sys
import zipfile


JOIN_EXE = "join.exe"
RF4HUB_FILES = ("launcher.exe", JOIN_EXE, "join-config-key.exe")
OPTIONAL_DOCS = {"LICENSE": "LICENSE-RF4HUB"}


def _copy_member(zf, member, destination):
    destination.parent.mkdir(parents=True, exist_ok=True)
    with zf.open(member) as source, destination.open("wb") as target:
        shutil.copyfileobj(source, target)


def _derive_public_key(key_path):
    result = subprocess.run(
        ["openssl", "pkey", "-in", str(key_path), "-pubout", "-outform", "DER"],
        check=True,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    if len(result.stdout) < 32:
        raise ValueError("OpenSSL returned an invalid Ed25519 public key")
    return base64.b64encode(result.stdout[-32:]).decode("ascii")


# ---- 无 OpenSSL 时的纯 Python 实现 ----
#
# 为什么需要：上面两个函数硬依赖 openssl 命令行，而 Windows 默认不带它
# （本地常见环境 `openssl` 不在 PATH，嵌入 RF4HUB 这一步会直接失败）。
# 组装发布包不该要求先装 OpenSSL。
#
# 格式口径与 OpenSSL 保持一致，否则 RF4HUB 侧读不懂：
#   私钥 = PKCS#8（DER，未加密），算法 OID 1.3.101.112（Ed25519）
#   公钥 = SubjectPublicKeyInfo（DER），同一 OID + 32 字节原始公钥
# 两边都是固定前缀 + 32 字节种子/公钥，可以精确构造，不需要通用 ASN.1 编码器。

# Ed25519 在 PKCS#8 里的固定 DER 前缀（算法标识 + OCTET STRING 头）
_PKCS8_ED25519_PREFIX = bytes.fromhex("302e020100300506032b657004220420")
# Ed25519 在 SPKI 里的固定 DER 前缀
_SPKI_ED25519_PREFIX = bytes.fromhex("302a300506032b6570032100")


def _ed25519_public_from_seed(seed):
    """用纯 Python 由 32 字节种子算出 Ed25519 公钥（RFC 8032）。"""
    p = 2**255 - 19
    d = -121665 * pow(121666, p - 2, p) % p
    q = 2**252 + 27742317777372353535851937790883648493

    def x_recover(y):
        xx = (y * y - 1) * pow(d * y * y + 1, p - 2, p)
        x = pow(xx, (p + 3) // 8, p)
        if (x * x - xx) % p != 0:
            x = (x * pow(2, (p - 1) // 4, p)) % p
        if x % 2 != 0:
            x = p - x
        return x

    def add(P, Q):
        x1, y1, z1, t1 = P
        x2, y2, z2, t2 = Q
        a = (y1 - x1) * (y2 - x2) % p
        b = (y1 + x1) * (y2 + x2) % p
        c = t1 * 2 * d * t2 % p
        dd = z1 * 2 * z2 % p
        e, f, g, h = b - a, dd - c, dd + c, b + a
        return (e * f % p, g * h % p, f * g % p, e * h % p)

    def mul(s, P):
        Q = (0, 1, 1, 0)
        while s > 0:
            if s & 1:
                Q = add(Q, P)
            P = add(P, P)
            s >>= 1
        return Q

    def compress(P):
        x, y, z, _ = P
        zinv = pow(z, p - 2, p)
        x = x * zinv % p
        y = y * zinv % p
        return (y | ((x & 1) << 255)).to_bytes(32, "little")

    h = hashlib.sha512(seed).digest()
    a = int.from_bytes(h[:32], "little")
    a &= (1 << 254) - 8
    a |= 1 << 254
    # 基点：y = 4/5，x 取偶分支
    By = 4 * pow(5, p - 2, p) % p
    Bx = x_recover(By)
    B = (Bx, By, 1, Bx * By % p)
    return compress(mul(a, B))


def _ensure_key_pure_python(path):
    seed = os.urandom(32)
    der = _PKCS8_ED25519_PREFIX + seed
    path.parent.mkdir(parents=True, exist_ok=True)
    # OpenSSL 写的是 PEM（-----BEGIN PRIVATE KEY-----），这里保持同格式，
    # 这样两种来源生成的密钥文件可以互换，也不会让 .gitignore/文档口径失配。
    b64 = base64.encodebytes(der).decode("ascii").replace("\n", "")
    body = "\n".join(b64[i:i + 64] for i in range(0, len(b64), 64))
    path.write_text("-----BEGIN PRIVATE KEY-----\n" + body + "\n-----END PRIVATE KEY-----\n",
                    encoding="ascii")
    try:
        path.chmod(0o600)
    except OSError:
        pass  # Windows 上 chmod 语义有限，失败不影响可用性
    return seed


def _read_key_seed(key_path):
    """从 PKCS#8 PEM 里取出 32 字节种子。"""
    text = key_path.read_text(encoding="ascii")
    body = "".join(line.strip() for line in text.splitlines() if not line.startswith("-----"))
    der = base64.b64decode(body)
    if not der.startswith(_PKCS8_ED25519_PREFIX):
        raise ValueError("私钥不是未加密的 Ed25519 PKCS#8")
    seed = der[len(_PKCS8_ED25519_PREFIX):]
    if len(seed) != 32:
        raise ValueError("Ed25519 私钥长度异常")
    return seed


def _openssl_available():
    try:
        subprocess.run(["openssl", "version"], check=True,
                       stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    except (OSError, subprocess.CalledProcessError):
        return False
    return True


def _ensure_key(path, use_openssl):
    if path.is_file():
        return
    if use_openssl:
        path.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            ["openssl", "genpkey", "-algorithm", "ED25519", "-out", str(path)],
            check=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        path.chmod(0o600)
        return
    _ensure_key_pure_python(path)


def _derive_public_key_fallback(key_path):
    """纯 Python 由私钥推公钥，替代 openssl pkey -pubout。"""
    seed = _read_key_seed(key_path)
    return base64.b64encode(_ed25519_public_from_seed(seed)).decode("ascii")


def _sha256(path):
    digest = hashlib.sha256()
    with path.open("rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _write_json(path, value):
    with path.open("w", encoding="utf-8", newline="\n") as target:
        json.dump(value, target, ensure_ascii=False, indent=2)
        target.write("\n")


def stage(package, target, *, local=False):
    package = Path(package).resolve()
    target = Path(target).resolve()
    if not package.is_file():
        raise ValueError(f"RF4HUB package not found: {package}")

    sha = _sha256(package)
    if os.environ.get("RF4HUB_SHA256") and os.environ["RF4HUB_SHA256"].lower() != sha:
        raise ValueError("RF4 Hub package checksum mismatch")
    with zipfile.ZipFile(package) as zf:
        bad = zf.testzip()
        if bad:
            raise ValueError(f"RF4HUB package contains a corrupt entry: {bad}")

        package_members = {}
        for member in zf.namelist():
            normalized = member.replace("\\", "/")
            if normalized.endswith("/"):
                continue
            if normalized in package_members:
                raise ValueError(f"duplicate RF4 Hub entry: {normalized}")
            package_members[normalized] = member

        package_root = PurePosixPath("RF4-Hub/compatibility")
        if local and "rf4hub-compatibility.json" in package_members:
            package_root = PurePosixPath()
        members = {}
        for name in RF4HUB_FILES:
            expected = str(package_root / "bin" / name)
            if expected not in package_members:
                raise ValueError(f"missing RF4 Hub component: {expected}")
            members[name] = package_members[expected]

        # This schema distinguishes Hub builds from legacy launcher archives.
        # The package digest and trusted release source are checked separately.
        manifest_path = str(package_root / "rf4hub-compatibility.json")
        manifest_entry = package_members.get(manifest_path)
        if not manifest_entry or zf.getinfo(manifest_entry).file_size > 65536:
            raise ValueError("missing or oversized RF4 Hub compatibility manifest")
        manifest = json.loads(zf.read(manifest_entry).decode("utf-8-sig"))
        if (not isinstance(manifest, dict) or manifest.get("schema") != 2
                or manifest.get("process_injection") is not False):
            raise ValueError("unsupported RF4 Hub login component version")

        bin_dir = target / "bin"
        cert_dir = target / "certs"
        docs_dir = target / "docs"
        bin_dir.mkdir(parents=True, exist_ok=True)
        cert_dir.mkdir(parents=True, exist_ok=True)
        docs_dir.mkdir(parents=True, exist_ok=True)

        for name, member in members.items():
            _copy_member(zf, member, bin_dir / name)

        for source_name, target_name in OPTIONAL_DOCS.items():
            normalized = str(package_root / source_name)
            if normalized in package_members:
                member = package_members[normalized]
                _copy_member(zf, member, target / target_name)
        join_doc = str(package_root / "docs" / "join-exe.md")
        if join_doc in package_members:
            member = package_members[join_doc]
            _copy_member(zf, member, docs_dir / "RF4Hub-Compatibility-join-exe.md")

    key_path = cert_dir / "join-config.key"
    # 有 openssl 就用它（与历史产物完全一致）；没有就走纯 Python 实现。
    # 两者生成的私钥都是未加密 PKCS#8 PEM，可互换。
    use_openssl = _openssl_available()
    _ensure_key(key_path, use_openssl)
    if use_openssl:
        public_key = _derive_public_key(key_path)
    else:
        public_key = _derive_public_key_fallback(key_path)
    _write_json(
        bin_dir / "join.json",
        {
            "config_url": "https://127.0.0.1:443/.well-known/rf4-join.json",
            "config_key": public_key,
            "cert": "server.crt",
            "region": "CN",
            "account": "player",
        },
    )
    _write_json(
        target / "rf4hub-compatibility.json",
        {
            "schema": 1,
            "source_release_tag": os.environ.get("RF4HUB_RELEASE_TAG", ""),
            "source_asset_name": os.environ.get("RF4HUB_ASSET_NAME", package.name),
            "source_asset_sha256": sha,
            "entrypoints": [f"bin/{name}" for name in RF4HUB_FILES],
        },
    )


def main(argv):
    local = argv[1:2] == ["--local"]
    if local:
        argv = argv[1:]
    if len(argv) != 3:
        print("usage: stage_rf4hub_compatibility.py [--local] <RF4-Hub.zip> <server-stage>", file=sys.stderr)
        return 2
    try:
        stage(argv[1], argv[2], local=local)
    except (OSError, subprocess.CalledProcessError, ValueError, zipfile.BadZipFile) as exc:
        print(str(exc), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
