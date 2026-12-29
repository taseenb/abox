---
title: Read the doctor
description: "Check a box's health with the doctor and the status command, repair safe drift, and read the results."
sidebar:
  order: 12
---

`abox doctor` checks the whole box and tells you what is wrong. `abox status` gives a shorter answer: what the box is doing now.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)).

## Run it

```sh
abox doctor
abox doctor --fix
abox doctor --json
```

The doctor checks the platform, the instance manifest, the accounts, the tool tree, the configuration, the credentials, each harness, the harnesses' isolation, the prompts, the repositories, the projects, the people list, the skills store, the units, the server, the web UI, the daemon, the capacity, the budgets, the extensions (including the repository host's rows), the git gateway, the firewall, the backups, the logs and standby.

The `standby` row says whether the box is on standby. Both states are ok.

The doctor runs the checks of every harness that the configuration holds. A harness that is still recorded but that the configuration no longer holds has no rendered configuration, so the doctor skips its checks and prints one line (`checks: skipped (not in the configuration)`). When the harness of runs that name none is awake and has a server, the doctor asks it for its health and then for the models you configured. The doctor does not wake an idle harness. For each other harness, it checks the service, the packages, the configuration and the models. The doctor holds no password for a harness.

- `--fix` first repairs safe drift: file ownership, the firewall, rendered units and configuration. It also limits the web account's access to the service account's home to what agentd shares with it. It releases a run's leftover working copy that no run uses. It starts a service of abox that is stopped, and restarts only what needs it. It does not wait for a run in flight, so a restart can interrupt one. It starts a harness's socket that is down. It does not repair another extension's services: `abox config sync` does. Then it runs the checks. Each repair is one line, followed by the usual report:

  ```text
  ✓ Fixed: ownership and modes
  ✓ Fixed: the units and the harness's configuration
  ✓ Fixed: the units · agentd restarted
  ```

  The first two lines show on every `--fix`, even when nothing was wrong.

  A repair that did not work shows as a `✗ Could not fix: ...` line, and its details are printed under `Details:`. `-v` prints them as they happen.
- `--json` prints the report as one JSON object and keeps no log.
- The install ends with its own run of the doctor. In that run, a code host's credential that is not set yet is a warning with the next step, not a failure. An example is the `github` extension before any App key or token is sealed. Because of this warning, an install without a credential completes. A plain `abox doctor` still fails that row until a credential is sealed.

A run by a person keeps its log at `/var/log/abox/doctor-<time>.log`, where the time is in UTC (`YYYYMMDDTHHMMSSZ`). The link `latest-doctor.log` points to the newest one. `abox logs` shows the newest install, upgrade or doctor log. When the report has a failure, it ends with three lines:

- `Run sudo abox doctor --fix to repair safe drift.`
- `This check's log:` and the path of that file.
- `Install logs:` and their folder.

Rows that the repository host adds are named by its id, for example `github`. The row `This box has no repo host, so no work starts. Run sudo abox ext add github to add one` means that you should add the `github` extension. See [Add, remove and purge an extension](/docs/how-to/extensions/).

## The agents' Claude settings

A box that runs Claude on your Claude sign-in has a file that the agents own: `~/.claude/settings.json` in their home. On a default box, this is `/home/abox-agent/.claude/settings.json`. If the file sets an endpoint or a key, later runs may send their conversations to another endpoint or use another key. Such a setting is a variable in `env`: `ANTHROPIC_*`, `CLAUDE_CODE_*`, a proxy (`HTTP_PROXY`, `HTTPS_PROXY` or `ALL_PROXY`, in any case), `NODE_OPTIONS`, `NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED` or `SSL_CERT_FILE`. It can also be a helper key: `apiKeyHelper`, `awsAuthRefresh`, `awsCredentialExport` or `otelHeadersHelper`. The doctor also warns when the file is not valid JSON, because Claude Code may still read it. A run steered by a prompt injection could have written the file. The doctor reads a copy of the file and warns:

```text
[warn] extension claude-code — checks.settings: the agents' Claude settings (~/.claude/settings.json) set env ANTHROPIC_BASE_URL. With a subscription sign-in, later runs may use another endpoint or key. Remove it, or use an API key. Run sudo abox provider login anthropic
```

