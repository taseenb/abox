# Extensions

A box's core is agentd, the web UI and the workspace helper. Everything else is an **extension**: a folder with a
manifest, `extension.json`, and the files it places. An extension is installed only when the admin's
`~/.abox/config.json` asks for it. The engine writes its units from the manifest, journals every piece it makes, and
removes exactly those pieces.

This page is how extensions work inside. To add, change and remove them, see
[how to](https://abox.my/docs/how-to/extensions/). To write one, see the
[extensions guide](https://abox.my/docs/guide/) and the
[manifest reference](https://abox.my/docs/reference/manifest/). The boundary is in
[security](security-extensions.md#extensions).

- **One privilege model**, for abox's own extensions and outside ones. The manifest declares; abox manages and filters.
  abox writes every unit, runs every data hook and command check in a sandbox, refuses what is clearly dangerous and
  shows each [risk level](#the-risk-level).
- **A harness is the one trusted extension.** Only the release's own extensions (origin `abox`) may provide
  `agent-harness@1`, which runs as the agents with the provider keys and the subscription. Only they may declare the
  harness's profile in that block: `reserved_home`, `env_prefixes`, `skills_link`, `subscription`, `auth`, `alias`,
  `admin`, `session` ([harness drivers](harness-drivers.md#the-persons-session)). A `repo-host@1` provider may declare
  `env_prefixes` too. The core knows the role, never a harness's name. Two harnesses with the same alias are both
  refused.
- **Only the admin installs.** An agent can suggest an extension in a comment.

## The catalog

The release's extensions are its catalog: `extensions/<id>/`, installed as `/opt/abox/extensions/`, root's, read-only
and replaced by an upgrade. They have no code in abox: each is a manifest, a `main.ts` and what it imports, like an
extension from outside. The installer's choices are in `extensions/install.json`.

| Id | Risk | What it gives |
|---|---|---|
| `docker` | root-equivalent | The root engine for the box's own services, and rootless Docker for the agents ([Docker](#docker)) |
| `hindsight` (Memory) | root-equivalent | Long-term memory in Docker; requires `docker` and provides `memory@1` ([hindsight](hindsight.md)) |
| `mise` | elevated | Runtimes that each repository's own files choose (`mise.toml`, `.tool-versions`, `.nvmrc`, `.python-version`) |
| `claude-code`, `opencode` | elevated | The harnesses: each provides `agent-harness@1`, and its sessions are its data |
| `github` | elevated | `trigger@1` and `repo-host@1` ([github](#github)) |

Each one's options, packages and risk reasons are on its page under
[official extensions](https://abox.my/docs/reference/extensions/).

**Harnesses** are chosen at the install (`--harness ID[,ID]` or `none`; without the flag a terminal asks, and without a
terminal the `default` of `install.json` is added). The harness is added once per box (`defaults_added` in the
instance manifest). Its pinned binary is fetched with the tool tree, because the model catalog asks the harness before
any service runs. A box with no harness starts no work: agentd waits, `abox doctor` warns (exit 0), and
`abox model set` is refused. A configured harness whose unit is missing is a failure.

**The outside catalog** is `/var/lib/abox/extensions/<id>/`, root's (`0700`): `tree/`, the extension as approved, and
`source.json` (`0600`: the source, the digest, the size, who added it and when). An upgrade keeps it. Each load checks
the tree against the digest. A tree that changed or that no longer passes the rules is left out and shown as `broken`,
and the rest of the box goes on.

## The verbs

`abox ext` and its verbs are in the [command reference](https://abox.my/docs/reference/cli/ext/). The verbs are
ordinary applies: `sudo abox config sync --dry-run` shows the same plan, and editing `extensions` in the config does
the same as `ext add` and `remove`.

- A command that changes the config puts it back when you decline, interrupt, or the plan refuses it.
- When one extension fails in an apply, the others converge and the core applies the configuration. An extension that
  requires the failed one waits. The command exits non-zero and names each failure, and the next apply tries again.
  Two failures stop the apply before the core restarts: the active harness's, and any failure during `abox update`,
  whose rollback needs the first failure.
- `ext remove` of a harness is refused when it is the default with another installed, when a repository or project
  names it, and when a run or session uses it.

## The risk level

abox computes each extension's level from its manifest. The level is the highest of the extension's reasons, and each reason is a line of its consent.

| Level | Its reasons |
|---|---|
| `root-equivalent` | Docker engine access (`capabilities.docker`, which a `compose.yaml` implies, because any container can mount the host); an apt repository (`packages.apt_repository`: its packages' scripts run as root, now and at every upgrade, from the repository's owner) |
| `elevated` | apt packages from the box's own sources (their scripts run as root); npm tarballs (`packages.npm`: unpacked by root into `/opt/abox/<id>/`, pinned by sha512 integrity); a packaged unit enabled (`packages.units`); a service `as: root` or with the network (`the network for its service X`); an op with `network: true` (`the network for its op X`, or `its ops A, B`); a download (pinned by SHA-256); a model (a provider key its services load); a plugin for Claude or OpenCode (pinned by SHA-256: code that the harness runs as the agents, with the model providers' keys); an MCP server for the agents (`agents.mcp_servers`: code that the harness runs as the agents); a page that may ask a write of its own extension (`web.ops`); a check that reads files of the agents' home (`checks[].reads`); a provided contract whose `risk.provide` is above `low` (`can start agent runs`, `holds code-host credentials`, `runs the agents`) |
| `low` | everything else: files, data folders, generated credentials, services on the extension's own account, the agents' path, variables and folders, subordinate ids, skills, repository commands, a page that asks only reads |

`ext list` shows the level. `ext status ID` shows the reasons too, and so do the consent and the web UI. An [admin
operation](#admin-operations) raises the level only when it has `network: true` (elevated), or when it writes and the
extension's page may ask it (elevated).

**The gate** is the place where a consent is required for code from outside the release. (The admin already runs the release as root.) An outside
extension's add (`--from`, a kept tree's `ext add ID`, or `--staged`) or update asks for its id
typed instead of `y` when its level is `root-equivalent`. The web UI has a field for it. `--yes` also needs `--allow-root-equivalent`
(without it, the command exits 2 and names the flag; the web API uses `allow_root_equivalent`). An update that changes the level says so.

## The plan

`config sync --dry-run` and each verb, before it asks, print each extension as installed (`+`), updated (`~`, with the
reason) or removed (`-`). Installs run in dependency order, taken from each record's manifest, and removals in reverse.
Each step checks the real state, so a second apply changes nothing and a rerun finishes one that stopped half way. A
Ctrl-C lets apt finish, marks the extension `failed` and exits 130. An apply waits for another process's apt or dpkg
lock and names that process.

**An update removes what the new manifest no longer declares** (the journal's [sweep](#the-record-and-its-journal)):
units, files, credentials, plugins, MCP servers, skills, an enabled packaged unit, the agents' path and variables, and
packages that nothing else needs. Data folders and the agents' folders stay, and the record keeps them so that a purge
finds them. A failed update sweeps nothing.

**Restarts.** The record keeps each started system unit's inputs: a digest of its text, the extension's digest and the
sealed credentials it loads. A change restarts the unit. Adding or removing one extension restarts no other's units.
A harness and an agents' service restart only between runs ([its services](#its-services)).

**The health wait.** After an apply starts or restarts units, it asks `GET /health` of each contract the extension
provides, every 2 seconds, up to the providing service's `timeout` (60 seconds by default). A timeout fails the apply
with the last 40 journal lines. `401` of kind `auth` (no credential yet) passes with a warning. Three answers in a row
of `503` `transient` or `429` `rate` (the host is away) warn and go on; a `503` with no kind does not. A harness whose
service did not change is not asked, because the question would start it.

**The plan is bound to the files.** If a byte of a manifest or an extension's file changed between the plan and the
apply, the apply refuses as stale. An `flock` on `/etc/abox` keeps two applies apart; a second waits up to a minute. A
dry run takes no lock.

## Remove versus purge

`ext remove` (or an apply after you delete the key), in order:

1. makes a **final backup** in `/var/backups/abox/<id>/` when the extension has a `data.backup` hook (a failed backup
   warns and the removal goes on; an interrupted one removes nothing);
2. takes the Compose project down (`docker compose -p abox-ID down --remove-orphans`);
3. stops and removes the units abox wrote, and disables a packaged unit that abox enabled;
4. removes its files, the agents' `PATH` entries and variables, what it gave the harnesses, and the credentials it
   generated (but those kept with its data);
5. removes the packages that it installed and no other extension needs. A package that was there before stays. apt
   simulates first, and when the removal would take a dependent package, the packages stay with a warning.

The data stays:

| Extension | Kept by `remove`, deleted by `purge` |
|---|---|
| `docker` | `/var/lib/docker`, `/var/lib/containerd`, the agents' `~/.local/share/docker` |
| `hindsight` | `/var/lib/hindsight`, `/var/backups/hindsight`, `hindsight_db_password` |
| `mise` | the agents' `~/.local/share/mise` |
| `claude-code` | the agents' `~/.local/share/abox/claude-code` and `~/.claude/projects` |
| `opencode` | the agents' `~/.local/share/abox/opencode` |

`ext purge` removes, then deletes the data folders, the images, the kept credentials and every archive in
`/var/backups/abox/<id>`. It also deletes the empty folders above the data, so the extension can be added again. It
keeps the data folders outside the agents' home when a package of the extension was on the box before abox, or stays
installed. A purge that fails half way keeps in the record what it did not delete.

Removal works from the record, not from the catalog, so an extension whose folder is gone is removed whole (with no
final backup). A record that still holds data is the **remnant** (status `removed`) until a purge or a new add.
`abox uninstall` removes every extension through the same engine
([what it keeps](install.md)).

## The record and its journal

The instance manifest (`/etc/abox/instance.json`, `0644`, never a secret) keeps one record per extension under
`extensions.<id>` (`"v": 3`): `origin`, `version`, `options_hash`, `status` (`installed`, `failed` or `removed`), the
folder's `digest`, the applied `manifest`, an update's `previous` manifest, the units' `inputs`, and the **journal**.
The journal has one entry per effect on the box: `{n, kind, key, undo, gen, data}`. `undo` says when it is undone (at
a removal, only at a purge, or never), and `gen` which apply last made it.

| Kind | The effect | Undone |
|---|---|---|
| `compose` | a Compose project | at a removal, first |
| `user-unit`, `unit` | a unit abox wrote | at a removal |
| `packaged-unit` | a package's unit, and whether abox enabled it | at a removal: disabled if abox enabled it |
| `run-dir` | `/run/<id>` | at a removal (a harness's is emptied) |
| `file`, `plugin`, `plugin-config`, `skill`, `agents`, `page` | files, harness pieces, skills, the agents' path and variables, the page | at a removal |
| `data-dir` | a data folder | at a purge |
| `image` | a container image | at a purge |
| `credential` | a sealed credential | at a removal; at a purge when kept with the data |
| `package`, `apt-source` | an apt package (and whether abox installed it), the repository abox wrote | at a removal |
| `account`, `group` | an outside extension's account or group | at a removal, once none of its packages stays |
| `dir`, `subids`, `folder` | folders of the agents' or the person's home, subordinate ids, an outside extension's namespace folders | never |

- Each step writes its entries **before** acting, and every undo treats what is gone as done. So a later apply,
  removal or purge finishes a half-done one.
- The record is **read strictly** ([architecture](architecture.md#instance-manifest)). An unknown key or a wrong type
  stops `config sync`, `abox ext` and the person's sessions; `status`, the doctor and uninstall skip what they cannot
  read. A record of another version is refused by its id and never read as empty.
- **One replay** serves removal, purge, an update's sweep and an upgrade's rollback: Compose projects, units,
  `/run/<id>`, files, data folders, images, credentials, packages, apt sources, then accounts, newest first within a
  tier. A failed replay keeps what it did not undo.
- **The sweep** runs only after a successful apply, and undoes what only an older generation made. What is undone only
  at a purge, or never, stays and is reported.

### What stays on the box

By decision, neither a removal nor a purge takes back the folders that `agents.dirs` asks for in the agents' and the
person's homes (but a data folder), the agents' subordinate ids, and an outside extension's `/var/cache/<id>` and
`/var/log/<id>`. `ext status` lists them as `left on the box`. The journal also does not undo what left the box: what a
hook or service sent, a pushed branch, a comment, what a container wrote through Docker outside the extension's folders,
and the agents' work in their clones.

## Models

An extension may run on a model (its manifest's `models`), such as Memory's `llm`. abox takes the extension's own
option (`extensions.<id>.<option>`), else the small model, else the default, and the first whose provider speaks one of
the extension's APIs, without its `#variant`.

- An install or update is refused when its model does not resolve or has no sealed key, and the refusal names the
  `provider login` to run. When an installed extension's model stops resolving, the doctor warns and the units keep
  their model.
- Only the services that list the model load the provider's key, and only that key. Hooks get its name, never the key.
- `provider logout` refuses a key that an installed extension uses.
- What the model spends is not in abox's totals.

## Open a port from your computer

An extension's published ports are on the box's loopback, and no setting puts them on the local network. Open one with
an SSH tunnel ([sessions](https://abox.my/docs/how-to/sessions/)).

## Contracts

A **contract** is what an extension serves to abox's core: HTTP/1.1 over a Unix socket under a versioned name
(`NAME@MAJOR`), from the release's registry (`/opt/abox/contracts/`). `memory@1`, Memory's own API, is served on a
loopback URL instead. `run-state@1` goes the other way: the core provides it, and an extension consumes it. An
extension defines no contract. The socket units, the groups, how the core finds providers and the doctor's checks are
in [architecture](architecture.md#contracts); each contract's operations are in its README
([registry](../contracts/README.md)).

- **`single` or `multi`.** A box has one provider of `repo-host@1` and `memory@1`, and any number of `trigger@1` and
  `agent-harness@1`. Among harnesses, the config's `harness` names the one of runs that name none. Each is rendered into
  its own folder with its own provider keys ([what they share](security.md#the-claude-harness)).
- **The permission is a group**: `abox-trigger-1`, `abox-repo-host-1`, `abox-agent-harness-1`, `abox-run-state-1`.
  The agents' account is in none ([contracts and sockets](security-extensions.md#contracts-and-sockets)).

### Providing one

```json
"services": { "github": { "run": ["{{node}}", "{{ext.dir}}/src/server.ts", "{{provides.trigger@1}}", "{{provides.repo-host@1}}"] } },
"provides": { "trigger@1": { "service": "github" }, "repo-host@1": { "service": "github" } }
```

- `provides.K.service` is a system service. A long-running one serves a socket; a `oneshot` serves `memory@1`'s URL.
  `agent-harness@1`'s is an `as: agents` service that provides nothing else.
- abox writes `abox-ID-SLUG.socket`: `/run/abox-svc/SLUG/ID.sock`, `root:abox-SLUG`, `0660` in a `0750` folder, and
  systemd hands it to the service, so a restart queues requests. Run by hand, the service listens on `{{provides.K}}`
  (`/run/ID/contracts/SLUG.sock`, also in `ABOX_PROVIDE_SLUG`). A container binds `/run/ID/contracts`.
- **A `memory@1` URL** is `http://127.0.0.1:PORT` (a number or `{{options.NAME}}`), with no path. Its consumers are
  Memory's plugins in the agents' account, which is in no provider's group, and abox's sandbox keeps a long-running
  service off the loopback: hence a `oneshot` that starts what serves. The URL has no key: any local process reaches it.
- Providing `trigger@1`, `repo-host@1` or `agent-harness@1` is `elevated`, and `memory@1` is `low`. An update's diff
  shows a contract it starts or stops providing, and a removal says what the core loses.

### Consuming one

```json
"services": { "watch": { "run": ["{{node}}", "{{ext.dir}}/src/watch.ts"] } },
"consumes": { "run-state@1": { "service": "watch" } }
```

Only the core's contracts can be consumed (there is one, [run-state@1](../contracts/run-state@1/README.md)), by a
long-running system service of the extension's account or root's. That service alone gets the group, the socket's
folder bound read-only and `ABOX_CONSUME_SLUG`. abox binds the folder, not the socket, because systemd makes the
socket again when agentd restarts. The socket stops with agentd, so a connection never starts it. It has no stream: the
consumer polls, and reads all again when `epoch` changes. Consuming it is `low`.

## Upgrade and rollback

An upgrade replaces the catalog and converges every installed extension. Its snapshot first backs up each extension's
data with its `data.backup` hook; a failed backup stops the upgrade. A failed upgrade's rollback stops the units,
undoes what that apply added (from the journal entries newer than the snapshot), restores the tree, `/etc/abox`, the
units and the record, then the data. When it cannot restore data, it prints the `abox ext restore` line to run
([Memory](architecture.md#memory-an-extension-like-the-others)).

Outside extensions are kept:

- **The new release checks them first**, with its own `ext validate --installed`, under the apply lock, before the
  snapshot (a dry run too). An unknown key, an `abox` range or `format` that excludes it, a newer
  `provides.K.revision` or a refused import stops the upgrade with nothing changed. An older revision only warns.
- The snapshot holds the outside catalog, without staged trees and the trees kept for `--back`.
- They converge from their unchanged trees: units are rendered again (with the new release's sandbox), and they name
  the installed tree, never the upgrade's source, so a reboot finds every folder.

`abox uninstall` without `--purge-data` keeps the data and lists it. `sudo ./uninstall.sh --purge-retained` from a
release tree deletes it later, with the kept credentials, logs and backups; of extensions' data it deletes only paths
under `/var/lib/<id>` or `/var/backups/<id>`. A new install uses the kept data of the release's own extensions. An
outside extension cannot take its data back: staging it names the data and the command that deletes it.

## What the agents and agentd see

An extension's `PATH` entries and variables are in the agents' unit templates, so every command of the agents has them.
`agents.path`, `env` and `dirs` apply to the person's account too, unless `agents.person` is `false`.

`/etc/abox/extensions.json` (root's, `0644`, no secret) holds each extension's resolved options, prepare commands,
what it gives the agents, its `notice` and its `page`. agentd never reads a manifest.

- **The cost notice** (`notice`) is added to each cost line agentd writes, in the order of the ids.
- **Prepare commands** (`repo.prepare`) run as the agents in the repository's tree after each checkout, 20 minutes in
  all. A failure blocks the run and shows the command and the end of its output. `mise install` trusts the repository's
  own `mise.toml`, so what that file runs, it runs as the agents.

**MCP servers.** `agents.mcp_servers.NAME: {run, env}` gives the agents a stdio MCP server that the tree ships. It
names no harness: each harness's render places it in its own configuration. The person's sessions do not get it
(`examples/mcp-server`).

- NAME is the id or `ID-NAME`, unique across extensions and plugins of a harness.
- `run` is a `.js`, `.mjs` or `.ts` file of the tree. abox copies its folder into the agents' `~/.ID/mcp/NAME/`, so its
  imports must stay inside (a script at the root is copied alone). A link is refused.
- `env` follows `agents.env`'s rules and never holds a secret. The server runs without the providers' key variables,
  but as the agents, so it can read the harness's process: that guards against a mistake, not hostile code.
- A changed server restarts OpenCode's server, after runs in flight. It is `elevated`.

**Skills** (`skills/NAME/SKILL.md`) belong to the extension (`ext:ID`) in the box's store: `skills remove` and `sync`
leave them, and an admin's skill of the same name makes abox refuse the extension.

## Docker

The `docker` extension is all manifest. It has two parts: the **root engine** for the box's own services, and
**rootless Docker for the agents**, so they run a repository's containers with no access to the root engine.

- **Packages** that are already on the box are recorded as pre-existing and never removed. Docker's apt repository is
  added when a package is missing, its key checked against the SHA-256 in the manifest; its packages' scripts run as
  root at every upgrade. The distribution's `docker.io` stops the install (`packages.conflicts`).
- **Data**: `/var/lib/docker`, `/var/lib/containerd` and the agents' `~/.local/share/docker`. A purge deletes the root
  ones only when abox installed the engine. Removal is `apt-get remove`, never `purge`: on Debian 12, purging
  `docker.io` deletes `/var/lib/docker`. abox never writes `/etc/docker/daemon.json`.
- **The agents' daemon** is a user unit of `abox-agent`, outside the hardened units, with subordinate ids
  (`agents.subids`, never removed). Its `daemon.json` binds published ports to `127.0.0.1` on every network; an
  explicit `-p 0.0.0.0:P:P` still binds every address, at the agents' own level. `DOCKER_HOST` points the agents at
  it. A container cannot reach the box's loopback.
- **No account is in the `docker` group**, which is root on the box; `abox doctor` fails when the agents' or the
  person's account is in it.
- **The firewall.** Docker's own rules give containers egress, even with UFW's forward policy at DROP. abox never
  touches another tool's rules; its own table (`inet abox`) holds extensions' containers and the agents' account off
  the box and the local network ([the firewall](security.md#the-firewall)). An extension's containers cannot ask a
  private name server named in `daemon.json`'s `dns`; the doctor warns when `dns` holds only such addresses.
- **Docker 28 or later** is needed for a Compose extension. abox installs only missing packages, so update an older
  engine yourself (`sudo apt-get install --only-upgrade docker-ce docker-ce-cli containerd.io docker-compose-plugin`).

## github

The `github` extension is the box's trigger source and repository host, from its own service `abox-github.service`.
agentd holds no GitHub credential ([security](security.md#credential-handling),
[architecture](agentd.md#the-github-extension)). The chassis reads `repo-host@1` as root for `abox repos`, the
doctor and the wizard. It is installed by default, once per box (`defaults_added`): after `ext remove github`, no later
install or update adds it back. For its use, see
[GitHub App or token](https://abox.my/docs/installation/github-app-or-token/).

- It calls GitHub's REST and GraphQL APIs with Node's `fetch`, and starts no child process. The token is only in the
  `Authorization` header: never in an argument, an environment, a log or a file. An answer is read up to 32 MiB.
- A call waits at most 5 s inside itself; only the App's calls are retried, twice. A longer rate limit fails `rate`
  with `retry_after`, read from GitHub's status and message alone. A 403, 404, 409 or 422 that is no rate answer is
  `refused`, and agentd does not retry it. A renamed repository is refused with a token.
- `auth` (`app`, the default, or `token`) names the credential: `github_app_key` or `github_token`. Its own operations
  seal them, only after GitHub accepts the value; `auth set` of them is refused (`credentials.NAME.set_by`).
  `credentials.NAME.when` marks a credential that counts only for one option value. `ext remove` keeps them and
  `purge` deletes them.
- Without a credential the service still starts, and every call answers `auth` with the command that connects the box.
- Without the extension, agentd waits for a repository host and nothing starts
  ([operations](operations.md#agentd-waits-for-a-repo-host)).

The source is in `extensions/github/src/`: `serve/` (the contracts), `http/` (every request and the one error map),
`auth/`, `api/`, `events/` (comments and labels into items, the cursor), `host/` and `ops/`.

### The access read

Before a run, a push or `abox repos add`, abox asks whether the box can push to the repository and open a pull request
there: the `access` read of [repo-host@1](../contracts/repo-host@1/README.md#repo), which says what any host answers.
This extension asks GitHub, with the credential of the mode in use:

| Question | The App's installation | Classic token | Fine-grained token |
|---|---|---|---|
| Push | `contents: write` | write access | `Contents: write`, the repository selected |
| Pull request | `pull_requests: write` | the `repo` scope and push | `Pull requests: write` |
| A change under `.github/workflows/` | `workflows: write` | the `workflow` scope | GitHub doesn't tell: `not checked` |

- **Push** is git's own receive-pack check. The extension reads only its status and pushes nothing.
- **A fine-grained token's pull requests** are asked with an empty `POST /repos/OWNER/REPO/pulls`, which creates nothing:
  `422` is a yes, a `403` that says `Resource not accessible` a no, and anything else `not checked`. Such a token does
  not reach repositories where its owner is an outside collaborator.
- A yes is kept for a minute and any other answer for 12 seconds, so a new permission is seen a few seconds later.

## Extensions from outside

Treat an extension from outside as root code on your box: abox cannot judge what it does. It shows all of it before it runs,
limits where it writes and what it reads, and binds what you approved to what is installed
([security](security-extensions.md#extensions-from-outside)).

### Adding one

The sources are a folder, a zip or a public `https://HOST/PATH[@REF]` git URL
([how to](https://abox.my/docs/how-to/extensions/#add-one-from-outside-abox)). The web UI takes a URL only.

- **What is taken.** In a git folder, the tracked files and the untracked ones git does not ignore. Never
  `node_modules/`, dot paths or the author's tooling. A link or special file is refused. At most 1,000 entries,
  16 MiB, 4 MiB a file.
- **The clone** gets none of your credentials or configuration: no prompt, hooks, submodules, LFS or redirects; https
  only, one commit deep, 5 minutes, an empty home. Only the time bounds its size before the check. No user, password,
  query or fragment in the URL. abox pins the commit.
- **Staged, then asked.** The box checks the tree again, that the id is new and not one abox ships, that `requires` is
  in the catalog, and that no `/var/lib`, `/var/backups`, `/run`, `/var/cache` or `/var/log` folder of the id, and no
  account or group `<id>` or `<id>-NAME`, exists that the extension did not make (root's or a person's account is
  always refused). The tree waits in `.staged/` (root's, pruned after an hour). The consent shows the source, digest,
  risk reasons, each service's account, network and Docker access, the page, each hook in full, the other files and
  the plan, with control characters replaced. No is the default.
- **Installed as approved:** the staged tree must still have the digest you saw.
- **Exports are checked** after the consent and before anything applies: abox imports the entry as the extension's
  dynamic account in an op's sandbox with no network (`abox-exports-ID_*`, 30 s), under Node 26's permission model,
  after reading a fresh mark on stdin so that a forged answer is not believed. A missing export refuses, with nothing
  written.
- **Scripts:** `--yes` needs `--digest`, so only a reviewed tree installs; a root-equivalent one needs
  `--allow-root-equivalent` too. A client's second step (`--staged HEX`) takes the apply lock before the catalog
  changes.
- The audit records `ext.add` with the source and digest.

### What a hook can do: the sandbox

An extension's data hooks (`data.backup`, `data.restore`) and `checks[].command` run in this sandbox. This includes abox's own extensions. Both run as root in a transient unit, but a data hook whose folders are in the agents' home runs as the agents ([data](#data)). A data hook's unit is `abox-hook-<id>_<hook>-<pid>-<n>`, and the hook has 30 minutes. A check's
unit is `abox-check-<id>_<n>-<pid>`, and the check has its own `timeout` ([checks](#checks-and-health)). The journal keeps their output (`sudo abox journal
--ext ID`). The reasons and what abox probes are in [security](security-extensions.md#extensions-from-outside).

| | |
|---|---|
| writes | only its own data folders (`/var/lib/<id>…`, `/var/backups/<id>…`, bound back into the sandbox; abox makes them before the hook runs and sets them at every apply: root's `0700`, or `0750` to the group `<id>` when a package of the extension made it, or `UID:UID` `0700` for an owned folder, `data.owners`), or its own folders in the agents' home; the rest of the system is read-only |
| reads its own | its tree and `/etc/abox/ext/<id>/`, read-only |
| `/var/lib`, `/var/backups` | empty but for its own data folders and, read-only, the package database `/var/lib/dpkg` (world-readable, no secret: a hook and a command check get it, a service does not). abox's state and backups, the credential store's key, the web's state and every other extension's data are not there. A host whose accounts come from SSSD (`/var/lib/sss`) is out of scope: only the accounts of `/etc/passwd` and systemd's user database resolve |
| hidden | the credential store, `/etc/abox`, abox's logs, `/home`, `/root`, the homes of abox's accounts and the admin wherever they are (but for the extension's own data folders there, for a data hook, and the files of the agents' home a check names in `reads`, copied in read-only: [checks](#checks-and-health)), `/etc/shadow`, `/etc/gshadow`, `/etc/ssh`, the sudoers files |
| `/run` | empty but for the journal, notify, resolver and user-database sockets and `/run/<id>`: no systemd manager, D-Bus or abox helper, and Docker's socket only with `capabilities.docker` (root-equivalent) |
| system calls | an ordinary service's only (`SystemCallFilter=@system-service`; any other fails with `EPERM`): no mount, kernel module, clock, reboot, swap or raw I/O call |
| privileges | a fixed set of capabilities for its own files and a low port, never `CAP_SYS_ADMIN` or `CAP_SYS_PTRACE`; no switching to another account, no signal to another account's process; no new privileges, devices, namespaces, set-uid files, kernel tunables, modules, logs or clock |
| processes | abox reads systemd's version, and it stops with an error if it cannot; on systemd 257 and later a PID namespace of its own (`PrivatePIDs=yes`): the box's other processes are out of view (a service `as: root` is PID 1 there: [SIGTERM](#its-services)); on 252 and 255 they stay in view, and another account's are neither readable nor signalled (so for a service `as: own`, which has no PID namespace: the kernel refuses a user namespace for an account other than root) |
| network | none (Unix sockets only). abox pulls the images a hook needs (`capabilities.docker.images`) before its services start, and the plugin tarballs after them |
| file modes | `UMask=0077`: what it creates is its account's alone; it opens what it shares itself (`chmod`, `install -m`, a `chown` of a folder for its service) |
| environment | `PATH`, `ABOX_EXT_*` (its id, folder, options as JSON, images and models as JSON: never a key), `ABOX_HOOK`, `ABOX_AGENTS_*`, `ABOX_ARCH`, `ABOX_PROVIDE_*`, for a harness `ABOX_SEALED_KEYS` (the names of the sealed provider keys, never a value) and, with Compose files, `COMPOSE_PROJECT_NAME`, `ABOX_BRIDGE` and `COMPOSE_FILE`; a backup or restore hook gets its folder, `/run/abox-hook/dump`, as its first argument |

Exit code 0 means success. Any other exit code fails the backup or restore that ran the hook, and the failure shows what the hook printed. A hook is a file named `NAME.ts`, `.mjs`
or `.js` (erasable TypeScript, `node:` imports and the tree's own files, nothing from npm; `ext validate`, `add`, `update`, the upgrade and the doctor refuse any other import, with its file and line: [the one import rule](#the-extension-contract)), or a script with a `#!` line that does not
name `node` (`node` is not on the box's `PATH`). abox refuses a binary.

The sandbox does not cover the following, and the consent says so: the packages' install scripts, which apt runs as root; any container the
engine starts under Docker access; what a service with network access sends out of the data it can read; the prepare commands and the
agents' services, which run at the agents' trust; and a kernel exploit.

### Its services

abox writes every unit from `services`; no unit file of a tree reaches systemd. A system service is `abox-<id>.service`
or `abox-<id>-<name>.service`, with a socket unit for each contract; `systemctl cat` shows the text: the hooks' sandbox
without the time limit and package database, `UMask=0077`, `KillMode=mixed`.

`type` is `Type=` (`notify`, or a `oneshot` that stays active), `restart` is bounded (5 starts in 5 minutes),
`timeout` is the start timeout and the health wait, `credentials` and `models` are encrypted credentials of the
extension's own, `delegate` is for an agents' service. No condition, path unit, dependency on another's unit or
`forking` can be declared.

- **The account** is never the manifest's choice. `as: own` (the default) is `<id>` with `DynamicUser=yes`, writing
  only `/run/<id>` and its state folder `/var/lib/<id>`. `as: root` is root in the same sandbox (elevated).
  `as: agents` is a user unit at the agents' trust. A harness's service is a system unit as the agents, started by its
  socket. An account or group named after an outside id belongs to that extension alone, or staging and apply refuse.
- **The network.** Without `network`, `PrivateNetwork=yes`. With it, the service reaches out but not the box's
  loopback, link-local, multicast or private addresses (the local network, containers, the box's own address), and
  nothing there reaches it. No key opens them. Two ways stay open: a private name server the box asks, on every port,
  and public IPv6 addresses.
- **Docker.** With `capabilities.docker`, hooks and system services get the root engine's socket (an `own` service
  joins the `docker` group).
- **Restarts.** A changed agents' unit restarts between runs (`/etc/abox/restart-owed`); a system one at once.
- **SIGTERM.** A root service must handle it: on systemd 257 and later it is PID 1 of its own namespace, where an
  unhandled signal is dropped, and each stop then waits 90 s.
- **Folders** named after the id belong to the extension. One that another owner made stops that extension's converge,
  and the doctor fails until you move it.
- **Bounds**: `system-aboxext.slice`, `MemoryMax=` the extension's `mem_gib` plus 25% (2G without), `TasksMax=512`. A
  Compose unit's bound does not cover its containers. The harness keeps the box's server limits, and the agents' user
  services have none ([the slice](architecture.md#the-extensions-slice)).

### Updating

`ext update` of a version tag moves to the newest tag above it (`git ls-remote`, with no credentials; a pre-release
only from a pre-release). A branch or another tag is fetched again, never the same version tag (use `--ref TAG`), and a
commit stays. abox checks the new tree as an add, and shows the manifest's diff, each hook and changed file, any change
of network or risk, and what the plan drops. A root-equivalent tree asks for its id. `--check` changes no tree; it
records `latest` in `source.json`, so `ext list` and the web show it without the network. A new requirement is added to
the config. The audit line is `ext.update`.

The replaced tree is kept until a later apply settles the extension, one per extension. `--back` applies it with the
same diff and consent, and keeps the one it replaced. Backups and snapshots do not hold it, and abox's own extensions
keep none. An edit of the config that drops an outside extension keeps its tree; only `ext remove` deletes it.

### The doctor

`abox doctor` adds `outside extension ID` lines: a tree changed since approval (a failure) or different from what was
applied, a manifest this release refuses, a gone tree, a namespace folder or account that the record does not own, a
failed last apply, and staged trees older than a day. `--fix` repairs the outside catalog's mode only. Each extension
also has a line per harness plugin (its entry imported as the agents) and a warning when its model no longer resolves,
beside its [checks](#checks-and-health).

### In the web UI

Configuration → Extensions shows each risk level, and for an outside one its source, digest and who added it. A
root-equivalent install or update is enabled only after you type its id. **Add from a git URL** needs a fresh login:
**Plan** stages the tree (`ext.stage`, the CLI's parser), and **Install** sends only the id and the digest of the tree
and the plan, so only that tree installs, within an hour and on an unchanged config. The audit names the URL's host and
ref, never the URL. The web adds no folder or zip. **Back up** and **Restore…** (`ext.backup`, `ext.restore`) need a
fresh login and use only the archives in `/var/backups/abox/ID`, with their `.sha256` checked; whole-box archives are
the CLI's. A failed apply that is only extensions' shows each and `extensions_failed`.

## The extension contract

What the engine does with any extension and enforces on it.

- **The manifest is strict**: an unknown, repeated or differently cased key is refused, and so is a control character
  in an option. Problems come all at once, each as `extension.json:LINE:COL: PATH: WHAT`. Anything beyond the
  extension's own namespace raises its [risk level](#the-risk-level). The only placeholders are the documented ones,
  and there is no logic.
- **The box builds nothing**: hooks and services run with abox's own Node (26), with no npm.
- **The entry.** A declaration with no command (an op or service without `run`, a check with a `name`, a data hook set
  to `true`) runs abox's runner (`runner/src/extmain.ts`), which imports `main.ts` or `main.js`, in the unit that the
  declaration writes. So it has no more privilege than a command.
- **No lifecycle hook.** An extension has no install, update or removal script. A root escape hatch would be the widest
  grant, and no check could read what it runs. A case that needs one needs a new declaration
  ([security](security-extensions.md#extensions)).
- **One import rule.** A shipped file imports only its own folder, `node:` modules, `import type` from `abox:ext` and
  absolute paths (`packages.npm`), so the tree works wherever it is copied. A lexer reads the imports, so it cannot
  see a computed `import(x)`.
- **The order of an apply**, per extension, dependencies first: the agents' folders, files, page and credentials; units
  and sockets; apt then npm packages; images (pulled before start, retried); packaged units; subordinate ids; start or
  restart; the agents' services; the health wait; harness plugins and skills; the agents' `PATH` and variables. Each is
  journalled before it acts.

### The Compose convention

`compose.yaml` at the root (no other name) makes a Compose extension. It implies, and a `services.ID` entry may
override field by field:

- `requires: ["docker"]` and `capabilities.docker` (root-equivalent); the images stay pinned in
  `capabilities.docker.images`, and the file names them as `${ABOX_IMAGE_NAME}`;
- the service `ID`: `as: root`, `oneshot`, `docker compose up -d --wait --remove-orphans`, stop `docker compose stop`;
  so such an id is 24 characters at most;
- a data folder for each bind source in `/var/lib/ID` or `/var/backups/ID`; any other bind is under a declared root
  data folder or `/run/ID`;
- `COMPOSE_PROJECT_NAME`, `ABOX_BRIDGE` and `COMPOSE_FILE` in every unit, hook and check, and `DOCKER_CONFIG` in the
  units. A service's `env` may not set the project, file or Docker config.

### The Compose scan

abox reads `compose.yaml` as text at every check. It refuses:

| Refused | Why |
|---|---|
| `include`, `extends` | content the scan does not see |
| `build` | runs outside the project; name a published image |
| `models` | a model runner on the host does the work |
| a volume that is `external`, `name`d, has `driver_opts` or a non-`local` driver | it can hold another extension's data or mount a host folder or share |
| `provider`, `develop`, `external_links`, `gpus`, `runtime`, `device_cgroup_rules`, `use_api_socket` (unless false), in services, jobs and `pre_start` | they reach the host |
| a file without [the networks block](#the-projects-network), any other network, or another key under `default` | the firewall knows containers by their bridge |
| `network_mode` but `none` or `service:NAME` of the file; `volumes_from: container:…` | leaves the project |
| `privileged`, `cap_add`, `devices`; `pid`, `ipc`, `uts`, `userns_mode`, `cgroup` set to `host`, `container:…` or another project's service | opens the host |
| `security_opt` but `no-new-privileges` and `seccomp:builtin` | removes the confinement |
| a bind or a `file:`, `env_file`, `label_file` outside the extension's root data folders; a `$` or a variable as a bind source; a path below another bind mount of the file | a value known only at run time, or a link to any host path |
| a `logging` driver but `json-file`, `local`, `journald`, `none`; `logging` with no driver or as a flow | the engine would send output where the firewall does not see |
| an image from a registry on the box or the local network (a private address, `localhost`, a name with no dot, `.local`, `.lan`, `.internal`, `.home.arpa`), or a variable as the registry but `${ABOX_IMAGE_NAME}` | the engine pulls it itself |
| `credential_spec` | the engine reads a host file |
| a published port not on `127.0.0.1` or `[::1]`: no address, `0.0.0.0`, `[::]`, a variable address, a long entry without `host_ip` | the root engine publishes on every address; use a [tunnel](#open-a-port-from-your-computer). `expose` is not checked |
| what it cannot read surely: anchors, aliases, merge keys, tags, tabs, a second document, multi-line quoted or flow values, a block scalar for a checked value, a checked key in a flow | the scan must not guess |

At an install, update or sync, abox starts nothing when a host path of the file is or passes through a symbolic link
below the data folder. A start by systemd at boot does not look. The scan filters what is clearly dangerous; it is not
a sandbox, because Docker access is root-equivalent ([security](security-extensions.md#extensions)).

### The project's network

Each `compose.yaml` holds this block, also when no service uses the network:

```yaml
networks:
  default:
    driver_opts:
      com.docker.network.bridge.name: ${ABOX_BRIDGE:?abox sets it}
```

`ABOX_BRIDGE` is `abx-` and 11 hex digits of the id's SHA-256. abox's firewall knows the containers by it: they reach
the internet and each other, but open no connection to the box, its published ports, other extensions' containers, or
any local, private, link-local or multicast address, and they cannot spoof a source address. The box reaches their
published ports. A `dns:` server at a private address does not answer them.

- **Docker 28 or later** is needed: an older engine asks a private name server from the container's network. abox
  refuses the install, a held package included.
- A project on another network is taken down once and started on its bridge; its volumes and data stay. A running
  container that is not the project's keeps the old network: abox changes nothing and names it.
- As root, the doctor checks each project's network.
- **A model on the local network** is refused for a Compose extension (Memory), by address or by name. One already
  installed with a public name that resolves there still applies, and the doctor fails.

### The Compose project

The project is `abox-ID`, and a removal takes it down. abox refuses a manifest command (`run`, `stop`, a check's) that
runs `compose` with another `-p` or `--project-name`, in any spelling, before the subcommand, and an unknown global flag
there. This covers only the declared words and is not a boundary: a script or program of the extension that calls
`docker compose -p …` is the author's responsibility, and that container outlives the removal.

### A published port in a command

`docker run`, `create` and `compose run`, `create` publish on every address with `-p`, `--publish`, `-P`,
`--publish-all` or `--service-ports`, and the root engine has no `daemon.json` of abox's. So abox refuses a manifest
command with one of them after the subcommand, the container's own arguments included. Declare `ports:` in
`compose.yaml` on `127.0.0.1` instead. What a shipped program runs is its author's.

### Data

`data.dirs` are `/var/lib/ID…`, `/var/backups/ID…` or `~/…`. The guide tells [what an author
declares](https://abox.my/docs/guide/data/). What the engine enforces:

- At every apply each root folder, and every level up to `/var/lib/ID`, is root's `0700`, or `0750` with the group `ID`
  that a package of the extension made. A service's state folder is systemd's.
- `data.owners` (uid 1 to 65533) makes a folder below `/var/lib/ID` `UID:UID` `0700`, never recursively; the levels
  above stay root's, so a host account with that uid cannot reach it. Not in a state folder, and no data folder below.
- `/var/lib/X` is allowed when `packages.apt` installs `X` or `X.*`, never one of abox's or the system's folders. An
  outside extension is refused when it exists already. A purge deletes it only when no package was there before.
- A restore stops the extension's units, runs the hook and starts them, also when the hook fails. `scheduled: true`
  adds the extension to the nightly backup, which else names it as left out.
- A `~/` folder is never inside abox's own paths, but for the harness's own `reserved_home`. Its hooks run as the
  agents, because the agents can put a link where the folder was
  ([security](security-extensions.md#data-in-the-agents-home)): each existing folder is bound into the sandbox, and nothing else
  of the homes.

### Checks and health

The doctor checks that every unit abox wrote and every `packages.units` entry is active, and asks each provided
contract's `/health`. `checks` add more: a `command`, or a `name` that is the entry's export. Each runs as a transient
unit (`abox-check-ID_N-PID`) in the data hooks' sandbox, with the data read-only, no network, Docker's socket only with
`capabilities.docker`, and 10 seconds by default, 30 at most. It needs root. Only an export can warn (the runner exits
3); a command's exit 3 is a failure.

**Reading the agents' files.** `reads` lists at most 4 `~/…` files. Root copies each (a regular file, at most 1 MiB,
never through a link) into its own folder and binds the copy read-only at the file's path, so the check never reads a
file that the agents swap in. No path may be in another harness's `reserved_home` or another extension's `~/.ID`. The
consent lists them.

### A page

A page is `page.ts` (or `page.js`), or a folder `web/` with an `index.html`; the manifest says what it may ask, as in
`"web": { "ops": ["ext.status"] }`. It is a tab of **Settings** titled with the manifest's `name`. Writing one is in the
[guide](https://abox.my/docs/guide/pages/).

- **Files:** `.html`, `.ts`, `.js`, `.css`, `.svg`, `.json`, `.txt`, UTF-8, at most 64 files and 1 MiB.
- **Types are stripped at placement** by the box's Node, as root under the permission model (no file, network or child).
  Only erasable syntax; an error stops before any file moves.
- **What it may ask:** abox's reads and the extension's own operations. Never an abox write (`ext.*`,
  `config.replace`, `config.restore`, `secret.import`), a stream (`abox.ask_stream` spends a model outside the run
  budgets), a callback or another extension's operation. `ext validate`, the engine and the web server each refuse.
  The exceptions are a harness's page: `harness.files_*` (only the harness that keeps the admin tree gets the writes),
  `provider.login` for its own `subscription` provider and `harness.signin` for itself. An operation goes through the
  web's session and rules, and a sensitive one needs a login of the last 10 minutes.
- **Served** from `/etc/abox/pages/<id>/` (root's) at `/x/<id>/`, with no session, because a page holds no secret. Its
  policy is `sandbox allow-scripts allow-forms`, `default-src 'none'`, its own scripts, styles and images only,
  `connect-src 'none'`, `X-Frame-Options: SAMEORIGIN`. So it has an opaque origin, no cookie, secret, `fetch`, window or
  inline script, and no reach into the UI. The server never runs a page.
- **The broker** (`web/src/lib/page-broker.ts`) answers only the frame, for `op`, `poll`, `handoff`, `openLink`, `copy`
  and the theme. `openLink` takes an `https` link with no user and opens it only after a dialog names the host; `copy`
  takes one plain line of at most 1,000 characters, while the admin's click holds
  ([security](security-extensions.md#extensions), [architecture](architecture.md#the-web-ui)).
- **The kit** is `/kit/abox.js`, `abox.css`, `tokens.css` and `icons.css`, the UI's own; its types are
  `web/kit/abox.d.ts`, and `runner/test/kit-reads.test.ts` fails when an official page declares a read it does not type.
- **Risk:** a page that may write is `elevated`. A page can send what its operations answer anywhere by navigating its
  frame, so declare only what it needs.

### Admin operations

`ops` declares what an admin may ask while the extension runs: from the CLI (`abox ext op ID NAME`), the web or the
extension's page. Writing one is in the [guide](https://abox.my/docs/guide/admin-operations/).

- **The consent** has a line per operation: read, write or callback, its credentials, what it seals and sets, a
  hand-off's origins and the network. A changed operation is a changed consent.
- **It runs as the extension, never as root.** The root helper finds it in the consented record and refuses when the
  folder is not the approved one. It runs in a transient unit (`abox-op-ID_NAME-…`) in the services' sandbox, with the
  listed credentials only, network only with `network: true`, and `timeout_s` (60 by default).
- **Effects are typed.** The answer holds only `result`, `seal`, `set` and `handoff`, 1 MiB at most. One miss refuses
  it all: a `seal` outside `seals`, a `set` outside `sets` or with a value the option refuses, a hand-off outside its
  `origins`, or a secret argument (4 bytes or more) outside `seal`. The helper then seals, writes the options and
  applies once under the lock. The audit holds the arguments but secrets, and none of a `sensitive` op's.
- **Logs are redacted, the answer is not.** stderr shows a secret argument (8 bytes or more, raw or JSON) as
  `<secret KEY>`, not other encodings. An operation must not print its secrets.
- **`test`** must be a plain read. `abox auth test` and the install run it
  ([guide](https://abox.my/docs/guide/admin-operations/)). The install does not seal a `--credential` that it rejects.
- **Refused for every extension:** root, another extension's or abox's credentials, config or options, an `ext.*`
  write, a stream, a callback asked outside the hand-off route, an `http:` or wildcard origin, a shell in `run`, more
  than 16 operations, and an id that starts one of abox's operations.
- **The web** reads `/etc/abox/ext-ops.json` (root's, no command, no secret) and asks only a page's declared
  operations. A hand-off's form is kept 15 minutes; the helper adds a one-time `state`, and the callback
  (`/api/handoff/callback`, no session) is matched by it and passes `{code, kept}`, never the state.

### Commands and guided setup

`commands` adds one word, `abox WORD [VERB]`, and `setup` a guided `abox ext setup ID`
([the keys](https://abox.my/docs/reference/manifest/#commands)). They add no power: each verb and step is something
`ext op` can do. The consent shows both.

- A word runs on the box (`sudo abox WORD`) or from a client, which asks the box's words. An argument `app_id` is
  `--app-id`; a `files` flag is read on the person's machine, checked, sent on stdin and named for deletion.
- A verb may not be `help`, a flag not one of abox's own, and a word not a command, harness, alias or another
  extension's id or word. No project may be named after an installed word.
- A setup asks `choose`, runs the choice's steps (`show` a read; `op`, with `ask`, `files`, `retry`; `handoff`, the
  web's form), offers to add `person` to the people list (yes by default, never without a terminal) and shows `then`.
  `question` is asked at the end of an install when the box says the extension is not connected.
- `extensions/github/extension.json` is the example: the word `github` with `setup`, `app` and `token`.
- The web's **Operations** button builds a form from an op's `args`. `abox web --open
  '/config/extensions?op=ID.NAME&ID.NAME.ARG=VALUE'` opens it filled, only from the login link; a secret never comes
  from a link and nothing runs until Run.

## Writing an extension

The [extensions guide](https://abox.my/docs/guide/) is the author's page, and `examples/` holds three small ones.
In this repository, an extension's tests are in its `test/`: `bash tests/fast.sh runner:github/ops` runs one. After a
change under `contracts/`, `node scripts/dev/kit.mjs` rewrites each official extension's kit. The official
extensions are tested to work copied out of the repository (`cli/internal/ext/outsidetree_test.go`).

### The rules every extension meets

The per-key rules are in the [manifest reference](https://abox.my/docs/reference/manifest/). The engine adds these, for
abox's own extensions too:

| What | Rule |
|---|---|
| id | never one whose names cover abox's own (`secrets`, `gh`, `llm`, `provider`, `run`, `clone`, `hook`, `bind`…); in abox's catalog it is the folder's name |
| names | units `abox-<id>[-<name>].service`, agents' `<id>[-<name>].service` (none for an id `dev-…`), credentials `<id>_<name>`; no two extensions declare the same unit, credential, file, skill, MCP server or plugin, or a path in another's `~/.ID` |
| service commands | 1 to 64 words, quoted, no control character; the first a plain absolute path, `{{node}}` or `{{ext.dir}}/FILE`, never in abox's tree or state but the extension's own `tools/` and `ext/` |
| file modes | four octal digits, `0` first, not writable by others; root files only under `/etc/abox/ext/<id>/` or `/opt/abox/tools/<id>/` |
| service variables | not `PATH`, `HOME`, `CREDENTIALS_DIRECTORY`, `NOTIFY_SOCKET`, `LD_*`, `LISTEN_*`, `SYSTEMD_*`, `ABOX_*`, `COMPOSE_PROJECT_NAME`, `COMPOSE_FILE` |
| home paths | never abox's own in the agents' home (units, `~/workspace`, `~/.ssh`, shell files) or a harness's `reserved_home`; data dirs never abox's own or another extension's |
| agents' variables | not `PATH`, `HOME`, `USER`, `SHELL`, `BASH_ENV`, `ENV`, proxy and CA variables, `LD_*`, `ABOX_*`, `NODE_*`, `BUN_*`, `GIT_*`, `XDG_*`, or a harness's or repo host's `env_prefixes` |
| credentials | `generate: hex32` or `supplied: true`; `unless_data` at or below a root data folder, never with `supplied` |
| skills | NAME lowercase words and dashes, 64 at most, unique; an outside one holds nothing like a credential |
| `install.json` | only the release's ids; `ask` and `about` one line of 160 |

An outside extension also: its id is not one abox ships, `abox-*`, or a folder name that systemd or the system keeps
(its hooks and services get `/run/<id>`); no folder, account, group or sealed credential of that id exists that it does
not own; root data dirs are `/var/lib/<id>…`, `/var/backups/<id>…` or a package's `/var/lib/X`; the agents' path is
`/opt/abox/tools/<id>/…` or `~/…`. Every file is UTF-8 with no NUL but the [icon](https://abox.my/docs/guide/model/#the-icon),
which is required; hooks, run files and `compose.yaml` are 256 KiB at most, and other large or minified files are
flagged. A binary is a `files` download pinned by SHA-256 per architecture.

**The secret scan** of an outside extension's skills is the one of an agent's pushes: 378 rules (abox's, Titus's from
Nosey Parker and Kingfisher), with keywords, an entropy floor and placeholder words (`example`, `xxxx`, `your-`…) that
drop a find. A test holds the first-party skills to it.
