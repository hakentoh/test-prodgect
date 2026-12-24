import hashlib
import json
from pathlib import Path
import tempfile
import unittest
import zipfile

from package_core import FILES, package, stage_metadata


class CoreTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.stage = Path(temp.name) / "stage"
        for name in FILES + ["config.yaml", "certs/server.key", "bin/join.exe",
                            "bin/launcher.exe", "data/rf4server.db", "bin/join.json"]:
            path = self.stage / name
            path.parent.mkdir(exist_ok=True, parents=True)
            path.write_bytes(b"fixture")
        self.commit = "a" * 40

    def prepare(self, channel, tag):
        (self.stage / "version.json").write_text(json.dumps({channel: {"version": tag}}))
        stage_metadata(self.stage, tag, self.commit, channel)

    def test_refuse_mismatched_metadata(self):
        for name, key, value in [
                ("rf4ss-compatibility.json", "commit", "b"*40),
                ("rf4ss-compatibility.json", "capabilities", []),
                ("rf4ss-build.json", "host_api", "2"),
                ("rf4ss-build.json", "resources", {})]:
            self.prepare("stable", "v1.2.3")
            path = self.stage / name
            data = json.loads(path.read_text())
            data[key] = value
            path.write_text(json.dumps(data))
            with self.assertRaisesRegex(ValueError, "compatibility"):
                package(self.stage, "v1.2.3", self.commit, "stable")

    def test_only_keyless_inputs_and_exact_hashes(self):
        for channel, tag in [("stable", "v1.2.3"), ("preview", "preview-20261219T123456Z-aaaaaaa")]:
            self.prepare(channel, tag)
            archive = package(self.stage, tag, self.commit, channel)
            with zipfile.ZipFile(archive) as z:
                self.assertEqual(len(z.namelist()), 15)
                build = json.loads(z.read("rf4ss-build.json"))
                self.assertEqual(build["host_api"], "1")
                self.assertIn("request-hooks", build["capabilities"])
                self.assertEqual(build["resources"]["server_data/static.sqlite3"],
                                 hashlib.sha256(z.read("server_data/static.sqlite3")).hexdigest())
                self.assertEqual(sorted(z.namelist()), sorted(FILES + ["rf4ss-core.json"]))
                hashes = json.loads(z.read("rf4ss-core.json"))["files"]
                self.assertEqual(hashes, {name: hashlib.sha256(z.read(name)).hexdigest() for name in FILES})
                self.assertFalse(any(name.startswith(("certs/", "data/", "bin/join", "bin/launcher"))
                                     or name == "config.yaml" for name in z.namelist()))

    def test_identity_and_missing_inputs(self):
        self.prepare("stable", "v1.2.3")
        for args in [("v1.2.4", self.commit, "stable"), ("v1.2.3", "b"*40, "stable"),
                     ("v1.2.3", self.commit, "preview")]:
            with self.assertRaises(ValueError):
                package(self.stage, *args)
        (self.stage / "bin/seed.exe").unlink()
        with self.assertRaises(FileNotFoundError):
            package(self.stage, "v1.2.3", self.commit, "stable")
