import unittest

from rf4records_fish_map import FISH_MAP


class FishMapTests(unittest.TestCase):
    def test_carp_keys(self):
        self.assertEqual(FISH_MAP["Common Carp"], "carp")
        self.assertEqual(FISH_MAP["Wild Carp"], "common_carp")

    def test_herring_keys(self):
        self.assertEqual(FISH_MAP["Pontic shad"], "cha_herring")
        self.assertEqual(FISH_MAP["Black-spined Herring"], "c_herring")
