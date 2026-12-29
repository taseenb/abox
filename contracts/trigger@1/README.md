# trigger@1

Signals from a trigger source: what people say to the agents, from wherever they say it (GitHub issues and pull
requests first; a chat later). The source **extracts** its own channel's syntax (GitHub: the `/abox` line outside
fences and quotes) and skips bots and itself; it knows no verb and no trust. The core reads the text (its grammar,
`runner/src/grammar.ts`: the verbs, the options, the message), admits the person (its people list) and decides
**policy** on the signals (who may start, steer or stop a run, the budgets, the queue, scheduling) without knowing the
channel. The core reads a thread's context for the prompts, replies on the thread, and sets its status, which the
source shows in its channel (GitHub: the five `agent:*` labels).

`binding: multi`: the core takes items from **every** source, each through a socket of its own, in provider-id order,
and in its own pass (its cursor, its acknowledgement and its back-off: one source's rate limit pauses that source
alone).

The first-party `github` extension provides it (`extensions/github/src/events/source.ts`, `GitHubSource`), over its
own service's socket; agentd uses it through that socket (`runner/src/contracts-http.ts`). Its types are `types.ts`
beside this page (`TriggerSource`, `TRIGGER_SOURCE_OPERATIONS`, `Signal`, `HostError`), the one source of its shapes
(revision 2, which added `person.account`; `reopen` is its one optional operation, `contract.json`'s `optional`), which a provider or a consumer
imports as it is (Node's own type stripping runs it) and agentd re-exports (`runner/src/contracts.ts`). Any extension
may provide it.

In the examples `SOCK` is a provider's socket, `/run/abox-svc/trigger-1/ID.sock`, which systemd holds for it (root's and
the group `abox-trigger-1`'s, which agentd is in). Over a socket the URL's host is never read: `http://events/…`.

## A source of your own

A trigger source turns something that happens elsewhere into work: a chat message, a ticket or a file dropped in a folder.
Start from the template, a source over a folder. Its `README.md` says what each file does and how to drop an item in.

```sh
abox ext init ./my-source --provides trigger@1
(cd my-source && npm test)
abox ext add --from ./my-source
```

```json
"services": { "source": { "run": ["{{node}}", "{{ext.dir}}/services/source.ts", "{{provides.trigger@1}}", "/var/lib/my-source"] } },
"provides": { "trigger@1": { "service": "source", "revision": 2 } },
"data": { "dirs": ["/var/lib/my-source"] }
```

The operations below say what a source does. Three rules are not in them:

- **It reads no trust.** Give `person.id` as your channel names the person, and filter nobody. The box's people list
  names them `my-source:PERSON`, and only a listed person starts, steers or stops a run.
- **It names a target.** A signal names a `repo`, a `project` or a `channel`. The admin links a channel to a
  repository or a project in the config's `bindings`. A signal with no target, or for a repository the box does not
  have, gets a reply on its thread (the unknown repository once per thread per hour) and is settled.
- **It may name who sets the box up.** A guided setup's `setup.person` names one of your reads, which answers
  `{source, id, name?}`, or `{}` when it does not know who.

The template keeps no state and reads no `since`, `follow` or `follow_only`: your source handles all three. It takes
files by name, 50 a page, and stops before a file that does not parse and changed in the last 10 seconds, which may
be half written. A file whose name starts with a dot is not a signal yet.

## Ids are never in a path

A thread, an item and a reply target are **opaque** to the core and may hold any character: GitHub's thread is
`owner/name#N`. A path does not carry a `/` inside one segment (an escaped `/` is read as a separator by many a
router), so every route is a fixed path and every argument travels beside it: a `GET`'s in its query (escaped as
`URLSearchParams` escapes it; a list is its name repeated, `repos=acme%2Fweb&repos=acme%2Fapi`, and a list of one is
the name once), a `POST`'s in its JSON body. A `2xx` answer's JSON body is the answer.

## A signal

```json
{
  "id": "acme/web#issue:2511948876",
  "source": "github",
  "thread": "acme/web#42",
  "thread_short": "issue-42",
  "kind": "command",
  "text": "use the new install command",
  "person": { "id": "alice", "name": "alice", "account": "583231" },
  "reply_to": "issue:42",
  "repo": "acme/web",
  "at": "2026-11-22T09:00:00Z",
  "ref": "2511948876"
}
```

An inline review comment's signal also has `"location": {"path": "src/x.ts", "line": 12}` (its file, and its line while
the diff still has it).

