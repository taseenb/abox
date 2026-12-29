---
title: Logs and history
description: "Read what the box did: the run history, the journal, the install, upgrade and doctor logs, and the audit trail."
sidebar:
  order: 13
---

abox keeps five records that you can read: a line for each run, the live journal of its services, the newest install, upgrade or doctor log, an audit trail of every change, and the git gateway's record of your sessions' pushes.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)).

## What each run did

```sh
abox history
abox history -n 50 --repo acme/web
abox history --project shop
abox history RUN
```

The first three commands list runs, one line each: time, run id, thread, trigger, outcome, pull request, duration, cost, review, harness and models. A correction's outcome starts with `fix:`, and the thread of a project's run ends with the project's name. The list shows the last 20 runs. `-n N` shows the last N runs, and `-n 0` shows them all. `--repo OWNER/REPO` limits the list to one repository. `--project NAME` limits it to one project, and the name is matched without case. `--repo` and `--project` do not go together. `--json` prints it for scripts. With a run id, `abox history RUN` shows that run's stages, sessions and steps. A blocked run also shows its `class:` and `recover:`, the steps to fix it. A run's last 8 hex digits name it, as the footer of its comments shows them: `abox history 4f2a9c1e`. The task commands and the web's `/runs/4f2a9c1e` take them too. When several runs end with the same digits, abox lists them and asks for the full id. The list holds runs only. The explorer's answers and abox's reads of plain messages on a task's thread are no run, so they have no line.

## The journal

```sh
abox journal -n 100
abox journal -f
abox journal --unit agentd,harness
abox journal --ext github
```

The journal is what the box's services print as they run. `-f` follows it. `--unit` picks the services. The choices are `harness`, `agentd`, `web`, `secrets-proxy`, `helper`, `gateway` (the git gateway) and `session` (your sessions' server and terminals). The harness choice means every harness the box holds, Claude, OpenCode or both; a harness's id or alias (`claude-code`, `claude` or `opencode`) picks that one alone. With two harnesses, each harness's line is named by its id. The default is `agentd,harness,web`. `--ext ID` shows an installed extension's lines instead. These are the lines of its services (including the agents' user services), data hooks, operations and export check. On the box, `--ext` needs `sudo`. It does not go with `--unit`. `--json` prints one entry per line.

## Install, upgrade and doctor logs

```sh
abox logs
abox logs -n 200 -f
```

This shows the newest log that abox wrote: an install's, an upgrade's or a doctor's. After an upgrade, whether it failed or not, this is the upgrade's own log. It is the full log that the output of a failed upgrade points to (`Full log:`). Each of these commands prints one line for each step and keeps every line in its log under `/var/log/abox`. `-v` on the command prints the same lines as it runs.

## The audit trail

```sh
abox audit -n 50
```

abox records every change made from the CLI or the web UI. The record shows when it happened, where it came from (`cli`, `web`, or `ask` for a proposal of `abox ask`), who made it, what it was and how it ended. The trail is the file `/var/log/abox/admin.jsonl`. The command shows the oldest line first. `-n N` shows the last N lines. N is from 1 to 1000, and 50 by default. abox keeps at least the last 31 days of the trail.

The git gateway keeps its own record of what your sessions push: `/var/log/abox-gateway/gateway.jsonl` on the box, one line for each push, draft pull request and access check. `abox audit` does not show it.

## In the web UI

The Logs page starts paused. Press play to follow the logs. It also has a Files tab. The audit trail is under Health, then Audit. See [Open the web UI](/docs/how-to/web-ui/). The web UI masks anything that looks like a secret. `abox journal` shows the lines as they are, so read them before you share them.

**Next:** [Ask abox a question](/docs/how-to/ask/)
