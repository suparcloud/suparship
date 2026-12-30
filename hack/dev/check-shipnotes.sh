#!/usr/bin/env bash
# Read-only check through the browser-facing route, including a database read.
set -euo pipefail
base="${1:-http://shipnotes-frontend.staging.localhost}"
expected="${2:-}"
attempts="${SHIPNOTES_CHECK_ATTEMPTS:-1}"
case "$attempts" in ''|*[!0-9]*|0) echo "Expected a positive attempt count" >&2; exit 2;; esac

get() {
  curl --noproxy '*' --connect-timeout 2 --max-time 5 -fsS "${base%/}/$1"
}

check() {
  local frontend api
  get '' | grep -q 'id="root"' || return 1
  frontend="$(get version.txt)" || return 1
  api="$(get api/version | python3 -c 'import json,sys; print(json.load(sys.stdin)["version"])')" || return 1
  if [[ -z "$frontend" || "$frontend" != "$api" || ( -n "$expected" && "$expected" != "$api" ) ]]; then
    echo "Shipnotes versions: frontend=$frontend api=$api expected=${expected:-matching}" >&2
    return 1
  fi
  get api/notes | python3 -c 'import json,sys; sys.exit(not isinstance(json.load(sys.stdin), list))' || return 1
  echo "Shipnotes ready at $base (frontend and API $api, notes readable)"
}

for ((i=1; i<=attempts; i++)); do
  if check; then exit 0; fi
  if ((i < attempts)); then sleep 5; fi
done
echo "Shipnotes is not ready at $base. Check ingress, pods, and database connectivity." >&2
exit 1
