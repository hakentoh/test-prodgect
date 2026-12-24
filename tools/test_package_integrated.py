import hashlib
import json
import tempfile
import unittest
import zipfile
from pathlib import Path

from package_core import FILES, host_contract
from package_integrated import build

class IntegratedPackageTests(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix='rf4-integrated-test-'))
        self.tag = 'v1.0.0'
        self.commit = 'a' * 40
        self.server = self.tmp / f'RF4SS-Core-{self.tag}-game-4.0.25034-{self.commit}.zip'
        inventory = {}
        with zipfile.ZipFile(self.server, 'w') as z:
            for name in FILES:
                if name == 'server_data/static.sqlite3': data = (Path(__file__).resolve().parents[1] / name).read_bytes()
                elif name == 'server_data/compat_parts.json': data = (Path(__file__).resolve().parents[1] / name).read_bytes().replace(b'\\r\\n', b'\\n')
                else: data = b'fixture-' + name.encode()
                if name not in ('rf4ss-build.json', 'version.json'):
                    z.writestr(name, data)
                inventory[name] = hashlib.sha256(data).hexdigest()
            identity = dict(schema=1, component='rf4ss', capabilities=host_contract()['capabilities'],
                version=self.tag, commit=self.commit, channel='stable', game='4.0.25034',
                host_api='1', resources={n: inventory[n] for n in ('server_data/compat_parts.json','server_data/static.sqlite3')})
            build_bytes = json.dumps(identity).encode(); inventory['rf4ss-build.json'] = hashlib.sha256(build_bytes).hexdigest()
            z.writestr('rf4ss-build.json', build_bytes)
            version_bytes = json.dumps({'stable': {'version': self.tag}}).encode(); inventory['version.json'] = hashlib.sha256(version_bytes).hexdigest()
            z.writestr('version.json', version_bytes)
            z.writestr('rf4ss-core.json', json.dumps({'schema':1,'platform':'windows-amd64',
                'layout':'hub-core-v1','requires':['local-identity','hub-supervisor'],'files':inventory}))
        self.hub = self.tmp / 'hub.zip'
        with zipfile.ZipFile(self.hub, 'w') as z:
            for name in ('RF4Hub.exe','compatibility/bin/launcher.exe','compatibility/bin/join.exe','compatibility/bin/join-config-key.exe'):
                z.writestr('RF4-Hub/' + name, b'hub')
            z.writestr('RF4-Hub/catalog/rf4ss-distribution.json',
                json.dumps({'schema':1,'gameVersion':'4.0.25034','flavors':['hub','hub-mod']}))
        hub_sha = hashlib.sha256(self.hub.read_bytes()).hexdigest()
        (self.tmp / 'rf4hub-release.json').write_text(json.dumps({
            'schema':1,'channel':'stable','release_tag':'v0.4.4',
            'asset_name':'RF4-Hub-v0.4.4-win-x64.zip','sha256':hub_sha}), encoding='utf-8')

    def test_pure_package_contains_one_verified_core_and_no_mod_components(self):
        pure = build('hub', self.tag, '4.0.25034', 'stable', self.hub, self.server, self.tmp)
        with zipfile.ZipFile(pure) as z:
            names = set(z.namelist())
            self.assertIn('RF4-Hub/components/' + self.server.name, names)
            self.assertFalse(any('/ofcm/' in name for name in names))
            manifest = json.loads(z.read('RF4-Hub/rf4ss-distribution.json'))
            self.assertEqual(manifest['flavor'], 'hub')
            self.assertEqual(manifest['server']['commit'], self.commit)

    def test_mod_package_requires_a_complete_verified_ofcm_release(self):
        with self.assertRaises((ValueError, FileNotFoundError)):
            build('hub-mod', self.tag, '4.0.25034', 'stable', self.hub, self.server, self.tmp, self.tmp)
