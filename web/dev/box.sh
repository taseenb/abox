#!/usr/bin/env bash
# Real data with hot reload: an SSH tunnel to a box's web service, and Vite in front of it.
# ABOX_WEB_SSH holds the box's ssh arguments, a jump host included:
#   ABOX_WEB_SSH='-J user@jump -p 2223 tester@127.0.0.1' npm run dev:box
# `npm run login` prints a login link for the Vite origin.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
: "${ABOX_WEB_SSH:?set ABOX_WEB_SSH to the ssh arguments of the box, for example '-p 2223 user@host' (a ProxyJump works too)}"
[[ -d node_modules ]] || { echo "web/node_modules is missing: run (cd web && npm ci --ignore-scripts)" >&2; exit 1; }
read -r -a ssh_args <<<"$ABOX_WEB_SSH"

ssh -N -L 49381:127.0.0.1:49381 -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 "${ssh_args[@]}" &
tunnel=$!
trap 'kill "$tunnel" 2>/dev/null || true' EXIT INT TERM

for _ in $(seq 1 100); do
  curl -fsS --max-time 1 http://127.0.0.1:49381/healthz >/dev/null 2>&1 && break
  kill -0 "$tunnel" 2>/dev/null || { echo "the SSH tunnel stopped; is something already listening on 127.0.0.1:49381?" >&2; exit 1; }
  sleep 0.3
done
curl -fsS --max-time 1 http://127.0.0.1:49381/healthz >/dev/null 2>&1 || { echo "the box's web service does not answer through the tunnel (abox web status on the box)" >&2; exit 1; }

echo "tunnel up; Vite on http://localhost:5173. Get a login link with: npm run login"
./node_modules/.bin/vite
