# Hello

An abox extension, `hello`, made by `abox ext init` (abox dev).

| File | What |
|---|---|
| `extension.json` | the manifest: what the extension installs, places and runs; every key is in [abox's docs](https://abox.my/docs/reference/manifest/) |
| `icon.png` | the extension's icon, required: a PNG of exactly 256 × 256 pixels, at most 64 KiB; this one is a placeholder to replace |
| `main.ts` | the entry: the op `hello` (`abox -b BOX ext op hello hello`), the export each declaration with no command runs |
| `main.ts` | also the service `heartbeat` (it writes `/run/hello/heartbeat` every minute) and its check, for `sudo abox doctor` |
| `test/` | its tests, on your machine (`npm test`, below); `test/run.ts` is what they share |
| `contracts/repo-host@1/` | `repo-host@1`'s `contract.json`, `types.ts`, `fake.ts` and `check.ts`, copied from abox's registry (`/opt/abox/contracts/repo-host@1/` on a box): its routes, its operations' types (the service's handlers answer them), a fake provider and its conformance check |
| `contracts/lib/check.ts` | what the contracts' checks share (a copy of abox's) |
| `contracts/lib/host-error.ts` | `HostError`, the kinds of a failure the service answers with (a copy of abox's) |
| `contracts/lib/listen.ts` | how the service listens: on the socket systemd hands it, else at a path (a copy of abox's) |
| `contracts/lib/serve.ts` | how a contract's HTTP is answered: a JSON body read with a bound, a JSON answer, `isMain`, `exitAfterFlush`; the fake answers with it (a copy of abox's) |
| `services/host.ts` | the repo host, a stub: it serves `repo-host@1` on its socket, the repositories of `/var/lib/hello/repos.json`, each one's remote under the option `remote_base`, the changes it opens kept in `/var/lib/hello/changes.json` |
| `test/host.test.ts` | runs `repo-host@1`'s conformance check against the host |
| `contracts/trigger@1/types.ts` | trigger@1's types, which `repo-host@1`'s `types.ts` imports (a copy of abox's) |
| `tsconfig.json`, `package.json`, `abox-ext.d.ts` | for checking the TypeScript's types on your machine (`abox-ext.d.ts`: `abox ext types --for . --out abox-ext.d.ts`, again after a change to `extension.json`); the box never runs npm |
| `extension.schema.json` | the manifest's JSON Schema (`abox ext schema`), so an editor checks it as you type |

Every file but the icon is text that a person can review. abox refuses any other binary file. `node_modules/`, paths starting
with a dot and your own tooling (`extension.schema.json`, `abox-ext.d.ts`, `tsconfig.json`, `test/`, and
`contracts/*/fake.ts` and `check.ts`) are left out of the extension: they never reach the box. `abox ext init` adds
parts with its flags: `--service` (a service and its check, exports of `main.ts`), `--compose` (a `compose.yaml`: its
unit, images and data folder follow from it), `--page` (a one-script page), `--skill` (a skill for the agents),
`--typecheck` (the files that check the types) and `--provides K` (a service that serves the contract K, and its
tests).

The TypeScript is what Node runs as it is (it strips the types: no build step), so it uses erasable syntax only (no
`enum`, `namespace` or parameter properties), imports Node's standard library (`node:fs`) and this folder's files by
their `.ts` name, and nothing from npm.

## Check it

```sh
npm install && npm run check   # the TypeScript's types (TypeScript and Node's types, on your machine only)
abox ext validate .            # the extension: ok hello VERSION sha256:…, or one problem a line
```

No box is needed.

## The contract

The extension serves a contract of abox's registry: HTTP/1.1 over a Unix socket, under a versioned name, which abox's
core uses. abox's docs say how to write a provider (https://abox.my/docs/guide/contracts/). The contract itself is
`contracts/NAME@MAJOR/README.md` in abox's repository.

Its tests run on your machine with Node 26, nothing else (no box, no npm install):

```sh
npm test    # node --test test/*.test.ts
```

### Providing repo-host@1: a repo host

- **`extension.json`**: `provides.repo-host@1` names the service that serves it, `host`; the apply
  waits for its `GET /health` after it starts the units, and `sudo abox doctor` asks it. Providing `repo-host@1`
  is `elevated` (a repo host holds code-host credentials: the consent says so). A box has one repo host: where GitHub's
  is there too, `ext add` refuses yours (remove github first).
- **`services/host.ts`** listens on the socket systemd hands it (named `repo-host-1`: on a box,
  `/run/abox-svc/repo-host-1/hello.sock`, root's and the group `abox-repo-host-1`'s, which agentd is in), else on `{{provides.repo-host@1}}`,
  its first argument (`/run/hello/contracts/repo-host-1.sock`), through `contracts/lib/listen.ts`. It is a stub: the repositories it knows are `/var/lib/hello/repos.json`, its
  second argument, `{"OWNER/NAME": {"default_branch": "main", "private": false, "files": {"README.md": "…"}}}` (a
  repository's root files: none, an empty repository), and it keeps the changes the core opens in
  `/var/lib/hello/changes.json`. `/var/lib/hello` is the service's state folder (`data.dirs` holds it: abox gives an
  own service `StateDirectory=`, which systemd keeps at `/var/lib/private/hello`, `/var/lib/hello` its link); write
  `repos.json` there as root.
- **A real host serves git over HTTPS.** agentd clones, fetches and pushes a repository from the `remote` its host
  answers, an `https://` URL with no user or password in it (it refuses anything else), and asks a `credential` before
  each git operation. The stub answers the option `remote_base` (its third argument; `--set remote_base=URL`, by
  default `https://git.example.com/`) with `SLUG.git` after it, and no credential: an empty user and the password
  `none`, which a git server that asks for none never reads. Yours answers its code host's clone URL and a short-lived
  token for the one operation (`expires_at` when it stops working), opens a pull request from the pushed branch
  (`draft`), says its state (`change`: merged or closed ends the agent's work on it), its diff and its review feedback; a host that reaches the network declares `services.host.network`. Each operation is in
  `/opt/abox/contracts/repo-host@1/README.md` on a box.
- **`test/host.test.ts`** runs `contracts/repo-host@1/check.ts` against it on a socket of this machine. On a box you can
  wipe, as root (it opens a draft change from the branch `abox-check`):
  `sudo /opt/abox/node/current/bin/node /opt/abox/contracts/repo-host@1/check.ts /run/abox-svc/repo-host-1/hello.sock SLUG`.

## Add it to a box

```sh
abox -b BOX ext add --from .                         # this folder; shows what it does and asks
abox -b BOX ext add --from https://HOST/OWNER/REPO@v0.1.0   # once published: a public repository, a tag per version
```

Try it first on a box you can wipe. The consent shows its risk level. An extension that provides `trigger@1` or
`repo-host@1` is `elevated`, because it can start agent runs or holds code-host credentials. A Compose project or an apt
repository makes it `root-equivalent`, and the consent then asks you to type the extension's id. abox's docs list every
reason (https://abox.my/docs/guide/model/#risk-levels). `sudo abox doctor` on the box checks its units and runs its checks (the
`extension hello` lines).

## Update it

Raise `version` in `extension.json`, then:

```sh
abox -b BOX ext update hello --from .               # this folder
abox -b BOX ext update hello --ref v0.2.0           # a git source
```

## Remove it

```sh
abox -b BOX ext remove hello    # keeps its data (/var/lib/hello…) and a final backup, if it has any data
abox -b BOX ext purge hello     # deletes the data, the final backups, the images and the kept credentials
```
