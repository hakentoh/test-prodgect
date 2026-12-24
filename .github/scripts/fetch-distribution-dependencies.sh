#!/usr/bin/env bash
set -euo pipefail
channel="$1"
case "$channel" in preview|stable) ;; *) exit 2 ;; esac
dir="$(mktemp -d "$RUNNER_TEMP/rf4-dependencies.XXXXXX")"
# Private output files avoid interleaving writes from the two fetchers.
GITHUB_OUTPUT="$dir/hub.out" bash .github/scripts/fetch-rf4hub-release.sh "$channel" "$RUNNER_TEMP/rf4hub-$channel.zip" > "$dir/hub.log" 2>&1 &
hub=$!
GITHUB_OUTPUT="$dir/ofcm.out" python3 tools/fetch_ofcm_release.py "$channel" "$RUNNER_TEMP/ofcm-$channel" > "$dir/ofcm.log" 2>&1 &
ofcm=$!
rc=0
wait "$hub" || rc=1
wait "$ofcm" || rc=1
cat "$dir/hub.log" "$dir/ofcm.log"
if (( rc )); then exit 1; fi
# Each fetcher emits its own release_tag. Expose only the two validated paths.
grep '^package_path=' "$dir/hub.out" >> "$GITHUB_OUTPUT"
grep '^release_dir=' "$dir/ofcm.out" >> "$GITHUB_OUTPUT"
