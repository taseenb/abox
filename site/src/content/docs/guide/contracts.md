---
title: Contracts
description: "Serve the core as a trigger source or a repository host. A contract is HTTP over a Unix socket under a versioned name."
sidebar:
  order: 4
---

A contract is HTTP/1.1 over a Unix socket, under a versioned name. abox defines the contracts, an extension provides them, and only abox's own units use them. The registry holds four that an extension may provide: `agent-harness@1`, `memory@1`, `trigger@1` and `repo-host@1`. One goes the other way: the core provides `run-state@1`, the box's runs, and an extension's service consumes it ([below](#consume-the-boxs-runs)). An extension defines none of its own.

**Prerequisites:** [Services](/docs/guide/services/).

## Provide one

Serve the contract from a system service and name that service in `provides`:

```json title="extension.json"
{
  "id": "my-source",
  "version": "0.1.0",
  "name": "My source",
  "description": "A trigger source: signals from a folder.",
  "icon": "icon.png",
  "services": { "source": { "run": ["{{node}}", "{{ext.dir}}/services/source.ts", "{{provides.trigger@1}}", "/var/lib/my-source"] } },
  "data": { "dirs": ["/var/lib/my-source"] },
  "provides": { "trigger@1": { "service": "source" } }
}
```

The provider keeps its own program, here `services/source.ts` as in the template. The program takes its socket and its folder as arguments, so the service gives a `run`. abox writes the socket unit `abox-my-source-trigger-1.socket`. The socket is `/run/abox-svc/trigger-1/my-source.sock`, owned by `root:abox-trigger-1`, with mode `0660`. systemd holds the socket and hands it to your service, so a restart queues connections instead of refusing them.

A service that provides a contract on a socket is a long-running system service. It cannot be a `oneshot`, and it cannot run `as: agents`. No service of yours may be named after a contract's socket, such as `trigger-1` or `repo-host-1`.

Each contract's `README.md` describes its operations, routes and answers. It is `contracts/K/README.md` in abox's repository, and `/opt/abox/contracts/K/README.md` on a box. The contract's `types.ts`, which `abox ext init --provides K` copies, holds the same shapes as types.

## Listen and answer health

`abox ext init DIR --provides trigger@1` writes a service that listens through `contracts/lib/listen.ts`. It serves on the socket that systemd passes. When you run it by hand, it serves on the path in the `{{provides.trigger@1}}` word. A provider in a container binds the folder `/run/ID/contracts` and reads that path from a variable, such as `ABOX_PROVIDE_TRIGGER_1`. The service answers `GET /health` with `200`. The apply waits for that answer after it starts the units, and the doctor and `abox ext status` ask for it too.

A service may need a credential that the admin sets after adding the extension. Until the service has it, answer `401` with `{"error": "…", "kind": "auth", "hint": "how to set it"}`. The apply then warns with the hint instead of failing, and the doctor reports the problem.

The site behind your service may not answer, or may limit your requests. Answer `503` with `{"error": "…", "kind": "transient"}`, or `429` with `{"error": "…", "kind": "rate"}`. After three such answers in a row, the apply warns and goes on. The doctor fails until the site answers. Answer within 5 seconds, because the apply waits no longer for one answer.

## Which contracts, and how many providers

- `agent-harness@1`: the agents' harness (Claude, OpenCode). A box may have several providers. The configuration names the default one, which runs every run that names no harness. Only abox's own harness extensions provide it, and its service runs as the agents. abox refuses an outside extension that declares it. It also answers root's `ask`, the question behind `abox ask`. This is one model turn with no tool, and only root asks it.
- `trigger@1`: a box may have several providers. Each item names a `person`, and its target: a `repo`, a `project`, or the source's own `channel`, which the box's configuration links to one of them. Only a person on the people list, as `ID:PERSON` with your extension's id, starts, steers or stops a run. The list is the project's own when it has one, and the box's otherwise. When a listed person names a repository that the box does not have, abox replies on the thread and says so. agentd keeps each provider's cursor.
- `repo-host@1`: one provider for each box. abox refuses a second one.
- `memory@1`: Memory's API, not a neutral contract. One provider for each box. A `oneshot` service serves it on a URL, not a socket. `url` is `http://127.0.0.1:PORT`. It is required for `memory@1` and refused for the others.

`abox ext init` has templates for `trigger@1` and `repo-host@1`. `memory@1` and `agent-harness@1` have none. abox refuses a provided contract that is not in its registry.

## Test it against a fake

`abox ext init --provides K` writes the contract's `fake.ts` and `check.ts` into your folder, with a test. Both run on your machine, with Node 26 and no box:

```sh
abox ext init my-source --provides trigger@1
cd my-source
npm test
```

`check.ts` asks each operation once and checks the status and the shape of the answer.

The service's handlers are typed. `--provides K` copies the contract's `types.ts` and `contracts/lib/serve.ts`, and each handler answers its operation's type. To type-check them, run `npm install`, then `npm run check`. `npm test` needs no install. `serve.ts` reads a JSON body (`readJson`) and answers (`send`), so a handler does not write the HTTP envelope again.

## Name the revision

A contract has a revision, 1 for its first. abox is in alpha, so a contract can change within its revision. The changelog then says when a source or a harness of your own must follow. The revision can rise for a new optional operation. A provider built for an older revision still works, and it lacks what the newer revision added. `provides.K.revision` is the revision your provider is built for, and no key means 1. If it is older than the box's, the extension still works and `abox ext validate` warns that it may lack the optional operations. If it is newer, abox refuses the extension. Update abox, or use a version of the extension written for it.

The keys are in [`provides`](/docs/reference/manifest/#provides).

## Consume the box's runs

`run-state@1` is the core's own contract: agentd serves the box's runs, read-only. `GET /runs` answers the runs in flight (each one's phase, its start, its agents' last activity, whether the stalled-run check acts on it), `GET /tasks` the tasks (each thread's work, with its state and phase), and `GET /events?after=NEXT` the moments since a cursor (a run started, entered a phase, the check acted, it ended with its outcome; a task entered a state). Name the service that reads it in `consumes`:

```json title="extension.json"
{
  "id": "my-watch",
  "version": "0.1.0",
  "name": "My watch",
  "description": "Follows the box's runs.",
  "icon": "icon.png",
  "services": { "watch": { "run": ["{{node}}", "{{ext.dir}}/services/watch.ts"] } },
  "consumes": { "run-state@1": { "service": "watch" } }
}
```

That service, a long-running one of your account or root's, alone gets the socket: the group `abox-run-state-1`, the folder `/run/abox-svc/run-state-1` in its sandbox, and its path in `ABOX_CONSUME_RUN_STATE_1`. An agents' service, a `oneshot` and another extension's contract are refused. There is no stream: poll `events` every few seconds and keep `next`. When `epoch` changes, agentd restarted: read `runs` and `tasks` again and ask from 0. When an answer has `gap: true`, some moments were lost: read `runs` and `tasks` again. While agentd is stopped the socket is gone, so try again later. Consuming it is `low` on the consent. Test against the contract's `fake.ts`. The key is in [`consumes`](/docs/reference/manifest/#consumes).

**Next:** [Admin operations](/docs/guide/admin-operations/)
