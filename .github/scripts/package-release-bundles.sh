#!/usr/bin/env bash
set -euo pipefail
HUB_ZIP="${1:?hub zip}"
CORE_ZIP="${2:?Core server zip}"
OFCM_DIR="${3:?ofcm release dir}"
DIST="${4:?distribution output dir}"
TAG="${5:?tag}"
CHANNEL="${6:?stable|preview}"
GAME="${7:-4.0.25034}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mkdir -p "${DIST}"
HUB_PATH="$(python3 "${ROOT}/tools/package_integrated.py" hub "${TAG}" "${GAME}" "${CHANNEL}" "${HUB_ZIP}" "${CORE_ZIP}" "${DIST}")"
MOD_PATH="$(python3 "${ROOT}/tools/package_integrated.py" hub-mod "${TAG}" "${GAME}" "${CHANNEL}" "${HUB_ZIP}" "${CORE_ZIP}" "${DIST}" "${OFCM_DIR}")"
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  echo "hub_path=${HUB_PATH}" >> "${GITHUB_OUTPUT}"
  echo "hub_mod_path=${MOD_PATH}" >> "${GITHUB_OUTPUT}"
  echo "hub_asset_name=$(basename "${HUB_PATH}")" >> "${GITHUB_OUTPUT}"
  echo "hub_mod_asset_name=$(basename "${MOD_PATH}")" >> "${GITHUB_OUTPUT}"
fi
