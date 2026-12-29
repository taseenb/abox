---
title: Services
description: "Declare a program abox runs for the extension: abox writes its units, its account and its sandbox."
sidebar:
  order: 3
---

A service is a program your extension runs on the box. You declare it in `services`. abox then writes its systemd units from the declaration, with the sandbox settings in their text. You write no unit file yourself.

**Prerequisites:** [Start with abox ext init](/docs/guide/ext-init/). `abox ext init DIR --service` writes a service like this one.

## A service in `main.ts`

Declare the service and leave `run` out. The service is the export `services.NAME` of your folder's entry file, `main.ts` (or `main.js`). abox's own runner calls it.

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A heartbeat service on its own account, with no network.",
  "icon": "icon.png",
  "services": {
    "heartbeat": {}
  }
}
```

```ts title="main.ts"
import { setTimeout as sleep } from "node:timers/promises";
import type { Service } from "abox:ext";

export const services: Record<string, Service> = {
  async heartbeat(ctx) {
    while (!ctx.signal.aborted) {
      ctx.log("alive"); // stderr: the unit's journal
      await sleep(60_000, undefined, { signal: ctx.signal }).catch(() => {});
    }
  },
};
```

abox writes the unit from the declaration, with the sandbox in its text, as it would for a command. The account, the network and the credentials come from the declaration, never from the code. The service runs until the function returns or `ctx.signal` aborts. The signal aborts when systemd stops the service (SIGTERM). Node strips the types, so there is no build. `abox ext types --out abox-ext.d.ts` writes the types for your editor. A service receives `ctx.log`, `ctx.signal` and `ctx.options`. If `main.ts` has no export of that name, the unit fails with this message: `main.ts exports no service "heartbeat"`. `abox ext validate` and the add command find the problem first.

The one service that a `compose.yaml` implies runs Compose instead. That service is named after the id ([below](#a-compose-extensions-id-is-24-characters-at-most)).

## The unit and its name

The system unit is `abox-ID.service` when the service's name is the id, and `abox-ID-NAME.service` otherwise. For `my-tool` above, the unit is `abox-my-tool-heartbeat.service`. A service that runs as the agents is a user unit named `ID.service` or `ID-NAME.service`.

A service name matches `^[a-z][a-z0-9-]{0,23}$`, so it has at most 24 characters.

## The account and the network

`as` chooses the account that runs the service:

- `own` (the default): an account named `ID`, which can write only `/run/ID` and its state folder;
- `root`: the root account, inside the sandbox (elevated);
- `agents`: the agents' user manager, with the agents' powers.

`network` (elevated) lets the service connect to other hosts. Without it, a system service has only its own loopback. With it, the service still cannot reach the box's loopback, link-local or multicast addresses. It cannot reach the local network, Docker's containers or the box's own private address either, and nothing there can reach the service. The box's name servers stay reachable.

No key opens the local network. An [operation](/docs/guide/admin-operations/) with `network` has the same limits.

These limits do not cover three cases:

- When the box asks a name server at a private address, that address is open on every port. On most Ubuntu boxes the name server is `127.0.0.53`, which answers name lookups only.
- Public addresses are open. On a network with IPv6, the other machines usually have public IPv6 addresses.
- On a box with a public address, a service with `network` that listens on every address can be reached from the internet.

A `oneshot` service stays active after it exits. abox limits how often the other services restart. abox records the inputs of each started unit: its text, the extension's digest and the credentials it loads. abox restarts the unit when one of them changes.

## Stop on SIGTERM

A service that runs as root must handle SIGTERM. On systemd 257 and later it runs in a PID namespace of its own, where its main process is PID 1, and the kernel drops a signal that PID 1 has no handler for. Such a service waits 90 seconds at each stop, removal and update, and is then killed. A service on the extension's own account has no such namespace. In a service of the entry, abox's runner handles SIGTERM and aborts `ctx.signal`. A Node program of your own calls `process.on("SIGTERM", …)`. A shell script sets a trap, as in `/bin/sh -c 'trap "exit 0" TERM; sleep infinity & wait'`.

## A service with a command

A service that is not your entry's code gives a `run` command (and a `stop` command, when it has one). This can be a package's program, a pinned download, or a Node file of your own that is a program with a `main` of its own, as a contract's provider is:

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A heartbeat service that is a program of its own.",
  "icon": "icon.png",
  "services": {
    "heartbeat": { "run": ["{{node}}", "{{ext.dir}}/heartbeat.ts"] }
  }
}
```

`run` and `stop` are lists of words. There is no shell, so a `$` or `%` in a word is never expanded. The first word is one of:

- an absolute path, such as a package's `/usr/bin/NAME`;
- `{{node}}`, the box's own Node, followed by your `.ts` or `.js` file;
- `{{ext.dir}}/FILE`, a text file of your folder with a `#!` line.

The unit, the account and the sandbox are the same as for an export. The difference is the program. Yours is a whole program, and abox's runner is not part of it.

## A Compose extension's id is 24 characters at most

A `compose.yaml` at the folder's root implies a service named after the id. Since a service name is 24 characters at most, a Compose extension's id is 24 characters at most, not 32.

A Compose file also implies `requires: docker` and Docker access, so the extension is root-equivalent. Its Compose project is named `abox-ID`. `abox ext init DIR --compose` writes a working Compose extension.

## A Compose file's network

Your `compose.yaml` must hold this block:

```yaml title="compose.yaml"
networks:
  default:
    driver_opts:
      com.docker.network.bridge.name: ${ABOX_BRIDGE:?abox sets it}
```

abox sets `ABOX_BRIDGE` in the environment of your units, data hooks and command checks. abox refuses a file without the block, and a file with any other network. A service can still use `network_mode: none` or `network_mode: service:NAME`.

The containers reach the internet and each other. abox's firewall stops them from opening a connection to the box or to the local network. The box still reaches the ports that they publish.

The extension needs Docker 28 or later. abox refuses to install it on an older Docker, and tells the admin how to update.

## Next steps

The manifest keys are in [`services`](/docs/reference/manifest/#services). To keep a service's state, see [Data and backups](/docs/guide/data/). To have the doctor check it, see [Checks and health](/docs/guide/checks/).

**Next:** [Contracts](/docs/guide/contracts/)
