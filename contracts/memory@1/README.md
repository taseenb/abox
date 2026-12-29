# memory@1

The agents' long-term memory: Hindsight's HTTP API, as Memory (the `hindsight` extension) serves it. A memory **bank**
holds what was retained (memories, the documents they came from, pages); recall finds what matches a query, reflect
answers a question from it. The routes are Hindsight's, unchanged: each request reaches Hindsight as it was sent. This
file gives each operation one example; Hindsight's own API reference (hindsight.ai/oss) has every field. It
has no `types.ts`: no TypeScript consumer reads it, and this page and the reference above are its shapes. Revision 1,
no optional operation; served on a URL (`contract.json`'s `transport`), so it has no socket and no group.

In the examples `MEM` is the provider's endpoint: Memory's URL, `http://127.0.0.1:8888` (its option `ports.api`). The
fake below serves one such URL and the check takes one. A bank id is one path segment, escaped as `encodeURIComponent`
escapes it:
`coding-agent::abox` is `coding-agent%3A%3Aabox`.

## On the box

Memory provides it on its URL (`provides.memory@1.url`, [Memory](../../docs/hindsight.md#the-api-and-the-ui)):
Compose publishes the API on the box's loopback, as Hindsight documents a local
server. Memory's service is a oneshot (it starts the Compose project), so the contract has no socket unit and no group (abox
refuses a long-running provider of memory@1: its sandbox keeps it off the box's loopback, and the agents' account, the
plugin's, is in no provider's group);
the apply's health wait and `abox doctor` ask `MEM/health`. No key guards it: any process on the box reaches the whole
API, as the web UI's port does ([security](../../docs/security.md)). The plugin's `apiUrl` is that URL. From the box:

```sh
curl http://127.0.0.1:8888/health      # 200
```

Every request the plugin (`@vectorize-io/hindsight-coding-agents` 0.10.1) makes is an operation of memory@1: the list
is `testdata/plugin-requests.json`, enumerated from the pinned tarball, and `go test ./internal/contract/...` checks
each one. memory@1 leaves out what the plugin does not ask on a box: the delete of a bank or a document, which nothing in it
calls, and the live sessions and mental models, which are behind settings that abox leaves off.

## Operations

### health

`GET /health`: `200` when Hindsight serves.

```sh
curl "$MEM/health"
# {"status":"healthy","database":"connected"}
```

### recall

Read what a bank holds: `POST …/memories/recall` (memories matching a query, no model in the loop), the bank's
documents (`GET …/documents`, filtered by `tags`, `q`, paged by `limit` and `offset`), its knowledge pages (the tree,
one page, a search).

```sh
curl -X POST -H 'Content-Type: application/json' \
  -d '{"query": "how are the tests run", "types": ["observation"]}' \
  "$MEM/v1/default/banks/coding-agent%3A%3Aabox/memories/recall"
# {"results": [{"id": "…", "text": "The suites run through tests/fast.sh …", "type": "observation", …}]}
```

### retain

Store: `POST …/memories` (`{"items": [{"content", "context", "document_id", "tags"}], "async": true}`), then follow its
operation (`GET …/operations`, `GET …/operations/ID`) until it is `completed`.

```sh
curl -X POST -H 'Content-Type: application/json' \
  -d '{"items": [{"content": "The gate runs in a container", "tags": ["source:conversation"]}], "async": true}' \
  "$MEM/v1/default/banks/coding-agent%3A%3Aabox/memories"
# {"success": true, "bank_id": "coding-agent::abox", "items_count": 1, "async": true, "operation_id": "…"}
curl "$MEM/v1/default/banks/coding-agent%3A%3Aabox/operations/OPERATION_ID"
# {"id": "…", "status": "completed", …}
```

### reflect

`POST …/reflect`: an answer synthesised from the bank by Memory's model (slow: seconds to minutes).

```sh
curl -X POST -H 'Content-Type: application/json' \
  -d '{"query": "why does the gate run in a container?", "budget": "low"}' \
  "$MEM/v1/default/banks/coding-agent%3A%3Aabox/reflect"
# {"text": "…", …}
```

### banks

Set up an agent's bank: the server's version (`GET /version`, `GET /v1/version`), the bank's configuration
(`GET …/config`), the import of a bank template (`POST …/import`, which makes the bank when it is missing), and its
pages and folders (`POST …/pages`, `POST …/pages/folders`, `PATCH …/pages/nodes/ID`; Hindsight 1.2's names, and before
them `…/knowledge-base/pages`, `…/knowledge-base/folders` and `…/knowledge-base/nodes/ID`, which the plugin asks after a
404).

```sh
curl "$MEM/version"
# {"api_version": "1.4.1", …}
curl "$MEM/v1/default/banks/coding-agent%3A%3Aabox/config"
# {"bank_id": "coding-agent::abox", "config": {…}, "overrides": {…}}
```

Hindsight's MCP endpoint (`/mcp`) is not an operation: it carries every memory operation under one route, and no
consumer uses it.

## The fake

`node fake.ts PORT` serves every operation on `http://127.0.0.1:PORT` (`0`: a free port) from memory, never Hindsight:
banks are made on first use, a retain is a memory and a document whose operation completes at once, recall matches
words, reflect joins what recall finds; the pages and folders are kept too. A page, a node or an operation it does not
hold is `404`, a page or a folder whose name exists is `409`, a body that is not a JSON object is `422`, and a route
outside the contract is `404`. It prints `listening http://127.0.0.1:PORT` (the port it got) once it serves and stops on
`SIGTERM`.

## The check

`node check.ts URL` (`http://127.0.0.1:8888`, or the fake's) asks each operation once on a provider's URL, the route and
the answer's field this page shows for it (`health`'s `status`, `recall`'s `results`, `retain`'s `success`, `reflect`'s
`text`, `GET /version`'s `api_version`): `ok memory@1: 5 operations`, or the first mismatch and exit 1 (exit 2: no URL,
or not `http://HOST[:PORT]`, a socket path among them). It writes to the bank `abox-check` (a retain): ask the fake,
your provider, or one on a box you can wipe, never a Memory whose `abox-check` bank you keep. An operation of
`contract.json` it has no question for fails it too: a change to the contract changes `check.ts`.
