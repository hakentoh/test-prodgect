import unittest
from pathlib import Path

from check_release_notes import valid_notes


class ReleaseNotesTest(unittest.TestCase):
    def test_manual_notes(self):
        line = "支持客户端版本：4.0.25034"
        self.assertTrue(valid_notes("Title\r\n" + line + "\r\nDescription"))
        for body in (None, "", "4.0.25034", line + "5", "支持客户端版本：4.0.12345",
                     "客户端版本 4.0.12345\n" + line):
            with self.subTest(body=body):
                self.assertFalse(valid_notes(body))

    def test_generated_notes(self):
        scripts = Path(__file__).resolve().parents[1] / ".github/scripts"
        for channel in ("release", "preview"):
            script = (scripts / f"build-{channel}.sh").read_text(encoding="utf-8")
            notes = script.split('cat > "${RELEASE_NOTES}" <<EOF\n')[1].split("\nEOF")[0]
            self.assertTrue(valid_notes(notes), channel)
