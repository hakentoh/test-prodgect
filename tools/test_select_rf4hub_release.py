import unittest

from select_rf4hub_release import select


def release(tag, prerelease, created, asset=None, draft=False):
    return {
        "id": created,
        "tag_name": tag,
        "draft": draft,
        "prerelease": prerelease,
        "published_at": f"2026-12-07T{created:06d}Z",
        "assets": [
            {
                "name": asset or f"RF4-Hub-{tag}-win-x64.zip",
                "url": f"https://api.example/assets/{created}",
                "browser_download_url": f"https://github.example/assets/{created}",
            }
        ],
    }


class SelectRF4HubReleaseTest(unittest.TestCase):
    def test_accepts_rf4_hub_desktop_bundle_with_embedded_compatibility(self):
        got = select(
            [release("v0.4.4", False, 500, asset="RF4-Hub-v0.4.4-win-x64.zip")],
            "stable",
        )
        self.assertEqual(got["asset_name"], "RF4-Hub-v0.4.4-win-x64.zip")

    def test_stable_prefers_desktop_to_legacy_update(self):
        entry = release("v0.5.0", False, 501)
        desktop = {"name": "RF4-Hub-Desktop-v0.5.0-win-x64.zip", "digest": "sha256:" + "a" * 64}
        entry["assets"].append(desktop)
        self.assertEqual(select(entry, "stable")["asset_name"], desktop["name"])
        entry["assets"].append(desktop)
        with self.assertRaises(ValueError):
            select(entry, "stable")

    def test_preview_prefers_matching_desktop_over_kit_and_component(self):
        tag = "preview-abcdef012345"
        item = release(tag, True, 500, asset="RF4Hub-Compatibility-test-windows-amd64.zip")
        name = f"RF4-Hub-{tag}-win-x64.zip"
        item["assets"].extend([{"name": name}, {"name": f"RF4-Hub-Theme-Kit-{tag}.zip"}])
        self.assertEqual(select([item], "preview")["asset_name"], name)

    def test_rejects_desktop_from_another_release(self):
        with self.assertRaises(ValueError):
            select([release("v1.0.0", False, 500, asset="RF4-Hub-v0.4.4-win-x64.zip")], "stable")

    def test_release_never_falls_back_to_standalone_or_duplicate_assets(self):
        for tag, preview in (("v1.0.0", False), ("preview-abcdef012345", True)):
            channel = "preview" if preview else "stable"
            item = release(tag, preview, 500, "RF4Hub-Compatibility-preview-deadbeef-windows-amd64.zip")
            with self.assertRaises(ValueError):
                select([item], channel)
            item = release(tag, preview, 500)
            item["assets"] *= 2
            with self.assertRaises(ValueError):
                select([item], channel)

    def test_preview_selects_newest_preview(self):
        got = select(
            [
                release("preview-old", True, 100),
                release("preview-new", True, 300),
                release("v1.0.0", False, 400),
            ],
            "preview",
        )
        self.assertEqual(got["release_tag"], "preview-new")

    def test_stable_ignores_preview_and_draft(self):
        got = select(
            [
                release("preview-new", True, 300),
                release("v1.0.1", False, 200),
                release("v1.0.2", False, 400, draft=True),
            ],
            "stable",
        )
        self.assertEqual(got["release_tag"], "v1.0.1")

    def test_broken_latest_must_not_select_an_older_release(self):
        latest = release("preview-abcdef123456", True, 300)
        latest["assets"] = []
        with self.assertRaises(ValueError):
            select([latest, release("preview-abcdef123457", True, 200)], "preview")

    def test_requires_one_canonical_asset(self):
        broken = release("preview-new", True, 300)
        broken["assets"] = []
        with self.assertRaisesRegex(ValueError, "no RF4HUB preview release"):
            select([broken], "preview")


if __name__ == "__main__":
    unittest.main()
