import base64
import hashlib
import json
import os
import tempfile
import unittest
import warnings
import zipfile
from pathlib import Path
from unittest import mock

import stage_rf4hub_compatibility

from stage_rf4hub_compatibility import (
    _ed25519_public_from_seed,
    _ensure_key_pure_python,
    _read_key_seed,
    stage,
)


# RFC 8032 §7.1 的 Ed25519 测试向量（secret key 只含 32 字节种子）。
RFC8032_VECTORS = (
    (
        "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60",
        "d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a",
    ),
    (
        "4ccd089b28ff96da9db6c346ec114e0f5b8a319f35aba624da8cf6ed4fb8a6fb",
        "3d4017c3e843895a92b70aa74d1b7ebc9c982ccf2ec4968cc0cd55f12af4660c",
    ),
    (
        "c5aa8df43f9f837bedb7442f31dcb7b166d38535076f094b85ce3a2e0b4458f7",
        "fc51cd8e6218a1a38da47ed00230f0580816ed13ba3303ac5deb911548908025",
    ),
)


def make_package(path, root="RF4-Hub/compatibility", separator="/", join_name="join.exe", schema=2, injection=False):
    prefix = f"{root}{separator}" if root else ""
    with zipfile.ZipFile(path, "w") as archive:
        for name, body in {
            "launcher.exe": b"launcher",
            join_name: b"join",
            "join-config-key.exe": b"join-key",
        }.items():
            archive.writestr(f"{prefix}bin{separator}{name}", body)
        manifest = {"schema": schema}
        if injection is not None:
            manifest["process_injection"] = injection
        archive.writestr(f"{prefix}rf4hub-compatibility.json", json.dumps(manifest))
        archive.writestr(f"{prefix}README.md", b"# RF4HUB\n")
        archive.writestr(f"{prefix}LICENSE", b"MIT\n")
        archive.writestr(f"{prefix}快速开始.txt", b"start\n")
        archive.writestr(f"{prefix}发布说明.md", b"notes\n")
        archive.writestr(f"{prefix}docs{separator}join-exe.md", b"# Join\n")


