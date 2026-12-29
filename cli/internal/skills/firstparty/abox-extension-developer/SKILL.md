---
name: abox-extension-developer
description: Write, validate and add an abox extension (extension.json, its main.ts entry, services, checks, data hooks, admin operations, a Settings page, skills for the agents) for abox __VERSION__. Use when the user wants an abox extension, an extension.json, a page or an operation for one, or to package a tool for abox boxes.
metadata:
  abox-version: "__VERSION__"
---

# Writing an abox extension (abox __VERSION__)

abox runs coding agents (its harness extension's) on a box (an Ubuntu or Debian machine). An **extension** is a folder that gives the
box and its agents something more: Debian packages, files, a pinned binary, services, data folders, variables,
directories on the agents' PATH, skills for the agents. Its manifest, `extension.json`, declares all of it; abox
installs it, writes its services' systemd units, records every piece, and removes it cleanly. There is no root
escape hatch: what an extension does is what it declares (a data folder's backup and restore are its only hooks).
Every extension, abox's own included, has one privilege model: what the manifest declares sets its **risk level**, which
the admin sees before anything runs.

This skill comes with abox __VERSION__ (`abox skills export abox-extension-developer` writes it): its rules are that
release's. `abox ext validate` is always the judge; the `abox` skill covers using abox itself.

## The workflow

1. **Start from the scaffold:** `abox ext init DIR` (the id is DIR's name, or `--id ID`). It writes the one-file
   extension that passes validation: `extension.json` (its identity, its icon and one admin operation, `hello`, with no
   command), `icon.png` (abox's placeholder: replace it with the extension's own) and `main.ts`, its **entry**, which
   exports `ops.hello`. Each flag adds a part that passes too: `--service` a
   service and its check (`services.heartbeat`, `checks.heartbeat`: exports of `main.ts`), `--compose` a
   `compose.yaml` (its unit, images and data folder follow from it, the folder owned by the image's uid), `--page` a
   one-script page in abox's Settings (`page.ts` on the page kit's `abox.ui`, asking `ext.status` and its own op, with `test/page.test.tsx` on the kit's stub), `--skill` a
   skill for the box's agents, `--typecheck` the files that check the types on the user's machine (`tsconfig.json`,
   `package.json`, `abox-ext.d.ts`, and the manifest's schema, named by `$schema`), `--provides K` a service that
   serves the contract K, with its tests and a README. Read the comments, then change what the user needs: delete what
   you remove (a file the manifest no longer names stays in the tree, goes to the box and changes the digest), and
   rewrite the placeholder texts (the description, a skill's body: validation cannot tell them from yours). The most
   common extension, a Debian package and a skill for the agents, needs no entry: this manifest, its icon and
   `skills/ripgrep/SKILL.md`:

   ```json
   {
     "id": "ripgrep",
     "version": "0.1.0",
     "name": "ripgrep",
     "description": "Installs ripgrep from the box's apt sources and gives the agents a skill on using it.",
     "icon": "icon.png",
     "packages": { "apt": ["ripgrep"] }
   }
   ```
2. **Edit `extension.json`.** Keep only the sections the extension needs. Every key and its rule:
   [references/manifest.md](references/manifest.md); the JSON Schema: [references/schema.json](references/schema.json)
   (`--typecheck`'s `"$schema": "./extension.schema.json"` lets an editor check it as you type).
3. **Check the TypeScript's types** (optional): with `--typecheck`'s files, `npm install && npm run check` in DIR
   (TypeScript, on the user's machine: the box never runs npm); `abox ext types --for DIR` prints the entry's types alone, with the manifest's own `Options`, `NAMEArgs`, `Ops`, `Services` and `Checks`. Run it again after you change `extension.json`. The template is `export const ops: Ops = {...}`, which needs no narrowing.
4. **Validate, and repeat until it passes:** `abox ext validate DIR` prints `ok ID VERSION sha256:…` (off a box with a
   `note:` line after it), or one problem a line (exit 1). Fix each problem it names; do not guess around it. It needs no box and no root. A `note:` line is
   not a problem (what only a box can check: an id abox ships, what `requires` names, a file hard to review).
   `abox ext validate --show DIR` then prints, still offline, its risk, the consent the user will see, each unit file
   abox writes from it and its page: read it before adding it.
   **Then run it here, with no box:** `abox ext run DIR op|check|service NAME` runs one export under Node's permission
   model (it reads the folder, writes only `TMPDIR`; on Node 25 or newer only an op or service that declares `network` reaches the network; Node 22.18 or newer, and on Node 23, 23.6 or newer). A seal or a set
   shows by name and is never applied. A hand-off needs a box. A page: `abox ext preview DIR [--answers FILE]` serves
   it on 127.0.0.1 in Settings' frame, with the extension's own ops run for real. On a box the user can wipe,
   `abox -b BOX ext dev DIR` is one round of add or update: the user answers its one consent (no flag skips it) and it
   follows the journal until Ctrl-C. Tests: `npm i -D vitest jsdom` and `npx vitest run` for a page (`--page` writes
   no `package.json`).
5. **Add it to a box the user can wipe:** `abox -b BOX ext add --from DIR` (from the user's machine), or `sudo abox ext
   add --from DIR` on the box. abox shows what the extension will do (its risk level, packages, files, services,
   data hooks, network, operations, page) and asks; only the user answers (a root-equivalent extension: its id typed). Then
   `abox -b BOX ext status ID` and `abox -b BOX ext list`; its operations: `abox -b BOX ext ops ID`, `abox -b BOX ext op
   ID NAME`.
6. **Update it:** raise `version`, validate, then `abox -b BOX ext update ID --from DIR` (a git source: `--ref TAG`).
7. **Remove it:** `abox -b BOX ext remove ID` keeps its data folders; `abox -b BOX ext purge ID` deletes them. Purge is
   for data folders: an extension that declares none has nothing to purge, and its purge says so.
8. **Publish it** (when the user wants): a public git repository with `extension.json` at its root (or in a folder:
   `--path DIR`) and a tag per version; a box adds it with `ext add --from https://HOST/OWNER/REPO@TAG` and pins the
   commit.

Never run `ext add`, `ext update`, `ext remove` or `ext purge` on a box without the user asking for it: they change the
box. Validation changes nothing.

## The rules that matter most

- **The id** (2-32 characters: lowercase letters, digits, dashes, a letter first) is the extension's namespace. The
  units abox writes for its services are `abox-ID.service` or `abox-ID-NAME.service` (`.timer`, `.socket`), the
  agents' ones `ID.service` or `ID-NAME.service`; its services' own account is `ID`; its credentials `ID_NAME`
  (dashes as `_`); its root files under `/etc/abox/ext/ID/` (configuration) or `/opt/abox/tools/ID/` (programs); its
  root data folders `/var/lib/ID…` or `/var/backups/ID…`. Files and folders in the agents' home are `~/…`, outside the
  paths abox writes itself (`~/.ssh`, a harness's reserved_home, `~/workspace`, the shell's startup files…). It must not
  be an id abox ships (`docker`, `hindsight`, `mise`…) or cover abox's own names (`ext`, `secrets`, `run`, `hook`…),
  nor `abox`, `abox-*` or a folder the system keeps under `/run`, `/var/cache` or `/var/log` (`credentials`, `user`,
  `systemd`, `journal`, `apt`…): the box refuses a new id whose folder is already there.
- **The risk level** is computed from the manifest: **root-equivalent** for `capabilities.docker` (Docker engine
  access: any container can mount the host) or `packages.apt_repository` (its packages' scripts run as root at every
  upgrade); **elevated** for `packages.apt`, `packages.units`, a service `"as": "root"`, a service's
  `network`, a download; **low** otherwise. The admin adds a root-equivalent extension only by typing its id
  (a script: `--yes --digest sha256:… --allow-root-equivalent`). Declare the least the extension needs: a service on its own account
  with no network, a package from the box's sources rather than a repository.
- **Packages** come from the box's own apt sources: `"packages": {"apt": ["jq"]}`. They land on the agents' usual PATH
  (`/usr/bin`): `agents.path` is only for a folder under `/opt/abox/tools/ID/` or `~/`. abox removes a package with the
  extension unless another extension needs it or it was on the box before. They are installed before its services
  start. An apt source is declared too: `packages.apt_repository` declares one (its key pinned by SHA-256;
  root-equivalent). `packages.units` names units the packages ship (`docker.service`), enabled and started after
  them. `packages.conflicts` stops the install while a package is on the box, with the reason the manifest gives.
- **A program that is not packaged** is a pinned download: an `https://` URL and a SHA-256 for each architecture
  (`amd64` and `arm64`), a target under `/opt/abox/tools/ID/`, mode `0755`, and its folder in `agents.path`. See
  [references/example-tool/](references/example-tool/).
- **The entry** is `main.ts` (or `main.js`) at the folder's root. A declaration with no command runs its export of
  that name, through abox's runner, in the unit abox writes from the declaration (the account, the sandbox, the
  network, the credentials and the timeout are the declaration's): an op without `run` calls `ops.NAME(request, ctx)`
  (`request.args`, `request.options`, `request.box`; it returns the result, or `ctx.answer({result, seal, set,
  handoff})`; a throw fails it with the message), a service without `run` `services.NAME(ctx)` (it runs until it
  returns or `ctx.signal` aborts at systemd's stop), a check with a `name` and no `command` `checks.NAME(ctx)` (`true`
  passes, a string is the failure), and `"backup": true`, `"restore": true` `backup(ctx)` and `restore(ctx)`
  (`ctx.args[0]` the folder, `ctx.env` the hook's variables). `ctx.log(line)` writes to stderr. The types are
  `import type { Ops, Services, Checks, Hook } from "abox:ext"`, which Node erases: `abox ext types --for DIR` prints them. Every export gets one `ctx` with `log`, `options`, `env` and `box` (`{}` except for an op; `box.web_origin` and `box.callback_url` are set when the web calls an op). A
  missing export is refused by `ext validate` (with Node 26 on the machine) and by the box before an add. Node runs the
  TypeScript as it is (it strips the types: no build): erasable syntax only (no `enum`, `namespace` or parameter
  properties), Node's standard library (`node:fs`) and the folder's own files by their `.ts` name, nothing from npm
  (vendor what you need, as text). The one import rule: a shipped file imports only its own folder, `node:` and
  `import type … from "abox:ext"`. `ext validate`, add, update, the upgrade and the doctor refuse a path that leaves the
  folder, a bare package and `abox:ext` as a value, naming the file and the line (a computed `import(x)` is not read). A `run` or a `command` still works, for a binary or a program of your own.
- **Data hooks** (`data.backup`, `data.restore`: a consistent dump of a running database, and its restore) are best
  the entry's exports (`"backup": true`, `"restore": true`); a path in the folder (a `.ts`, `.js` or `.mjs` file run
  by the box's Node, or a text file with a `#!` line) works too. Each gets `ABOX_EXT_ID`, `ABOX_EXT_DIR`,
  `ABOX_EXT_OPTIONS` (JSON), `ABOX_HOOK` (`backup`, `restore`), `ABOX_AGENTS_USER`, `ABOX_AGENTS_UID`,
  `ABOX_AGENTS_HOME`, `ABOX_ARCH` (`amd64`, `arm64`), and the folder to back up into or restore from (`ctx.args[0]`, a path hook's first
  argument). Returning (exit 0) is success; a throw (anything else) fails the backup or restore with what it said.
  They run as root in a sandbox: they write only the extension's data folders, see nothing of `/etc/abox` but
  `/etc/abox/ext/ID/`, nor the homes or the credentials, make only the usual services' system calls, and reach no
  network (abox pulls the images `capabilities.docker.images` names before its services start); with
  `capabilities.docker` they reach the root Docker engine.
  [references/sandbox.md](references/sandbox.md) says what a hook and a service may do.
- **Files** are written inline: `"files": [{"target": "/etc/abox/ext/ID/ID.conf", "mode": "0644", "render": true,
  "content": "port={{options.port}}\n"}]` (a string as it is, or any JSON value written as indented JSON); `source`
  names a file of the folder for a large one, `url` a pinned download. A harness plugin's `config` takes `content`
  (a JSON object) too.
- **Every extension has an icon:** the manifest's `icon` names a PNG of the tree, exactly 256 × 256 pixels (square), at
  most 64 KiB, holding its image alone (a `.png` file of the image's chunks only, at their spec's lengths, no text, time
  or colour profile chunk, nothing after its end, not in `skills/`, no `files[]` entry installing it); the web UI shows it
  beside the extension's name. Export it without metadata. Make it legible at 16 pixels and readable on light and
  dark backgrounds (a mark on a rounded tile of its own), and use another project's logo only as its owner allows.
- **The whole tree but the icon is text** a person can review: a file that is not UTF-8 (or holds a NUL) is refused, a hook over
  256 KiB too; any other file over 256 KiB or with a line over 1,000 characters (minified code) is flagged on the
  consent screen and by `ext validate`. A binary the extension needs is a pinned download (below). `node_modules/` and
  paths starting with a dot are left out of the extension, and so is the author's tooling that never ships:
  `extension.schema.json`, `abox-ext.d.ts`, `tsconfig.json`, the root `test/` folder, and `contracts/*/fake.ts` and
  `check.ts` (`package.json` and `README.md` ship; `ext validate --show` says what was left out).
- **Services** are declared, never written: there are no unit files (a `systemd/` or `user/` folder is
  refused). `"services": {"NAME": {}}` runs the entry's `services.NAME`; a `run`
  is a list of words, no shell, its first a plain absolute path (a package's `/usr/bin/X`, a download under
  `/opt/abox/tools/ID/`), `{{node}}` (with a `.ts` file next) or `{{ext.dir}}/FILE` (a text file with a `#!` line,
  which abox writes executable), never in abox's tree or state. `as` is `own` (the default: the extension's own account, which writes only `/run/ID`, and `/var/lib/ID` when `data.dirs` holds it: its state folder), `root` (root in the
  sandbox, elevated: to keep data in the data folders) or `agents` (a user unit of the agents' account). `type` is
  `simple`, `notify` or `oneshot` (no forking; a oneshot stays active once it exits); `network` gives it the network
  (the internet, never the box's loopback or the local network, and no key opens them); `env` its variables (never `PATH`, `HOME`, `LD_*`, `LISTEN_*`, `SYSTEMD_*`, `ABOX_*`…);
  `credentials` its sealed credentials (at `$CREDENTIALS_DIRECTORY/NAME`). abox
  writes the unit with the hooks' sandbox in its text and bounds its restarts. A service's main process handles
  SIGTERM: it is PID 1 of its own PID namespace, where an unhandled signal is dropped, so each stop would wait 90 s
  (an entry's service: `ctx.signal`, which the runner aborts; a program of its own: `process.on("SIGTERM", …)`, a
  shell wrapper `trap "exit 0" TERM`).
- **Docker access** (root-equivalent) is a `compose.yaml` at the folder's root (the only name): it implies `"requires":
  ["docker"]`, `capabilities.docker`, the service `ID` (`as` `root`, `type` `oneshot`, `run` `/usr/bin/docker compose
  up -d --wait --remove-orphans`, `stop` `/usr/bin/docker compose stop`; a `services.ID` entry changes any of them,
  field by field) and a data folder for each bind source in `/var/lib/ID` or `/var/backups/ID`. Its units, hooks and
  command checks get `COMPOSE_PROJECT_NAME=abox-ID`, `ABOX_BRIDGE` and `COMPOSE_FILE`, its units each pinned image
  (`capabilities.docker.images`) as `ABOX_IMAGE_NAME`. It needs Docker 28. The file must hold this block, and no other
  network (its containers reach the internet, never the box or the local network):

  ```yaml
  networks:
    default:
      driver_opts:
        com.docker.network.bridge.name: ${ABOX_BRIDGE:?abox sets it}
  ```

  The file is read as text and refused when it gives a container
  the host (`privileged`, a host namespace, `cap_add`, `devices`, a `security_opt` but `no-new-privileges` or
  `seccomp:builtin`, a `network_mode` but `none` or `service:NAME`, a volume's `external`, `name`, `driver_opts` or
  `driver` but `local`, `use_api_socket`, `provider`, `models`, `gpus`, `runtime`, a bind mount, `env_file`, secret or
  config file outside the extension's data folders, a published port on another address than `127.0.0.1`: write
  `127.0.0.1:8080:80`; the admin opens it from their computer with `ssh -N -L 8080:127.0.0.1:8080 you@box`) or
  brings in what abox does not see (`include`, `extends`, `build`: write the services out, with published images) or
  cannot be read with certainty (anchors, aliases, tags, multi-line flows).
- **Skills for the box's agents** are the folder's `skills/NAME/SKILL.md`, each found there (no manifest key), with
  front matter `name` (the folder's name: words of lowercase letters and digits joined by single dashes, 64 at most) and
  `description` (when to use it, 1024 characters at most). Nothing in them may look like a credential: an example key
  holds a placeholder word (`<your-key>`, `xxxx`, `example`).
- **Checks** (`checks`) are what `abox doctor` runs for the extension: `{"name": "NAME"}` calls the entry's
  `checks.NAME` (`true` passes, a string is the failure), `{"command": [...]}` a program (exit 0 passes); within
  `timeout`, 10 s by default, 30 at most; run as the hooks run, in the sandbox, its data folders read-only, only by a
  root doctor; the end of its output is shown on a failure. The rest follows from the manifest: the doctor checks that every unit abox wrote and every
  `packages.units` entry is active, and asks `GET /health` of every contract the extension provides; the converge
  waits for each one's answer after it starts the units (the providing service's `timeout`, 60 s by default) and
  `abox ext status` asks them.
- **Admin operations** (`ops`) are what an admin may ask of the extension while it runs (link an account, seal a key,
  switch a mode): `ID.NAME`, asked by `abox ext op ID NAME KEY=VALUE`, the web, or the extension's own page. Each says
  whether it reads or writes, its `args` (a `secret` one is never logged), the credentials it may read, what it may
  `seals` and `sets` (its own supplied credentials and options only), `network`, `timeout_s`. It runs as the extension,
  never as root, in a transient unit with the extension's sandbox: the entry's `ops.NAME(request, ctx)` (or a `run`)
  gets `{op, args, options, box}` and answers `result`, `seal`, `set` and `handoff`, nothing else; abox checks each
  against the manifest and refuses the whole answer on one miss. A refusal is `{error: "why"}`. An operation named
  `test` (a plain read) is the extension's check of its credentials: `abox auth test ID` runs it.
- **A page** in abox's Settings: `page.ts` (or `page.js`) at the folder's root, one script, or a `web/` folder with an
  `index.html` (`.html`, `.ts`, `.js`, `.css`, `.svg`, `.json`, `.txt`; 64 files and 1 MiB). abox strips the types
  and serves it framed, with no cookie, no `fetch` and no network of its own: the page kit's global `abox`
  (`/kit/abox.js`, loaded first) is its only way out: `abox.op(name, args)`, `poll(id)`, `handoff(name, args)`,
  `openLink(url)`, `theme()`, `onTheme(listener)`, and `abox.ui` (`el`, `icon`, `status`, `row`, `section`, `button`, `failed`: build the markup on those classes, with no helper of your own); `abox.op("ext.status")` is typed by the read's name (`AboxReads`), an own op as `abox.op<T>("ID.NAME")`; a failed call rejects with an error whose `kind` says why. It may ask
  only what `web.ops` lists: abox's reads (`ext.status`, `auth.status`, `repos.list`…) and its own extension's
  operations (`ID.NAME`), never an abox write. `/kit/abox.css` gives the UI's classes (`.section`, `.section-header`,
  `.list` of `.row`s with `.lead`, `.main`, `.status`, `.actions`; `.dl`, `.surface`, buttons `.xs`, `.lg`) and
  `<span class="icon" data-icon="KIND">` its icons; Settings titles the page, so it starts with its first `.section`.
  A page that may ask a write makes the extension elevated. Its types: `abox ext types`. Test it with `installStub(window, answers)` from `test/kit/stub.js`.
- **An MCP server for the agents:** `agents.mcp_servers.NAME: {run, env}`, harness-neutral (NAME is the id or `ID-NAME`; `run` a `.js`, `.mjs` or `.ts` of the tree; its folder is copied into the agents' `~/.ID/mcp/NAME/`; `env` under `agents.env`'s rules, never a secret). The consent shows an elevated line for it. Give an `abox` range that starts at an abox that knows the key (this one, `__VERSION__`).
- **A command word:** `commands: {word, summary, default?, verbs?}` gives the extension `abox WORD`. `default` is the read it runs alone, one of the extension's own reads or a core read that has a command and that `web.ops` lists. A verb runs one of the extension's ops, or its setup. The word adds no power: each verb is an op that `abox ext op` runs already. `abox ext words` lists the installed words.
- **A setup:** `setup: {choices, then?}` gives the extension a guided setup, `abox ext setup ID`. Each step shows one of its reads, runs one of its ops, or hands off to the box's web form. A secret is asked masked or read from a file, and it never passes in a command line. The setup adds no power: each step is an op that `abox ext op` runs already.
- **Examples:** `examples/` in the abox repository holds `hello-world` (the tutorial's end state), `page-op` (a page with its test) and `mcp-server`. Copy one and change it.
- **Contracts** are the seams an extension serves for abox: `provides` names one (`trigger@1` a source of work,
  `repo-host@1` a repository host; `memory@1` a URL a Compose project serves). `abox ext init DIR --provides K` writes
  a service that serves K with typed handlers (the contract's `types.ts`, `contracts/lib/serve.ts`; `npm run check`
  type-checks them), its tests (`npm test`, Node 26, no box) and the contract's fake and check. `provides.K.revision`
  names the contract revision the provider is built for (no key: 1): an older one than abox's only warns, a newer one is
  refused. The harness contract is abox's own extensions'; so is `HarnessExport`.
- **Further fields** (each in [references/manifest.md](references/manifest.md)): `models` (an LLM model abox resolves,
  its provider key loaded only by the services that list it), a credential's `unless_data`, `capabilities.docker.images`
  (pinned by digest), `resources` (`disk_gib`, `mem_gib`), `format: port` options and
  `harness.ID.plugins` (a pinned tarball).
- **Options** are what the admin sets (`"options": {"port": {"type": "number", "default": 8080, "description": "…"}}`);
  a rendered file (`"render": true`), a variable or a service uses one as `{{options.port}}`; also
  `{{agents.home}}` and `{{agents.uid}}`, and in a service or a command check `{{ext.dir}}` (the extension's folder on
  the box) and `{{node}}` (the box's Node).
- **The agents' variables** (`agents.env`) are capital letters, digits and `_`, never `PATH`, `HOME`, the proxy and CA
  variables, nor `LD_*`, `ABOX_*`, `NODE_*`, `BUN_*`, `GIT_*`, `XDG_*`, nor a harness's `env_prefixes`.
- **No secret in the tree.** An extension never holds a token or a key: an option's value is the admin's, not a secret.
- **Refused as dangerous**, for every extension: a file mode with the set-uid, set-gid or sticky bit (four octal
  digits, `0` first) or write for others; a service command in abox's tree or state; a service variable systemd or the
  loader reads; a socket on abox's ports; another extension's or abox's paths; a Compose file that gives a container
  the host.
- Every key of the manifest is known: an unknown or misspelled one is refused, so is a key given twice.

## Commands

| Command | What |
|---|---|
| `abox ext init DIR [--id ID]` | scaffold the one-file extension (`extension.json` and `main.ts`) that passes validation |
| `abox ext init DIR --service --compose --page --skill --typecheck` | the scaffold, plus a service and its check (exports of `main.ts`), a `compose.yaml`, a one-script page (`page.ts`, on the page kit; `web.ops` the operations it may ask), a skill for the agents, the type-checking files: any of them |
| `abox ext init DIR --provides K` | the scaffold, plus a service that serves the contract K (`trigger@1`, `repo-host@1`; `memory@1` has none: its provider is a oneshot Compose project serving a URL) and its tests: `npm test` in DIR (Node 26, no box) |
| `abox ext types [--for DIR] [--out FILE]` | the entry's types, the module `abox:ext`; with `--for DIR` the folder's own `Options`, `NAMEArgs`, `Ops`, `Services`, `Checks` |
| `abox ext run DIR op\|check\|service NAME [--set K=V] [--secret K=PATH\|-]` | run one export here, no box, no root (Node's permission model) |
| `abox ext setup ID` | walk the extension's declared setup on the box (`abox -b BOX ext setup ID` from a client) |
| `abox ext words` | list the command words the installed extensions declare |
| `abox ext preview DIR [--answers FILE]` | serve the page on 127.0.0.1 until Ctrl-C, the own ops run here |
| `abox -b BOX ext dev DIR` | one round of add or update on a box the user can wipe: one consent, then the journal |
| `npm install && npm run check` | in DIR, with `--typecheck`'s files: check the TypeScript's types (the user's machine only) |
| `abox ext validate DIR` | the judge: `ok ID VERSION DIGEST`, or one problem a line (also a `.zip`) |
| `abox ext validate --show DIR` | the same, then its risk, the consent, its unit files and its page, on named stand-ins (no box) |
| `abox ext schema [--out FILE]` | the manifest's JSON Schema for this abox version |
| `abox -b BOX ext add --from DIR` | add it to a box (shows what it does and asks) |
| `abox -b BOX ext status ID`, `abox -b BOX ext list` | its state on the box |
| `abox -b BOX ext update ID --from DIR` | install a new version |
| `abox -b BOX ext remove ID`, `abox -b BOX ext purge ID` | remove it (purge: its data too) |
| `abox -b BOX ext ops ID`, `abox -b BOX ext op ID NAME KEY=VALUE` | list and run its admin operations |
| `abox skills export abox-extension-developer --dir DIR` | write this skill again (for another abox version: `--force`) |

## Where the details are

- [references/manifest.md](references/manifest.md): every section and key, its rule and an example.
- [references/sandbox.md](references/sandbox.md): what a hook and a service can and cannot do; testing a hook.
- [references/schema.json](references/schema.json): the manifest's JSON Schema.
- [references/example/](references/example/): what `abox ext init --service --compose --skill --typecheck` writes (an
  op, a service and its check in `main.ts`, a Compose project with an owned data folder, an option, a variable, a
  skill, the type-checking files).
- [references/example-tool/](references/example-tool/): a pinned binary for the agents, on their PATH, with a skill.
