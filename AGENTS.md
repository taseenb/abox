# AGENTS.md

abox turns an Ubuntu or Debian computer into a box that runs coding agents (Claude, OpenCode), driven by GitHub issues and pull requests, or by a person in a terminal.
This file is the map for a coding agent that works on abox itself. **[DEVELOPMENT.md](DEVELOPMENT.md) is the guide:** set up, where to change what, tests, rules. Read it before your first change.

A Go CLI installs and manages the box, as root where it must. A TypeScript daemon, agentd, runs the work. GitHub is reached only by the `github` extension, whose service holds the credentials.
The CLI, the git gateway and agentd talk to it over the sockets of its contracts (`repo-host@1`, `trigger@1`). The agents run in an account of their own (`abox-agent`), a person's sessions in another (`abox-dev`), and neither holds a GitHub credential.

## Layout

| Path | What |
|---|---|
| `cli/` | The Go CLI, for the box and for the client. `cmds/` (one folder for each command), `ops/` (what a command does), `box/` (accounts, paths, configuration), `life/` (install, upgrade, uninstall), `apply/`, `diag/` (doctor), `ext/` and `engine/` (extensions), `gateway/` (git for sessions), `session/`, `sys/` (every call to the system), all below `cli/internal/` |
| `runner/src/` | agentd: `daemon/` (threads, states, polling), `run/` (one run), `contracts.ts` (its seams), `observe/` (read-only data for the web UI), `web/` (the web server), `mcp/` (abox's MCP server), `extmain.ts` (runs an extension's `main.ts`) |
| `web/` | The web UI (React). `public/kit/` is the page kit for extensions, `boxes/` the client's page of all the boxes |
| `extensions/` | abox's own extensions, each with its `extension.json`, code and `test/`. None has Go |
| `contracts/` | The interfaces between the core and the extensions: a schema, types, a fake and a conformance check for each |
| `config/`, `systemd/` | What a box gets: default configuration, firewall, prompts, roles, unit templates |
| `site/`, `website/`, `brand/` | The user docs, the website, and the look that all of them share |
| `docs/` | How abox works inside, for contributors and operators |
| `examples/` | Example extensions for authors |
| `tests/`, `scripts/` | Shell suites and the scripts that choose and run tests; builds, recordings, containers |
| `tmp/` | Scratch, ignored by Git |

## Commands

```sh
bash tests/select.sh                  # prints the test command that your change needs
bash tests/fast.sh go docs            # runs chosen checks; its header lists them
cd cli && go test -tags aboxtesthooks ./internal/PKG/...
cd runner && npx tsx --test --test-force-exit --test-timeout=120000 --import ./test/isolate-host.ts test/FILE.test.ts
cd runner && npm run typecheck        # the daemon, the extensions, the contracts, the extensions' pages
cd web && npx vitest run src/FILE.test.tsx
node scripts/dev/kit.mjs              # after a change below contracts/, web/public/kit/ or web/kit/
```

## Hard rules

- Never print, log or commit a secret, or pass one on a command line. An agent on a box never gets a GitHub credential.
- The core names no extension: `cli/`, `runner/src/`, `web/src/`, `config/` and `systemd/` speak of contracts.
- Read `docs/architecture.md` and `docs/security.md` before you change accounts, units, credentials, or what agentd publishes.
- A test comes with each change. Run what `tests/select.sh` prints. A recorded file that moves is recorded again, read, and committed with the change.
- Say what is, in code comments and docs: no history, no old versions, no names of people, machines or private repositories.
- Source files stay below 500 lines. abox is in alpha: write no migrations and no code for older versions.
- No workflow on GitHub Actions. Every test runs on a developer's computer.
- Commit by explicit paths with a Conventional Commits message. Don't push, tag, release or deploy, unless the person you work for asks for it.
- Every command has a time limit. If a step is silent for much longer than usual, find out what it waits for, and don't start it again as it was.
- Put scratch files in `tmp/`, and a longer command (a chain, a loop, an inline program) in a script there: `bash tmp/NAME.sh`.
- If you run inside an abox box: you have no credentials. Implement, test, update the docs, and leave the push and the pull request to abox.
