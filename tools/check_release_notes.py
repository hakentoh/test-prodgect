"""Check the client version Hub will read before uploading a manual release."""

import json
import re
import sys


def valid_notes(body):
    if not isinstance(body, str):
        return False
    versions = re.findall(r"客户端版本[^\d\r\n]{0,15}(4\.\d+\.\d{4,6})", body)
    return ("支持客户端版本：4.0.25034" in body.splitlines()
            and set(versions) == {"4.0.25034"})


if __name__ == "__main__":
    with open(sys.argv[1], encoding="utf-8") as event:
        notes = json.load(event)["release"].get("body")
    if not valid_notes(notes):
        raise SystemExit("Release 正文须单独写明「支持客户端版本：4.0.25034」，且不能有冲突版本")
