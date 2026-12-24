#!/usr/bin/env bash
set -euo pipefail

STAGE="${1:?missing core stage}"
[[ -f "$STAGE/rf4ss-build.json" && -f "${RF4HUB_PACKAGE:?missing Hub package}" ]]
DIST="$(dirname "$STAGE")"
PACKAGE_NAME="$(basename "$STAGE")"
ASSET_NAME="$PACKAGE_NAME.zip"
ASSET_PATH="$DIST/$ASSET_NAME"
mkdir -p "$STAGE/certs"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -sha256 -nodes \
  -keyout "${STAGE}/certs/server.key" -out "${STAGE}/certs/server.crt" \
  -days 3650 -subj "/CN=api.rf4game.ru" \
  -addext "subjectAltName=DNS:api.rf4game.ru,DNS:localhost,IP:127.0.0.1" >/dev/null 2>&1
chmod 600 "${STAGE}/certs/server.key"

sed \
  -e 's/replace-with-shared-random-secret/local-development-tunnel-psk/g' \
  -e 's/replace-with-long-random-secret/local-development-jwt-secret/g' \
  -e 's/replace-with-strong-password/admin123/g' \
  config.example.yaml > "${STAGE}/config.yaml"

bash .github/scripts/stage-rf4hub-compatibility.sh "${RF4HUB_PACKAGE}" "${STAGE}"

if find "${STAGE}" -type f \( -name 'rf4server.db' -o -name '*.db-wal' -o -name '*.db-shm' \) | grep -q .; then
  echo "refusing to package runtime save files" >&2
  exit 1
fi

(cd "${DIST}" && python3 -m zipfile -c "${ASSET_NAME}" "${PACKAGE_NAME}")
ASSET_SHA256="$(sha256sum "${ASSET_PATH}" | awk '{print $1}')"

echo "PACKAGE=$ASSET_PATH"
echo "SHA256=$ASSET_SHA256"
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  echo "asset_sha256=$ASSET_SHA256" >> "$GITHUB_OUTPUT"
fi
