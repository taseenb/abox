# run-state@1

The box's runs, read-only: the runs in flight (each one's phase, its start, when its agents last did something,
whether the stalled-run check is acting on it), the tasks (each thread's work and its state) and the moments (a run
started, entered a phase, the check acted, it ended; a task changed its state). An extension follows the box's work with
it: a status page, a notifier, a watchdog of its own.

`provided_by: "core"`: the **core** provides this contract (agentd), and an extension's service **consumes** it. The
manifest names the service (`"consumes": {"run-state@1": {"service": "S"}}`, [extensions](../../docs/extensions.md#contracts));
that service alone gets the contract's group (`abox-run-state-1`), the socket's folder in its sandbox, and the socket's
path in `ABOX_CONSUME_RUN_STATE_1`. It must be a long-running system service, not a oneshot or an agents' service. No
extension provides it: a manifest that does is refused. `binding: single`: the box has one provider, agentd.

systemd holds the socket, `/run/abox-svc/run-state-1/core.sock` (`abox-agentd.socket`: root's and the group's,
`0660`), and hands it to agentd; it stops with agentd, so a consumer's connection never starts agentd. agentd answers
from its start, also while it is paused or waits for its harness: `runs` is then the state file's runs, and no moment
happens until it works again. Its types are `types.ts` beside this page (`RunInFlight`, `Task`, `Moment`, the answers), the one
source of its shapes (revision 1, no optional operation), which a consumer imports as it is (Node's own type stripping
runs it). `ring.ts` is how every provider keeps and answers the moments (agentd's server and the fake alike).

Every operation reads: nothing a consumer asks changes the box. What it answers is ids, states, phases and times: never a
run's cost, its prompts, a thread's text, the agents' words or a block's reason (only its class). In the examples
`SOCK` is `/run/abox-svc/run-state-1/core.sock`; the URL's host is never read: `http://run-state/…`.

## Polling

There is no stream in @1: a consumer polls. `runs` and `tasks` are the state now; `events` is what happened since a cursor. A
consumer keeps `next` and asks `events?after=NEXT` every few seconds (agentd records the moments as they happen; one
answer holds at most 200, the provider keeps the newest 1000). `epoch` is the provider's start: when it changes
(agentd restarted), the consumer reads `runs` and `tasks` again and asks `events` from 0. A cursor past the newest moment is
another epoch's, read as 0. `gap: true` says that moments after the cursor were
dropped before they were asked for: read `runs` and `tasks` again.

## Operations

### health

`GET /health` → `{"status": "ok", "epoch": TIME}`.

```sh
curl -s --unix-socket SOCK http://run-state/health
# {"status":"ok","epoch":"2026-12-10T12:00:00.000Z"}
```

### runs

`GET /runs` → `{"epoch", "runs": [RUN…]}`, every run in flight, oldest first. A run has `run_id`, `source` (the event
source's id) and `thread` (opaque: the source's own form), `repo`, `project` (a project's run), `harness` (the id of the
harness it runs on), `phase` (`triaging`, `planning`, `building`, `delivering`, `correcting`, `waiting`), `started_at`,
`last_activity_at` (its agents' last message, tool call or tool result; absent before the first) and `stalled`
(`{at, nudged_at?}`, while the stalled-run check acts on its turn).

```sh
curl -s --unix-socket SOCK http://run-state/runs
# {"epoch":"…","runs":[{"run_id":"r-20261210-120100-a1b2","source":"tracker","thread":"acme/web#42","repo":"acme/web",
#  "phase":"building","started_at":"2026-12-10T12:01:00.000Z","last_activity_at":"2026-12-10T12:09:30.000Z"}]}
```

### tasks

`GET /tasks` → `{"epoch", "tasks": [TASK…]}`, every task that is not `idle` or `done`, the oldest state first. A task
is a thread's work across its runs. It has `source`, `thread`, `repo`, `project` (a project's task), `state`, `since`
(when it entered its state) and:

- `state`: `queued` (waiting for a slot, before or after its run started), `working`, `waiting` (on its `on`:
  `answers`, the answers to its questions; `budget`, a person raising its budget; `confirm`, a person confirming a
  change to a decision; `approval`, a person approving its plan; or `push`, a person approving the push of a change
  that touches security-sensitive files), `paused`, `review` (its change is open), `blocked` or `cancelled` (a
  person stopped it).
- `phase`: a `working` task's run's (`triaging`, `planning`, `building`, `delivering`, `correcting`).
- `run_id`: the run that holds it, when one does.
- `plan`: a planned task's plan, numbers only (never a title or a text). `stage` is where the plan is: `planning`
  (being written), `approval` (waiting for a person's approval), `phases` (its phases running) or `done` (all of them
  done). `phase` is the phase in progress (1 up), `phases` the number of phases, `done` the steps ticked and `total`
  all the plan's steps. `gates` is `phase` when the plan waits for approval after each phase.

```sh
curl -s --unix-socket SOCK http://run-state/tasks
# {"epoch":"…","tasks":[{"source":"tracker","thread":"acme/web#42","repo":"acme/web","state":"working",
#  "phase":"building","run_id":"r-20261210-120100-a1b2","since":"2026-12-10T12:01:00.000Z"}]}
```

### events

`GET /events?after=SEQ` (no `after`: 0; a whole number, else `400`) → `{"epoch", "events": [MOMENT…], "next", "gap"}`.
A moment has `seq` (1 up from the epoch), `at`, `kind`, `source`, `thread` and `repo`, the run's `run_id` (a `task`
moment's only when a run holds the task), and:

| `kind` | When | Its own field |
|---|---|---|
| `started` | a run started (a triage, or a correction on its change) | `phase` |
| `phase` | the run entered a phase (its plan, its build, its correction, its delivery, waiting for a slot) | `phase` |
| `stalled` | the stalled-run check acted on its turn | `action`: `interrupted`, `nudged`, `blocked` |
| `task` | a task entered a state | `state` (the state entered) and `from` (the state it left) |
| `ended` | the run ended | `outcome` (its verdict: `delivered`, `corrected`, `answered`, `needs-info`, `question`, …; or `blocked`, `cancelled` (a person stopped it), `paused` or `released`) and, when blocked, `class` (`stalled`, `timeout`, `tests`, `budget-run`, …) |

```sh
curl -s --unix-socket SOCK 'http://run-state/events?after=4'
# {"epoch":"…","events":[{"seq":5,"at":"…","kind":"stalled","run_id":"…","source":"tracker","thread":"acme/api#7",
#  "repo":"acme/api","action":"nudged"}],"next":5,"gap":false}
```

Any other route is `404`; a request target that is no path is `400`. No request stops the provider.

## Risk

Consuming `run-state@1` is `low`: it **reads the box's runs: their repositories, threads, phases and times** (the
consent's line names it). It never starts, steers or stops a run.

## The fake

`node fake.ts SOCKET` serves every operation on the Unix socket `SOCKET` from memory: two runs in flight (one building,
one whose triage stalled and was nudged), their tasks, a blocked one and a plan waiting for approval, and seven moments
(its `FIXTURE`). It prints `listening SOCKET` once it serves and stops on `SIGTERM`. Imported, `fakeRunState(seed)` is
the same state in-process: `setRun`, `endRun`, `setTask`, `endTask` and `add` (a moment) change it as a test goes;
`serve(socket, seed)` serves it.

## The check

`node check.ts SOCKET` asks each operation once on a provider's socket and checks the answer's fields this page shows
(`health`'s `status` and `epoch`; `runs`' `epoch` and each run's ids, `phase` and `started_at`; `tasks`' `epoch` and
each task's ids, `state`, `since` and its `plan`'s `stage` and counts, when it has one; `events`' `epoch`, `next`, `gap`
and each moment's `seq`, `at`, `kind` and ids (a `task` moment's `state` and `from`), asked with `after=0`):
`ok run-state@1: 4 operations`, or the first mismatch and exit 1. It changes nothing. An operation of `contract.json` it
has no question for fails it too.
