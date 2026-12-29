# Contracts

A contract is a service one extension provides and the core uses, by a versioned name; a **core contract** is the
reverse, a service the core provides and an extension's service consumes (`run-state@1`). It speaks HTTP/1.1, with JSON
bodies, and server-sent events for streams. Every contract but `memory@1` is served on a Unix socket, so
`curl --unix-socket` debugs it. systemd holds the provider's socket, `/run/abox-svc/SLUG/ID.sock`, and the contract's
system group (`abox-SLUG`) is the permission: only root and the units in the group open it. These are the core's own
units and, for a core contract, the extension's service that consumes it. `memory@1` is served on a URL of the box's
loopback, with no group. How an extension declares `provides` and where its sockets
are is in [contracts](../docs/extensions.md#contracts); how to write a provider, in
the [extensions guide](https://abox.my/docs/guide/contracts/).

This folder is abox's registry: the **first-party** contracts, one folder each, installed as `/opt/abox/contracts/`:
[`memory@1`](memory@1/README.md), the agents' long-term memory; [`trigger@1`](trigger@1/README.md) and
[`repo-host@1`](repo-host@1/README.md), the signals of a trigger source and a code host's repositories and changes
(the first-party `github` extension provides both from its own service; agentd reads them, and the chassis, as root,
reads `repo-host@1`); [`agent-harness@1`](agent-harness@1/README.md), the agents' harness (sessions, prompts,
messages, permissions, cost), the one contract provided by a service run as the agents (`"provider_account": "agents"`);
[`run-state@1`](run-state@1/README.md), the box's runs read-only (in flight, and each run's moments), the one core
contract (`"provided_by": "core"`): agentd provides it, on `/run/abox-svc/run-state-1/core.sock`, and an extension's
service consumes it (the manifest's `consumes`).

## Names

- A contract is `NAME@MAJOR` (`memory@1`), in this folder as `NAME@MAJOR/`. An extension provides one of these; it
  defines none of its own.
- `NAME` is lowercase letters and digits in words joined by single dashes (`repo-host`), 32 characters at most, a letter
  first. `MAJOR` is 1 to 999.
- A breaking change is a new major (`memory@2`); during a transition a provider serves both.
- In unit, file and group names, `@` becomes `-` (`memory-1`): the **slug**.

## The folder

| File | What |
|---|---|
| `contract.json` | the contract, below |
| `README.md` | what each operation does, its request and its answer, with a `curl --unix-socket` example |
| `types.ts` | the shapes of each operation's request and answer, below (`memory@1` has none). `agent-harness@1` and `run-state@1` have more modules, which their README names |
| `fake.ts` | a provider that serves every operation from fixtures, for consumers' fast tests: `node fake.ts SOCKET` (the box's Node runs it as it is, no dependencies; `package.json` here makes it a module), listening on the Unix socket `SOCKET` and printing `listening SOCKET` once it serves (`memory@1`: `node fake.ts PORT`, on the loopback) |
| `check.ts` | its conformance check: `node check.ts SOCKET` asks each operation of `contract.json` once, on a provider's socket, and checks the status (`2xx`) and the answer's shape; it prints `ok NAME: N operations` (and each optional one the provider lacks: `, without the optional access`), or names the first mismatch and exits 1. Every contract has one. `memory@1`'s takes a URL. The others take more arguments, which their README names. |
| `testdata/` | the contract's own fixtures, when it has any (`memory@1`: the requests of the plugin that uses it) |

