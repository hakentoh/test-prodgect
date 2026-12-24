#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
STAGE_SCRIPT="${ROOT}/.github/scripts/stage-windows-quickstart.sh"
TMP="$(mktemp -d)"
trap 'rm -rf "${TMP}"' EXIT

COMMIT_SHA=0123456789abcdef0123456789abcdef01234567

check_case() {
  local channel="$1"
  local stage="${TMP}/${channel}"

  mkdir -p "$stage/server_data"
  printf 'fixture' > "$stage/server_data/static.sqlite3"
  printf '{}' > "$stage/server_data/compat_parts.json"
  bash "${STAGE_SCRIPT}" "${stage}" test-version "${COMMIT_SHA}" "${channel}"

  local quickstart="${stage}/快速开始.txt"
  [[ -f "${quickstart}" ]]
  "${PYTHON:-python3}" - "${stage}/rf4ss-build.json" "$channel" <<'PY'
import json,sys
with open(sys.argv[1],encoding='utf8') as f: m=json.load(f)
assert (m['component'],m['channel'],m['version'],m['game'])==('rf4ss',sys.argv[2],'test-version','4.0.25034')
assert m['host_api']=='1'
assert 'request-hooks' in m['capabilities']
PY
  "${PYTHON:-python3}" - "${stage}/rf4ss-compatibility.json" "$channel" <<'PY'
import json,sys
with open(sys.argv[1],encoding='utf8') as f: m=json.load(f)
assert (m['component'],m['channel'],m['version'],m['gameVersion'],m['hostApi'])==('rf4ss',sys.argv[2],'test-version','4.0.25034','1')
assert 'shared-tunnel-rpc' in m['capabilities']
PY
  [[ ! -f "${stage}/启动服务器.cmd" ]]
  [[ ! -f "${stage}/加入服务器.cmd" ]]

  grep -Fq "rf4_server_simulator test-version 快速开始" "${quickstart}"
  grep -Fq "Commit: ${COMMIT_SHA}" "${quickstart}"
  grep -Fq "服主在后台给你建的玩家账号" "${quickstart}"
  # 默认账号口径必须说清「兼容账号仍可登录 + 上线前改掉」，
  # 否则服主会以为默认账号已失效而不去改 login_password。
  grep -Fq "login_password" "${quickstart}"
  grep -Fq "仍然可以登录" "${quickstart}"
  grep -Fq "上线前必须改掉" "${quickstart}"
  # 原启动器 #31 合入后，启动器冷启动迁移前会做整份 data 快照；
  # 只有库损坏报错才清理旁路并重试一次，仍失败则回滚。
  grep -Fq 'data\backups\data-' "${quickstart}"
  grep -Fq "备份失败会中止迁移" "${quickstart}"
  grep -Fq "自动重试一次" "${quickstart}"
  grep -Fq "仍失败会从快照回滚" "${quickstart}"
  grep -Fq "不要手工删" "${quickstart}"
  grep -Fq "不会无条件删 WAL" "${quickstart}"
  if grep -Fq "不会替你备份或回滚" "${quickstart}"; then
    echo "quickstart 仍声称启动器不备份/回滚，与 原启动器 #31 合入后的行为冲突: $(grep -n '不会替你备份或回滚' "${quickstart}")" >&2
    return 1
  fi
  # logs 不在发布包里，必须标注「不随包」。
  grep -Fq "不随包" "${quickstart}"
  grep -Fq "发布包必需，勿删" "${quickstart}"
  grep -Fq "不要分享 data" "${quickstart}"
  grep -Fq "导入 ZIP 不会读取" "${quickstart}"
  grep -Fq "迁移进度" "${quickstart}"
  grep -Fq "存档与备份 → 存档迁移" "${quickstart}"
  grep -Fq "仅限手工部署" "${quickstart}"
  grep -Fq "RF4Hub.exe" "${quickstart}"
  grep -Fq "http://127.0.0.1:9500/admin/" "${quickstart}"
  grep -Fq "rf4_x64.exe" "${quickstart}"
  grep -Fq "加入朋友" "$quickstart"
  grep -Fq "开房或只开服" "$quickstart"
  grep -Fq "一次性邀请" "$quickstart"
  grep -Fq "开启局域网服务" "$quickstart"
  grep -Fq "RF4 Hub" "${quickstart}"

  if [[ "${channel}" == "preview" ]]; then
    grep -Fq "这是 Preview 包" "${quickstart}"
  else
    ! grep -Fq "这是 Preview 包" "${quickstart}"
  fi
}

check_case stable
check_case preview
echo "stage-windows-quickstart: stable/preview ok"