| Field | What |
|---|---|
| `id` | the signal's id, the source's, unique per signal (GitHub: the repository, then where the message is and its id: `acme/web#issue:2511948876` (a comment), `#inline:ID` (an inline review comment), `#review:ID` (a review's text), `#issue-body:N` (the text of issue N), `#opened:N` (the new issue N)). Delivery is at least once: the core drops an id it has seen |
| `source` | the source's name (the provider's id: `github`) |
| `thread` | the thread the signal is on, opaque to the core (GitHub: `owner/name#N`, the issue or the pull request the comment is on; `context` names the issue an agent's pull request is for) |
| `thread_short` | the thread in a branch-safe form, unique within its `repo` (GitHub: `issue-N`); the core names a run's branch `agent/THREAD_SHORT-SLUG` |
| `kind` | `command` (a message to the box: its `text` is what follows the prefix, which the source took off), `message` (a plain message on a thread the core follows, `items`' `follow`), `opened` (a new thread with no command) |
| `text` | the message, its channel's syntax taken off (GitHub: what follows `/abox`, the words `stop` and `status` included: the core's grammar reads them). For `message` it is the whole message, and for `opened` the thread's title |
| `person` | `{id, name, account?}`: who said it. `id` is the handle that the people list names as `SOURCE:ID` (GitHub: the login; an edited comment's last editor, `ghost` when GitHub cannot name them). `account` is the source's own id of the account, an opaque string of 1 to 64 of A-Z, a-z, 0-9, `.`, `_` and `-` (GitHub: the user's number). It stays when the person takes another handle, and no other account gets it. A bot or an editor that the source can't name has none. A people list's entry with an account admits only a signal with the same one. Only a listed person starts, steers or stops a run |
| `reply_to` | opaque: given back with each reply to the signal (GitHub: the issue or the pull request the comment is on) |
| `repo` | optional: a repository slug of the repo host's (`repo-host@1`), the signal's target |
| `project` | optional: a project's name, the signal's target |
| `channel` | optional: the source's own place the signal was said in, which the config's bindings link to a target |
| `at` | when it was written, ISO 8601 |
| `location` | optional: an inline review comment's `{path, line}` in the change |
| `ref` | optional: the message's id in its channel, a string (GitHub: the comment's id), which the core's ledger names the run's trigger by (`trigger.ref`) |
| `edited` | optional, `true` when there: the message was edited after it was written. The core reads a message once: an edit of one it read is not read again, and on a thread it follows it says so, once a thread an hour, when the text differs from the one it read (a message given again unchanged, edited or not, gets nothing). An edited message it never saw is read as new only when its `at` is after the point the core had read the source to (its last acknowledgement, or the skip's `since`), less 10 minutes. An older one is settled unread, so an old command never acts again |
| `closed` | optional, `true` when there: the thread is closed (GitHub: the issue or the pull request is closed or merged); the core answers no stranger there (nor any other refusal: it settles the signal with no reply). Absent: the thread is open, or the source does not know. |

## Errors

A failed operation answers a non-`2xx` with `{"error": TEXT, "kind": KIND}`, and `"retry_after": SECONDS` when the
source knows it, and `"hint": TEXT` when the admin has something to do about it: a sentence the core shows as it is
(GitHub's rejected token: `GitHub rejected the box's token. It may have expired or been revoked. Run sudo abox github
token to replace it.`; its App's key: `GitHub rejected the box's App key. The App or this key may have been deleted.
Run sudo abox github app to give a new key.`). `KIND` is as the core backs off for it (`types.ts` `HostError`,
`HostErrorBody`):

| Kind | Status | What the core does |
|---|---|---|
| `auth` | 401 | the source's credential was refused: the core shows the `hint` and asks again every 5 minutes, until the source accepts the credential |
| `rate` | 429 | rate limited: it waits `retry_after` before asking again (without one, 1 minute, doubled at each new limit); 30 minutes at most |
| `transient` | 503 | it asks again at the next tick |
| `refused` | 403, 404, 409, 422 | this request will not work again (no such thread, a body it cannot take) |

## Operations

### health

`GET /health`: `200` when the source serves, from what it knows already (no call to its channel): `{"status": "ok",
"login", "push", "marks", "words"}`. A source with no working credential answers `401` with the kind `auth` and a
`hint`. `push`, optional, is `true` for a source that answers a waiting `items` as soon as a signal comes (a chat's):
the core then keeps one `items` open (`wait` 25) in a pump of its own and passes what comes as its poll would; a
source without it is polled. `login` is who the source acts as in its channel (GitHub: the App's bot or the token's
account; its own comments are skipped). `marks` are the texts its channel shows the five marks as, `{"working",
"waiting", "paused", "review", "blocked"}` (GitHub: its five `agent:*` labels). A reply of the core names a mark when
it says that the mark was removed ("Stopped waiting for answers and removed `agent:waiting`."). A source that shows no
marks leaves `marks` out, and the core's replies then name none. A thread's state shows one mark, or none:

| State | Mark (as an `agent:*` label) |
|---|---|
| `working`, `queued` | `working` (`agent:working`) |
| `waiting` | `waiting` (`agent:waiting`) |
| `paused` | `paused` (`agent:paused`) |
| `review` | `review` (`agent:review`) |
| `blocked` | `blocked` (`agent:blocked`) |
| `idle`, `cancelled`, `done` | none |

`words` is `{thread, threads}`, what the channel calls a thread (GitHub: `issue`, `issues`): the core's replies, the
run prompts' instruction to the agent, the web UI and `abox history` say them for this source's
threads. A source that gives none is said in `thread` and `threads`. Each word follows the rule of
[repo-host@1's](../repo-host@1/README.md#health): 1 to 32 printable characters, no Markdown metacharacter, no space at
either end. If either is bad, agentd drops the source's `words`, logs one warning and says the neutral ones.

```sh
curl --unix-socket "$SOCK" http://events/health
# {"status":"ok","login":"abox-app[bot]","marks":{"working":"agent:working","review":"agent:review",
#  "waiting":"agent:waiting","paused":"agent:paused","blocked":"agent:blocked"},
#  "words":{"thread":"issue","threads":"issues"}}
```

### items

`GET /items?after=CURSOR&retry=ID&wait=S&limit=0&repos=SLUG&prefix=P&follow=THREAD&follow_only=true&since=TIME`: the
signals after `CURSOR`, `{"items": [SIGNAL…], "cursor": CURSOR, "next_ms": MS}`, oldest first.

`follow` (repeated) names the core's engaged threads and their open changes (200 at most an ask, the most recently
active first). The source sends a signal of kind `message` for each plain message on one of them, by anyone but the
source's own account, and none for another thread. It reads them from the streams it reads already, so `follow` adds no
call. Past 200 the core asks again for each further 200, with the same `after` and `follow_only=true`: the source
answers only the plain messages on those threads (no command, no new thread; from what its last read held, when it can,
with no call) and its cursor unchanged, so every engaged thread is read at each poll. A box with 200 or fewer makes one
ask. The core admits a message only from a listed person.

`next_ms`, optional, is the source's floor in milliseconds before the core asks again (its rate governor).

`repos` (repeated) are the core's repositories, in the core's order: the source reads those, in that order (GitHub polls
each one's comments); a source without repositories ignores them. `prefix` is the admin's mention prefix (GitHub:
`/abox`), which starts its channel's syntax. Without them the source reads what it was set up with.

A long poll: with nothing new it waits up to `S` seconds (25 at most, 0 the default) for an item before it answers an
empty list. The core asks a source without `push` with `wait=0`, and GitHub's source never waits.

The core passes the last `cursor` back, which **acknowledges** every item before it but those it names in `retry`
(repeated: the ids it could not settle, a failed reply or a rate limit): the source gives those again. Without `after`
the source starts from now, or from `since`: it never replays its channel's history. `limit=0` only acknowledges (the
core does so at the end of each pass) and answers no item.

`since` (ISO 8601, with no `after` only) is where a new start reads from in place of now: the core passes the time of
`abox standby off --skip` until the source's first acknowledgement, so a message written between the skip and that ask
is read (a time later than now is now). A source compares it at its own precision: GitHub's whole seconds read a message
of the time's own second.

GitHub answers its commands and messages oldest first, then its new issues, oldest first; a signal it gave and was not
told is settled is its stream's again (its repository's cursor holds), after a restart too.

**The cursor is the core's.** The source keeps no state of its own: the core keeps the cursor each acknowledgement
answered, per source, in `state.json` (`sources`), and passes it back as `after`. It is opaque to the core (GitHub's
is JSON text that holds each repository's `since` and the numbers of the issues whose text is settled). A cursor a
source cannot read starts it from now, never from history. A poll's `repos` are the repositories it reads: one the
core did not name (a refused one) keeps its position in the cursor. An acknowledgement's `repos` are every configured
one, and the cursor keeps only theirs: a repository removed from the configuration and added back starts from now. A
pass a rate limit cut acknowledges nothing. The item at the boundary (GitHub: the comment at a repository's `since`)
comes again, and the core drops an id it has settled.

```sh
curl --unix-socket "$SOCK" 'http://events/items?after=17&wait=0&repos=acme%2Fweb&repos=acme%2Fapi&prefix=%2Fabox'
# {"items":[{"id":"acme/web#issue:2511948876","source":"github","thread":"acme/web#42",…}],"cursor":"18"}
```

### ack

`POST /items/ack` `{"id": ID}`: shows in the channel that the item was taken (GitHub: the eyes reaction on the
comment, or on the issue for a command in its text; none for a review, which takes no reaction). `200` `{"ok": true}`;
an id the source never gave, or acknowledged before, is a no-op.

```sh
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' -d '{"id": "acme/web#issue:2511948876"}' \
  http://events/items/ack
# {"ok":true}
```

### context

`GET /threads/context?thread=THREAD&comments=false`: what the prompts are made from, `{"title", "body", "url",
"author", "labels", "comments", "open"}` and, when the channel numbers its threads, `"number"`. `comments` are
`{"author", "at", "body"}`, oldest first (`"comments_cut": true`: the oldest were left out of a thread with more text
than the source keeps; GitHub's keeps the newest 8 MiB); `open` is false for a closed thread (nothing new starts on it). GitHub's is
the issue's, the fields of the prompts' `ISSUE_JSON`. `comments=false` lets the source leave the comments out: the
core's routing asks so, for any thread, and asks with the comments only for a canonical one. GitHub then reads an
issue in one REST call. Asked of a change's conversation with `comments=false`, the answer is its request's (`number`
the issue's) with `"change"`, the change's id, or, for a change the agent did not open, `"foreign": true` (nothing
runs on it), with `"change"` when it is still a change of the repository (not a fork's): the core then serves it only
when a thread of another source recorded that change, `"fork"` is not true and `"head"` (the change's head branch) is
the branch that thread recorded, routing the item as that thread's and replying there. A source that cannot tell
whether a change is a fork's says `"fork": true`: an absent `"fork"` means that it is not. `"reply_to"`, when given, is
where a reply to an item on the thread asked goes, given back as `reply`'s `reply_to` (GitHub: `pull:N` on a pull
request's conversation, `issue:N` on an issue's); absent: the item's own.

`"thread"` and `"thread_short"` name the **canonical** thread the asked one belongs to (GitHub: the issue, for a
comment on its agent's pull request too: `acme/web#42`, `issue-42`); the core keys the thread's state by it. Absent:
the thread asked. `"shown"` is the state the thread's channel shows (GitHub: its `agent:*` label, by the priority
`working`, `blocked`, `waiting`, `paused`, `review`; `idle` for none). An admin may change it by hand (GitHub: remove
`agent:blocked`, add `agent:review`); the core takes a `shown` state that differs from its own as the admin's (it logs
so) and routes from it, except while a run is in flight on the thread. A shown `idle` agrees with `done` and
`cancelled`, which a channel need not mark. A source whose channel shows no state leaves `shown` out: the core routes
from its own state.

```sh
curl --unix-socket "$SOCK" 'http://events/threads/context?thread=acme%2Fweb%2342'
# {"title":"The README is out of date","body":"…","url":"https://github.com/acme/web/issues/42","author":"alice",
#  "labels":["agent:working"],"comments":[{"author":"bob","at":"…","body":"…"}],"open":true,"number":42,
#  "reply_to":"issue:42","thread":"acme/web#42","thread_short":"issue-42","shown":"working"}
```

### reply

`POST /threads/replies` `{"thread", "text", "reply_to", "run_id", "once", "mention"}`: posts `text` on the thread, to
`reply_to` (an item's, or its thread's `context`'s); without `reply_to`, on the thread itself (a run's result, its
block, a change that ended; GitHub: an issue comment, and on a change's conversation when `thread` is the change's
id). `text` is CommonMark, posted as given: the core makes what a model wrote in it inert for CommonMark with
GitHub-flavoured autolinks (no @-pings, other repositories' links and references neutralised: `publicText`,
`runner/src/publictext.ts`, the repository's own link taken from the repo host's `remote`), and the source makes its
own channel's syntax safe on top. `run_id` is the run's, when there is one. `once`, when given, is a text the reply
holds: when an earlier reply on `reply_to` holds it, nothing is posted and that reply answers (a run's result is
posted once, a restart after it was posted included). Only the source's own replies count (GitHub: the comments of its
own login). `mention`, when given, is a person's `id`: the source writes it as its channel's mention (GitHub: `@login `)
at the start of the text. A reply is never edited: each is posted anew. A field that the operation does not name changes
nothing. `200` `{"id", "url"}`: the reply's id and, when it has one, its link.

```sh
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' \
  -d '{"thread": "acme/web#42", "text": "Working on it.", "reply_to": "issue:42", "run_id": "20261122090000000-0a1b2c3d"}' \
  http://events/threads/replies
# {"id":"2511950000","url":"https://github.com/acme/web/issues/42#issuecomment-2511950000"}
```

### status

`POST /threads/status` `{"thread", "state", "run_id", "from", "undo"}`: the thread's new state, which the core owns, for
the source to show (its mark, by the table of [health](#health); GitHub: `agent:working`, `agent:waiting`,
`agent:paused`, `agent:review` and `agent:blocked`, every other state none). `state` is a `TaskState`: one of `idle`,
`queued`, `working`, `waiting`, `paused`, `review`, `blocked`, `cancelled` and `done`; `run_id`
is the run's, when there is one. The core sends one status per change of state, never one for the state a thread is
already in. `200` `{"ok": true}`.

| Field | What |
|---|---|
| `thread` | the canonical thread (`context`'s `thread`) |
| `state` | the new state |
| `from` | the state the change takes the thread out of (the channel stops showing it). Absent: none: a run takes the thread and what the channel showed stays shown (a retry's `blocked` until its run is admitted, then a status `from: blocked`; a change's `review` while a correction works on it) |
| `undo` | `true`: the status takes back a start that did not begin (a rate limit, a prompt that never reached the model); the source reverses what the start showed |

`from` and `undo` let a source show each step as it should. GitHub writes its labels from them
(`extensions/github/src/events/labels.ts` `statusCalls`). The new state's label is added, then the left one's is
removed. A start taken back removes `agent:working` first, then gives a re-triage's `agent:waiting` back. A retry's
admitted run removes `agent:blocked`. A change that ended (`from: review` to `done` or `blocked`) removes
`agent:working` and `agent:review`, then adds a closed change's `agent:blocked`. A task that ends otherwise (`cancelled`
or `done`) loses the label of the state it left, and `agent:review`, which a correction keeps while it works. A source
that shows one mark per state can ignore both fields.

```sh
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' \
  -d '{"thread": "acme/web#42", "state": "review", "from": "working", "run_id": "20261122090000000-0a1b2c3d"}' \
  http://events/threads/status
# {"ok":true}
```

### prepare

`POST /threads/prepare` `{"repo"}`: the repository's channel is ready for the core's work, asked before the core reads
its items at each pass (GitHub: its five `agent:*` labels exist, made when missing). A source with nothing to do
answers at once. `200` `{"ok": true}`.

```sh
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' -d '{"repo": "acme/web"}' http://events/threads/prepare
# {"ok":true}
```

### shown

`GET /threads/shown?repo=SLUG&state=STATE`: the repository's open threads whose channel shows `state`, `{"threads":
[THREAD…]}` (GitHub: the open issues with its label; a state with no label, none). The core asks at its start for
`working`. A thread shown working with no run in flight lost its run (a crash) or got the label by hand. The core sets
it to `blocked` and sends that status, unless the task is queued. A source that shows no state answers none.

```sh
curl --unix-socket "$SOCK" 'http://events/threads/shown?repo=acme%2Fweb&state=working'
# {"threads":["acme/web#42"]}
```

### open

`GET /threads/open?threads=THREAD&threads=THREAD…`: which of the threads asked are closed, `{"closed": [THREAD…]}` (a
list is its name repeated, as `items`' `repos`): each the opposite of `context`'s `open`, with less read (GitHub: the
issues' states, one GraphQL call per repository and 100 threads). A thread the source does not know (GitHub: a number
it does not resolve) is not closed. The core names 100 threads at most in one ask. It asks for the threads it follows
(the prune of closed threads), for the threads of the active runs at its start and at each poll of them, and for a
thread before it refuses a message there or acts on a plain message.

```sh
curl --unix-socket "$SOCK" 'http://events/threads/open?threads=acme%2Fweb%2342&threads=acme%2Fweb%2343'
# {"closed":["acme/web#42"]}
```

### reopen (optional)

`POST /threads/reopen` `{"thread": THREAD}`: opens a closed thread again, `{"ok": true}` (an issue's state set open; a
change's thread is refused, 403). An open thread stays open. A listed person's command with no verb (`/abox TEXT`) on
a closed issue asks it, then the core goes on as on an idle thread (a new task). A command with a verb, or one on a
closed change, reopens nothing. The operation is optional (`contract.json`'s `optional`): a source without it (a
chat's) answers 404. The core then replies "This is closed. Reopen it, then comment again.", as it does when the
reopen fails.

```sh
curl --unix-socket "$SOCK" -X POST -H 'Content-Type: application/json' -d '{"thread":"acme/web#42"}' http://events/threads/reopen
# {"ok":true}
```

## Risk

Providing `trigger@1` is `elevated`: its signals **can start agent runs** (the consent's line). Who may act is the
core's (its people list names `SOURCE:ID`); the core's policy applies to every source alike. No extension can use it:
abox refuses `consumes.trigger@1`.

## The fake

`node fake.ts SOCKET` serves every operation on the Unix socket `SOCKET` from memory, never GitHub: one item on the
thread `acme/web#1` (its `FIXTURE`, with a login, marks and the words `ticket` and `tickets`), a thread it does not
hold made on first use (empty and open), every reply and status kept. `items` journals `repos`, `prefix`, `follow`,
`follow_only` and `since` and applies none of them; `prepare` does nothing; `shown` answers the open threads named
`REPO#…` whose `shown` is the state asked; `open` the threads asked whose `open` is false (one it does not hold is
open); `reopen` sets a thread open (seeded with `reopen: false` it has none, as a chat's). It prints `listening
SOCKET` once it serves and stops on `SIGTERM`. Imported, `fakeEvents(seed)` is the same source in-process, one method
per operation (the core's unit tests; `login` `fake` and no marks or words unless seeded): `push` adds an item and
answers a waiting `items` at once, `calls`, `replies`, `statuses` and `acks` are what it was asked. Seeded with `push:
true` it plays a chat-style source: its health says `push`, and its signals may name no repository, only their
`channel` (the core's `e2e-contracts-chat.test.ts`).

## The check

`node check.ts SOCKET [THREAD [REPO]]` asks each route once on a provider's socket, the argument and the answer's fields
this page shows for it (`health`'s `status`, `login` and, when there, `push`, each of the five `marks` and the two
`words`; `items`' `items` and `cursor`, asked with `repos` and `prefix`, `next_ms` when there, and each signal's `kind`,
`person`, `ref` and target (`repo`, `project`, `channel`); `ack`'s `ok`, `context`'s fields, `reply`'s `id`, `status`'
`ok`, `prepare`'s `ok`, `shown`'s `threads`, `open`'s `closed`, `reopen`'s `ok`, or its 404 for a source without it):
`ok trigger@1: 10 operations`, or the first mismatch and exit 1. It replies on `THREAD` (default `acme/web#1`, the
fake's), sets its status `idle`, reopens it (an open thread stays open), and prepares `REPO` (default `acme/web`; GitHub
makes its labels there when they are missing): ask the fake, your provider, or a thread and a repository you own, never
one people read. A route of `contract.json` it has no question for fails it too: a change to the contract changes
`check.ts`.