class StageRF4HubCompatibilityTest(unittest.TestCase):
    def test_desktop_package(self):
        with tempfile.TemporaryDirectory() as tmp:
            package = Path(tmp) / "hub.zip"
            target = Path(tmp) / "server"
            make_package(package, root="RF4-Hub/compatibility")
            with mock.patch.dict(os.environ, {"RF4HUB_SHA256": "a"*64}):
                with self.assertRaisesRegex(ValueError, "checksum"):
                    stage(package, target)
            stage(package, target)
            self.assertTrue((target / "bin/join.exe").is_file())
            self.assertFalse(list(target.glob("*.cmd")))
            self.assertFalse(list(target.glob("*快速开始*")))

    def test_rejects_non_boolean_or_missing_injection_flag(self):
        with tempfile.TemporaryDirectory() as tmp:
            package, target = Path(tmp) / "hub.zip", Path(tmp) / "out"
            for value in (True, None, 0, "false"):
                with self.subTest(value=value):
                    make_package(package, root="RF4-Hub/compatibility", injection=value)
                    with self.assertRaisesRegex(ValueError, "unsupported"):
                        stage(package, target)
                    self.assertFalse((target / "bin").exists())

    def test_exact_desktop_root_and_unambiguous_manifest(self):
        with tempfile.TemporaryDirectory() as tmp:
            package, target = Path(tmp) / "hub.zip", Path(tmp) / "out"
            for prefix in ("RF4-Hub/archive", "archive/compatibility", "RF4-Hub/./compatibility",
                           "RF4Hub-Compatibility-preview", ""):
                with self.subTest(root=prefix):
                    make_package(package, root=prefix)
                    with self.assertRaises(ValueError):
                        stage(package, target)
                    self.assertFalse((target / "bin").exists())
            make_package(package, root="RF4-Hub/compatibility")
            with warnings.catch_warnings(), zipfile.ZipFile(package, "a") as z:
                # Windows zipfile normalizes these separators while writing the fixture.
                warnings.filterwarnings("ignore", "Duplicate name:", UserWarning)
                z.writestr(r"RF4-Hub\compatibility\rf4hub-compatibility.json",
                           '{"schema":2,"process_injection":false}')
            with self.assertRaises(ValueError):
                stage(package, target)
            self.assertFalse((target / "bin").exists())

    def test_rejects_duplicate_component_before_copying(self):
        with tempfile.TemporaryDirectory() as tmp:
            package, target = Path(tmp) / "hub.zip", Path(tmp) / "out"
            make_package(package)
            with self.assertWarns(UserWarning), zipfile.ZipFile(package, "a") as z:
                z.writestr("RF4-Hub/compatibility/bin/join.exe", b"second")
            with self.assertRaisesRegex(ValueError, "duplicate"):
                stage(package, target)
            self.assertFalse((target / "bin").exists())

    def test_rejects_legacy_login_before_copying(self):
        with tempfile.TemporaryDirectory() as tmp:
            package = Path(tmp) / "old.zip"
            target = Path(tmp) / "server"
            for options in ({"join_name": "RF4 开源版启动器.exe"}, {"schema": 1}):
                with self.subTest(options=options):
                    make_package(package, root="RF4-Hub/compatibility", **options)
                    with self.assertRaises(ValueError):
                        stage(package, target)
                    self.assertFalse((target / "bin").exists())

    def test_stages_client_and_trust_material(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / "RF4Hub-Compatibility-preview-windows-amd64.zip"
            target = root / "server"
            make_package(package, root="RF4-Hub/compatibility")

            env = {
                "RF4HUB_RELEASE_TAG": "preview-test",
                "RF4HUB_ASSET_NAME": "RF4-Hub-preview-test-win-x64.zip",
            }
            with mock.patch.dict(os.environ, env, clear=False):
                stage(package, target)

            for name in ("launcher.exe", "join.exe", "join-config-key.exe"):
                self.assertTrue((target / "bin" / name).is_file())
            self.assertTrue((target / "bin" / "join.json").is_file())
            self.assertTrue((target / "certs" / "join-config.key").is_file())
            self.assertFalse((target / "加入服务器.cmd").exists())
            self.assertTrue((target / "docs" / "RF4Hub-Compatibility-join-exe.md").is_file())

            join = json.loads((target / "bin" / "join.json").read_text(encoding="utf-8"))
            self.assertEqual(join["config_url"], "https://127.0.0.1:443/.well-known/rf4-join.json")
            self.assertEqual(len(join["config_key"]), 44)
            self.assertEqual(join["account"], "player")

            manifest = json.loads((target / "rf4hub-compatibility.json").read_text(encoding="utf-8"))
            self.assertEqual(manifest["source_release_tag"], "preview-test")
            self.assertEqual(
                manifest["source_asset_sha256"],
                hashlib.sha256(package.read_bytes()).hexdigest(),
            )

    def test_reuses_existing_config_key(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / "RF4Hub-Compatibility-preview-windows-amd64.zip"
            target = root / "server"
            make_package(package)

            stage(package, target)
            key_before = (target / "certs" / "join-config.key").read_bytes()
            join_before = (target / "bin" / "join.json").read_bytes()
            stage(package, target)

            self.assertEqual((target / "certs" / "join-config.key").read_bytes(), key_before)
            self.assertEqual((target / "bin" / "join.json").read_bytes(), join_before)

    def test_accepts_compress_archive_backslash_paths(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / "RF4Hub-Compatibility-preview-windows-amd64.zip"
            target = root / "server"
            make_package(package, root="", separator="\\")

            stage(package, target, local=True)

            self.assertTrue((target / "bin" / "launcher.exe").is_file())
            self.assertTrue((target / "docs" / "RF4Hub-Compatibility-join-exe.md").is_file())

    def test_rejects_package_without_client_entrypoint(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / "broken.zip"
            with zipfile.ZipFile(package, "w") as archive:
                archive.writestr("RF4Hub-Compatibility-preview/bin/join.exe", b"join")

            with self.assertRaisesRegex(ValueError, "launcher.exe"):
                stage(package, root / "server")


class PurePythonEd25519Test(unittest.TestCase):
    """固定向量：Ubuntu CI 自带 openssl 只会走旧分支，这里必须直接测纯 Python 实现。"""

    def test_matches_rfc8032_public_key_vectors(self):
        for seed_hex, public_hex in RFC8032_VECTORS:
            with self.subTest(seed=seed_hex):
                derived = _ed25519_public_from_seed(bytes.fromhex(seed_hex))
                self.assertEqual(derived.hex(), public_hex)

    def test_generated_pkcs8_pem_round_trips(self):
        with tempfile.TemporaryDirectory() as tmp:
            key_path = Path(tmp) / "certs" / "join-config.key"
            seed = _ensure_key_pure_python(key_path)

            self.assertEqual(len(seed), 32)
            text = key_path.read_text(encoding="ascii")
            self.assertTrue(text.startswith("-----BEGIN PRIVATE KEY-----\n"))
            self.assertTrue(text.endswith("-----END PRIVATE KEY-----\n"))
            self.assertNotIn("\r", text)

            body = "".join(
                line for line in text.splitlines() if not line.startswith("-----")
            )
            # PKCS#8 固定前缀 16 字节 + 32 字节种子。
            self.assertEqual(len(base64.b64decode(body)), 48)
            self.assertEqual(_read_key_seed(key_path), seed)

    def test_rejects_unexpected_key_format(self):
        with tempfile.TemporaryDirectory() as tmp:
            key_path = Path(tmp) / "join-config.key"
            key_path.write_text(
                "-----BEGIN PRIVATE KEY-----\n"
                + base64.b64encode(b"\x30\x2e" + bytes(46)).decode("ascii")
                + "\n-----END PRIVATE KEY-----\n",
                encoding="ascii",
            )
            with self.assertRaisesRegex(ValueError, "PKCS#8"):
                _read_key_seed(key_path)


class KeyDerivationBranchTest(unittest.TestCase):
    """无 openssl 时必须走纯 Python；有 openssl 时保持原路径不变。"""

    def test_uses_pure_python_when_openssl_missing(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / "RF4Hub-Compatibility-preview-windows-amd64.zip"
            target = root / "server"
            make_package(package)

            with mock.patch(
                "stage_rf4hub_compatibility._openssl_available", return_value=False
            ), mock.patch(
                "stage_rf4hub_compatibility._derive_public_key"
            ) as openssl_derive:
                stage(package, target)

            openssl_derive.assert_not_called()
            key_path = target / "certs" / "join-config.key"
            seed = _read_key_seed(key_path)
            join = json.loads((target / "bin" / "join.json").read_text(encoding="utf-8"))
            self.assertEqual(
                join["config_key"],
                base64.b64encode(_ed25519_public_from_seed(seed)).decode("ascii"),
            )
            # 客户端文件照常嵌入，无 openssl 不影响布局。
            for name in ("launcher.exe", "join.exe", "join-config-key.exe"):
                self.assertTrue((target / "bin" / name).is_file())

    def test_pure_python_path_is_stable_across_reruns(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / "RF4Hub-Compatibility-preview-windows-amd64.zip"
            target = root / "server"
            make_package(package)

            with mock.patch("stage_rf4hub_compatibility._openssl_available", return_value=False):
                stage(package, target)
                key_before = (target / "certs" / "join-config.key").read_bytes()
                join_before = (target / "bin" / "join.json").read_bytes()
                stage(package, target)

            self.assertEqual((target / "certs" / "join-config.key").read_bytes(), key_before)
            self.assertEqual((target / "bin" / "join.json").read_bytes(), join_before)

    def test_prefers_openssl_when_available(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / "RF4Hub-Compatibility-preview-windows-amd64.zip"
            target = root / "server"
            make_package(package)

            # 有 openssl 时不得改动原有路径：私钥仍由 openssl 生成、公钥仍由 openssl 派生。
            with mock.patch(
                "stage_rf4hub_compatibility._openssl_available", return_value=True
            ), mock.patch(
                "stage_rf4hub_compatibility._ensure_key"
            ) as ensure_key, mock.patch(
                "stage_rf4hub_compatibility._derive_public_key",
                return_value="openssl-public-key",
            ) as openssl_derive:
                stage(package, target)

            self.assertIs(ensure_key.call_args.args[1], True)
            openssl_derive.assert_called_once()
            join = json.loads((target / "bin" / "join.json").read_text(encoding="utf-8"))
            self.assertEqual(join["config_key"], "openssl-public-key")


if __name__ == "__main__":
    unittest.main()
