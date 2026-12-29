# Architecture

How the box is built. The daemon that runs the work is in [agentd](agentd.md), and why each boundary exists is in
[security](security.md).

abox has two modes with the same harnesses, repositories, values and git access. In **autonomous mode**, agentd drives a
run from a trigger to a draft pull request, and the agents work as the agents' account. In **direct mode**, a person
drives the harness in a session, as the person's account, and agentd takes no part. Their pushes go through the
[git gateway](#the-git-gateway).

| Part | Code | Section |
|---|---|---|
| Accounts and paths | `cli/internal/box`, `life` | [accounts](#accounts-and-privileges), [paths](#paths) |
| The record of what abox made | `box/instance.go` | [instance manifest](#instance-manifest) |
| Configuration | `apply`, `configsync`, `box/configtype.go` | [configuration flow](#configuration-flow), [the core's units](#the-cores-units) |
| Credentials and git | `creds`, `proxy`, `gateway` | [credential flow](#credential-flow) |
| The daemon | `runner/src` | [agentd](agentd.md) |
| Web UI and admin helper | `runner/src/web`, `cli/internal/ops` | [web UI](#the-web-ui) |
| Extensions and contracts | `ext`, `engine`, `contracts/` | [extensions](#extensions), [contracts](#contracts), [Memory](#memory-an-extension-like-the-others) |
| Install, upgrade, commands | `life`, `sys` | [install flow](#install-and-uninstall-flow), [trust boundaries](#trust-boundaries) |

Go packages are under `cli/internal/`.

## Accounts and privileges

| Account | What it is |
|---|---|
| Admin | any `SUDO_USER` or `--admin-user`, uid ≥ 1000, with sudo |
| Service (`abox`, `abox-2`…) | uid ≥ 1000, no password, nologin, own group; home `0750`; user units; marker GECOS `abox-service-account` plus `/etc/abox/instance.json` |
| Agents (`<account>-agent`) | the harness servers and their agents; no credential, no sudo |
| Person (`<account>-dev`) | the person's sessions and pushes |
| Web (`<account>-web`) | the web server; system account, no home, own group |

Linger is on for the service and agents' accounts, so their user managers (the agents' runs rootless Docker) run without
a login. The installer refuses to guess the admin, and never adopts an account without both its marker and the record.

### The person's account

`abox-dev` is for direct mode. Every install and upgrade makes it: no password, nologin, own group only, no
supplementary groups, no linger, marker `abox-dev-account`, home and `work/` `0750` with no ACLs (an ACL is a doctor
failure). Uninstall removes it with its home unless `--keep-account`.

The harness units, the workspace helper, agentd and the web server hide `~abox-dev` with `InaccessiblePaths=`. The agents'
user manager and a plugin's import rely on file permissions. The manager has a drop-in of its own
(`user@UID.service.d/abox-wall.conf`) that hides every harness's files, the units' credentials and cron's spool.

A session is a transient unit `abox-dev-session-HARNESS-RANDOM` with its own sandbox: it writes only its home and sees
neither the agents' home nor the admin's. A harness's `session` block may declare a server of the person's own
([harness drivers](harness-drivers.md#the-persons-session)): OpenCode does (`abox-dev-opencode.service`,
`127.0.0.1:49384`, stopped 60 minutes after its last session by a timer), Claude does not. Root makes its password at the
first session after a boot. Each harness has a session layer (`/etc/abox/<id>/session/`) that merges after the box's
configuration, makes the session ask before acting, and is read by no run. A daily timer cleans `work/`'s `scratch/`
folders ([operations](operations.md#the-persons-sessions)).

Each account has its own toolchain. An extension's `agents.path`, `env` and `dirs` apply to the agents' account and the
person's (`"person": false` keeps them to the agents'), resolved with each account's home and uid. Nothing the agents can
write is on the person's `PATH`. A service `as: agents`, the subordinate ids and Docker's group stay the agents'.

## Paths

Every file, its writer and its reader are in [reference](reference.md#files-and-units). The main places:

| Path | What |
|---|---|
| `/opt/abox/` | the tool tree, root's: `bin`, `config` (run prompts in `config/prompts/`), `contracts`, `extensions` (the catalog), `runner`, `web`, `node`, `systemd`, `tools/` (pinned binaries), `<id>/` (an extension's npm pins). `/usr/local/bin/abox` links into it |
| `/etc/abox/` | `instance.json`, `config.json`, `extensions.json`, `STANDBY`, `restart-owed`, one folder per harness, `prompts/`, `pages/`, `repo-env/`, `proxy/`, web login grants |
| `/etc/credstore.encrypted/abox-*.cred` | sealed credentials |
| `/var/lib/abox/` | root's state: retained list, probes, upgrade snapshots, outside extensions, the skills store, config sync |
| `/var/lib/abox-web/` | the web account's index and used links |
| `~abox/.local/state/abox/` | agentd's state: `state.json`, `status.json`, `runs.jsonl`, `trails/`, `decisions/`, `handoffs/`, `idle`. The web account reads the state folder, ledger, status and trails through the group |
| `/var/backups/abox/`, `/var/log/abox*`, `/var/lib/hindsight` | backups, audit and gateway logs, Memory's data |
| `~/.abox/`, `~/.abox/state/BOX/` | the admin's configuration, admin tree and prompts; the client's sync records |
| `/run/abox-svc/`, `/run/abox-control/`, `/run/abox-admin/` | the providers', control and admin sockets |

Unit files are templates: every account-specific value (`User=`, `HOME`, `PATH`, paths of credentials) is substituted
from the resolved account and install paths, so nothing is tied to `/home/abox`.

## Instance manifest

`/etc/abox/instance.json` records everything abox made, each record tagged with its provenance. **Uninstall trusts only
this file.** It is one Go type (`box.Instance`):

```json
{ "schema": "abox/instance@1", "schema_version": 1, "install_id": "uuid", "created_at": "…", "updated_at": "…",
  "admin": {…}, "account": {…}, "agent_account": {…}, "dev_account": {…}, "web_account": {…},
  "paths": [], "files": [], "admin_files": [], "units": [],
  "secrets": { "key": "tpm2|host", "items": [] }, "web": {…}, "service_reset": {…}, "packages": [], "apt_sources": [],
  "repo_secrets": […], "defaults_added": ["github"], "upgrades": [],
  "extensions": { "ID": { "v": 3, "origin", "version", "options_hash", "status", "digest", "manifest": {…}, "journal": [] } },
  "journal_n": 3, "core": { "units": {…}, "harness_restart": {…} } }
```

It is **read strictly**: an unknown or duplicate key, a key in another case, a wrong type or trailing text is an error
that names the key, and nothing is ever read as empty. When it cannot be read, uninstall and upgrade change nothing, the
doctor fails, status shows `invalid`, and the credential store, the engine and `web enable|disable` stop. One store
(`sys.InstanceFile`) writes it, atomically (temp file, sync, rename, `0644`), and each journal step is written before it
acts. abox never removes what is not recorded. The extension record and journal are in
[extensions](extensions.md#the-record-and-its-journal). `core.units` is what each core unit last started or reloaded with
and what an apply owes it; `core.harness_restart` the files each harness's render named; `defaults_added` the defaults
already added, so an admin's removal sticks.

## Configuration flow

```
admin edits ~/.abox/config.json, prompts/ and DIR/ (a harness's admin tree)     (no sudo)
  abox config edit | harness files | repos | ext add ...   lock, checks, then sudo abox config sync
  abox config sync
    1 compare the admin's files with the deployed /etc/abox/ against the last sync, per file; back up what moves
    2 the apply, under the apply lock (flock on /etc/abox), even when nothing moved:
        validate; each harness's render and then smoke export on the candidate (a refusal deploys nothing)
        write config.json atomically, copy DIR/ and prompts/ (staged, swapped), write the harnesses' answers
        converge extensions (install, update, remove), then the skills store
        settle the core's units (restart, reload or nothing)
```

**Config sync** (`cli/internal/configsync`, `cmds/config`): the set is `config.json`, `prompts/**` and `DIR/**`. A plan
(`syncstate`, shared with `skills sync`) has a sha256 manifest per side and for the last sync, conflicts settled by
`--prefer` or a question, and backups. `config.json` changed on both sides is merged three-way per key
(`configsync.MergeConfig`); a value changed differently on both is a conflict named by its dotted path. From a client,
the box's side is its admin tree, so a change made there and not applied settles in one sync. The client calls the box's
hidden `config state` and `config write` as root. `config.write` holds the admin file's lock and the apply lock, refuses a
change planned on a stale state, reads and removes the admin's files through a handle that refuses links, refuses names
outside the set and files over 4 MiB, restores them if the apply never started and records the deployed set. Every sync
calls it, so a sync with nothing to move still converges the box. `status` carries `sync.config` and `sync.skills`
digests, from which the client prints a notice.

**The schema** rejects unknown keys at every level with a JSON path. `box.Config` is the one typed value
(`box.ConfigFrom`), with `box.Validate` the validator, held with the runner's `parseConfig` to
`cli/testdata/config-vectors.json`; its field tags are the only key table, a number keeps its text and object keys keep
file order. Writers edit the document through `box.ConfigDoc` (one named edit per change), so the admin's order and numbers
stay. agentd's reload keys (`apply.AgentdKeys`) are held to the runner by a test and fixture. Secrets never appear in this
file ([every key](reference.md)).

**`status.json`** is one type on each side (`StatusDoc` in `runner/src/status-types.ts`, `box.StatusDoc`), held by the
golden `cli/testdata/status-doc.json`. The Go read refuses an unknown key or wrong type, so a version mismatch shows as
`unreadable` with a warning naming the key. `apply.RunsInFlight`, which decides whether a restart waits, reads it
leniently on purpose: a strict refusal would count no run and restart under them.

**The harness's files** are checked by its own `render` and `smoke` exports ([harness drivers](harness-drivers.md#render))
before the core writes them.

**The admin tree** is the admin's own files for a harness, declared by the manifest (`provides["agent-harness@1"].admin`:
a folder and kinds). A box has one: the default harness's, or the first other installed one that declares it (OpenCode's
kinds are agents, commands, plugins and `opencode.jsonc`; Claude declares none). The core knows no kind: `adminfiles.Tree`
reads the manifest and the checks are the harness's `render` ([the admin tree](harness-drivers.md#the-admin-tree)). Every
render checks the deployed copy. There is no skills kind.

**The skills store** `/var/lib/abox/skills/store/` (root's, read-only to the agents) holds the box's skills for every
harness. The agents' units bind it on `.agents/skills/` (an empty mount point of root's; `-` skips a missing store, and
the doctor fails). The agents' user units have no bind. abox ships two skills of its own (embedded, for `ask`'s context
and `skills export`); a run gets a skill only through `abox skills add` or an extension. A client checks a skill (name
rule, front matter, 200 files and 1 MiB, plain files) and sends it to root, which checks again, backs up what it replaces,
writes beside the old copy without following links, renames it into place and records it in the manifest. A write planned
on a changed store is refused. After extensions converge, `apply.ConvergeSkills` puts in `skills/NAME/` as `ext:ID` and
drops those of removed extensions; a name an admin skill holds refuses the extension
([operations](operations.md#skills)).

**The prompts** the admin may override are seven (`box.Prompts`): `run/triage`, `run/build`, `run/correct` and the agent
bodies `lead`, `builder`, `reviewer`, `triage`. Run templates apply to every harness; bodies to OpenCode (Claude reads its
roles from `/opt/abox/config/roles/`). The apply checks names, text, placeholders and no front matter, then deploys to
`/etc/abox/prompts/`, with each override's base so the upgrade can say which defaults changed. agentd reads a run template
from there if it is a regular file, per run, so a changed template restarts nothing
([operations](operations.md#prompts)).

## The core's units

The harnesses' units, agentd and the web server follow an extension service's rules: each declares what it reads at
start and at reload, and one decision restarts, reloads or leaves it (`apply.Units`, `coreunits.go`; the table is
`ext.CoreUnitsFor`). A harness's unit is its extension's service (`ext.HarnessUnit`), started by its socket at the first
request and ending after 60 minutes idle. agentd starts after the harnesses' sockets; the web server after the default
harness's unit. Both learn the default harness from `ABOX_HARNESS_UNIT` and `ABOX_HARNESS`.

| Unit | Runs use it | Restarts on | Reloads on |
|---|---|---|---|
| default harness | yes | `file:provider-env`, then its render's `restart` paths (Claude names none, so its whole folder; OpenCode: `ask`, `commands`, `opencode.jsonc`, `plugins`) | |
| agentd | no | `unit`, `credentials` | `config:agentd`, `capacity:agentd`, `file:provider-env`, `providers` |
| web server | no | `unit`, `credentials` | |
| other harness | its own runs | `file:provider-env.<id>`, then its render's `restart` paths | |

An input is hashed: `unit` (the rendered text, and its socket's; a change of the slots changes the memory, CPU and task
limits written there), `credentials` (their ciphertext), `file:P`
(`/etc/abox/P`), `config:agentd` and `capacity:agentd` (the values agentd reads), `providers` (the sorted sockets'
paths). The server reads agents' files per session and Claude its roles per session, so neither is an input, nor is the
skills store. A runtime swapped under an unchanged `plugins` entry is not imported again, so the swap owes a restart.

**One decision** (`SettleCore`), after the apply's steps, per unit in `CoreUnitsFor`'s order: restart if a restart input
changed or one is owed; else reload if a reload input changed or is owed; else nothing, except that agentd reloads after
the default harness restarted. A unit with no record is compared with the box as the apply began. A stopped web server
or harness is not restarted: its socket starts it. A failed apply, restart or reload leaves `owed`, and the next apply does
the work. `doctor --fix` asks the same function without waiting for runs: it restarts an inactive or hung agentd or web
server, and starts a harness's socket. The plan prints one line per unit with its reason. Code that starts or restarts a core
unit outside this path calls `RecordCoreUnit`; a start abox did not make (systemd's own, an admin's) is not recorded, and
costs one restart too many at most.

The jobs of an apply hang off one `apply.Box` (`Config`, `Harness`, `Units`, `Creds`), each pointing back to it. Never copy
a `Box` by value, because the copy's jobs would go on working on the original: `Box.Clone` makes a copy with its own.

### agentd's reload

`ExecReload=/bin/kill -HUP $MAINPID` with `RestartForceExitStatus=SIGHUP`. The wrapper execs Node with tsx's loader so
agentd is the main process. `apply.(*Units).Reload` runs `systemctl reload` (starting an inactive agentd; a refused reload
falls back to one restart) and polls `status.json`'s `reload` every 250 ms. Only an answer at or after the signal counts,
and only with the digest of the bytes abox expects (`apply.ReloadDigest`, vectors in
`cli/testdata/reload-digest-vectors.json`), so an answer made without one input is no answer. An `error` fails the apply
and owes the reload; no answer in 30 s does one restart. What agentd does on it is in [agentd](agentd.md#its-reload).

### Restarts owed to 0 runs

A unit the runs use (the harnesses', and every extension service `as: agents`) restarts only when no run is in flight,
that is when `status.json` shows none holding a session (every phase but `waiting`) or agentd is not active. For a harness
that is not the default, only the runs on it count; once its restart is owed, it waits until no run is in flight on any
harness. Else the restart is owed: the unit goes on with what it has, root lists it in `/etc/abox/restart-owed`
(`{"units":[{"unit","as"?,"reason","at"}]}`), and agentd queues new requests with `restart-owed` and starts no waiting
run. At the end of an idle tick off standby, agentd writes `status.json` then `idle`; `abox-restart-owed.path` starts a
root oneshot that, under the apply lock and trusting neither file, removes the signal and restarts only what is listed,
with no run in flight: the agents' units, other system units, the default harness (waiting for OpenCode's port), then
reloads agentd. An idle harness is not started. A failed one stays listed and agentd rings again. A file that is not
this JSON counts as the default harness's. First starts and removal stops are not deferred. An upgrade is refused while
a run is in flight. On standby an owed restart waits ([security](security.md#host-and-runtime-boundary)).

## Credential flow

```
TTY / --secret-file / --credential / generated
   -> systemd-creds encrypt -> /etc/credstore.encrypted/abox-*.cred
        -> unit LoadCredentialEncrypted= -> /run/credentials/<unit>/<name> (tmpfs)
        -> transient probe unit (abox probe llm): prints pass/fail only
```

A value is never echoed, in argv or in a file abox writes. No script calls `systemd-creds decrypt`: systemd decrypts when
it starts a unit. Rotation seals a staged file, probes it, then replaces the live one. Who may read what is in
[security](security.md#credential-handling).

- **The server password** is OpenCode's generated credential (32 random bytes), made when the extension is added and
  never rotated. Only `abox-opencode.service` loads it; agentd and `abox run` hold no copy and the server masks it.
- **Provider keys** are sealed one by one (`provider_<id>`) and exported to the server under that provider's catalog
  variable names, mapped in `/etc/abox/provider-env` (and `provider-env.<id>` for another harness). A unit loads a
  line per provider that a model uses and has a key, because systemd refuses a missing file. Each harness loads its own
  models' keys; agentd loads all, only to redact exact values, and deletes the variables from its environment. A service
  that lists a model (Memory) loads that model's one key.
- **GitHub credentials** live only in the `github` extension. Only its service and its own admin operations (transient
  units) read them; `set_token` and `set_app` test before sealing. The core has no GitHub code: `auth status` lists all
  sealed credentials and `auth test` runs each extension's `test`. For each git operation agentd asks `POST
  /repo/credential {slug, use}` on the provider socket and gets an App installation token for that repository only, or
  the token.

**Repository secrets.** `abox secret set` reads the value on the client and pipes it to the box's hidden `secret put`,
which seals it and writes a placeholder into the repository's env file. Only `abox-secrets-proxy.service` loads the
secrets and the box CA's key. It is a dynamic user that serves the agents' and person's accounts only, on
`127.0.0.1:49382`:

```
command (placeholder + proxy env) -> CONNECT host:443 -> proxy (checks caller's uid)
    bound host:   TLS from the box CA (name-constrained), placeholder -> value in headers, TLS to the host
    other host:   blind tunnel
```

The env file reaches agents' commands through abox's OpenCode plugin (by working directory), setup and test commands
through the `env` of `validate` (reserved names refused), a person's OpenCode session through its own copy of the plugin,
and Claude through `abox-env.sh` (`CLAUDE_ENV_FILE`). agentd masks the plain values ([secrets](security.md#repository-secrets)).

### The git gateway

The gateway lets the person's account fetch and push the configured repositories with no credential of its own; the
credential stays with the repository host's extension. It never accepts a push to a default branch or a tag.
`abox-gateway.service` runs the box's binary as agentd's account in `abox-repo-host-1`, with the proxy's sandbox and
network access, on the listener `abox-gateway.socket` hands it (`127.0.0.1:49383`; other ports: OpenCode `49380`, web
`49381`, proxy `49382`, person's OpenCode `49384`, ask `49385`).

```
abox-dev's git -> http://127.0.0.1:49383/OWNER/REPO.git -> gateway -> the host's credential (repo-host@1) -> the host
```

Each request is checked: the socket's owner (from `/proc/net/tcp`) is `abox-dev` (else 403); the secret is in Basic auth
(none 401, wrong 403; `abox-agent` has neither); the path names a configured repository (else 404). It passes git's smart
HTTP upstream with a credential (`fetch` or `push`) that never reaches the caller or a log. A push's commands are read
first: a tag, a ref outside `refs/heads/` or the default branch in any case refuses the whole push, with git's own `ng`
report. The host's messages pass through. `POST /abox/draft {slug, head, title, body}` opens a draft (same checks; an open
one for the branch is returned with `existing: true`); `GET /abox/access/OWNER/REPO` says what the credential may do. One
line per push, draft and access read goes to `/var/log/abox-gateway/gateway.jsonl`, with no secret. Install and upgrade
make the secret, sealed for the unit (`abox-gateway-secret`) and in `~abox-dev/.git-credentials` (`0600`); root keeps a
fingerprint so the doctor can compare without printing
([operations](operations.md#the-persons-account-and-the-git-gateway)).

## The web UI

```
agentd writes: runs.jsonl (ledger, never pruned), trails/, status.json  (group-readable)
abox-web.socket  root's, holds 127.0.0.1:49381 and hands it over, so the port is never free
abox-web.service as abox-web: no credential, one writable directory
  observe/  reads those, derives index.sqlite (full-text search) in /var/lib/abox-web; no HTTP, no login
  web/      login, Host and Origin gate, headers, JSON API, each request's proof, static files
    POST /api/ops/<op> -> one JSON line -> /run/abox-admin/socket -> abox-admin@.service (root, per connection)
                          a fixed catalog of ops -> STANDBY, control socket, admin.jsonl
  /opt/abox/web   the built UI, root's, read on every request
browser: ssh -N -L PORT:127.0.0.1:49381; login by a link only root can mint
```

The UI is a static app in `web/`, built by `scripts/build.sh`; its types come from `runner/src/observe/types.ts`, so API
and UI cannot drift, and its design tokens from `cli/internal/look/tokens.json`. Three of the accounts take part: the
service account runs agentd, the agents' account the harnesses, the web account the server. None holds a GitHub
credential. The web unit alone adds the service account's group (`SupplementaryGroups=`), so the web account reads the
ledger, status and trails and nothing else of agentd's, and never writes them; agents' and person's homes are hidden from
it, and a test fails on a write outside `/var/lib/abox-web`.

**The operations layer** (`cli/internal/ops`). Every write a face offers is one operation: typed arguments, no prompt, no
output of its own, its own result, **audited after it ends** whatever the outcome. CLI verbs and the admin helper call the
same ones, and a CLI flow writes its own audit line (`flow.Env.Audited`). The layer holds credential, provider, model,
config, repos, projects, people, secret, ext, limits, prompts, harness, skills, standby and task operations.
`web/ops.ts` lists what the web may ask; `CLIOnly` ones (`session.*`) the helper refuses. A write to configuration,
credential, model, skill or extension runs under the apply lock; a change to the admin's file is planned first
(`apply.Plan` with a digest) and applied only with it, holding that file's lock, keeping ten versions. Every probe is
recorded in `probes.json`. Packages `creds`, `repoflow`, `extflow`, `adminfiles` and `ops` do not import the command
framework: they take a `flow.Env` (`extflow.Env`), and `internal/layers` enforces the order.

**The admin helper** is the hidden `admin serve` in `abox-admin@.service`, one process per connection (`Accept=yes`), one
JSON line in (version, id, operation, arguments, actor's session digest and login time) and one out (`ok` and `result`,
or `error` with a kind; a stale plan's `conflict` carries the new plan and digest). The socket is root's and the web
account's group, `0660`, and the helper answers only a caller whose unit is `abox-web.service`. It knows a fixed catalog
(the web server's allow-list is generated from it), decodes arguments strictly, refuses a sensitive operation whose login
is older than ten minutes before reading them, and repeats only a known operation's id and name.

**Writes.** `POST /api/ops/<op>` checks, in order: content type (415), `Origin` (403), cookie and proof (401), the
allow-list (404: the core catalog plus the extensions' rows of `ext-ops.json`), the page rule (403), a fresh login for a
sensitive one (403 `fresh_login`), then the helper. A long one answers 202 with an id only that session may poll. At most
four run at once (429), 64 ended ones are kept, and a plain read marked `CacheFor` is served again. Reasons: [security](security-web.md#the-web-account-and-the-admin-helper).

**Ask abox.** `abox ask` is the operation `abox.ask_stream` (a stream, read only, 300 s, no fresh login); on the box it
runs in process, from a client as `admin op` over ssh, and the web uses `POST /api/stream`. The request goes on standard
input, never a command line. It builds context from the binary's skills and an allow-listed read of the box (identifiers,
states, numbers), picks `--model`, else `models.abox`, else `models.default`, and asks the harness's `/ask_stream`
(150 s), which keeps to abox's subjects. One audit line holds model, cost and the count of masked values, never text; an
ask is not counted in budgets. The text is masked as it streams (`mask.Stream`): always the masked prefix that the rest
cannot change. A complete line is masked as a line; PEM blocks are held to END, `KEY=` lines until three or the end. At
64 KiB the answer is cut and unpriced. The caller going away cancels it.

**Proposals** (`ops.Proposals`). From a successful answer: a closed fenced block holding one `abox` command, parsed with
the CLI's parser, or a whole `SKILL.md`. Each becomes `{kind, command, op, args, summary}`, at most three. The CLI and the
web's Review run the operation's `plan` step, show it, and `apply` with its digest after a yes. `Actor.Ask` marks them
(`via: ask` in the audit), the web accepts `X-Abox-Via: ask` only for an op that says `proposed`, and `ops.Do` refuses an
unproposed one.

**Streaming** (`Op.Stream`: `journal.follow`, `abox.ask_stream`, client-only `box.glance`). A beat after 15 s of silence; a
closed peer ends it at once. `GET /api/stream/<op>?args=` serves SSE, `POST` for `Op.Body` with a write's checks. At most
4 streams, 2 per session, each checked against its session at every line. The page never reconnects, so no question is
asked twice. The journal is read with `journalctl -o json` and masked in the helper (`cli/internal/mask`, Go form of
`runner/src/mask.ts`).

**Stop and retry** go through agentd's [control API](agentd.md#the-control-api) by `task.*` and `sources.skip`.

**The page rule.** An extension page's requests carry `X-Abox-Page: <id>` (set by the UI's broker; without it a request is
the UI's own). The server allows only an operation the page declares in `web.ops` that is its own extension's or a read of
the core's; no page asks a stream. A harness's page may also write the admin tree, seal its subscription
key and read its own sign-in ([the full rule](extensions.md#a-page)).

**The browser hand-off** (the GitHub App's creation). An operation with a callback (`ops.Op.Handoff`, or an extension's
`handoff`) starts with `return_path` `/settings/x/<id>`; the web server keeps the flow in memory (one, 15 minutes),
serves its form to that session, and takes `GET /api/handoff/callback?code&state`, the one route with no session (a
`SameSite=Strict` cookie never comes, so the one-time state matches). The callback operation runs as the session that
began it, gets the code and what it kept but never the state, and the App's key never reaches the web server
([security](security.md#the-github-app)). The web code has no word of GitHub, and a test keeps it so.

**Extension pages.** `GET /x/<id>/PATH` serves `/etc/abox/pages/<id>` with no session, through the UI's static reader,
under its own CSP (`sandbox allow-scripts allow-forms; default-src 'none'; …; connect-src 'none'`) and `X-Frame-Options:
SAMEORIGIN`. `/settings/x/<id>` frames it in a sandboxed iframe, and the broker (`web/src/lib/page-broker.ts`) answers
only that frame: `op`, `poll`, `handoff`, `openLink` (https, confirmed), `copy` (on click) and theme
([security](security-extensions.md#extensions)). The page kit is `web/public/kit/`.

**Several boxes.** The server accepts a loopback `Host` on any port and names its cookie after the box's install id
([client](client.md#the-web-ui)).

**What the pages record.** The delivered diff is made after the secret scan and before the commit, masked per file, cut at
256 KiB and stored as `trails/<run_id>.diff`. A ledger line carries at most 64 sessions and 200 paths, `status.json` 16
agents a run. The index has `INDEX_VERSION` and is rebuilt from the ledger when it differs. Control, interpret and
explore lines are no run. The `blocked` line holds reason, class and recovery steps. A run is named by its last 8 hex
digits. `GET /api/runs/:id/diff` opens `O_NOFOLLOW` and masks again. Shapes are in `observe/types.ts`.

## Extensions

An extension is a folder of the catalog (`/opt/abox/extensions/<id>/`) with a manifest `extension.json`, strictly checked
([manifest](https://abox.my/docs/reference/manifest/)), and its payload. One privilege model covers abox's own and outside ones: **the manifest
declares, and abox writes every unit and filters.** `Manifest.Risk` computes the level (`low`, `elevated`,
`root-equivalent`) for consent; `ext.Check` refuses what is clearly dangerous at validate, staging and every load; the
Compose scan reads `compose.yaml` as text and fills in the unit, Docker capability and data folders. The verbs are in
[extensions](extensions.md).

**The engine** compares the config's `extensions` with the record and plans `install`, `update` (new version, changed
files or options, a failed apply, a missing resource or changed unit inputs) or `remove`. It installs in dependency order
and removes in reverse. Each step checks the real state and records what it made; the plan's digest covers each folder's
digest, so a change between plan and apply makes it stale. Above `apply`: `life` (lifecycle), `engine` (the engine, data
hooks; imports nothing from `life`) and, below both, `hostpkg` (apt and pinned npm tarballs).

**One install:** the agents' directories; files (pinned by sha256) and the page; credentials; system units (written, not
started); packages (apt first, then npm pins checked by sha512 into `/opt/abox/<id>/`); images (retried, before services,
because hooks have no network); packaged units and subordinate ids; start; health wait (`GET /health` per provided
contract every 2 s, up to the service's timeout; a 401 `auth` counts as up with its hint); harness plugins (fetched,
checked, imported as the agents, swapped in last); skills and the agents' `PATH` and env; the generation sweep.

A model is resolved by `box.SelectModel`, and a plan with a model that cannot run is refused. `ext.RenderUnits` writes a
unit from the declaration with the sandbox of `ext.SandboxOf`, which depends only on the manifest and the host, so
adding or removing another extension changes no unit. `refreshSandboxes` renders all again for host changes. The catalog is
read from the installed tree, never a temporary source. Data hooks, a doctor's command check and an op run in that
sandbox as transient units, hooks bounded at 30 minutes; one for folders in the agents' home runs as the agents, on a lent
folder or copy. A removal runs the final backup, undoes the journal and keeps data folders until a purge; it reads the
manifest from the record.

**The record** (`"v": 3`) keeps the applied manifest, folder digest, previous manifest, unit inputs and the **journal** of
every effect (`ext/journal.go`: each kind's inverse, when it runs and its order). Entries are written before the step
acts, and inverses are idempotent. After a successful converge only, a sweep undoes older generations; one replay
(`ext.Replay`) serves removal, purge, sweep and rollback, by tier (Compose, agents' units, units, `/run`, files, data,
images, credentials, packages, sources, accounts), newest first. What only a purge undoes stays as the **remnant**. A
record of another version or with an unknown key is refused, never read as empty; `config sync`, `ext` and sessions stop,
status, doctor and uninstall skip it
([extensions](extensions.md#the-record-and-its-journal)).

The **apply lock** is an `flock` on `/etc/abox` itself, inherited by the upgrade's installer (`ABOX_APPLY_LOCK_FD`); others
wait a minute and are told who holds it. A dry run takes none. Ctrl-C lets apt finish and leaves the extension `failed`.

**The runtime's view** is `/etc/abox/extensions.json` (ids, options, prepare commands, what they give the agents, page
rights, notice; no secret). agentd reads it, never a manifest.

**Admin operations** (`ext/ops.go`) are `ID.NAME`, through the same helper. The helper uses the consented manifest of an
installed, settled extension, never a core namespace, and `engine.OpRunner` requires the folder's digest to be the
record's. The command runs in a transient unit with the extension's account, sandbox, credentials and network rule; the
answer (1 MiB) is decoded strictly and each `seal`, `set`, hand-off origin checked against the manifest, with no secret
echoed; one miss refuses it. Effects go through the normal paths under the apply lock. Writes are audited.
`ext-ops.json` is the web's second allow-list ([extensions](extensions.md#admin-operations)).

**Ports** are all on the loopback; the Compose scan refuses any other. **The model catalog** is the harness's `catalog`
export (`hostcall.Catalog`, offline bounded at 70 s and cached for root, online at 35 s never cached), over which the
config's `providers` are laid; `picker` and the web name no harness.

**Outside extensions** live in `/var/lib/abox/extensions/<id>/`, read with outside rules against `source.json`'s digest; a
broken one is left out and listed. `exttree` turns a folder, zip, tar or git URL into a tree, `ext stage` checks it and
shows consent, `ext add --staged` moves it in and applies. A root-equivalent one needs its id typed or
`--allow-root-equivalent`. Hooks run as transient units with only `PATH` and `ABOX_*` variables, in an allow-list sandbox
where `/run`, `/var/lib` and `/var/backups` are empty but for the extension's own folders
([security](security-extensions.md#extensions-from-outside)). An upgrade runs the new tree's `ext validate --installed` first.
`ext run` and `ext preview` run an author's code under Node's permission model, which guards mistakes, not hostile code;
`abox WORD` and setup run the extension's ops through the box, with secrets on stdin
([security](security-extensions.md#the-authors-local-runs)).

### The extensions' slice

Extensions' system services run in `system-aboxext.slice` (weight 50 against the core's 100; not `abox-ext.slice`, which
systemd would read as a child of `abox.slice`). The harnesses' units have the box's own limits.

### The firewall

`abox-firewall.service` loads `config/firewall.nft`, abox's own table `inet abox` ([security](security.md#the-firewall)),
a oneshot that starts before `sysinit.target`, stops by deleting the table, and reserves the ports where the web UI opens
on a person's computer. The held accounts' ids come as `-D held` values rendered from the account database and
`/etc/subuid`, so the table loads before names resolve. Each apply runs `ConvergeFirewall` before anything else, with
`reload-or-restart`, and the doctor checks the loaded rules' comments and ids. The address ranges are one list
(`box/localnet.go`), which the sandbox, Compose scan, proxy and config check read.

## Contracts

A contract is a versioned HTTP/1.1 service over a Unix socket, in `contracts/NAME@MAJOR/` with its operations, routes and
risk level ([contracts](../contracts/README.md)). An extension provides one and only abox and root use it, except the
core's `run-state@1`, which agentd provides and an extension consumes. **systemd holds the provider's socket, and a system
group is the permission.**

- **Socket units.** For each provided socket contract the engine writes `abox-ID-SLUG.socket`:
  `/run/abox-svc/SLUG/ID.sock`, root's, `SocketGroup=abox-SLUG`, `0660` in a `0750` folder, in the provider's `Sockets=`,
  so requests queue while the service restarts. A changed socket unit stops the service first. The provider takes the
  descriptor named by `LISTEN_FDNAMES` (`contracts/lib/listen.ts`), else makes its own (tests, by hand).
- **A `oneshot` provider** (Memory) has no process to hand a socket to, so it has a URL (`ext.URLContracts`: `memory@1`,
  by a oneshot because a long-running service's sandbox keeps it off the loopback). `trigger@1` and `repo-host@1` are
  sockets. `repo-host@1` and `memory@1` take one provider, `trigger@1` and `agent-harness@1` several.
- **Groups**: `abox-agent-harness-1`, `abox-repo-host-1`, `abox-run-state-1`, `abox-trigger-1` and one
  `abox-harness-ID` per release harness, made before any unit starts, with `/run/abox-svc` folders from
  `tmpfiles.d/abox.conf`. agentd is in trigger, repo-host and agent-harness; the gateway in repo-host; the agents' and web
  accounts in no provider's group (`tests/core-groups.test.sh`). Root dials with no group. A foreign member is warned
  about, and uninstall keeps its group.
- **`run-state@1`** ([contract](../contracts/run-state@1/README.md)) is the runs, read-only. agentd's
  `abox-agentd.socket` holds it (`PartOf=` agentd, so a connection never starts it); a consuming service alone gets the
  group, the folder read-only and `ABOX_CONSUME_RUN_STATE_1`. `daemon/runstate.ts` serves it, with the last 1000 moments.
- **`agent-harness@1`** ([contract](../contracts/agent-harness@1/README.md)) is agentd's operations on the harness. Only a
  release extension may provide it, because it runs as the agents with the provider keys (`claude-code`, `opencode`). Its
  unit sets `User=` to the agents, their home and `PATH`, `ABOX_TREE`, hides the admin's home, binds the skills store and
  has no start limit. It also has `ask` (`POST /ask`): one model turn with no tool or subagent (Claude: no settings, hooks
  or MCP; OpenCode: a second server on `127.0.0.1:49385`, stopped after 10 idle minutes, with no instructions, skills or
  plugins), in an empty folder, one at a time, at most 4,000 characters of question, 256 KiB context, 64 KiB answer and
  120 s ([the ask](harness-drivers.md#the-ask)).
- **Two harnesses** are walled off: each has its own folder, provider keys and group `abox-harness-ID`; units hide the
  other's paths and runtime folders and see only their own credentials; the workspace helper and the agents' user manager
  (via `abox-wall.conf`, written before linger) hide every harness's; a plugin's import runs in a walled transient unit.
- **The default harness** is the config's root `harness`, which `extensions` holds; without the key it is the first of the
  release's harnesses there. None is a state: nothing runs agents and the doctor warns. A run takes another installed one by name ([agentd](agentd.md#the-runs-harness)).
  `abox harness default ID` writes it through a plan. `login`, `logout` and `status` run the extension's `bin/claude-auth`
  as the agents on the caller's terminal; `login` is refused while `provider_anthropic` is sealed. abox never copies,
  logs, backs up or shows Claude's credentials file, and reads only the sign-in's end date
  ([security](security.md#the-claude-harness)). `~/.claude/skills` is root's link to `~/.agents/skills`; a real folder
  there is copied to the backups before the link replaces it.
- **The OpenCode extension** (`extensions/opencode/`) takes its binary and client as npm pins and is added once per box.
  The core restarts its unit only for files it writes that OpenCode reads, with no run in flight.
- **The host call** (`ext/hostcall`) is the one way the core calls a harness's export (`catalog`, `models`, `render`,
  `smoke`): as root in a sandboxed transient unit ([harness drivers](harness-drivers.md#the-host-call)). The doctor checks
  each contract's socket unit, owner and mode.

## Memory, an extension like the others

Memory is `extensions/hindsight/`: a manifest, files and TypeScript, with no Go of its own, and everything it uses in the
engine is open to any extension ([hindsight](hindsight.md)). Its `compose.yaml` gives it Docker, data folders and owners,
and it serves `memory@1` on a URL. Each harness gets the plugins of its block in the manifest. A model that does not
resolve refuses the plan, while an installed Memory keeps running. With no record, "not installed" is normal; with one, a
down Memory is a failure.

## Install and uninstall flow

The steps and refusals are in [install](install.md): install runs through `life.Steps`; upgrade hands over to the target's
upgrader, snapshots, installs and rolls back on failure; uninstall trusts only the record.

### The commands abox runs

Every command the Go side runs has a bound (`sys/timeouts.go`): `TimeoutSystemctl` 30 s for calls that wait for no job,
`TimeoutSystemctlJob` 65 min for those that do (longer than the longest manifest start of 3600 s), `TimeoutCaptured`
10 min, 64 MiB per output stream (`CaptureLimit`). `sys.Systemctl` is the one caller: `daemon-reload`, `enable` and
`start` fail their step (a failed start rolls back an upgrade); `stop` and `try-restart` warn unless the unit is absent;
`reset-failed` is ignored. One `apply.Box` serves an install and reloads systemd only after a new or changed unit file, but
always the first time, so a run finishes a dead one's job.

## Trust boundaries

[security](security.md) holds the reasoning: the admin home is touched only in `~/.abox/`, and the instance manifest is the
sole authority for removal; no account logs in with a password or joins a supplementary group beyond the units' contract
groups; outside root code runs only after consent, in a sandbox that hides abox's credentials and every other extension's
data; secrets stay out of argv, logs and files abox writes; third-party telemetry is off.

### What the client leaves behind

`abox web` with several boxes and none named serves one page of all boxes (`cmds/webcmd/all.go`), built from `web/boxes/`
into `cmds/webcmd/allpage/` and embedded (a `go build` alone has none). `glances.go` follows each box with `admin op
box.glance` over ssh, which writes a line when something changes and a beat each second. After a command the client may
leave SSH's control master (60 s, [one connection](client.md#one-connection-per-burst)), its sudo agent (memory only,
answers only its own uid on a socket in a `0700` directory, exits once empty; [security](security.md#credential-handling))
and the `abox web --detach` tunnel ([client](client.md#the-web-ui)).
