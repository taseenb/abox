# Operations

What an operator checks and repairs on a box. How to use abox is on [the site](https://abox.my/docs/). Lookup tables are in the
[reference](reference.md). How the box works inside is in [architecture](architecture.md), the daemon in [agentd](agentd.md), and
the threats and limits in [security](security.md).

## Status

```bash
abox status                                # harness, agents, runs, spend, models, extensions
abox status -v                             # ... and the account, tree, units, server and daemon
sudo abox doctor [--json]                  # full check, with credential and server probes
systemctl status abox-opencode.service     # or abox-claude-code.service: the box's harness
systemctl status abox-agentd.service abox-web.service
sudo abox harness status                   # each harness: service, sign-in or key, model, activity
sudo abox ext status                       # the extensions' units and health checks
sudo abox journal -n 50                    # harnesses, agentd and web UI (-f follows)
sudo abox journal --ext ID
sudo abox logs -n 100                      # newest install, upgrade or doctor log
```

agentd writes JSON to the journal. It writes the ledger `~abox/.local/state/abox/runs.jsonl`, which `sudo abox history` reads, and
a masked trail for each run in `~abox/.local/state/abox/trails/`. `~abox` is the generated service home (`/home/abox`, or
`/home/abox-2` if the name collided, as `abox status` shows). The harnesses and their agents run as `abox-agent`, whose home holds
the working trees (`~abox-agent/workspace/<owner>__<repo>`) and the harnesses' own state. agentd's repositories are
`~abox/repos/<owner>__<repo>.git` ([why](security.md#the-agents-account)).

## Is it alive?

```bash
abox status               # what the agents do, the runs, the spend
sudo abox journal -f      # live server and daemon events
sudo abox run             # one real cycle through a transient unit
```

agentd talks to each harness's service (`abox-claude-code.service` or `abox-opencode.service`). It reads model keys only to
redact their values. It is enabled and starts after the harness's socket listens. The harness's server starts on first use and stops
when idle. agentd recovers from a server restart by itself: it compares the harness's instance and wakes an orphaned turn once. A
run keeps the harness it started on, also after the default changes.

`abox status` prints one line for each thing the box lacks to start work (a harness, a repository host), with the command that
fixes it, also while agentd is paused. `--json` has `needs: [{contract, providers}]`. With no harness the `Harness` row says
`none`, and no model can be set. With two repository hosts, agentd binds none and says why.

### status.json

`status` reads `~abox/.local/state/abox/status.json`, which agentd rewrites every cycle. The `Agents` row summarises it
(`● working: building o/r#8`, `● idle`, `● standby`, or `✗ not running`).

| `state` | Meaning |
|---|---|
| `running` | runs are in flight. `runs` lists each with its thread, repository, `phase` (`triaging`, `planning`, `building`, `correcting`, `delivering` or `waiting` with a reason), session, `harness`, cost and progress |
| `idle` | no run is in flight, and discovery and heartbeat are current |
| `error` | agentd stopped on a fatal error, or GitHub rejects the box's credential. With a run in flight the state stays `running` and the error is a warning |
| `paused` | the standby file exists, so no GitHub call is made. `runs` still lists runs that go on |
| `waiting` | no repository host or no harness is there, so no work starts. The `waiting` key names `repo-host@1` or `agent-harness@1` |

`last_outcome` (`Last run:`) is the last run's verdict, or `blocked` with the reason. `queue` is what waits, `capacity` the
number of slots ([Parallel runs](#parallel-runs)) and `Spend` the day's and the run's spend against the budgets, or `unlimited`
when the default model reports no cost. `abox status` also:

- warns after a refused reload, and says why ([A refused reload](#a-refused-reload));
- warns about a skill that the store lists with no folder on the box (`sync.skills_missing` in `--json`);
- refuses a `status.json` key that it does not know, which means agentd and `abox` differ in version. The file then counts as
  unreadable (`--json`: `status_file: unreadable` and `status_problem`), and the doctor's `agentd` row warns too;
- under `-v`, shows each trigger source and the repository host (`ok`, `rate-limited`, or `error` for a refused credential), and
  warns `! SOURCE: SLUG is not served (KIND)` for a repository that cannot be served.

The run state is in the service account's home, so without root the `Agents` row says `the run state needs root`. abox grants the
admin no access by group or ACL, because that would widen the account boundary.

### A stale or stalled run

agentd's heartbeat is the time of its last cycle. `abox status` calls it stale after two minutes. The doctor fails `heartbeat`
after 15 minutes during a run, and warns on the `agentd` row after 30 minutes without one. The run's last
activity is `last_activity_at` in `status.json` (a message, tool call or tool result in any session; a call still running counts
for up to 10 minutes). The doctor's `progress` check fails a triage, build or correction with no activity for `limits.stall_min`
(10 by default). It does not judge delivery, which runs tests.

agentd acts on a silent turn itself. After `limits.stall_min` minutes it interrupts the turn and starts a new one with one nudge.
A turn that is silent for another window is interrupted again and the run is blocked. With `limits.stall_nudge` false, the first
window blocks. `limits.stall_min` 0 turns the check off. A tick that could not read the sessions does not count as silence.
`limits.max_run_min` (off by default) blocks a run older than that many minutes. Each step is a `stalled` line in `runs.jsonl`.
Read `sudo abox journal -n 50`, or end the run with `sudo abox stop TASK`
([stalled runs](https://abox.my/docs/how-to/models-and-limits/#stalled-runs)).

### Run history

`sudo abox history [-n N] [--repo OWNER/REPO] [--project NAME] [--json]` prints one line for each run, and `sudo abox history RUN`
one run with its stages, sessions, steps and, when blocked, its `class:` and `recover:`
([logs and history](https://abox.my/docs/how-to/logs-and-history/)). The command reads `runs.jsonl` backwards, up to 64 MiB, and
warns on stderr when older runs are not shown. It refuses a ledger that is a link, a named pipe or a folder. Control characters in
any field show as `?`, because the service account writes the file and the command prints on a root terminal. The lines were
redacted when written, and the file is private to the service account, which is why the command needs `sudo`.

### "I commented `/abox` and nothing happened"

Wait a minute, then look at the box
([what starts a task](https://abox.my/docs/how-to/run-an-agent/#when-nothing-happened)):

```bash
abox status                            # paused? error?
sudo abox journal -n 100               # `mention discovery` and `mention` lines
sudo abox run --dry-run --ignore-pause # what is waiting, and what each would do
abox config show --deployed
```

The usual causes: standby; agentd inactive; the person is not on the people list; the repository is not on the box, or is
disabled; the comment was written before abox first saw the repository, or edited after abox read it; the writer is the token's
own account (`sudo abox doctor` warns `same account`); or the App cannot see the repository
(`sudo abox ext op github app_status`).

### When agentd stops making progress

agentd waits at most 120 seconds for an answer of a harness (150 for an `ask`), so a hung harness cannot hold it. A watchdog
covers the rest. With no progress mark for 15 minutes, agentd logs `agentd made no progress for 900 s; exiting for the service to
restart it` and exits with code 70. `Restart=on-failure` restarts it after 5 seconds, and its start recovers a step that was cut
short. The watchdog does not catch a loop that never yields, a slow pass that still progresses, or a step's own work (tests and
delivery). agentd gives each request to the workspace helper 30 minutes at most.

### state.json and its fallback

agentd's state is `~abox/.local/state/abox/state.json`. A save renames a sibling file over it, and keeps the previous save as the
hard link `state.json.prev`. Renames are not synced to disk, so a power cut can lose the last saves. When `state.json` is missing
or corrupt at start, agentd starts from `.prev` and logs one error line. When both are bad, agentd does not start and says
`state.json is corrupt (FILE): ...; state.json.prev: ...`.

## The web UI

The web UI shows the box's services, runs, cost and trails, and makes changes through a root helper. It is its own unit,
`abox-web.service`, on its own account (`abox-web`, no login and no home), and listens on `127.0.0.1:49381` only, held by root's
`abox-web.socket`. It is on by default. [Open the web UI](https://abox.my/docs/how-to/web-ui/) tells how to use it, and
[security](security-web.md#the-web-account-and-the-admin-helper) what it may do.

```bash
sudo abox web              # a one-time login link and the tunnel command
abox web status [--json]
sudo abox web disable      # stops both units; enable starts them
sudo abox web enable
```

The link works once and lasts 5 minutes, and a login lasts 8 hours. Restarting the unit ends every login. To change the port by
hand, add a drop-in to both units with the same number: `Environment=ABOX_WEB_PORT=PORT` on the service, and `ListenStream=` then
`ListenStream=127.0.0.1:PORT` on the socket. Then `systemctl daemon-reload` and `systemctl restart abox-web.socket`. A server
whose port differs from its socket's refuses to start.

### What the numbers mean

The web UI counts as `abox history` does.

- **Day** is the UTC day of a run's first event. **Duration** is the last event minus the first. p50 and p90 use nearest rank.
- **Cost** is `cost_total_usd` of the run's last event that has one, children and subagents included. A blocked run has no
  per-session breakdown, so its cost per model shows `(not itemised)`. Totals leave out Memory's model calls.
- The explorer's and the interpreter's spend is in no run. The index counts it on the day of the line that records it.
- `reconcile` is the pseudo run id under which agentd records that an opened pull request ended. History, retry and the web leave
  it out.

### Trails and retention

A run's trail is `~abox/.local/state/abox/trails/<run_id>.jsonl`, masked, with previews of 500 characters
([what is masked](security-web.md#run-trails-and-the-web-ui)). A run's file stops at 8 MiB. A delivered run also has `<run_id>.diff`,
the pushed change, up to 256 KiB. A trail error never fails a run: agentd logs it once, counts `trail_errors` in `status.json`,
and the doctor warns.

| Key | Default | Meaning |
|---|---|---|
| `limits.trail_retention_days` | 30 | trails older than this are deleted. `0` keeps them |
| `limits.trail_max_mb` | 1024 | the size of all trails together. The oldest go first, and never a run in flight. `0` is no cap |

agentd prunes at start and once a day, and not while paused. `runs.jsonl` is never pruned. The web unit's search index,
`/var/lib/abox-web/index.sqlite`, is about 1.5 times the size of the trails. It is rebuilt when missing and never backed up.

### Changing the box from the web UI

The page's controls run the same operations as the commands. It asks the **admin helper**, a root service that answers one
request per connection on `/run/abox-admin/socket`, only for `abox-web.service`. The helper takes a fixed list of operations with
checked arguments, is limited to `MemoryMax=640M`, and runs no shell. A sensitive change needs a login from the last 10 minutes
([security](security-web.md#the-web-account-and-the-admin-helper)). Every change to the configuration shows the plan of
`sudo abox config sync --dry-run` first, and applies only that plan's digest. The previous file is kept in `~/.abox/backups/`, and
the box keeps the last ten deployed copies (`/etc/abox/config.json.bak.<UTC stamp>`).

### The audit trail

Each change made through the operations is one JSON line in `/var/log/abox/admin.jsonl` (root's, group log, `0640`), with the
time, request id, operation, `via` (`cli`, `web` or `ask`), who did it, the arguments, the outcome and the duration. It never
holds a value, a key, a question or a file's text.

```bash
sudo abox audit            # the last 50 lines; -n N for up to 1000, --json
```

- A request refused before it ran is a line; a read is not. A request that the web server itself refuses (no login, stale login)
  never reaches the helper and leaves none.
- `abox ask` writes a line with its model and cost, and how many values it masked.
- A line that cannot be written is a warning and never fails the operation. The file keeps 31 days; past 1 MiB, older lines are
  pruned after a write. An uninstall keeps it unless you pass `--purge-logs`.
- A verb that you run from your computer with `-b` is recorded on the box. A dry run or a declined question writes nothing.

The git gateway keeps its own record ([The person's account](#the-persons-account-and-the-git-gateway)).

### Logs and the doctor

The web's **Logs** page reads the journal of the harnesses, agentd and the web UI through the helper, which masks each line by
pattern before it leaves the root side. The secrets proxy and the helper are switches, off at first. A stream lasts 25 minutes,
and the box serves 4 at once, 2 for each login. **Files** reads the last lines of `/var/log/abox`. **Health → Doctor** runs
`abox doctor --json` when you press its button. `sudo abox journal` shows lines unmasked.

### What `abox doctor` checks for the web UI

- The unit is installed and enabled (a disabled one is a warning), `/opt/abox/web/index.html` exists, `/etc/abox/web/grants` is
  closed to others, and the unit loads no credential and keeps `IPAddressDeny=any`.
- `web port`: the unit sets `ABOX_WEB_PORT`, and `abox-web.socket` listens on `127.0.0.1` at that port.
- `web account`: its marker, no login shell, no other group, read access to the ledger, `status.json` and trails through the
  service group (`--fix` adds it). It also warns about what the account can read that agentd does not share. `--fix` removes the
  access and deletes nothing.
- `admin helper`: `abox-admin.socket` is active, owned by root and the web group, and its unit has `MemoryMax=640M`.
- The port is open on `127.0.0.1` and nowhere else, held by `abox-web.socket`, and `/healthz` answers. The trails' size is checked
  against `limits.trail_max_mb`, and `trail_errors` warns.

## GitHub credential

The credential is a classic token with the `repo` scope, a fine-grained token (Contents, Issues and Pull requests read and write,
Metadata read), or the box's own GitHub App. A fine-grained token does not reach repositories where the user is only an outside
collaborator: GitHub answers 404. Setup, the choice between them and a partial installation are on the site
([GitHub App or token](https://abox.my/docs/installation/github-app-or-token/)). The access check of each repository is in
[the contract's README](../contracts/repo-host@1/README.md).

The credential lives only in the `github` extension (`github_token` or `github_app_key`, sealed as `abox-github-token.cred` for
the token). agentd stores none: the extension's service holds it and hands agentd one for each git operation. In App mode, a
fetch or clone gets a read-only token and only a push gets one that writes. The mode is `extensions.github.auth` in the
configuration, written by the extension's `use`, `set_token`, `set_app` and `app_convert` operations.

```bash
sudo abox ext op github test                    # names the token's kind
sudo abox github                                # mode, credential and each repository
sudo abox github token --token-file FILE        # test with GitHub, seal and apply
sudo abox ext op github use mode=app            # switch, only when GitHub accepts the credential
```

systemd hands the credential to the `github` service at start, so replacing a token restarts that service and not agentd. A token
that GitHub refuses leaves the sealed one in place. `abox auth set` refuses both credentials and names the command above.

For a token, the doctor also warns 7 days before it expires (`github token expiry`), when it reaches repositories that the box does
not have (`token reach`), and when its account owns a configured repository (`same account`: abox ignores what that account
writes). `/var/lib/abox/probes.json` holds the last result of each credential's test, never a value.

### The access check

abox asks the repository host, for each repository, whether the box can push and open pull requests there; how GitHub answers is in
[the contract's README](../contracts/repo-host@1/README.md). `repos add` refuses a repository that the box cannot push to. agentd reads
the same before a run, keeps the answer 10 minutes, and when the box cannot push or open pull requests, starts no run and replies once:
`The box cannot push to OWNER/REPO. FIX, then comment /abox again.` Later items on the thread get no more replies for an hour, but each
reads the access again, so the next `/abox` after you fix it starts. When the read itself fails, the run starts and the push check
stays. A project's correction reads every member's access first.

### The GitHub App

With a GitHub App the box acts as `<app>[bot]`, reaches only the repositories the App is installed on, and mints tokens that last an
hour for one repository. Create, install and switch it as on [the site](https://abox.my/docs/installation/github-app-or-token/); only
the extension's service reads its key ([security](security.md#the-github-app)). What an operator repairs:

- A repository the App cannot serve (not installed, suspended, a permission not accepted, renamed) is skipped and shown in `status`
  (`! github: o/r is not served (KIND)`). agentd asks again after ten minutes, and any success (`doctor`, `repos add`) ends the wait.
- A refused key pauses all GitHub work: `GitHub rejected the box's App key.` Run `sudo abox github app`. So does a clock more than a
  minute off (`timedatectl`) and a sealed key that does not read. An outage or a rate limit says nothing about the key.
- The doctor's `github app install` fails for a suspended installation, unaccepted permissions, a renamed repository, or an App
  installed on none of the enabled repositories, and warns when it is on some. `github app permissions` fails on missing ones,
  `events` warns on a webhook, `installation reach` warns when the App sees repositories the box does not have.
- A partial installation is a choice: the box watches only the installed repositories. Install the App there, or disable the
  repository. agentd picks up a new one within ten minutes.
- A private App installs only on the account that owns it. In an organisation an owner can install it, and so can a repository
  admin; a member can request it, and agentd sees it once approved.

Never run `systemd-creds decrypt`: systemd decrypts when it starts the unit, and the value stays in `$CREDENTIALS_DIRECTORY`.
Re-seal after firmware or Secure Boot changes. In host-key mode the doctor's `credential sealing` line says where the key is: the
credentials are as safe as that disk.

### A rejected GitHub token

When GitHub answers 401, agentd stops GitHub work instead of retrying each cycle. It logs one line, writes `state: error` with the
extension's hint, and retries every five minutes (`ABOX_AGENTD_AUTH_BACKOFF_MS`). Only the status counts, never text in a
message. A later rate limit ends the state, because GitHub rate-limits only tokens it accepted. A run in flight keeps working and
its delivery waits. Replacing the credential is the whole fix. The doctor says `GitHub rejected the box's token` only for a 401;
for an outage or a rate limit it names that cause.

### agentd waits for a repo host

With no repository host, no harness, or more than one repository host, agentd starts no work. `abox status` shows `● waiting for
repo-host@1: starts no work`, `status.json` has `"state": "waiting"`, and a `stop` or `retry` is answered `queued`. The usual
cause is that `github` was removed:

```bash
sudo abox ext status github
sudo abox ext add github                 # --set auth=token on a box that uses a token
```

With a host but no trigger source, agentd runs what it has and discovers nothing. When GitHub does not answer the box, the
`github` service answers `health` within 3 seconds with a `503`, an agentd that starts waits and shows the hint, and install,
`config sync`, `ext add` and upgrade warn and go on.

Each trigger source is read in its own pass with its own back-off. The repository host's back-off pauses everything. A signal for
a repository or project that the box does not have, or for a disabled repository, gets one reply for each thread, at most once an
hour, on sources that name a repository. The `github` source reads only enabled repositories, so it sends none. A signal with no
target gets "This thread is not linked to a repository." ([Bindings](#bindings)).

### Discovery interval and GitHub limits

The daemon ticks every 15 seconds (`ABOX_AGENTD_TICK_MS`) and runs discovery every fourth tick
(`ABOX_AGENTD_DISCOVERY_EVERY_TICKS`), so each repository is read once a minute when idle. An **engaged** thread is read sooner:
every 15 seconds for 5 minutes after the last message that a person may answer or the last command, then every 30 seconds until
15 minutes, then at the idle rate. With one slot, agentd also checks every 15 seconds while a step runs, so a `stop` comes
sooner. A source's answer may ask for a longer wait (`next_ms`). A source that pushes is not polled. No webhook is used, so the
box needs no inbound port.

An authenticated token gets 5,000 requests an hour. A poll asks for three lists for each repository (issue comments, review
comments and issues), one or two lookups for each mention, one page of changed pull requests and one call for each 100 followed
threads. The lists are conditional: when nothing changed, GitHub answers 304 and does not count the request
([what a pass asks GitHub](agentd.md#what-a-pass-asks-github)). When the expected requests pass half of those left, the
GitHub source asks the core to wait (`GitHub's rate limit is pressed`). Each App installation is counted apart.

A rate limit starts an exponential cooldown (1 minute, up to 30; `ABOX_AGENTD_RATE_LIMIT_BASE_MS`,
`ABOX_AGENTD_RATE_LIMIT_MAX_MS`). Discovery skips while it lasts, `status` and `doctor` show it, and no issue is labelled blocked
for it. A `retry_after` sets the cooldown, never past the maximum. A step that meets a wait (`delivery`, `triage verdict`) is
deferred. A delivery still failing past `repos[].timeout_min` blocks the run, with the pushed branch in the notice. A change
merged under a run is noted within a minute.

A 403, 404, 409 or 422 that is not a rate answer is a refusal, and agentd blocks the run at once. A 404 means the credential cannot
see the repository. When GitHub names the App token's `iat` or `exp`, the box's clock is off by more than a minute: run
`timedatectl`. A 5xx or no answer is retried.

## Models and provider keys

```bash
abox model show
sudo abox model set default <provider/model>[#variant]     # asks for the key if the provider has none
sudo abox model set --role reviewer <provider/model>
sudo abox model set small --clear                          # titles use the default model again
sudo abox provider list | login | test | logout [<provider>]
```

The choice is the harness extension's option `models` (`extensions.opencode.models` or `extensions.claude-code.models`), with
`default`, `small`, `abox` and `roles.ROLE`, and custom providers are the top-level `providers.<id>`
([models and limits](https://abox.my/docs/how-to/models-and-limits/)). `--harness ID` acts on another installed harness. With no
harness, no model can be set. A custom `settings.baseURL` may name a server on the internet or on the box itself; a local network
address is refused ([the firewall](security.md#the-firewall)). A model with no price, or no tool use, is accepted with a warning:

```text
warning: <ref> has no price; its cost counts as $0 and the cost limits do not apply.
```

On GitHub, a run that used such a model carries this line:

```text
**Warning:** cost not reported by the harness for <ref>: shown as $0, not counted against the cost limits.
```

`provider login` probes a new key before it replaces a sealed one, with one tiny request for each model in use. No balance is a
warning, not a failure: the key is sealed and runs on that model are blocked until the account has credit. It restarts the harness
(waiting for runs in flight) and agentd, which read keys at start. A box with no model, or no key for the default model's
provider, stays up: `status` shows the fix, and a `/abox` mention gets one reply saying nothing started.

The start check decides variants. A variant that the server's model lacks keeps the box from starting work, and `status` and the
doctor name it. A role with no model of its own inherits the default with its variant. OpenCode writes the roles' models into the
managed config, Claude into `/etc/abox/claude-code/managed-models.json`.

### Memory (Hindsight) and its model

Memory is the `hindsight` extension, off on a new box, installed with `sudo abox ext add hindsight`. Its model is
`extensions.hindsight.llm`, else the small model, else the default, among those whose API Memory speaks
([hindsight](hindsight.md#its-model)). With none, the plan refuses it.

**Memory costs are not included in the totals.** Memory calls its model on its own, and the box does not count it. While Memory is
enabled, the cost notice on GitHub ends with `Memory costs are not included; check your provider.`

Memory's database password is generated only while its database folder is empty, and is never replaced under a live cluster. If
the sealed copy is lost but the cluster was kept, the apply fails and names the command: seal the known password with
`sudo abox auth set hindsight_db_password --secret-file PATH`.

## Harnesses

A box holds Claude, OpenCode, both or none. `abox harness default` names the one that runs naming none use, and
`sudo abox harness status [ID]` shows each one, its credential and its service ([harnesses](https://abox.my/docs/how-to/harnesses/),
[sign-in](https://abox.my/docs/how-to/harnesses/#claude-sign-in-with-a-key-or-with-your-subscription)). What an operator repairs:

- A harness's service starts on first use and ends itself after 60 idle minutes. `status`, the doctor and the web say
  `idle (starts on use)` and ask it nothing. If its socket is down, the doctor fails it and `sudo abox doctor --fix` starts it.
- OpenCode answers `abox ask` on a second server, started at the first question and stopped after 10 idle minutes.
- With two harnesses, a wall keeps each out of the other's files and processes. The doctor checks it on the rows `ID isolation`,
  `workspace helper isolation` and `user manager isolation`. The last uses the drop-in
  `/etc/systemd/system/user@UID.service.d/abox-wall.conf`: a missing one, or a manager started before it, is fixed by
  `sudo abox upgrade`; when abox cannot tell, run `sudo systemctl restart user@UID.service`.
- On a sign-in (no Anthropic key sealed), the doctor warns when the agents' `~/.claude/settings.json` sets an endpoint, key, proxy
  or CA variable, or a helper key, because a steered run could have written it. Remove them, or use an API key. The check needs
  root ([security](security.md#the-claude-harness)).
- Removing a harness is refused while a session or run uses it, while a repository or project names it, and for the default while
  another is installed. The message names the command to run first.

## Standby

```bash
sudo abox standby on | off [--read|--skip] | skip
```

The standby file, `/etc/abox/STANDBY`, is root's, so agents cannot change it. While it exists, agentd reads no comments and starts
no work, but a stop from the box still works. **A run already in flight keeps working and spending**, with no budget check,
timeout or delivery until standby ends; `sudo abox stop TASK` ends it. On standby agentd still checks its models, without
starting a harness that rests. The installer leaves a new box on standby.

Turning standby off reads the comments made meanwhile; after an hour it asks first whether to skip them
([control a task](https://abox.my/docs/how-to/control-a-task/#standby)). `standby skip` passes the time to each source, which
reads from then. When agentd is busy, `standby off --skip` exits 1 and leaves standby on; run it again.

### Stop and retry from the box

`sudo abox tasks`, `stop`, `retry`, `steer`, `pause`, `resume` and `tasks go`
([control a task](https://abox.my/docs/how-to/control-a-task/#control-a-task-from-the-box)) send their request to agentd's control
socket, `/run/abox-control/socket` (root's). agentd answers accepted, queued or refused with the reason, and a refusal exits 1. On
standby it takes only stop, status and skip. Busy for over 10 seconds, it answers `queued` and acts at its next tick. When agentd
is not running: `Run sudo abox doctor.` Each final answer is a `control` line in the ledger. A stop keeps the work as a local
commit on the run's branch in the agents' clone (`~abox-agent/workspace/OWNER__REPO`); it is never pushed.

## Parallel runs

Runs in different repositories go at the same time, and a repository has one at a time unless `repos[].max_parallel_runs` (1 to 4)
allows more. The box carries `limits.max_parallel_runs`:

- `"auto"` (the default): `config sync` and the upgrade measure the box and write `/etc/abox/capacity.json`. A run is budgeted at
  2 cores, 3 GiB of memory and 10 GiB of free disk on the agents' home; the box keeps 2 cores and 4 GiB for itself, plus what its
  extensions take (`resources.mem_gib`: 2 GiB for Memory). The smallest gives the slots, 1 to 16. A box that cannot be measured
  runs one job and says why.
- A number from 1 to 16 overrides it. The doctor warns when it is more than half over the computed value.

A request that cannot start queues (`queued (#N)`), first come first served, at most 20. It waits for a busy repository or slot,
today's budget, memory or disk (agentd checks 3 GiB and 10 GiB at each start) or a service that must restart first. The units'
limits follow the machine: after new hardware or a new override, `sudo abox config sync` restarts the units whose limits changed.
The doctor's `capacity` check warns about a missing or outdated `capacity.json`.

`abox run` by hand refuses while the service runs. Stop it with `sudo systemctl stop abox-agentd.service`, and start it again
afterwards. A dry run works beside the service.

### Several runs in one repository

Each run has its own slot, a git worktree `<owner>__<repo>@k` of the agents' clone, on its own branch. The clone holds `.git`
only. A project's slots are `project.NAME@k`, and a project's run never builds beside a run of one of its repositories.

Triage names the areas that a change will touch. A new run builds at once only when nothing overlaps what the others plan or have
changed, and neither side touches a hot file (a lockfile or manifest, or anything under `migrations/`). Any doubt means it waits.
A waiting run holds no slot, shows as `waiting` in `status` and history, is decided again when the blocker ends, and is blocked
past `limits.max_run_min`. Every command of a run has `ABOX_SLOT` (0 to 3, or 4 to 7 for a project), for the ports of tests.

### Teams inside a run

`limits.max_builders_per_run` (1 to 6, default 1) lets a lead give disjoint parts to several builders in the run's one tree. They
run only the tests of their own files; the lead runs setup and tests once after them. One cost, timeout, stop and review limit
bound the team. Slots count runs, so the doctor's `capacity` warns when slots times builders exceed the cores.

## Dry run

```bash
sudo abox run --dry-run --ignore-pause
sudo abox run --dry-run --ignore-pause --repo OWNER/REPO --thread 'OWNER/REPO#42'
```

A dry run reads and writes nothing on GitHub. It reaches the repository host through its socket, as agentd does, reads the comment
streams from the core's cursors and logs `dry run: would ACTION` (`claim`, `steer`, `answer`, `retry` or the verb), `would refuse`
with the reason, `queued mention`, `SOURCE has no mention cursor yet`, and `cycle complete`. It runs no session, writes no state,
needs no server and takes no lock. `--thread` takes the id as the trigger source writes it, and needs exactly one repository.

Any other `abox run` runs one cycle (`--once`) in a transient unit with agentd's credentials, groups and environment, and holds no
GitHub credential. It exits with the cycle's status. With no repository host socket in `/run/abox-svc`, a dry run says `no repo
host is found`. Ctrl-C ends the command (exit 130), not the cycle. On standby both forms need `--ignore-pause`.
`sudo ./install.sh --check` validates the host and the plan and changes nothing.

## The doctor's log and repair

Each `sudo abox doctor` run without `--json` keeps its output in `/var/log/abox/doctor-<time>.log`, with `latest-doctor.log`
pointing at it. A report with a failure ends with `This check's log:` and the path.

`sudo abox doctor --fix` repairs safe drift (ownership and modes, firewall, rendered units and configuration, data directories)
and sets the nightly backup's timer. It restarts only what needs it, and does **not** wait for runs in flight. It restarts a
stale agentd and leaves a harness at rest and a disabled web UI alone. Extensions' units are the engine's: `sudo abox config
sync` converges them.

## Why a run was blocked

A block comment is one line, "abox cannot continue: REASON." and who acts. The steps are on the box: `sudo abox history RUN` prints
`class:` and `recover:`, and the web's run page shows them. The comment never shows what the agent said or the test output.

| Reason starts with | What to do |
|---|---|
| `session failed` with 401, `invalid api key` | `sudo abox provider login <provider>` |
| `session failed` with 402, `insufficient balance`, `quota`, `credit balance` | add credit at the provider (not abox's budget) |
| `session failed` with 429, `rate limit`, 5xx or `overloaded` | wait, then comment again |
| `run budget reached`, `daily budget reached` | `/abox retry` (a new budget), `/abox resume budget=+N` for a plan's phase, or after 00:00 UTC ([cost limits](https://abox.my/docs/how-to/models-and-limits/#cost-limits)) |
| `timed out` | past `repos[].timeout_min` or `limits.max_run_min`, or the server is unreachable: split the task or raise the limit, `sudo abox doctor` |
| `the run stalled` | `sudo abox journal -n 50`; raise `limits.stall_min`; comment `/abox` |
| `permission request rejected` | the agent asked for what abox does not grant: ask for a change inside the repository |
| `no changes in the working tree` | comment again, more specifically |
| `the diff or summary contains a credential-looking value` | nothing is pushed. Use a placeholder or the secret store, and rotate a real value |
| `push failed`, `commit failed`, `delivery failed` | `sudo abox auth test HOST` (the repository host's provider id), and check that `agent/` branches may be pushed |
| `delivery did not complete within the session timeout` | `sudo abox auth test github`; the code is pushed: open the pull request by hand, or comment `/abox` |
| `tests failed`, `setup failed` | fix the command in `repos[]` or the code; the web's run page shows the end of the output |
| `review limit reached` | reply with what to do differently, or raise `limits.max_fix_loops` |
| `triage still had questions after` | reply with the answers |
| `The plan was not written.` | `/abox retry` plans again |
| `could not start triage` | reply to try again; else `sudo abox doctor` |
| `triage output was not a valid verdict` | `/abox retry`; else another triage model, or `sudo abox prompts reset run/triage` |

A budget reached while planning, building or correcting does not block: the agent hands off and the task waits. A stop cancels; it
does not block. A change to a CI or ownership file waits for a person's approval
([approve](https://abox.my/docs/how-to/control-a-task/#approve-a-security-sensitive-change)).

### The comments abox posts

abox keeps no status comment. A task gets one comment at its start and one reply when a person is needed or a command changes its
course ([following a task](https://abox.my/docs/how-to/control-a-task/#following-a-task-and-the-labels)). One function posts every
comment. Right before posting it checks the thread, and drops a reply that a newer command made wrong (`a reply was not posted: the
thread moved on`). Each comment ends with a footer
`<sub>abox · KIND[ · detail][ · PR #N][ · $COST][ · run SHORT]</sub>`. A delivery reply also ends with an invisible marker
`<!-- abox-delivery:RUN_ID -->` (an answer `abox-answer`, a correction's summary `abox-summary`), so a restart does not post twice.

### What abox posts on a thread

A model's text lands on a public thread under the bot's account, and the model can read every file in the agents' home. So the
text is hostile data. One sanitiser (`runner/src/publictext.ts`, with `runner/src/safetext.ts`) covers every place where it is
posted, the pull request's body included. It removes images and invisible characters, shows HTML, mentions, references and links
to other sites as code, stops a line starting with a slash command, and escapes what could form markup. It does **not post the
text at all** when it looks like it holds a credential, a run id or another configured repository's name, and posts a notice
instead. Text that follows other words on a line is posted as one line.

## Review limit

The lead runs the review loop by its prompt: the builder edits, the reviewer answers with one JSON verdict. agentd reads the lead's
transcript only to count rounds, and the verdict is never a gate. `limits.max_fix_loops` (default 2, `0` off) is reached when the
reviewer finished that many times with `changes_requested`, or twice in a row with the same blocking ids. agentd tells the lead to
stop, and interrupts it if it goes on. When the tests pass, the draft pull request opens with a warning listing the open findings
(10 at most); when they fail, the run is blocked (`review-limit`).

## Labels

abox sets one label on the issue: `agent:working`, `agent:waiting`, `agent:paused`, `agent:review` or `agent:blocked`
([what each means](https://abox.my/docs/how-to/control-a-task/#following-a-task-and-the-labels)). A stopped or done task has none.
abox keeps the state itself, and the labels show it ([the thread state](agentd.md#the-thread-state)).

An admin can correct a state by hand on GitHub. A label that you change starts nothing by itself. abox reads it at the next
message on that thread while no run is in flight there, and logs `the thread's state as its channel shows it is taken as the
admin's`:

| You | The next `/abox` |
|---|---|
| remove `agent:blocked` or `agent:waiting` | starts the task afresh |
| remove `agent:review` | starts, and still corrects the task's open pull request |
| add `agent:review`, `agent:waiting` or `agent:blocked` | corrects, triages again or retries |

With several labels on an issue, abox takes the first of: working, blocked, waiting, paused, review.

## Running your app

abox does not run your repository's app or a dev server. A run starts it from the repository's own scripts, in a setup or test
command or as an agent's command, and picks its ports from `ABOX_SLOT` ([several runs](#several-runs-in-one-repository)). To see an
app yourself, start it in a session and reach its port over SSH
([open a port](https://abox.my/docs/how-to/sessions/#open-a-port-of-the-box)). The box opens no port to the network.

## Repository secrets

`abox secret` seals a repository's values for the secrets proxy ([secrets](https://abox.my/docs/how-to/secrets/), with
[what to check when a request fails](https://abox.my/docs/how-to/secrets/#when-a-request-fails)). The guarantees are in
[security](security.md#repository-secrets). The proxy, `abox-secrets-proxy.service`, runs only while a secret is set:

```bash
systemctl is-active abox-secrets-proxy
sudo journalctl -u abox-secrets-proxy -n 50     # each secret put into a request: its name, the host, the path
```

The doctor warns when the proxy's CA bundle is out of date (`sudo abox config sync` builds it again), when the box CA ends within
30 days, when a binding is too wide, and while a value lets the agents act on GitHub.

## Changing config

`abox config edit` opens `~/.abox/config.json`, validates it and syncs
([edit and sync](https://abox.my/docs/how-to/configuration/)). By hand: edit the file, `abox config validate`, then
`sudo abox config sync [--dry-run]`. The apply validates, backs up the deployed copy, renders the harnesses' files and agent units
and converges the extensions. `/etc/abox/config.json` is overwritten by the next apply, so edit the admin's file. The upgrade's
preflight and `abox doctor` fail on a deployed configuration that does not pass, and name the first problem. One editor runs at a
time (`~/.abox/.locks/`).

### Syncing the configuration

`abox config sync [--prefer local|box] [--yes] [--dry-run]` keeps `config.json`, `prompts/` and the harness's admin files the same
on your side and the box, then applies. A file changed on both sides is a conflict: `config.json` merges key by key first, and only
a value changed differently on both asks. What a sync replaces is kept in `~/.abox/backups/config-STAMP/` and
`/var/backups/abox/config-STAMP/`. It applies even when nothing moves, so it converges a box. The algorithm is in
[architecture](architecture.md#configuration-flow).

### What restarts when

The apply restarts or reloads only what reads the change ([the core's units](architecture.md#the-cores-units)). The plan lists one
line for each service (`sudo abox config sync --dry-run`).

| What changed | What happens |
|---|---|
| a value agentd reads (a limit, a repository, `mentions.prefix`, a model, a provider's `env`, capacity with the same slots, a provider's socket, a project, a people list, `bindings`) | agentd **reloads**; nothing is interrupted |
| `opencode.jsonc` (models, providers, MCP servers), `provider-env`, a command or plugin, a provider's key, the server's unit | the harness's server **restarts between runs**, then agentd reloads |
| an agent's file (your prompts), a skill | **nothing**: the server reads agents per session |
| agentd's unit or a credential it loads | agentd **restarts**; its runs go on |
| the slots | agentd restarts, the server between runs |
| the web server's unit, socket or credentials | the web server restarts if active |
| an extension's version, units or credential | its units restart; an agents' service **between runs** |
| anything else | nothing |

A restart between runs is owed while a run is in flight: `status` warns `! Restart owed: ...`, new requests queue, and
`abox-restart-owed.path` starts it at agentd's first tick with no run. The default harness's restart is owed while any run is in
flight, another harness's only while a run on that harness is. Once owed, a restart waits until no run at all is in flight. A
paused agentd gives no signal, so it waits for standby off. `sudo abox doctor --fix` restarts at once. An upgrade is refused while
a run is in flight.

### A refused reload

agentd refuses a reload whose files it cannot read or parse, and keeps what it had. The apply fails with the reason, and `status`
and the web show it. Fix the named file (usually `~/.abox/config.json`), then `sudo abox config sync`, with `--prefer local` if the
deployed copy changed too. Do not restart agentd meanwhile: it reads the same files at start. When agentd does not answer the reload
in 30 seconds, abox restarts it once.

### Adding a repository

`abox repos add` with no repository starts a wizard; with `OWNER/REPO` and flags it is scriptable
([add a repository](https://abox.my/docs/how-to/add-a-repository/)). It asks the `github` extension first: a repository the
credential cannot see or push to is refused. On a box with no repository host, or not yet connected, it is added unchecked, with
base `main`; run `sudo abox doctor` once connected.

**Public and private repositories on one box.** abox warns (`repos add`, the apply's plan, the doctor) when enabled repositories are
of both kinds, because text in a public repository's issues can steer agents into the private ones. Keep one trust domain for each
box ([security](security.md#host-and-runtime-boundary)). What GitHub reported is in `/var/lib/abox/repo-visibility.json`.

### The people list

Only a person on the box's people list (or a project's own, which replaces it) starts, steers, stops or asks the status of a run.
A new box lists nobody and the doctor warns. GitHub's own roles are not read.

```bash
sudo abox people list                    # lists, and recent refusals
sudo abox people add alice github:alice
sudo abox people remove alice
```

`add` stores the account's number after the login (`github:alice#583231`), so another account that takes the login later is not the
person. After a rename, remove the old login and add the new. An entry written by hand without the number counts for whoever has
the login, and the doctor warns. `github:ghost` is refused. A change reloads agentd, which drops the queued starts and waiting
messages of a removed person. agentd answers an unlisted person once on each thread, at most 5 a poll. The GitHub setup offers to
add you ([start a task](https://abox.my/docs/how-to/run-an-agent/#what-you-can-write)).

### Bindings

A source with no repositories, such as a chat, names a channel. `bindings` link a channel to a repository or a project:

```json
"bindings": [{"source": "chat", "channel": "C1", "repo": "acme/web"}]
```

Use `"project": "NAME"` for a project, one of the two, and one binding for each channel of a source. A signal with no target gets
one reply for each thread.

### Projects

A project groups repositories: one task, one slot, one draft pull request for each changed repository
([projects](https://abox.my/docs/how-to/projects/)).

```bash
abox project add shop acme/api acme/web
abox project list | show shop
abox project set shop --add acme/docs --remove acme/web
abox project rename shop store
abox project remove shop
```

What an operator may need: a repository is in one project at most, and `repos remove` of a member is refused until it leaves the
project. A move or rename is refused while a run of the project is in flight. The doctor's `projects` line fails when the box's
access does not reach a member (the `github access` row says why), and warns about a disabled one. agentd removes the folders of a
project that is no longer configured at its next start or reload, after its runs end, and leaves what it does not recognise, naming
it in the journal. Delivery first runs setup, tests and the secret scan of every changed repository, and pushes nothing when one
is refused.

## Your own OpenCode agents, commands, plugins and MCP servers

They live in `~/.abox/opencode/` and `config sync` deploys them to `/etc/abox/opencode-admin/`, readable by the agents, so keep
keys out of them. `abox opencode files` (or `abox harness files`) edits them; their rules are on the
[OpenCode page](https://abox.my/docs/reference/extensions/opencode/). The doctor's `admin files` row warns when the deployed copy
has problems (then the configuration does not render; `sudo abox config sync` names them), and `OpenCode drift` when
`/etc/abox/opencode` differs from the render.

## Skills

The box's skills are in the root-owned store `/var/lib/abox/skills/store/`, with `manifest.json` beside it
([add and sync skills](https://abox.my/docs/how-to/skills/)). The harnesses and the workspace helper see it read-only at
`~/.agents/skills`; Claude reaches it through the link `~/.claude/skills`. The doctor's `skills store` row fails when the folder is
missing (`sudo abox config sync`), and `--fix` restores the link and modes. A real folder where the link goes is first copied to
`/var/backups/abox/skills-STAMP/harness-skills/`. What a write replaces is kept in `/var/backups/abox/skills-STAMP/`. After an
uninstall with `--purge-data`, or on a new machine, add your skills before you `skills sync`, or the sync removes them from your
folder.

## Prompts

Seven prompts can be replaced: `run/triage`, `run/build`, `run/correct`, `agent/lead`, `agent/builder`, `agent/reviewer` and
`agent/triage` ([change the prompts](https://abox.my/docs/how-to/prompts/)). Overrides are in `~/.abox/prompts/` and deployed to
`/etc/abox/prompts/`. Defaults are in `/opt/abox/config/prompts/` and `config/roles/`. The doctor warns when a default changed under
an override or the deployed copy differs, and fails when a copy has problems (then abox's defaults are in force). An upgrade keeps
overrides and lists the changed defaults.

## The person's account and the git gateway

`abox-dev` is the person's own account, beside the agents' `abox-agent` ([architecture](architecture.md#the-persons-account)). The
git gateway is the one way it reaches the configured repositories. It never accepts a push to a default branch or a tag, and lets
the person delete or force-push any other branch ([architecture](architecture.md#the-git-gateway)).

| Doctor line | Checks | Fix |
|---|---|---|
| `dev account` | recorded, marked, `0750` home, `nologin`, no other group, no ACL, distinct from the service, agents' and Docker's accounts | `sudo abox upgrade`; for an ACL, `sudo setfacl -b HOME` |
| `gateway` | unit and `abox-gateway.socket` active; only `127.0.0.1:49383` listens, held by root's socket; the secret sealed and its copies match | `sudo abox upgrade`; if another account holds the port, stop it, then `sudo systemctl restart abox-gateway.socket` |

The secret's copies are the sealed credential `abox-gateway-secret`, `~abox-dev/.git-credentials` and root's fingerprint
`/var/lib/abox/gateway-secret.sha256`. Install and upgrade make it again when one is missing or differs. The gateway appends a line
to `/var/log/abox-gateway/gateway.jsonl` for each push, draft and access check, never a credential;
`sudo journalctl -u abox-gateway.service` shows its log.

## The person's sessions

`abox claude` and `abox opencode` open the harness as `abox-dev` on your terminal, in direct mode; agentd takes no part
([work in direct mode](https://abox.my/docs/how-to/sessions/)). The work is in `~abox-dev/work`, `abox push` sends it through the
gateway, and no backup holds it. Each open writes a `session.open` line to the audit with its cost, and the doctor's `budget`
line shows that day's spend beside the runs'. Sessions are never capped. `abox-dev-scratch.timer` deletes files older than a week from the projects' `scratch/` folders.

## Export, backup and restore

```bash
sudo abox export [--dir DIR]                 # non-secret configuration and manifest
sudo abox backup [--out DIR] [--skip ID]     # the whole box, one archive
sudo abox restore [--dry-run] [ARCHIVE]
sudo abox ext backup ID | restore ID [ARCHIVE|DIR]
```

Use and contents: [back up and restore](https://abox.my/docs/how-to/backup-and-restore/). `abox-backup.timer` runs
`abox backup --scheduled` at about 03:30; `"backup": {"scheduled": false}` turns it off, and the doctor warns when the newest archive
is older than 48 hours. A restore refuses an archive made by a newer abox, or by one too old to update. Its rules:

1. It restores only a credential that is missing and that opens on this box. A rotated key is never replaced by an older one.
2. Current configuration, prompts and OpenCode files are kept in `~/.abox/backups/`; a linked `prompts/` or `opencode/` is left
   alone.
3. It restores the missing trees of the catalog, applies, then restores skills (a skill of the same name is replaced and the old
   one kept in `/var/backups/abox/skills-STAMP/`).
4. Each extension's data is restored with its services stopped, after a backup of the data that are there
   (`/var/backups/abox/ID/before-restore-STAMP.tar.gz`; `ext restore` makes the same one). Without that backup they are not
   restored; `abox ext restore --no-backup ID ARCHIVE` goes past it. The replaced OpenCode databases are kept as
   `NAME.before-restore[.STAMP]`, Claude's sessions in `.before-restore.STAMP/`. A damaged `ask.db` is not restored.
5. agentd's state is merged at its start: live runs and cursors stay, a day's cost keeps the higher value, and ledger, trails,
   handoffs and decisions take what they lack. A restored task forgets kept work that the box lacks.
6. The box stays on standby. A failing part does not stop the others; the restore exits 1 and names each.

An upgrade keeps a snapshot in `/var/lib/abox/upgrades/`, which `abox ext restore ID` also accepts. Upgrade and uninstall:
[install](install.md).

## Tests

`tests/run.sh`, `tests/gate.sh` and `tests/fast.sh ITEM...` run the tests ([DEVELOPMENT.md](../DEVELOPMENT.md#test)).
`tests/docs.test.sh` keeps these pages true.

## Troubleshooting

- **No runs at all:** standby, agentd inactive, nobody wrote `/abox`, or the person is not listed. `abox run --dry-run
  --ignore-pause` shows discovery without the server.
- **A run is blocked:** `sudo abox history RUN`, then [the table](#why-a-run-was-blocked).
- **Memory:** off by default. `sudo abox ext status hindsight`, `systemctl status abox-hindsight`, and `sudo docker compose -p
  abox-hindsight ps`. When the API is healthy but `memory@1` does not answer (`curl http://127.0.0.1:8888/health`), run `sudo
  systemctl restart abox-hindsight` ([hindsight](hindsight.md#troubleshooting)).
- **Hindsight plugin fails to load:** the doctor checks that `/etc/abox/opencode/opencode.jsonc` lists the plugin's folder. Read the
  `failed to load plugin` lines in `~abox-agent/.local/share/opencode/log/opencode.log`, and the plugin's own
  `~abox-agent/.hindsight/coding-agents-logs/plugin.log`.
- **Lock held** (`agentd is running: pause it and stop it first`): `~abox/.local/state/abox/agentd.lock`. A dry run never takes it.
- **The doctor's `telemetry` row fails:** run `sudo abox doctor --fix`, which renders the units again.
- **The login link says "login failed":** used, older than 5 minutes, or cut when copied. Run `sudo abox web` again. After five
  failures in a minute, wait a minute.
- **The tunnel is open but nothing connects:** `abox web status`, `sudo abox journal -n 50`, `sudo abox doctor`.
- **The web UI is empty:** no run has finished yet, or runs are older than `limits.trail_retention_days`.
