---
title: Checks and health
description: "What the doctor verifies for an extension without being told, and the checks you add, which are exports of main.ts or commands."
sidebar:
  order: 9
---

abox checks an extension's health without any declaration from you, and `checks` adds checks of your own.

**Prerequisites:** [Services](/docs/guide/services/).

## What is checked by default

With nothing declared, the doctor checks that every unit abox wrote for the extension is active, and that every unit in `packages.units` is active. It also sends `GET /health` to every contract the extension provides ([Contracts](/docs/guide/contracts/)).

When the apply starts or restarts a unit of a provider, it waits for that provider's `/health`. Any 2xx or 3xx status passes. A provider that still waits for its credential can [answer `401`](/docs/guide/contracts/#listen-and-answer-health) instead, and one whose own site does not answer can answer `503` or `429`. abox asks every 2 seconds, up to the providing service's `timeout`. The default is 60 seconds when the service sets none, and the maximum is 3600.

## A check in `main.ts`

`checks` is a list of your own checks. Give each check a `name` and leave out `command`. The check is then the export `checks.NAME` of your folder's `main.ts` (or `main.js`, the entry), which abox's own runner calls.

A check runs as root in the extension's sandbox, with no network. Its data folders are read-only, and it gets the hooks' variables (`ABOX_EXT_OPTIONS`, `ABOX_AGENTS_HOME`, `ABOX_HOOK=check`). It must finish within its `timeout`, which is 10 seconds by default and 30 at most.

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A file and the doctor's check of it.",
  "icon": "icon.png",
  "files": [
    { "target": "/etc/abox/ext/my-tool/greeting.conf", "mode": "0644", "content": "greeting = hello\n" }
  ],
  "checks": [{ "name": "configured", "timeout": 20 }]
}
```

```ts title="main.ts"
import { existsSync } from "node:fs";
import type { Check } from "abox:ext";

export const checks: Record<string, Check> = {
  configured: () => existsSync("/etc/abox/ext/my-tool/greeting.conf") || "greeting.conf is missing",
};
```

The check returns `true` to pass, a string to fail (the doctor shows the string), or `{ warn: TEXT }` to warn ([below](#warn-instead-of-fail)). Anything else, or a throw, fails the check. A name has lowercase letters, digits and `_`, starts with a letter, and is 32 characters at most. Each check has its own name. `abox ext init DIR --service` writes a service and a check like this one. The check reads the heartbeat file that the service writes.

## A check with a command

A check that is not your entry's code gives a `command` instead of a `name`, and never both. The command is a list of words that must exit 0, like a service's `run`. When it fails, the doctor shows the last 2 KiB of its output.

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A check that runs a package's program.",
  "icon": "icon.png",
  "packages": { "apt": ["jq"] },
  "checks": [{ "command": ["/usr/bin/jq", "--version"], "timeout": 20 }]
}
```

Either kind runs in the same sandbox and within the same `timeout`.

## Warn instead of fail

A check can tell the admin about something to look at that is not a failure. Return `{ warn: TEXT }`, and the doctor shows TEXT as a warning instead of a failure:

```ts title="main.ts, an excerpt"
export const checks: Record<string, Check> = {
  configured: () => existsSync("/etc/abox/ext/my-tool/greeting.conf") || { warn: "greeting.conf is missing: sudo abox config sync" },
};
```

Only a check in `main.ts` can warn. A check with a `command` that exits 3 still fails, as it does for any exit code except 0.

## Read the agents' files

The check's sandbox hides the agents' home, so a check cannot read a file there. To read a file, name it in `reads`, as `~/` followed by a path below the agents' home. You can name 4 files at most. This works for both kinds of check.

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A check that reads a file in the agents' home.",
  "icon": "icon.png",
  "checks": [{ "name": "state", "timeout": 10, "reads": ["~/.my-tool/state.json"] }]
}
```

The check is the export `checks.state` of the folder's `main.ts`.

Before the check runs, root copies each file into a new folder that only root can read, and binds the copy at the file's own path, read-only. The check reads the file as it was at that moment, never a file that the agents swap in afterwards. In `main.ts`, the path is under `process.env.ABOX_AGENTS_HOME`.

- A file that does not exist stays missing: the check has to cope with that.
- A link, or a file over 1 MiB, fails the check.
- A file in another harness's reserved folder, or in another extension's `~/.ID` folder, is refused when the extension is added.

Claude's `settings` check works this way. With the Claude sign-in, it warns when the agents' `~/.claude/settings.json` sets an endpoint or key variable.

## When something fails

If a provider's `/health` does not answer before the service's `timeout`, the extension's apply fails and shows the socket and the last 40 lines of each service's journal. `abox ext status` asks the same `/health` and waits 10 seconds at most.

## Who runs them

Only the doctor, when it runs as root, runs a check, because a check runs your code:

```sh
sudo abox doctor
```

`abox doctor` needs root. Without root, such as in the web UI's Health, each of your checks is a warning that ends in `not checked. Run sudo abox doctor to check it`. `abox ext status ID` shows an installed extension's units and its health.

The keys are in [`checks`](/docs/reference/manifest/#checks). See also [Read the doctor](/docs/how-to/doctor/).

**Next:** [Testing](/docs/guide/testing/)
