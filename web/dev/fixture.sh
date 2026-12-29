#!/usr/bin/env bash
# The real web server on a seeded state directory, with Vite hot reload in front. No box, no SSH, no spend. Flags go to
# the fixture server: `npm run dev:fixture -- --reseed --follow`
# (--follow appends a step to the running run every few seconds, for the 5-second polling to show). PORT (default 49381)
# moves the fixture server, and Vite's proxy with it (ABOX_WEB_API), when 49381 is taken, as by a VM's port forward.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
[[ -d node_modules ]] || { echo "web/node_modules is missing: run (cd web && npm ci --ignore-scripts)" >&2; exit 1; }
[[ -d ../runner/node_modules ]] || { echo "runner/node_modules is missing: run (cd runner && npm ci --ignore-scripts)" >&2; exit 1; }

# the server runs under `node --import tsx` itself (no wrapper process), so that stopping it is one signal
port=${PORT:-49381}
# another program there (a VM's port forward, a box's tunnel) would answer in the fixture's place, with a real box's data
if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
  echo "another program has port $port. Take another one: PORT=49395 npm run dev:fixture" >&2
  exit 1
fi
(cd ../runner && exec node --import tsx dev/fixture.ts --port "$port" "$@") &
server=$!
trap 'kill "$server" 2>/dev/null || true' EXIT INT TERM

for _ in $(seq 1 100); do
  curl -fsS --max-time 1 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && break
  kill -0 "$server" 2>/dev/null || { echo "the fixture server stopped; see its output above" >&2; exit 1; }
  sleep 0.3
done
curl -fsS --max-time 1 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 || { echo "the fixture server did not come up" >&2; exit 1; }

echo "fixture server up on 127.0.0.1:$port; Vite on http://localhost:5173 (log in with the link above)"
ABOX_WEB_API="http://127.0.0.1:$port" ./node_modules/.bin/vite
