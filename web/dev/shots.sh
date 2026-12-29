#!/usr/bin/env bash
# Screenshots of every page but /look, which only the dev server serves: builds, serves dist/ on the
# fixture (as preview.sh does), logs in with the fixture's one-use link, and has headless Chrome take each page at 1440
# and 390 px, light and dark, into ../tmp/shots/<page>-<width>-<theme>.png (the repository's scratch folder). No new
# dependency: Chrome's own debugging protocol. PAGES=/,/health limits the pages, WIDTHS and THEMES the rest. Bounded:
# 3 minutes for the server, 10 for Chrome. LOOK=1 also shoots /look from Vite's development server on the same fixture
# (its proxy aimed at PORT through ABOX_WEB_API, so a VM's forward of 49381 is no matter), logged in with a second link;
# localhost:5173 must be free.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
web=$(pwd)
out=${SHOTS_DIR:-$web/../tmp/shots}
port=${PORT:-49391}
log=$(mktemp "${TMPDIR:-/tmp}/abox-shots-server.XXXXXX")
[[ -d node_modules && -d ../runner/node_modules ]] || { echo "run npm ci in web/ and runner/ first" >&2; exit 1; }
# a server left on the port (a stopped run's) would answer for the fixture: its login works, its operations do not
if curl -fsS --max-time 1 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1; then
  echo "127.0.0.1:$port already answers (a server left from an earlier run?): stop it, or set PORT" >&2
  exit 1
fi
npm run --silent build >&2
(cd ../runner && exec node --import tsx dev/fixture.ts --port "$port" --origin "http://127.0.0.1:$port" --static "$web/dist" --reseed) >"$log" 2>&1 &
server=$!
vite=
trap 'kill "$server" $vite 2>/dev/null || true; rm -f "$log"' EXIT INT TERM
grant=
for _ in $(seq 1 600); do
  grant=$(sed -n 's/.*#grant=\([A-Za-z0-9_-]*\).*/\1/p' "$log" | head -1)
  [[ -n "$grant" ]] && curl -fsS --max-time 1 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && break
  kill -0 "$server" 2>/dev/null || { echo "the fixture server stopped:" >&2; cat "$log" >&2; exit 1; }
  sleep 0.3
done
[[ -n "$grant" ]] || { echo "no login link from the fixture server" >&2; exit 1; }
mkdir -p "$out"
timeout 600 node dev/shots.mjs "http://127.0.0.1:$port" "$grant" "$out"
[[ "${LOOK:-0}" == 1 ]] || exit 0
if curl -fsS --max-time 1 http://localhost:5173/ >/dev/null 2>&1; then
  echo "localhost:5173 already answers (a Vite left from an earlier run?): stop it to shoot /look" >&2
  exit 1
fi
ABOX_WEB_API="http://127.0.0.1:$port" ./node_modules/.bin/vite --clearScreen false >>"$log" 2>&1 &
vite=$!
for _ in $(seq 1 100); do
  curl -fsS --max-time 1 http://localhost:5173/ >/dev/null 2>&1 && break
  kill -0 "$vite" 2>/dev/null || { echo "Vite stopped:" >&2; cat "$log" >&2; exit 1; }
  sleep 0.3
done
look=$(cd ../runner && node --import tsx dev/mint-grant.ts --origin http://localhost:5173 2>/dev/null | sed -n 's/.*#grant=\([A-Za-z0-9_-]*\).*/\1/p')
[[ -n "$look" ]] || { echo "no second login link for Vite's origin" >&2; exit 1; }
PAGES=/look ASK=0 timeout 300 node dev/shots.mjs http://localhost:5173 "$look" "$out"
