#!/usr/bin/env bash
# Extract an RF4HUB client package into an rf4ss release stage and make it trusted
# by the local server shipped in the same zip.
set -euo pipefail

RF4HUB_ZIP="${1:-}"
STAGE="${2:-}"
if [[ -z "${RF4HUB_ZIP}" || -z "${STAGE}" ]]; then
  echo "usage: $0 <RF4-Hub-tag-win-x64.zip> <server-stage>" >&2
  exit 2
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
exec python3 "${ROOT}/tools/stage_rf4hub_compatibility.py" "${RF4HUB_ZIP}" "${STAGE}"
