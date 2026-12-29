---
title: Testing
description: "Check an extension in steps: validate it, check its types, run it here, preview its page, try it on a box you can wipe, update it, and remove it."
sidebar:
  order: 10
---

Validate, run and preview the extension on your machine, with no box and no root. Then try it on a box you can wipe with `ext dev`.

**Prerequisites:** an extension folder ([Start with abox ext init](/docs/guide/ext-init/)). Node 22.18 or newer (on Node 23, 23.6 or newer) runs `ext run` and `ext preview`. A Node below 26 gets a warning, because the box runs Node 26. For the box steps, a box you can wipe.

## 1. Validate

```sh
abox ext validate ./my-tool
```

It reads `extension.json` strictly and shows every problem at once, one per line, in one round: the unknown keys first, then the rules' problems. Each line is `extension ID: FILE:LINE:COL: ` and then the problem in its own words. A key that the file lacks is placed at its nearest parent. A value of the wrong type still stops the rules for that round. For a misspelled key, the line adds `Did you mean`. When the folder is fine, it prints `ok`, the id, the version and the tree's digest:

```text
ok hello 1.2.0 sha256:…
note: requires docker: checked when it is added
note: whether its id is one of abox's own extensions': checked when it is added
```

A `note:` line reports something that only a box can settle. Problems look like this:

```text
extension hello: <DIR>/hello/extension.json:7:3: require: unknown key. Did you mean "requires"?
extension hello: <DIR>/hello/extension.json:8:88: files[0].mdoe: unknown key. Did you mean "mode"?
extension hello: <DIR>/hello/extension.json:8:13: files[0]: mode "" must be four octal digits, 0 first (0644)
note: whether its id is one of abox's own extensions': checked when it is added
```

Other problems name the rule they break:

```text
extension hello: <DIR>/hello/extension.json:3:3: version "1.2" is not MAJOR.MINOR.PATCH
extension hello: <DIR>/hello/extension.json:8:46: files[0].target: "~/.ssh/greeting.txt" is abox's own
<DIR>/hello: files/again.txt is a symbolic link. Only plain files are allowed
```

A problem with the folder's files, such as a symbolic link, has no line and column.

In a script or in CI, the exit code is the result. `--json` prints `{ok, id, version, digest, problems, notes}`.

Suppose the folder has an entry, `main.ts` (or `main.js`), and the manifest declares an operation, a service, a check or a data hook with no command. Then validation also imports the entry and names each declaration that the entry does not export:

```text
extension hello: main.ts exports no op "hello"
```

The import uses Node 26's permission model. The folder is read-only, with no network, child process or worker. The import needs Node 26 on your machine (or the box's own). Without Node 26, a note says `the entry's exports are checked on the box before it is added, because this machine has no Node 26`, and the box does that check before `abox ext add` or `abox ext update` applies anything. A folder with both `main.ts` and `main.js`, or a declaration with no command and no entry, is also a problem.

When the extension has a page, validation also strips each `.ts` file of the page, as the box does when it places the page. It reports the first file that does not strip, for example because of an `enum`. Without Node on your machine, a note says that the box checks the page.

Validation also reads each shipped `.ts`, `.mts`, `.cts`, `.js`, `.mjs` and `.cjs` file for its imports. A shipped file imports only its own folder, `node:` modules and `import type … from "abox:ext"`. It may also import an absolute path, such as the folder a `packages.npm` pin unpacks to (`/opt/abox/ID/…`). A path that leaves the folder, a bare package and `abox:ext` imported as a value are problems, with the file and the line. The hint says what to do. For a bare package, it says `Pin it in packages.npm and load it by its absolute path (/opt/abox/ID/...), or copy it into the extension's folder`. For a path that leaves the folder, copy what the file needs into the folder. For `abox:ext`, write `import type`. The folder's `test/` and the contracts' `fake.ts` and `check.ts` are not read, because they never ship.

`abox ext validate --show ./my-tool` then prints, offline, what adding the extension would mean: its risk and the reasons, the consent as `abox ext add` shows it, each unit file abox would write, and its page.

## 2. Check the types

`import type { Op } from "abox:ext"` is erased by Node, so the box needs nothing for it. To let your editor and `tsc` read the types, start the extension with the files that provide them:

```sh
abox ext init ./my-tool --typecheck
```

`--typecheck` writes `tsconfig.json`, `package.json`, `abox-ext.d.ts` (the declarations of the module `abox:ext`, which are `Op`, `Service`, `Check`, `Hook` and the contexts they receive, and your own `Options`, `NAMEArgs`, `Ops`, `Services` and `Checks`) and `extension.schema.json`. It also adds `$schema` to the manifest. In that folder, `npm install && npm run check` runs `tsc`. For an extension you already have, `abox ext types --for . --out abox-ext.d.ts` writes the declarations alone. Run it again after you change `extension.json`. An extension written with `--provides` has all of these files and runs its own tests with `npm test`.

## 3. Run it here

```sh
abox ext run ./my-tool op hello name=Ada
abox ext run ./my-tool check ready
abox ext run ./my-tool service heartbeat
```

`ext run` runs one export of the entry on your machine. It needs no box and no root. Node's permission model limits it. It reads the folder, writes only to a scratch folder (`TMPDIR`), starts no process or worker, and reaches the network only as the box would. On Node 25 or newer, an op or service that declares `network` reaches the network, and anything else is refused it. On an older Node, any run may reach the network, because its permission model does not cover it. A declared `run` command is the box's, so `ext run` does not start it. A folder that holds a link out of it is refused before the run, because Node would read through it.

- The options are the manifest's defaults. `--set KEY=VALUE` changes one.
- The op's arguments are checked as the box checks them. A key the op does not declare, a value outside its enum or pattern, or a control character is refused before the run.
- A secret comes only from `--secret KEY=FILE`, or from `-` for standard input.
- A seal or a set is shown by name, as `would seal NAME`. It is never applied, and its value is never printed.
- A hand-off needs a box. `ext run` refuses it and names `abox ext dev DIR`.
- A service runs until Ctrl-C. Its `ctx.signal` aborts then.

A check or a service that touches a box path fails here. The `--service` template writes to `/run/ID/heartbeat`, so it fails here on purpose. Run it on a box.

## 4. Preview the page

```sh
abox ext preview ./my-tool
```

`ext preview` serves the extension's page on `127.0.0.1` until Ctrl-C. It needs no box, no root and no consent. It prints a link. Open the whole link, because the token is in its `#grant=` part. The page sits in the same frame as in Settings, with the same sandbox, referrer policy and CSP, and a Dark/Light toggle. An edit to the page shows on reload. A change to `extension.json` needs a new preview. The page's calls to its own ops are checked as `ext run` checks them. [Pages](/docs/guide/pages/) has the details.

## 5. Try it on a box you can wipe

```sh
abox ext dev ./my-tool
```

`ext dev` is one round. It validates the folder here and reads the box's record. An extension that is installed gets an update, and any other gets an add. It shows the consent that `ext add` or `ext update` shows, and asks once. A terminal is needed. If you decline, nothing changes. If you accept, or the tree is unchanged, it follows the journal (`abox journal --ext ID -f`) until Ctrl-C.

There is no watch mode. A change is another `ext dev` run, with its own question. No flag skips the consent. A script uses `ext add --from DIR` or `ext update ID --from DIR`, with `--yes --digest`.

The same steps by hand:

```sh
abox ext add --from ./my-tool
abox ext status my-tool
```

abox shows the consent, then asks for confirmation. The journal lines of the extension and of its services, data hooks, operations and export check are one command away: `abox journal --ext my-tool`. Add `-f` to follow the journal, or `-n N` to show the last N lines. The CLI also shows an operation's stderr, and a failed operation names this command.

## 6. Change and update

Raise `version`, then:

```sh
abox ext update my-tool --from ./my-tool
```

abox shows the difference and asks for confirmation. If the tree is unchanged, abox says "nothing to update".

## 7. Remove and purge

```sh
abox ext remove my-tool
abox ext purge my-tool
```

`abox ext status` lists what a removal keeps until the purge.

## In a script

A script can add only a reviewed tree. `--yes` needs `--digest`, which is the digest that `abox ext validate` printed. A root-equivalent extension also needs `--allow-root-equivalent`.

Every flag is in [abox ext](/docs/reference/cli/ext/).

**Next:** [Publishing](/docs/guide/publishing/)