`lib/listen.ts` is no contract: the providers' listener, which the github service and the providers
`abox ext init --provides` writes import. `listen(server, name, path)` serves on the socket systemd hands the service by
name (`LISTEN_FDNAMES`, the contract's slug), else on `path`, which it makes beside and renames over.
`lib/serve.ts` is the HTTP envelope of a provider, beside `listen.ts`: `readJson(req, max?)` (a JSON object body, `{}`
when empty, `null` when over the bound or not an object; 1 MiB by default), `readBody` and `jsonObject` (its two halves,
for a provider that words its own refusals), `send(res, status, body, secrets?)` (JSON with its length; each secret of 8
characters or more is masked as `[MASKED]`), `isMain(import.meta.url)` and `exitAfterFlush(code)`. It is plain Node with
no dependency. `lib/run.ts` is no contract either: running a child (`runOnce`, a bound and a cut on its output), its
environment without credentials (`cleanEnv`) and a PATH an agent cannot plant a program in (`trustedPath`), one copy for
agentd and its workspace helper. `lib/host-error.ts` holds `HostError`, the failure of a trigger source's or a repo
host's operation, which `types.ts` exports again. `lib/check.ts` is what the checks share. `abox ext init --provides` copies `lib/check.ts`,
`lib/listen.ts`, `lib/serve.ts` and `lib/host-error.ts`.

Each official extension carries the files of this folder that it imports, as a byte copy in its own `contracts/` folder
(its kit: `NAME@MAJOR/contract.json`, `types.ts` and the rest, and `lib/`), so its tree imports nothing outside itself.
Its tests take a contract's fake and check from this folder. After a change here, run `node scripts/dev/kit.mjs`: it
rewrites every kit, the one of abox's own MCP server (`runner/src/mcp/contracts/`) and the client's copies, and the tests
fail until the copies match.

## `contract.json`

```json
{
  "name": "trigger@1",
  "summary": "Signals from a trigger source (GitHub issues and pull requests, a chat): the core polls them, reads their threads, replies on them and sets each thread's status",
  "binding": "multi",
  "transport": "socket",
  "group": "abox-trigger-1",
  "revision": 2,
  "operations": {
    "health": [["GET", "/health"]],
    "items": [["GET", "/items"]],
    "ack": [["POST", "/items/ack"]],
    "context": [["GET", "/threads/context"]],
    "reply": [["POST", "/threads/replies"]],
    "status": [["POST", "/threads/status"]],
    "prepare": [["POST", "/threads/prepare"]],
    "shown": [["GET", "/threads/shown"]],
    "open": [["GET", "/threads/open"]],
    "reopen": [["POST", "/threads/reopen"]]
  },
  "optional": ["reopen"],
  "risk": {
    "provide": { "level": "elevated", "text": "can start agent runs" }
  }
}
```

The file is read strictly: every key below is required (`group` for a socket contract only; `provider_account` only
for a contract provided as the agents; `provided_by` only for a core contract), no other key is allowed, none is given
twice or in another case, and nothing follows the object. The CLI (`cli/internal/contract`) reads every key, and takes
the sockets' groups and the URL contracts from these files. The runner (`runner/src/contract-facts.ts`) reads the
transport, the group, the revision, the optional operations and `provided_by`. It imports each contract's file by name,
so a new contract needs a line there.

| Key | What |
|---|---|
| `name` | the contract's name, its folder's |
| `summary` | what it is, one line (200 characters at most) |
| `binding` | `single`: a box has one provider (a second one is refused, naming both); `multi`: a box may have several, and the core reads every one (`agent-harness@1`: each run uses one of them, and the configuration's `harness` names the default) |
| `transport` | `socket`: systemd holds the provider's socket, `/run/abox-svc/SLUG/ID.sock`, handed to a long-running service; `url`: the provider serves the box's loopback on its `provides.K.url`, from a oneshot (`memory@1`) |
| `group` | a socket contract's system group, `abox-SLUG`: root and the units in it open the socket; install and update make it, uninstall removes it. A `url` contract has none |
| `revision` | the contract's revision, 1 for its first: it rises when the contract gains an operation within its major (a breaking change is a new major). A provider's manifest names the revision it is built for (`provides.K.revision`, no key: 1) |
| `operations` | name → its routes, each `[METHOD, PATH]`; 64 operations at most, 32 routes each |
| `optional` | the operations a provider may lack, a list of operation names (never `health`; `[]` for none): one built for an older revision answers their routes `404`, which the core and `check.ts` read as "without it", never as a refusal. A provider that has one never answers it `404`. The optional operations are `repo-host@1`'s `access` and `account`, `agent-harness@1`'s `ask_stream` and `trigger@1`'s `reopen` |
| `risk` | `provide`, `{"level", "text"}`: what providing it allows, a level (`low`, `elevated`, `root-equivalent`) and its consent line; a core contract has `consume` instead, what consuming it allows |
| `provider_account` | `agents` when the provider runs as the agents (`agent-harness@1`); no key: a system service of its own |
| `provided_by` | `core` for a core contract: the core provides it, on a socket (`/run/abox-svc/SLUG/core.sock`, systemd's), no extension may, and an extension's service consumes it; no key: an extension provides it |

A contract's shapes (each operation's request and answer) are its `types.ts`, the one source: a provider and a
consumer import it as it is. `runner/src/contracts-http.ts`'s `ANSWER_SHAPES` is not a second copy: it checks only the
fields the core itself reads, so a valid answer is never refused. `memory@1` has no `types.ts`: its README documents
its API.

An operation's name is lowercase letters, digits, `_` and `-`, a letter first, 32 characters at most.

### Operations and routes

An operation is the interface: what a provider serves and what the core calls. abox does not filter requests by it:
the socket's group is the permission.

- **Methods:** `GET`, `POST`, `PUT`, `PATCH` and `DELETE`, in capitals.
- **Paths:** `/SEGMENT/SEGMENT…` (or `/` alone), 256 characters at most:
  - `*` matches one segment (`/banks/*/memories`);
  - `**`, last only, matches one or more segments (`/files/**` takes `/files/a` and `/files/a/b`, not `/files`);
  - any other segment is literal, matched exactly (letters in the same case), and holds letters, digits and
    `- . _ ~ ! $ & ' ( ) + , = : @`; never `.` or `..`, an empty segment (`//`) or a trailing `/`.
- **A query string** is never part of a route: the path alone names the operation.
- **`health`** is in every contract, exactly `[["GET", "/health"]]`, and no other route may match `GET /health`. The
  apply's health wait (`"health": {"provides": …}`) and the doctor ask it on the provider's socket. Answer it `200`
  when the provider serves.
- A route is given once: two operations never share a `[METHOD, PATH]`.

### Risk

`risk.provide` is added to the provider's risk level, with its line on the consent, when it is above `low` (a `low` one
adds no reason; the consent's contract lines still name it). Providing a contract that can start agent runs or holds
code-host credentials is at least `elevated`. Each `text` is one line of 200 characters at most.

## Testing

`cd cli && go test ./internal/contract/...` reads every contract in this folder (each folder `NAME@MAJOR` with its
`contract.json`, `README.md`, `fake.ts` and `check.ts`, its name its folder's). Where `node` is on the PATH, it starts each
`fake.ts` on a socket and sends each operation once (its first route), expecting a `2xx`; `runner/tsconfig.json` checks
the fakes' types. `memory@1`'s test also checks that every request of `testdata/plugin-requests.json` is one of its
operations. The test fake of `repo-host@1` in Go is `cli/internal/contract/contracttest` (`RepoHostFake`).

`runner/test/contract-check.test.ts` runs each contract's `check.ts` against its `fake.ts` (it passes) and against
providers that answer the wrong shape or status (it fails, naming the operation); `runner/test/contracts.test.ts` checks
`trigger@1`'s and `repo-host@1`'s operations against agentd's interfaces (`runner/src/contracts.ts`), one method per
route. `agent-harness@1` has its own file, `runner/test/contract-agent-harness.test.ts`: its `check.ts` passes its
`fake.ts` with every operation asked, fails a provider that does not serve `tree` naming the operation, and the fake's
fixtures (a session busy and then idle, the builder's child, a pending permission, `model_unusable`) are asked over the
socket. `abox ext init --provides K` copies `contract.json`, `types.ts`, `fake.ts` and `check.ts` into the extension's
`contracts/K/` (`repo-host@1` also gets `trigger@1/types.ts`), and `lib/check.ts`, `lib/listen.ts`,
`lib/serve.ts` and `lib/host-error.ts` into its `contracts/lib/`, from the binary's own copies (`cli/internal/ext/authoring/contracts/`;
`trigger@1` and `repo-host@1`, the contracts with a template): a change here fails `go test ./internal/ext/` until
`node scripts/dev/kit.mjs` copies it. The variants' goldens
(`ABOX_GOLDEN_UPDATE=1 go test ./internal/cmds/extcmd/ -run InitVariants`) hold no copy: their test compares what ext
init writes under `contracts/` with this folder, and `runner/test/init-templates.test.ts` runs each variant's tests with
this folder's files added.
