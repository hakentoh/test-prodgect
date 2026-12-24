import unittest
from fetch_ofcm_release import select

def row(tag, preview, ident):
    return {'id': ident, 'tag_name': tag, 'target_commitish': 'a'*40,
            'published_at': f'2026-12-20T00:00:0{ident}Z', 'draft': False,
            'prerelease': preview, 'assets': []}

class FetchReleaseTests(unittest.TestCase):
    def test_channel_selects_only_matching_latest_code_release(self):
        with self.assertRaises(ValueError):
            select([row('interop-4.0.25034', False, 1)], 'preview', '4.0.25034',
                   {'tag_name':'interop-4.0.25034','draft':False,'prerelease':False,'assets':[]})
    def test_does_not_use_interop_as_latest_code(self):
        with self.assertRaises(ValueError):
            select([row('interop-4.0.25034', False, 1)], 'stable', '4.0.25034',
                   {'tag_name':'interop-4.0.25034','draft':False,'prerelease':False,'assets':[]})
