"""校验后台前端用到的 i18n 键是否都存在于五种语言词表里。

用法：python tools/check_admin_i18n_keys.py [页面文件...]
不带参数时校验 pages/accounts.js。
"""
import io
import json
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
APP = os.path.join(ROOT, "internal", "admin", "web", "app")
LOCALES = os.path.join(APP, "locales")
LANGS = ["zh", "en", "ru", "ja", "fr", "pt"]

# t('key') / t("key")
KEY_RE = re.compile(r"""\bt\(\s*['"]([^'"]+)['"]""")


def load_lang(lang):
    path = os.path.join(LOCALES, lang + ".json")
    with io.open(path, encoding="utf-8") as fh:
        return json.load(fh)


def main(argv):
    targets = argv[1:] or [os.path.join(APP, "pages", "accounts.js")]
    dicts = {lang: load_lang(lang) for lang in LANGS}
    bad = 0
    for target in targets:
        with io.open(target, encoding="utf-8") as fh:
            src = fh.read()
        keys = sorted(set(KEY_RE.findall(src)))
        print("%s: %d keys" % (os.path.basename(target), len(keys)))
        for lang in LANGS:
            missing = [k for k in keys if k not in dicts[lang]]
            if missing:
                bad += 1
                print("  %s missing %d: %s" % (lang, len(missing), ", ".join(missing)))
        # 顺带检查各语言词条数必须一致，避免生成物与词表错位。
        sizes = {lang: len(dicts[lang]) for lang in LANGS}
        if len(set(sizes.values())) != 1:
            bad += 1
            print("  locale size mismatch: %s" % sizes)
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
