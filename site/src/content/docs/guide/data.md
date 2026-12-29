---
title: Data and backups
description: "Declare the folders an extension keeps, who owns them, and the hooks that back them up and restore them."
sidebar:
  order: 8
---

An extension that keeps state declares its folders in `data`. abox makes them, keeps them when the extension is removed, deletes them on a purge, and can back them up.

**Prerequisites:** [Services](/docs/guide/services/).

## The folders

`data.dirs` lists the folders the extension keeps: `/var/lib/ID…`, `/var/backups/ID…` or `~/…`. It may also list `/var/lib/X`, where `X` is an apt package that the extension installs. abox refuses the extension when that folder was on the box before.

abox makes the root folders, those outside `~/`, before any data hook runs. Your program makes a `~/…` folder. abox makes a missing one only before a restore, as the agents'. A root folder belongs to root and has mode `0700`. It is `root:ID` with mode `0750` when the extension's packages made a group `ID`.

`abox ext remove` keeps the data folders. `abox ext purge` deletes them, and it also deletes the extension's archives in `/var/backups/abox/ID/`. A purge also deletes the empty folders left above the data, up to `/var/lib/ID` and `/var/backups/ID`. To keep an archive, copy it elsewhere first. A purge keeps the root folders while the extension's packages stay installed, and it warns you.

When `data.dirs` holds `/var/lib/ID` itself and at least one service runs as `own`, abox gives each such service, and each operation, `StateDirectory=ID`. Then systemd makes `/var/lib/private/ID` and links `/var/lib/ID` to it, and the service writes there. The hooks of this folder run as root and reach the same folder through the link.

A program that does not run as root, such as a container's account, owns its folder through `data.owners`. This key maps a folder below `/var/lib/ID/` or `/var/backups/ID/` to a uid from 1 to 65533. abox makes the folder, sets it to `UID:UID` with mode `0700` at every apply, and counts it as a data folder. A folder with an owner cannot be inside the services' state folder.

## Backup and restore in `main.ts`

`data.backup` and `data.restore` are the only hooks an extension has. Set each to `true`, and the hook is the export `backup` or `restore` of your folder's `main.ts` (or `main.js`, the entry), which abox's own runner runs. Each hook runs with no network and has 30 minutes. It runs as root, or as the agents when the data folders are in their home ([below](#data-in-the-agents-home)). A backup puts what it writes in the archive's `ext/ID/` folder. A restore gets that folder back, and abox never calls it with an empty one. Set `backup` and `restore` together.

abox runs the backup hook at every backup: `abox backup`, `abox ext backup`, before an upgrade, before a restore replaces the data, and at a removal, for a final backup. `abox ext purge` on an installed extension removes it first, so the hook runs then too, and then deletes that final backup with the data. A hook that fails stops the whole `abox backup`, an upgrade, and a restore of the extension. A removal goes on with a warning, and the data folders stay. When there is nothing to back up, such as when the service is stopped, leave the folder empty. abox then keeps no archive.

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A service that keeps its state, backed up every night.",
  "icon": "icon.png",
  "services": {
    "serve": {}
  },
  "data": {
    "dirs": ["/var/lib/my-tool"],
    "backup": true,
    "restore": true,
    "scheduled": true
  }
}
```

```ts title="main.ts"
import { cpSync, lchownSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import type { Hook, Service } from "abox:ext";

export const services: Record<string, Service> = {
  async serve(ctx) {
    // writes its state in /var/lib/my-tool while it runs
    await new Promise((stopped) => ctx.signal.addEventListener("abort", stopped, { once: true }));
  },
};

export const backup: Hook = ({ args }) => {
  cpSync("/var/lib/my-tool", args[0], { recursive: true }); // args[0]: the empty folder abox hands the hook
};

export const restore: Hook = ({ args }) => {
  const dir = "/var/lib/my-tool";
  cpSync(args[0], dir, { recursive: true });
  // the hook runs as root: give the files to the account that owns the folder
  const { uid, gid } = statSync(dir);
  for (const name of readdirSync(dir, { recursive: true, encoding: "utf8" })) lchownSync(join(dir, name), uid, gid);
};
```

This hook runs as root, so a restore must give the files back to the service's account. abox does not stop your service for a backup, so back up in a way that is safe while the service writes, such as a database's own dump. For a restore, abox stops your extension's services before the hook and starts them after it, also when the hook fails. So a restore hook cannot ask your service for anything.

`scheduled: true` adds the extension to the nightly backup. `ctx.args` holds the hook's arguments, with the folder first. `ctx.env` holds its variables, including `ABOX_EXT_OPTIONS`, the options as JSON. The hook returns when it is done. A throw fails the backup or the restore with the throw's message.

## Data in the agents' home

When `data.dirs` names `~/…` folders, the hooks run as the agents' account, not as root. The agents own these folders, so a root hook could be led elsewhere by a link.

- With hooks, `data.dirs` are all in the agents' home or all outside it. abox refuses a mix.
- The hook finds the home in `ctx.env.ABOX_AGENTS_HOME`. It sees its own folders there and nothing else of the homes.
- Each folder is a mount of its own. Replace what is in it. The hook cannot rename or delete the folder itself.
- What the hook writes is the agents' already, so a restore changes no owner.
- A backup may hold only files and folders. Leave links out, because a link in the backup folder fails the backup.
- When a folder is there but the hook cannot read it, throw. An empty backup folder means that there is nothing to back up.

## Hooks with files

A hook that is not your entry's code is a file of your folder. Give `data.backup` and `data.restore` a path each:

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "A service that keeps its state, with hooks that are programs of their own.",
  "icon": "icon.png",
  "services": {
    "serve": {}
  },
  "data": {
    "dirs": ["/var/lib/my-tool"],
    "backup": "hooks/backup.ts",
    "restore": "hooks/restore.ts"
  }
}
```

The folder also holds `hooks/backup.ts`, `hooks/restore.ts` and the `main.ts` that exports `services.serve`.

The file is a `.ts`, `.mjs` or `.js` file that the box's Node runs, or a script with a `#!` line. It gets the folder as its first argument and the options as JSON in `ABOX_EXT_OPTIONS`. Exit code 0 means success.

- Node strips the types, so a `.ts` hook uses erasable syntax only: no `enum`, `namespace` or parameter property.
- Do not start a hook with `#!/usr/bin/env node`. `node` is not on the box's `PATH`, so abox refuses it. Name the file `.ts`, `.mjs` or `.js` instead.
- A hook runs with the umask `0077`, so only its own account can read what it creates. A hook that writes a file for another account makes it readable itself.

## Run them by hand

```sh
abox ext backup my-tool
abox ext restore my-tool
```

`abox ext backup` writes an archive to `/var/backups/abox/ID`, or to the folder that `--out DIR` names. `abox ext restore` takes an archive or a folder. Without one, it uses the newest archive that holds the extension.

There is no hook of its own for an install, an update or a removal. (A removal runs the backup hook, for a final backup.) When your case is not covered, the answer is a declaration that abox lacks. A script is not the answer.

The keys are in [`data`](/docs/reference/manifest/#data).

**Next:** [Checks and health](/docs/guide/checks/)
