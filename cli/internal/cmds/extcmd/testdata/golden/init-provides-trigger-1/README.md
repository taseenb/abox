# Hello

An abox extension, `hello`, made by `abox ext init` (abox dev).

| File | What |
|---|---|
| `extension.json` | the manifest: what the extension installs, places and runs; every key is in [abox's docs](https://abox.my/docs/reference/manifest/) |
| `icon.png` | the extension's icon, required: a PNG of exactly 256 × 256 pixels, at most 64 KiB; this one is a placeholder to replace |
| `main.ts` | the entry: the op `hello` (`abox -b BOX ext op hello hello`), the export each declaration with no command runs |
| `main.ts` | also the service `heartbeat` (it writes `/run/hello/heartbeat` every minute) and its check, for `sudo abox doctor` |
| `test/` | its tests, on your machine (`npm test`, below); `test/run.ts` is what they share |
| `contracts/trigger@1/` | `trigger@1`'s `contract.json`, `types.ts`, `fake.ts` and `check.ts`, copied from abox's registry (`/opt/abox/contracts/trigger@1/` on a box): its routes, its operations' types (the service's handlers answer them), a fake provider and its conformance check |
| `contracts/lib/check.ts` | what the contracts' checks share (a copy of abox's) |
| `contracts/lib/host-error.ts` | `HostError`, the kinds of a failure the service answers with (a copy of abox's) |
| `contracts/lib/listen.ts` | how the service listens: on the socket systemd hands it, else at a path (a copy of abox's) |
| `contracts/lib/serve.ts` | how a contract's HTTP is answered: a JSON body read with a bound, a JSON answer, `isMain`, `exitAfterFlush`; the fake answers with it (a copy of abox's) |
| `services/source.ts` | the trigger source: it serves `trigger@1` on its socket, each file of `/var/lib/hello/inbox/` a signal, each reply and status a line of `/var/lib/hello/outbox.jsonl` |
| `test/source.test.ts` | runs `trigger@1`'s conformance check against the source, and an item from the inbox to the outbox |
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

### Providing trigger@1: a trigger source

- **`extension.json`**: `provides.trigger@1` names the service that serves it, `source`; the apply
  waits for its `GET /health` after it starts the units, and `sudo abox doctor` asks it. Providing `trigger@1`
  is `elevated` (its signals can start agent runs: the consent says so). agentd reads every `trigger@1` provider, each
  in its own pass beside GitHub's, with its own cursor: a signal from yours starts a run on one of the box's
  repositories, and the replies, the statuses and the run's result come back to yours.
- **`services/source.ts`** listens on the socket systemd hands it (named `trigger-1`: on a box,
  `/run/abox-svc/trigger-1/hello.sock`, root's and the group `abox-trigger-1`'s, which agentd is in), else on
  `{{provides.trigger@1}}`, its first argument (`/run/hello/contracts/trigger-1.sock`), through
  `contracts/lib/listen.ts`, and reads its folder, its second, `/var/lib/hello`: every `inbox/*.json` is a
  signal, taken by its name in order (the core keeps the cursor, the last name taken), and every reply and status
  the core sends is a line appended to `outbox.jsonl`. `/var/lib/hello` is the service's state folder (`data.dirs`
  holds it: abox gives an own service `StateDirectory=`): systemd keeps it at `/var/lib/private/hello`, root's `0700`
  above it, the extension's account its owner, and `/var/lib/hello` its link. Only root and the service write it.
- **Drop a signal in**, on a box: write its file beside the inbox (a name with a dot first is not a signal yet),
  readable by the service, then move it in whole. `repo` is one of the box's repositories (another gets a reply saying
  so); `thread` names the conversation (its replies and its run's branch, `agent/THREAD-…`); `person` is who said it:
  only a person on the box's people list (`hello:PERSON`) starts, steers or stops a run.

  ```sh
  cat > 0001.json <<'EOF'
  {"id": "0001", "repo": "OWNER/REPO", "thread": "readme", "person": "alice",
   "body": "Fix the install line in the README"}
  EOF
  sudo install -m 0644 0001.json /var/lib/hello/inbox/.0001.json
  sudo mv /var/lib/hello/inbox/.0001.json /var/lib/hello/inbox/0001.json
  sudo tail -f /var/lib/hello/outbox.jsonl   # {"at", "kind": "reply", "id", "thread", "reply_to", "text", "run_id"} and {"kind": "status", "thread", "state"}
  ```

- **Your own channel.** Keep the routes and the answers' shapes, and replace the folder: `items` answers what came
  after the cursor it is given (an opaque string of yours, kept by the core) and the ids the core names in `retry`
  again; `limit=0` only acknowledges; `reply` posts on the thread (`once`: a reply that holds the text is not posted
  twice); `status` shows the thread's state; `context` is what the prompts are made from. Each is in
  `/opt/abox/contracts/trigger@1/README.md` on a box.
- **`test/source.test.ts`** runs `contracts/trigger@1/check.ts` against it on a socket of this machine, then an item
  from the inbox to the outbox. On a box you can wipe, as root (it replies on THREAD and sets its status: lines of the
  outbox): `sudo /opt/abox/node/current/bin/node /opt/abox/contracts/trigger@1/check.ts
  /run/abox-svc/trigger-1/hello.sock THREAD REPO`.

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
