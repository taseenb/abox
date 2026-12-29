#!/usr/bin/env bash
# Production-identical: builds, then serves dist/ through the real web server (static files, CSP, cache headers) on the
# fixture state. Vite serves the dev page, so a CSP or caching regression only shows here. Flags go to the fixture
# server.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
[[ -d node_modules ]] || { echo "web/node_modules is missing: run (cd web && npm ci --ignore-scripts)" >&2; exit 1; }
[[ -d ../runner/node_modules ]] || { echo "runner/node_modules is missing: run (cd runner && npm ci --ignore-scripts)" >&2; exit 1; }
npm run --silent build >&2
cd ../runner
exec node --import tsx dev/fixture.ts --origin http://127.0.0.1:49381 --static "$OLDPWD/dist" "$@"
