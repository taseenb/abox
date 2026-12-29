#!/usr/bin/env bash
# atlas-gallery.sh [PORT]: serves the gallery of brand/atlas, every view, part and state, for a look at them while they
# change. Development only; the server is the website's Vite. Stop it with Ctrl-C.
set -euo pipefail
REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
[[ -x "$REPO/website/node_modules/.bin/vite" ]] || (cd "$REPO/website" && npm ci --silent --no-audit --no-fund)
cd "$REPO/website"
echo "http://127.0.0.1:${1:-4343}/atlas/gallery/index.html"
exec ./node_modules/.bin/vite "$REPO/brand" --config "$REPO/brand/atlas/gallery/vite.config.mjs" --port "${1:-4343}" --open false
