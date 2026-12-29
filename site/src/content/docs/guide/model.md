---
title: The extension model
description: "What an extension is: a folder and its manifest, the id that names everything it makes, and the risk levels."
sidebar:
  order: 1
---

An extension is a folder that gives the box and its agents more: Debian packages, pinned npm tarballs, files, a pinned program, services, a Compose project, data folders, variables, `PATH` entries, skills and plugins for the box's harness. The manifest, `extension.json`, declares all of it. abox runs no install or removal script of yours: it does each step from the manifest. Your code runs as root only where the manifest says so (a root service, a check, a data hook), in abox's sandbox. A removal runs the backup hook once, for a final backup. `abox ext purge` of an installed extension removes it first, so the hook runs then too, and the purge deletes that backup with the data.

**Prerequisites:** [Concepts](/docs/get-started/concepts/).

## The folder

Only `extension.json` and the icon are required. A simple extension is three files: `extension.json`, `icon.png` and `main.ts`. The other names are conventions.

| Path | What |
|---|---|
| `extension.json` | the manifest, at the folder's root |
| `icon.png` | the extension's icon, which the manifest's `icon` names: a PNG of exactly 256 × 256 pixels, at most 64 KiB ([the icon](#the-icon)) |
| `main.ts` (else `main.js`) | the entry. It holds the code of every operation, service, check and data hook that the manifest declares with no command. abox finds it by this name |
| `page.ts` (else `page.js`) | a page of one script. abox writes its `index.html` and strips its types |
| `web/` | a larger page; abox finds `web/index.html` by this name |
| `compose.yaml` | a Compose project the extension runs; abox finds it by this name |
| `skills/NAME/SKILL.md` | a skill for the box's agents. abox finds it, and the manifest never declares it. abox adds it to the box's skills store, and the extension (`ext:ID`) owns it. `abox skills remove` refuses to remove it, removing the extension drops it, and abox refuses to add it if an admin's skill already has that name. An outside extension's skill may hold nothing that looks like a credential, so write an example key as `<your-key>` |
| `README.md` | for people. abox ignores it |
| any other file | a module the entry imports (`./lib.ts`), or a file the manifest names, such as a `source`, a command's program or a hook |

Some files never ship with the extension: your tooling (`extension.schema.json`, `abox-ext.d.ts`, `tsconfig.json`, the root's `test/` folder, `contracts/*/fake.ts` and `check.ts`), dot files and `node_modules/`. In a git folder, a file that git ignores does not ship either. An untracked file that git does not ignore does ship, so keep no secret or private note in the folder. `abox ext validate --show DIR` lists the files that ship.

abox writes every unit file from the manifest. A unit file in your folder is never installed.

The manifest declares, and the entry implements. [An operation](/docs/guide/admin-operations/#an-operation-in-maints), [a service](/docs/guide/services/#a-service-in-maints), [a check](/docs/guide/checks/#a-check-in-maints) and [a data hook](/docs/guide/data/#backup-and-restore-in-maints) with no command each run the entry's export of the same name, under the account and in the sandbox that the declaration sets. A folder with both `main.ts` and `main.js` is a problem. So is a declaration with no command in a folder with no entry.

A small file's text can sit in the manifest too. A `files` entry gives exactly one of `content`, `source` (a file of your folder, for a large file) and `url`. `content` is a string, written as it is, or any other JSON value, written as JSON indented by two spaces. `"render": true` fills in `{{options.NAME}}` in it, as it does in a `source`:

```json title="files, an excerpt of extension.json"
"files": [
  { "content": "greeting = {{options.greeting}}\n", "target": "/etc/abox/ext/my-tool/greeting.conf", "mode": "0644", "render": true }
]
```

The tree has limits of 1,000 entries, 16 MiB in all and 4 MiB for each file. Every file is UTF-8 text. A file over 256 KiB, or one with a line over 1,000 characters, is a note. The admin's consent flags it as hard to review. An outside extension has a stricter limit for the programs abox runs. It is refused if a data hook file, or a program that a `run` starts as `{{ext.dir}}/FILE`, is over 256 KiB.

## The icon

Every extension has an icon: a PNG of exactly 256 × 256 pixels (square), at most 64 KiB, transparency allowed. The manifest's `icon` names its file (`"icon": "icon.png"`). The icon holds its image alone: a `.png` file of the image's chunks only, with no text, time or colour profile in it and nothing after its end, outside `skills/`, which no `files[]` entry installs. `abox ext validate`, `ext add` and `ext update` refuse an extension without one, or with one that breaks this rule, and their message states the rule. `abox ext init` writes a placeholder for you to replace.

The web UI shows the icon beside the extension's name: in Configuration > Extensions, in the consent, at the head of the extension's page in Settings and on its Settings tab, from 16 to 48 pixels. A single size of 256 pixels stays sharp at each of them, on screens of two and three times the density.

- Keep it legible at 16 pixels: one mark, few details, no text.
- Leave a margin. abox draws the whole canvas, so a mark that touches the edges looks larger than its neighbours.
- Make it read on a light and on a dark background. A mark on a tile of its own, with rounded corners and transparency around them, works on both.
- Export it at 256 × 256 pixels without metadata (many editors add text, time, Exif or colour profile chunks by default, which the rule refuses), or from an SVG with `rsvg-convert -w 256 -h 256 icon.svg -o icon.png`. Then check it with `abox ext validate DIR`.
- Use another project's logo only as its owner allows. Many owners require written approval for any use of their logo.

The icon is the extension's one file that is not text. Every other file must be UTF-8 and hold no NUL.

## The id is the namespace

The id has lowercase letters, digits and dashes, is 2 to 32 characters long, and starts with a letter. Every name that the extension makes contains the id, so two extensions never share a name, and abox can remove exactly what an extension made:

| What | Name |
|---|---|
| system units | `abox-ID.service`, `abox-ID-NAME.service` |
| the services' account | `ID` |
| credentials | `ID_NAME`, with the id's dashes written as `_` |
| root files | `/etc/abox/ext/ID/`, `/opt/abox/tools/ID/` |
| its page | served at `/x/ID/`, shown at `/settings/x/ID` |
| root data | `/var/lib/ID`, `/var/backups/ID` |
| a folder in the agents' home | `~/.ID/`. No other extension may declare anything in it |
| a provided contract's socket | `abox-ID-SLUG.socket` and `/run/abox-svc/SLUG/ID.sock`, where `SLUG` is the contract's name with a dash, such as `trigger-1` |
| runtime | `/run/ID/`, and the transient units `abox-op-ID_…`, `abox-hook-ID_…` and `abox-check-ID_…` |

An outside extension's id cannot be `abox` or `abox-*`, the id of an extension that abox ships, or the name of a system folder (`systemd`, `journal`, `apt` and others). It also cannot be a name that abox uses for its own units, credentials or operations, such as `backup`. `abox ext validate` reports all of these except the id of an extension that abox ships: the box checks that one when the extension is added.

## Risk levels

abox computes a level from the manifest. The consent shows the level first, with one line for each reason.

- **root-equivalent**: Docker engine access (a `compose.yaml` implies it) or an apt repository.
- **elevated**: apt packages, npm tarballs (`packages.npm`, pinned by their integrity), packaged units, a service that runs as root or uses the network, a download, a model (`models` uses a provider's sealed key), an operation that uses the network, an MCP server for the agents (`agents.mcp_servers`), a check that reads files of the agents' home, a plugin for a harness (`harness.ID.plugins`), a page that may ask an operation that writes, or providing `trigger@1` (it can start agent runs), `repo-host@1` (it holds code-host credentials) or `agent-harness@1` (it runs the agents, and only abox's own harnesses may provide it).
- **low**: everything else.

Declare only what you need. An outside extension and one of abox's own follow the same rules. No extension has more privilege because of where it comes from.

## The smallest manifest

Four keys identify an extension, and a fifth names its icon. Every key you add is listed in [extension.json, key by key](/docs/reference/manifest/).

```json title="extension.json"
{
  "id": "my-tool",
  "version": "0.1.0",
  "name": "My tool",
  "description": "What my-tool gives the box and its agents, in one sentence.",
  "icon": "icon.png"
}
```

The keys are in [extension.json, key by key](/docs/reference/manifest/).

**Next:** [Start with abox ext init](/docs/guide/ext-init/)