The warning names the keys and never their values. To clear it, remove the keys from the file. Edit the file as the agents' account. The check runs on a box with no Anthropic key sealed, which runs on the sign-in ([Claude: sign in with a key or with your subscription](/docs/how-to/harnesses/#claude-sign-in-with-a-key-or-with-your-subscription)). On an API key, Claude Code starts in a way that ignores these settings.

The check needs root. `abox doctor` always runs as root: on the box, use `sudo`. From a laptop, it runs with sudo on the box by itself.

## Status

```sh
abox status
abox status -v
```

```
abox 0.44.0 on this Mac · box box-1 (default)

THIS MACHINE
  Client      abox 0.44.0
  Boxes       ~/.config/abox/boxes.json · default: box-1
  Config      ~/.abox/config.json

BOX  box-1 · admin@192.0.2.10 · abox 0.44.0
  Harness     Claude · signed in (subscription)
  Agents      ● standby                    end it: abox standby off
  Runs        0 running · 1 slot (limited by RAM)
  Spend       unlimited · the harness reports no cost on a sign-in
  Models      default   anthropic/claude-haiku-5-5   medium
              small     = default
              abox      = default
              triage    anthropic/claude-sonnet-5-5
              lead      anthropic/claude-opus-5-5
              builder   anthropic/claude-opus-5-5    high
              reviewer  anthropic/claude-opus-5-5    high
              explorer  = default
  Extensions  Claude · Docker · GitHub · Memory · mise
  Config      ~/.abox/config.json on the box (valid)

! Config changed on the box. Run abox config sync
More detail: abox status -v · checks: abox doctor
```

THIS MACHINE is the client: its abox, its list of boxes and its own configuration. On the box itself, this section is left out and the box is named `BOX  HOSTNAME (this machine)`. Problems (`✗`) and warnings (`!`) come last, each with its command. `Next:` appears only when there is a problem. `-v` adds the details under `DETAILS`. These are the account, the tool tree, the manifest, the deployed configuration, the units, the server and the daemon's state, one item per line. The daemon's state includes a run's id, its session, the last run and the queue.

From a client, `abox status` runs with sudo on the box, as the doctor does. If the box asks for a sudo password, you type it once, and the run state is shown. The commands it prints are the ones you run on the client. On the box itself, `abox status` needs no root.

The agents' row shows one of these:

| Row | Meaning |
|---|---|
| `● working: building o/r#8` | one or more runs are in flight, each with its phase |
| `● idle` | no run in flight |
| `● standby` | the box is on standby: no new work starts (`abox standby off`) |
| `● standby · still working: building o/r#8` | runs that started before standby still go on and still spend |
| `● waiting for repo-host@1: starts no work` | no repository host is installed, so agentd starts nothing. With no harness, the row names `agent-harness@1` |
| `● no status yet` | agentd has not written its state yet |
| `the run state needs root` | you ran `abox status` without root; the row says how to read it |
| `✗ error` | the daemon's last cycle failed. The message follows, with the problems |
| `✗ not running` | agentd's unit is not running (`abox doctor --fix` starts it) |

`Runs` counts the runs. On a terminal of 80 columns or more, each run in flight is a lane below it:

```
  Runs        2 running · 3 slots (limited by CPU)
              acme/web#142  ■ ── ■ ── ▣ ── □ ┃ ○  builder · round 1  $0.42
              acme/api#138  ■ ── ■ ── ■ ── ■ ┃ ○  agentd · verifies  $1.10
```

The four stations are the triager, the lead, the builder and the reviewer. `■` is done, `▣` is at work and `□` is still to come. `┃` is agentd's own step, and `○` is the draft pull request. With `NO_COLOR=1` each station is its role's letter, upper case at work. In a pipe there are no lanes.

`Spend` shows `today $X of $Y` against the day's limit, and adds `no limit` when there is no limit. While one run is in flight, it also shows `this run $A of $B`. With more, it shows how many, such as `2 runs in flight`. When no limit can count the cost, the row shows one of these:

- `unlimited · the harness reports no cost on a sign-in`
- `unlimited · REF has no price`, where `REF` is the default model
- `unlimited · the harness reports no cost for REF`

`abox status --json` has the same information as fields: `auth`, `models`, `extensions`, `agents`, `runs` and `spend`. From a client, it also has `client`.

## In the web UI

In the web UI, open Health, then Doctor, and press the button to run it. It only checks: `--fix` is a command. See [Open the web UI](/docs/how-to/web-ui/).

**Next:** [Logs and history](/docs/how-to/logs-and-history/)
