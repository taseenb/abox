# abox web UI (`web/`)

The interface of `abox web`: a static single-page app (React, Tailwind, TanStack Query) that talks to the web server's
`/api/*` on the same origin. **Nothing in this directory runs on a box**: the box serves the release's `dist/` as plain files
(`$ABOX_TREE/web`, placed by `abox install` and `abox upgrade`).

The UI is ours. It started from a template once and has no link to it (`THIRD_PARTY.md`). It reads the box through
`/api/*`. It asks for a change through `/api/ops/` and `/api/stream/`. The web server has no privilege: it passes each
operation to the root helper, which knows a fixed list of operations
([docs/operations.md](../docs/operations.md#changing-the-box-from-the-web-ui)).

## Setup (once)

```sh
cd web && npm ci            # .npmrc turns on ignore-scripts and exact versions; Node 26
cd ../runner && npm ci      # the fixture server runs from the runner's tree
```

## The three ways to run it

| | Command | Data | Use it for |
|---|---|---|---|
| 1. daily | `npm run dev:fixture` | seeded fixture, the **real** server | all UI work, hot reload, no box, no SSH, no spend |
| 2. real data | `ABOX_WEB_SSH='<ssh args>' npm run dev:box`, then `npm run login` | a box through an SSH tunnel | real masked trails with hot reload |
| 3. production-identical | `npm run preview:fixture` | fixture, `dist/` served by the real server | CSP, headers, caching: what Vite's dev page cannot show |

**Tier 1.** `dev/fixture.sh` seeds `web/.dev/` (60 days, 3 repositories, every outcome, every blocked class, the awkward cases),
starts `runner/dev/fixture.ts` (the real `webd.ts`, port 49381) and Vite (`http://localhost:5173`). It prints a login link; open it.
A link works once and for five minutes: `cd runner && npm run web:mint` prints another. Flags go to the fixture server:
`npm run dev:fixture -- --reseed --follow` re-seeds and appends a step to the running run every 4 seconds, so the 5-second polling
has something to show. There is **no way to skip the login** and none is wanted. When 49381 is taken (a VM's port forward, a box's
tunnel), `PORT=49395 npm run dev:fixture` moves the fixture server and Vite's proxy with it.

**Tier 2.** `ABOX_WEB_SSH` holds the ssh arguments of the box, anything `ssh` takes (`-p 2223 user@host`, a `-J` jump host):
`dev/box.sh` opens `ssh -N -L 49381:127.0.0.1:49381` and starts Vite. `npm run login` runs `sudo -n abox web --json` on the box and
prints the link for the Vite origin (it needs passwordless sudo for that command; otherwise run `ssh -t <args> sudo abox web` and
swap the address in the printed link for `http://localhost:5173`).

**Tier 3.** `dev/preview.sh` builds and serves `dist/` on `http://127.0.0.1:49381`, the server's own origin.

**Screenshots.** `dev/shots.sh` builds, serves `dist/` on the fixture (port 49391, `PORT` to move it) and has headless Chrome
take every page at 1440 and 390 px, light and dark, into `../tmp/shots/` (`SHOTS_DIR`); `PAGES`, `WIDTHS` and `THEMES` narrow
it. `/look` is the development server's only: `LOOK=1` also starts Vite on the same fixture and shoots it (`localhost:5173`
must be free).

**The proxy rules** (`vite.config.ts`, development only): the web server checks `Host` against an allow-list and `Origin` against
`Host`, and is **not loosened for development**. The proxy rewrites `Host` to `127.0.0.1:49381` (`changeOrigin`) and `Origin` to
`http://127.0.0.1:49381`, or to the server `ABOX_WEB_API` names (`http://127.0.0.1:PORT` or `http://localhost:PORT`
only). The session cookie is `HttpOnly; SameSite=Strict` and works on `localhost:5173` through the proxy. Vite adds no
CORS header (`server.cors: false`); the server sends none.

## The page kit and the extensions' pages

An extension's page (`web/` in its folder) is served by the web server at `/x/<id>/` and framed by the UI at `/settings/x/<id>`
([docs/extensions.md](../docs/extensions.md#a-page)). `public/kit/` is the page kit it loads: `abox.js` (a classic script that
defines the global `abox`, the page's half of the broker's protocol; `src/lib/page-broker.ts` is the UI's), `abox.css` and
`tokens.css` (the design tokens, generated from `cli/internal/look/tokens.json` by `npm run tokens`, which
`src/look/tokens.test.ts` compares), and `icons.css` (the icons, written by `scripts/kit-icons.mjs`). Vite copies
`public/` into `dist/` as plain files, and the box serves them at `/kit/`. `kit/abox.d.ts` is the kit's types, for a
page's `// @ts-check`: it is outside the build, because nothing serves a `.ts` file. `kit/stub.js` and
`kit/stub.d.ts` are a stand-in for the broker, for a page's tests. `node scripts/dev/kit.mjs` copies them into the
client.

Vite's dev server proxies `/x/` and `/handoff/` (the web server's own routes) beside `/api`. The fixture (tiers 1 and 3) places
every `extensions/*/web` and a page of its own, `runner/dev/page`, as the engine does (`pages/<id>` and the summary's `page`), and
stands in for github.com on its port plus one (`runner/dev/fake-github.ts`), so **Create an App** can be tried with no GitHub.

## The build

No build is committed. `scripts/build.sh` runs this one when it is missing or older than its sources, and `scripts/release.sh` always does
(`scripts/build.sh --web` stops after it).

`npm run build` runs these steps in order: `npm run tokens`, the typecheck, `vite build` and `scripts/finish-build.mjs`, and then the page of all the boxes (`boxes/`, `boxes.config.ts`): the client embeds and serves that one, so it goes to `cli/internal/cmds/webcmd/allpage/`, not to `dist/`. `npm run build:boxes` builds it alone.
`npm run tokens` runs `scripts/tokens.mjs`, which writes `cli/internal/look/tokens.json` into `src/look/tokens.css`,
`src/look/tokens.ts` and `public/kit/tokens.css`. It also runs `scripts/kit-icons.mjs`, which writes `public/kit/icons.css`.
`finish-build.mjs` writes `dist/THIRD_PARTY_LICENSES.txt`: the licence file of every package in the bundle, from
`package-lock.json`, and the licences of the fonts, from `brand/fonts/fonts.json`.

The bundle may name no origin but
loopback, XML namespaces and the few strings of `tests/web-dist.test.sh`, no source map, no font or script from elsewhere. The page's CSP
(`default-src 'self'`, no inline script, no `eval`) is the real control.

## Dependencies

Runtime dependencies are the allow-list `ALLOWED_DEPS`; `tests/web-deps.test.sh` fails when `package.json` gains one that is not
on it, when a version is not exact, when the lockfile disagrees with `package.json` or resolves from anywhere but
`registry.npmjs.org`. No automatic updater (standing rule). On every dependency change run `npm audit --omit=dev` by hand.

## Code map and tests

`src/lib` router (History API), URL state, API client (types come from `runner/src/observe/types.ts`, **type-only**), session gate
(reads `#grant=` once, then removes it), polling, cursor paging (`useCursorRows`), theme, formatting (cached `Intl` formatters),
the Runs filter rules (`runs-query.ts`), the run timeline merge (`timeline.ts`) and trail-record readers (`trail-text.ts`);
`src/components` layout, table, SVG charts, the designed states and notices (`states.tsx`), form fields, stat cards, trail rows;
`src/look` the design tokens, the scale and the fonts; `src/routes.tsx` the table of the pages; `src/views` the pages:

- Overview (`/`), Swarm (`/swarm`), Runs (`/runs`, `/runs/:runId`), Tasks (`/tasks`, `/tasks/:key`), Stats (`/stats`),
  Search (`/search`), Logs (`/logs`) and Ask (`/ask`);
- Health (`/health`), with its harnesses, doctor and audit pages (`/health/harnesses` and the like);
- Settings: `/settings/providers`, `/settings/models`, `/settings/credentials` and an extension's page, `/settings/x/:id`;
- Configuration: `repos`, `projects`, `people`, `extensions`, `limits`, `prompts`, `skills` and `editor` under `/config/`;
- `/look`, the design's sample page, on the development server only.

The URL is the state of every list (`?outcome=blocked&sort=cost`, `/runs/ID?n=42` for a record, `/search?q=`).
Everything a trail or a ledger says is rendered as **text**, never as HTML. No Radix primitive is installed: the pages use
native elements (`select`, `details`, form controls). `npm test` (vitest, jsdom, Testing Library: each page against a fake of
the API, `src/test-server.ts`; it also runs the page tests of `extensions/` and `examples/`), `npm run typecheck`, `npm run lint`.
