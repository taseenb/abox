# agentd

agentd is the daemon that runs the work: it reads what people write, runs the agents, and delivers what they changed as
a draft pull request. This page says how it works inside. The box around it is in [architecture](architecture.md), why
each boundary exists in [security](security.md), and how to use it on the
[site](https://abox.my/docs/how-to/run-an-agent/).

| Part | Code | What it covers |
|---|---|---|
| [A run](#what-a-run-does) | `run/`, `daemon/` | the steps of one run |
| [The process](#the-process) | `agentd.ts`, `daemon/` | structure, delivery, slots, harnesses, reload, watchdog, stall, workspace helper |
| [Signals and the repo host](#signals-and-the-repo-host) | `daemon/discover.ts`, `contracts*.ts` | trigger sources, routing, push and polling, providers |
| [Tasks](#the-thread-state) | `daemon/threads.ts`, `task.ts` | thread state, state machine, control API |
| [Long tasks](#long-tasks-rotation-pause-and-the-budget-wait) | `daemon/rotate.ts` | handoff, pause, budget wait |
| [Conversations](#conversations-engaged-threads-questions-and-the-explorer) | `daemon/interpret.ts`, `explore.ts` | plain messages, questions, the explorer |
| [Plan mode](#plan-mode-planning-approval-and-phases) | `daemon/plan*.ts`, `phases.ts` | planning, approval, phases |
| [Comments, units, identity](#the-comments-on-a-thread) | `daemon/post.ts` | what abox writes back |
| [The repo host](#git-through-the-repo-host) | `git.ts`, `backoff.ts` | git, cursors, errors, cost of a pass, the github extension |
| [Trails](#trails) | `observe/` | the record of a run |

Paths below are under `runner/src/`.

## What a run does

1. **Discovery** ([polling](#polling)) reconciles merged and closed changes and closed threads, then handles new
   mentions, oldest first. A request that cannot start waits in a first-come queue.
2. **A command** does what the task's state says, not only what the message says
   ([state machine](#the-tasks-state-machine)). A claim fetches into agentd's own repository, has the workspace helper
   reset the run's tree to `origin/<base>`, and opens a `triage` session with the message as a maintainer's instruction.
3. **Triage** answers actionable or not, with a plan, questions or a reason. Questions become a round on the thread. A
   request that only asks a question goes to [the explorer](#conversations-engaged-threads-questions-and-the-explorer) and starts no build.
4. **The build** is a `lead` session with `builder` and `reviewer` subagents. They leave changes in the tree and never
   push. The reviewer answers one JSON verdict (`approve` or `changes_requested`, findings with a stable `id`, `blocking`
   or `minor`). agentd reads it only to show review rounds, never as a reason to trust the change.
5. **Verification.** The change is every file in the tree that git does not ignore. At each prepare the helper writes a
   fixed list of caches (`node_modules/`, `.venv/`, `__pycache__/` and the like) into the clone's `.git/info/exclude`.
   agentd then checks for an empty diff, runs `setup` then `test` in a scrubbed environment, scans added lines for
   secrets and blocked paths, commits, pushes the feature branch and opens a draft pull request. A change to a CI or
   ownership file waits for a person before the push ([the approval of a push](#the-approval-of-a-push)).
6. **During a run**, messages are steers. A comment on an open change starts a correction: additive commits, no force
   push.
7. **A failure** posts one line and marks the task blocked. The reason's class says who acts, and the ledger's `blocked`
   line holds the recovery steps.

The roles are `triage`, `lead`, `builder`, `reviewer` and `explorer`, and each uses a model of the run's harness. With no
usable model, agentd stays up, starts no model work and answers a request with the command that fixes it.

## The process

`agentd.ts` is the composition root: it reads the configuration, lists the providers' sockets, reads the credentials and
builds every collaborator. `agentd-env.ts` reads the environment, `makeTuning` holds every default, `contracts.ts` holds
the seams (`HarnessClient`, `TriggerSource`, `RepoHost`, `HostError`, the ledger's events), and `contracts-http.ts` is
their HTTP client.

- `run/` is a run's own files: prompts, verdict and comments; `policy.ts` (the security-sensitive paths that need a
  person's approval before the push, and the high-risk paths a change is flagged for); `held.ts` (a change that waits for
  that approval, kept at `refs/abox/held/BRANCH`); the build, `verify.ts` (setup and tests through the workspace
  helper), the scan, the push and the draft; the delivered diff and reviews.
- `daemon/` is the daemon, as functions of `(d: Deps, …)`: the loop (recovery, then one tick at a time), admission and
  scheduling, the run phases, the control API, mentions, discovery, the signals' model, the cursor, `RunStore`, thread
  state and `status.json`.

The harnesses are outside the runner. `extensions/opencode/` and `extensions/claude-code/` serve `agent-harness@1` on a
socket. OpenCode runs `opencode serve` on the loopback (and a second one for `abox ask`). Claude runs one `query()` of
the Claude Agent SDK per turn, imported from `/opt/abox/claude-code/sdk/`. agentd calls only the socket.

`runner/test/architecture.test.ts` enforces: only `agentd.ts` and `daemon/` import `daemon/`; nothing in `runner/src`
imports `extensions/`, and the `github` extension imports nothing from `runner/src`; nothing in `run/` imports `daemon/`,
`observe/`, `web/` or `agentd.ts`; nothing in `daemon/` builds a collaborator, has a runtime import cycle or holds
module-level mutable state; each field of `state.json` has one owner module, and only `RunStore` reads or writes the runs
in flight. A file in `daemon/` stays under 600 lines, other runner files under 800.

The e2e tests drive agentd against a fake harness and a fake GitHub API and compare each scenario's visible effects with
a golden (`runner/test/golden/e2e/`, [DEVELOPMENT.md](../DEVELOPMENT.md#test)).

### One delivery path

A build and a correction end alike. `finishDelivery` (`daemon/deliver.ts`) waits while the source or host is in
back-off, verifies and delivers (`run/verify-unit.ts` over `run/verify.ts`), saves the result, then completes the run:
the reply, the thread's state, the ledger and the end of the run. Each step is safe to repeat, so a restart in the middle
finishes and says nothing twice. A reply carries a hidden `once` mark (`<!-- abox-delivery:RUN_ID -->`, or
`abox-answer` for the explorer) that the source skips if the thread holds it.

A build opens a new draft change, and an open change for the branch ends the delivery at once. A correction delivers to
the change the run has, else it blocks. A project's correction opens a draft in a member that has none. A plan and a
phase set their own target. A retryable failure (an unreachable host, a draft that could not be opened after the push)
leaves the run active for the next tick. `timeout_at` is set at the first attempt (`timeout_min` of the repository or
project). Past it, a retry blocks the run and names the pushed branch.

### The approval of a push

A change that touches a security-sensitive file (`run/policy.ts`) is not pushed until a person approves it, because a host
may run a changed CI file as soon as its branch is there ([security](security.md)). `daemon/pushwait.ts` holds the flow:

1. The change passes its tests and its scan. agentd keeps each member's commit at `refs/abox/held/BRANCH` in its own
   repository, ends the run with its work kept, frees the slot and asks on the thread. The task is `waiting` on `push`.
2. A listed person's `/abox go` written after the question, or `abox tasks go` or the web with the id of that change,
   starts a run with no session and no tests. It scans the commit again and pushes exactly it.
3. A message with other words changes the work: the task resumes from the kept branch, and the new change is tested, scanned
   and held again. Words that only agree (`ok`, `lgtm`, `ship it`) approve nothing, and the reply names `/abox go`.
4. A push that fails after the approval puts the wait back, so the same change can be pushed once the cause is fixed.

`pause`, `resume` and `retry` are refused during this wait, and `stop` cancels the task.

### Several runs

`state.json` holds the runs in flight and waiting. A repository has up to `max_parallel_runs` (1 to 4) of them, the box
at most its slots (`/etc/abox/capacity.json`, sized from cores, memory and disk, or `limits.max_parallel_runs`). Each
slot `k` is a worktree `OWNER__REPO@k` of the agents' clone, and each run holds the lowest free one. A worktree is not a
security boundary: all runs use one account.

Admission checks, in order: no restart owed to a unit the runs use; the repository; a free slot; the day's budget,
reserved by the runs in flight; live memory and disk headroom. A request that fails waits with the reason. A repository
with a waiting run admits nothing new. agentd holds `agentd.lock`, so a second agentd (`abox run`) refuses to start;
`abox run --dry-run` takes no lock.

While another run is past its triage in the same repository (or in a project that shares one), `schedule.ts` decides with
no model whether to build now: only when the verdict's `areas` overlap neither the other runs' areas nor the paths their
slots changed, and neither side may touch a hot file. Unknown waits. A waiting run releases its slot, keeps its verdict,
posts nothing and is logged (`build_waiting`); `resume.ts` decides again when runs end and on discovery ticks. A run's
end releases its slot after marking it `ending`, and agentd's start finishes such ends.

A turn ends when the lead's session is idle and every session under it is too. A lead that idled before its subagents
finished is prompted once to review their work and summarise. The last message is the pull request's description, or a
correction's answer. What follows a turn runs as the run's step, off the tick, so one repository's tests never stall
another. With `limits.max_builders_per_run` above 1, a lead may start several `builder` subagents at once, each owning its
own files in the one tree, with one `reviewer` for the whole diff. Separate runs never share a tree.

### The run's harness

A box may have several harnesses ([contracts](architecture.md#contracts)). agentd chooses before admission
(`daemon/runharness.ts`): the `harness=` on the command's line, else the repository's, else the project's (for a
project's unit), else the box's root `harness`. An admin's retry names none. A harness that is not installed or has no
usable model is refused on the thread with the fix. agentd checks the default's models itself and another harness's on
that server (`models`). The run records it, every role uses it, and a new default applies at restart. The people list
admits work on every harness alike.

There is one client per harness (`ABOX_HARNESSES`, `ID:ALIAS` pairs), each on its own socket
(`/run/abox-svc/agent-harness-1/ID.sock`), found again at each request. Recovery is per harness (`daemon/instances.ts`):
`state.json` keeps each one's instance (`server_instances`). At start and each tick agentd asks every harness that holds
a run's session for its health. A new instance means it restarted under its runs, so agentd wakes each run whose turn is
not complete, once, and no others.

### Its reload

`SIGHUP` sets a flag. At the next tick, paused or not, agentd reads its configuration, `capacity.json`, the provider env
and the providers' sockets again, each once, and digests and parses those bytes (`reloadinputs.ts`,
`daemon/reload.ts`). Limits apply from that tick and slots at the next admission. An added repository is discovered at the
next discovery tick and its mentions count from then, with nothing replayed; a removed one with runs stays, disabled, until
they end. The default harness checks its models again (waiting for first use if idle; while it cannot answer, new runs
wait). Names in the provider env join those scrubbed from agentd's environment until a restart. A file that does not
parse keeps every value in force (`reload refused`). `status.json` answers `reload: {at, digest, error?}`
([how abox reads it](architecture.md#agentds-reload)).

### Bounds and the watchdog

Nothing agentd awaits may hang for good. A call of the OpenCode extension to its
server is bounded at 60 s, a harness request at 120 s (`ask`: 150 s), the
providers' [below](#agentd-and-its-providers), a workspace operation at 30 minutes. A watchdog (`daemon/watchdog.ts`) is the last
net: with no progress mark (each tick, polled run, repository read, the start's recovery) for 15 minutes
(`Tuning.stallMs`), it logs `agentd made no progress for 900 s` with the `phase`, exits 70, and systemd restarts it
5 s later. Its timer is not `unref`'d, or a hang with no handle would end with 0. It is not armed with `--once`, and it
cannot catch a loop that never yields.

### The stalled run

At each tick of a turn (`daemon/stall.ts`), a turn silent past `limits.stall_min` is interrupted with a flag (kept across
restarts). The interrupted outcome starts a new turn through the wake path with a fixed text. A second window, a refused
nudge or an interrupt that never ends blocks the run; with `limits.stall_nudge: false` the first window blocks. `0`
disables the check. `limits.max_run_min` blocks a run past its start plus the limit, also before a waiting run resumes.
This is not the watchdog above.

### The workspace helper

`workspaced.ts` runs as the agents' account and takes one newline-delimited JSON request per connection
(`workspace-proto.ts`), with a repository slug (no `@`) and a slot 0 to 3. Anything else is refused.

| Operation | What it does |
|---|---|
| `prepare` | resets the slot's worktree to the target on the run's branch and runs the extensions' prepare commands. The clone holds `.git` only; anything else in it is removed. Mode `seed` makes the clone only; mode `explore` makes `OWNER__REPO@explore`, detached, with no repository environment |
| `export` | writes the change as a one-commit bundle under `refs/abox/export/<tree>`, every file git does not ignore. `only` (1 to 8 paths) stages only those; `drop` removes paths first ([plan mode](#plan-mode-planning-approval-and-phases)) |
| `validate` | runs setup and test commands in the tree, with the repository's environment and `ABOX_SLOT` |
| `release` | removes the worktree; `keep` commits its work first ([the control API](#the-control-api)) |
| `changes` | the changed paths ("too many" past 1,000) |
| `files` | names and line numbers for a run's drawing ([the rule](security-web.md#run-trails-and-the-web-ui)); asked on a tick when a building run did something, without waiting |
| `slots` | the slots in use |

A project's task passes a `project {name, dir}` target: the tree is `project.NAME@k/DIR`, a worktree of the member's
clone, and `ABOX_SLOT` is `4 + k`, so ports stay apart. Five more operations work on a project's slot folders
(`project-reset`, `-release`, `-slots`, `-folders`).

## Signals and the repo host

agentd's core does not know GitHub. It takes **signals** from a trigger source and works through a **repo host**, two
first-party contracts: [`trigger@1`](../contracts/trigger@1/README.md) (`multi`: each source read in its own pass, in
id order) and [`repo-host@1`](../contracts/repo-host@1/README.md) (`single`). The `github` extension
([below](#the-github-extension)) serves both over Unix sockets. agentd holds no GitHub credential and imports none of its
code. Each operation has one method and one table row in `contracts.ts`, held equal to each `contract.json` by
`runner/test/contracts.test.ts`.

A **signal** is one message ([fields](../contracts/trigger@1/README.md#a-signal)): a `command` (the text after the
prefix), a plain `message` on a followed thread, or a thread `opened` with no command. Its `thread` is opaque to the core
(GitHub's is `OWNER/REPO#N`), `thread_short` is safe in a branch name, `person.id` is the source's stable handle and
`ref` the message's id. Delivery is at least once, so the core drops an id it has seen.

### A pass

At each discovery tick (`daemon/discover.ts`), each repository's channel is made ready in each source (`prepare`), then
each source is read with its own page, cursor, acknowledgement and back-off:

1. `items` answers a page for the core's repositories (round-robin, without the refused ones), given the admin's mention
   prefix, the cursor (`after`) and `follow`, the engaged threads.
2. The core drops ids it already settled. A plain message from a listed person goes to its thread's inbox. An `opened`
   thread on an enabled repository gets one reply that says how to start, when a listed person opened it, it is open,
   `new_thread_hint` is not `false` and no command for it is in the page. A `command` gets its target, then is refused or
   routed. Ids are kept as `SOURCE:ID` and refusals' throttle as `SOURCE:THREAD`, so sources never meet.
3. `items({after, retry, limit: 0, repos})` acknowledges the page and answers the advanced cursor. `retry` names unsettled
   items (a failed reply, a rate limit), which the source gives again. A pass cut by a rate limit acknowledges nothing.

**The source extracts, the core reads and admits.** The source takes its channel's syntax off (GitHub: the `/abox` line
outside code fences and quotes) and skips bots and itself; it knows no verb and no trust. The grammar (`grammar.ts`) reads
the verb (`plan`, `stop`, `retry`, `pause`, `resume`, `go`, `status`, `help`), options and text. `stop`, `pause`, `go`,
`status` and `help` take no text and are verbs only as the whole text (`go` may have options). The options `model=`,
`variant=`, `harness=` and `budget=` stand on the first line, `gates=` for `go`; `budget=` on a `retry` is refused. A text
with no verb is a message.

`admit` (`daemon/admit.ts`) decides for every source alike: only a person on the list that applies (`SOURCE:ID`, compared
without case) starts, steers, stops or asks status. A project's own list replaces the box's, even empty; an empty list
admits nobody. The source's word on its author (`author_association`) is not read. An entry fixed to an account also
refuses another account that took the login. A refused person gets one reply on each thread; a pass posts at most 5
refusals of every kind, newest first. A refusal on a closed thread (the source says `closed`, or `open` says so) is settled
with no reply and spends none of the 5. The last 20 refusals (time, id, name, thread, repository, never the text) go to `status.json`. An
admitted command is resolved (`daemon/control.ts`) within the queue of 20, the day's cost cap and the model check. Model
words in the core's comments are made inert (`publictext.ts`): no @-pings and no links or references to other
repositories.

A listed person may name a repository the box does not have or has disabled. It gets one reply that names the fix,
throttled once an hour per thread. These replies serve sources bound to channels: the `github` source reads only the
enabled repositories, so what is written on a disabled one is never read, even after it is enabled.

### Targets and bindings

A signal names its target as `repo`, `project` (its home is the first repository) or `channel`, which the config's
`bindings` link to a repository or a project (`{"source": "chat", "channel": "C1", "repo": "acme/web"}`, once per source).
A signal with no target gets one reply per thread that says it is not linked. The people list is the target repository's,
else the box's.

### Push

A source whose `health` says `push: true` is read by a pump (`daemon/pump.ts`): one `items` stays open with a `wait` of up
to 25 s. The loop passes each page between ticks, so a pushed signal never runs beside a request, a poll or a start. The
pump waits while agentd is paused, waits for its host or holds a back-off.

### Polling

The loop ticks every 15 s. Every 60 s a discovery pass asks each polled source for every repository
(`ABOX_AGENTD_TICK_MS`, `ABOX_AGENTD_DISCOVERY_EVERY_TICKS`). A repository with an active thread (run, queued request or
explorer question, or any engaged state) is asked sooner (`daemon/polling.ts`): every 15 s for 5 minutes after the last
abox message that a person may answer or the last message from a listed person, then every 30 s until 15 minutes, then at
the idle rate. A refusal does not restart the clock. While a run's step runs on a one-slot box, agentd checks every 15 s,
so a `stop` comes sooner. An `items` answer's `next_ms` holds that source back.

GitHub's governor sets `next_ms` (`extensions/github/src/http/governor.ts`), one window per credential: when the requests
expected before the reset pass half of `x-ratelimit-remaining`, it doubles the interval (15 s at least, the reset at
most). Webhooks are not used, so the box needs no inbound port.

### agentd and its providers

agentd lists the providers' sockets at start and at each reload: `/run/abox-svc/trigger-1/*.sock` (the stem is the
provider's id) and the one `repo-host-1` socket.

- **Bounds.** A request is bounded at 120 s (`items`: its `wait` plus 300 s). An answer over 64 MiB or a silent socket is
  `transient`. An error's text is cut to 4000 characters and is the provider's own, never an answer's body.
- **Each answer is checked** against `ANSWER_SHAPES`: a misfit is a `transient` error naming the field. Extra fields are
  the provider's own. A bad item of a page is settled and the page kept.
- **A source that fails is cut alone.** An item's `source` is its provider's id, never the item's word.
- **With no repo host**, `status.json` shows `waiting: "repo-host@1"` and the tick only writes the heartbeat; `skip` acts
  at once. With a host and no source, the rest runs.
- **Commits' author** is the host's last `health` answer. `health` is answered from the provider's cached state
  ([trigger@1](../contracts/trigger@1/README.md#health), [repo-host@1](../contracts/repo-host@1/README.md#health)), and a
  failed read keeps the last. A bad word (`daemon/health.ts`: 1 to 32 printable characters, no Markdown metacharacter)
  drops all the provider's `words` and the core says `thread` and `change`. The host may add protected CI and ownership
  globs (at most 32) to `run/policy.ts`.

### The thread state

The core owns each thread's state, `threads` in `state.json` (`daemon/threads.ts`, keyed `SOURCE:THREAD`). The record
holds:

- `state`: `idle`, `queued`, `working`, `waiting`, `paused`, `review`, `blocked`, `cancelled` or `done`. `waiting` waits
  `on` the `answers` to questions, a `budget`, a `confirm` (yes or no to a changed decision), an `approval` of a plan, or a
  `push` approval. `paused` is a person's pause or the session limit.
- the run in flight, the change (the host's id), the last branch, the repository, the triage rounds, the cost of ended
  runs and the last 20 run ids;
- queued `steers` (20 at most: past that the oldest is dropped and logged) and the count an ended task did not use;
- `stopped_by` and `kept` work of a cancelled task;
- the conversation's `inbox`, question `round`, decision count, pending `confirm`, `explore` question, `chatter`, hourly
  reply times and `closed`;
- for a planned task, `plan` (`state-plan.ts`); for a long task, `sessions`, `handoff`, `paused` (who, when, why) and
  `budget` (`limit_usd`, `spent_usd`, `hit`).

A merged change is remembered in `completed`, so it is announced once and never runs again; a command written before abox
saw the merge is refused, a later one is new. The entry is forgotten after 90 days. A thread is dropped when it closes,
when its change ends or when its questions are released. A `done` record stays while the thread is open.

**What a message means** is decided by the state and by what the message is (`daemon/control.ts` with
[the table](#the-tasks-state-machine)). A verb comes first. A prefixed request on `review` is a correction; on `waiting` an
answer, a yes or no, or a plan change; on `blocked` a retry; with a run or queued, a steer; on `idle`, `done` or
`cancelled` a claim. On an engaged thread, code reads an exact answer and a plain yes or no, and the
[interpreter](#conversations-engaged-threads-questions-and-the-explorer) reads the rest. A message on a change that
another source's run opened is resolved as the originating thread (`originOf`; GitHub names it for its own repository's
pull requests, never a fork's), and replies go to that source.

**Each change of state is sent to the source once** (`status`, with the state left and an `undo` for a start taken back).
GitHub turns them into the `agent:*` labels, the projection of `working`/`queued`, `waiting`, `paused`, `review` and
`blocked` (`idle`, `cancelled` and `done` show none; [the marks](../contracts/trigger@1/README.md#health)), in the order
of `statusCalls` (`extensions/github/src/events/labels.ts`). Each call is tried whatever the last did.

**Hand gestures.** GitHub sends no event for a label changed by hand, so it takes effect at the next message read. A
removed label makes the thread `idle`: a command claims it and a plain message is dropped. `context` reports the state the
channel shows, and the core takes a different one as the admin's, never while a run is in flight or for a `closed`
record. An added `agent:waiting` can leave a task waiting on nothing, and a request there starts a triage.

**Recovery** (`daemon/recovery.ts`). At start, a thread `working` with no run, or labelled so in its channel, becomes
`blocked` and its mark is replaced; a mention retries. A run cut before its first prompt puts the task and plan back where
the start left them.

### The task's state machine

`task.ts` holds the machine as data, with no I/O: per state, the events it takes and where each leads, the words for the
state, the verbs a person can use and what a plain message means. The views read it. `setState` asks it; a change the
table lacks is logged and still made, so a bug never stops a run.

| State | A plain `/abox` is | Takes |
|---|---|---|
| `idle`, `done` | a claim | claim, plan, queue |
| `queued` | a steer | start, resume, queue, pause, hold, stop, release |
| `working` | a steer | phase, wait, deliver, done, block, stop, recover, queue, release, pause |
| `waiting` (`answers`) | an answer | answer, go, resume, stop, queue, pause, hold, merged, closed |
| `waiting` (`approval`) | a revision | revision, go, stop, queue, pause, hold, merged, closed |
| `waiting` (`push`) | a change to the work | go, resume, stop, queue, hold, merged, closed |
| `waiting` (`confirm`) | a yes or a no | confirm, resume, stop, queue, merged, closed |
| `waiting` (`budget`) | none | resume, stop, queue, hold, merged, closed |
| `review` | a correction | correct, merged, closed, stop, release, queue, hold |
| `blocked` | a retry | retry, stop, queue, hold |
| `cancelled` | a claim | claim, plan, queue, retry |
| `paused` | none | resume, stop, queue, hold, merged, closed |

Every state but `done` also takes `done` when the thread closes. `hold` takes a queued, waiting, paused, review or
blocked task to `waiting` on a confirmation (or a paused task with a plan awaiting approval back to it), and `confirm`
takes it back. `working` has the run's phase (`triaging`, `planning`, `building`, `delivering`, `correcting`). A task
waiting for a slot shows as `queued`. `plan` starts plan mode from `idle`, `done` or `cancelled`; `revision` takes a plan
awaiting approval back to `working`. A retry from `blocked` or `cancelled` can lead to `waiting` again (approval or budget,
`daemon/plan-retry.ts`); it needs the plan's draft still open. A retry that queues stays a retry, so it keeps the work. A
plain `/abox` on a paused or budget-waiting task says how to go on and starts nothing.

### The control API

`control` (`daemon/control.ts`) is the one path that acts on a task: `start`, `plan`, `steer`, `answer`, `go`, `stop`,
`retry`, `status`, `pause`, `resume`. Sources, the CLI and the web call it. A request names the task, who asked and the
text, and gets `accepted`, `queued` or `refused` with a `why` that names the verb that applies, plus the task's view (and
`applied: now | after-step` for a steer). Each answered call but `help` writes one `control` ledger line. A source shows
accepted and queued as 👀 (some verbs also reply) and a refusal as a comment.

**The control socket** `/run/abox-control/socket` (`abox-control.socket`, `root:root` `0600`, in a `0700` folder) is handed
to agentd, which serves HTTP on it (`daemon/controlsock.ts`):

- `POST /control` `{verb, task, via, text?, options?}` for `stop`, `retry`, `steer`, `status`, `pause`, `resume`, `go`, and
  `{"verb": "skip", "via": "cli"|"web"}`. `start`, `plan` and `answer` come only from sources. A resume's `budget` adds 1 to
  100 dollars; a `go` takes `budget` (1 to 500) and `gates: "phase"`, approves a plan or gate or takes the recommended
  answers (then with no options), and is refused when nothing waits. To approve a push it also takes `change`, the id the
  task's view shows. Over 16 KiB or an unknown key is refused.
- `GET /tasks`, `/tasks/KEY` (state, phase, cost, waiting messages, kept work, runs, session, budget, pause, allowed verbs,
  plan, round, explorer, chatter), `/tasks/KEY/handoffs[/N]` and `/tasks/KEY/decisions` (masked; 404 with no log).

The server checks and hands to the loop (`ControlInbox`), which acts between ticks and beside a run's step, so no thread or
slot is claimed twice. Beside a step it takes only `stop` and `status`; on standby `stop`, `status` and `skip`. After 10
seconds the answer is `queued` and the request still runs, but it is in memory only, so a restart of agentd loses it. The Go operations `task.*` and `sources.skip`
call the socket for the CLI and the web. They are root's alone. With agentd stopped they say to run `sudo abox doctor`.

`skip` drops every source's cursor and keeps the skip's time, so each source starts from now ([the cursor](#the-cores-cursor)).

**A stop cancels the task and keeps its work** (`daemon/cancel.ts`). A working task is interrupted and nothing is pushed
(once pushed, a stop is refused). The helper's `release` with `keep: true` commits tracked and untracked files (not
ignored) to the run's branch as "abox: work kept when the run was stopped", removes the folder and keeps the branch;
`kept` records repository, branch and base. Only the run's own branch is kept. A retry prepares from it, on its old base,
and the first prompt says so. A later claim forgets kept work; a phase's delivery forgets it too. The push is a
fast-forward, so if the change's branch moved past the kept base, the task blocks (`KeptWorkError`). Kept work restored
from a backup is marked `restored`, and if the clone lacks it, that member starts without it. A stop on a waiting, paused,
review or blocked task cancels it too, and its open change stays open.

**Steers** (`daemon/steerqueue.ts`). The harness says when a steer reaches the model: `now` (OpenCode, next step) or `turn`
(Claude). On `planning`, `building` or `correcting` it is sent at once. On a queued task or in triage or delivery it waits
in `steers` (20 at most), acknowledged at once, and the next session's first prompt carries them. A delivery that ends in
review with steers starts a correction, unless the oldest came from the CLI or web. A CLI or web steer needs a run or a
queued task. A task that ends drops them and says how many.

### Long tasks: rotation, pause and the budget wait

A planning run, build or correction can outlast a harness session. Its lead moves to a fresh session when its context
passes the handoff point, a person pauses it, or the budget or session limit asks. Triage, delivery and subagents keep
one session each.

**The handoff point** (`daemon/handoffpoint.ts`) is set for each lead session: the project's `handoff_tokens`, else the
repository's, else 300,000, capped at 70% of the model's window (60% when the harness's reminder is `turn`; an unknown
window reads as 200,000, which covers Claude's models, so they hand off at 140,000 at most). The `handoff` op can also
`ask` the lead to hand off now, or say this is the `last` session ([the contract](../contracts/agent-harness@1/types.ts)
lists the `ask` reasons).

**The reminder.** When the lead's context passes the point, and at least 20,000 tokens past the session's first read, or
the core asked, the harness adds abox's reminder to the next tool result (again every 30,000 tokens). Claude does this in
a PostToolUse callback, OpenCode in abox's plugin; a `turn` harness gets a steer at the end of the turn.

**The `handoff` tool.** abox's MCP server (`mcp/abox-mcp.ts`, stdio, started by the harness in the agents' account) has
`ask_people` and `handoff`. The harness refuses a subagent's call and a call below the point that nobody asked for, keeps
an accepted one on the session, and refuses the lead's other tools afterwards. The server opens no socket or file
([security](security-extensions.md#the-abox-mcp-server)).

**Rotation** (`daemon/rotate.ts`). At the lead's idle with an accepted handoff:

1. Waits up to 5 minutes for subagents, then interrupts them and names them in the next prompt.
2. Checks the handoff as untrusted text, masks and stores it at first read.
3. Runs the checks gate (`checksgate.ts`): the repository's `setup` and `test` (each member's), 10 minutes or
   `timeout_min` if less. A failure does not stop the rotation: the next prompt names the command, exit code and last 40
   lines. A planning run has none.
4. Adds the session's cost to the task's and opens a fresh lead session.

The next prompt (`run/handoff-prompt.ts`) holds the header (`[abox · task KEY · session N of 50]`), the checks' result,
stopped subagents, a resume's direction or the answers, queued messages, decisions and the handoff, framed as the previous
session's own notes. Each session has its own `timeout_min` and stall window. A lead that ends a turn with no handoff
ends the phase. A restart mid-rotation reads the same handoff and goes on.

**The session limit** is `limits.max_sessions` (50). The last one is told so, and after its handoff the task pauses with
reason `limit` and a comment that says `/abox resume` gives 50 more.

**Pause** (`daemon/pause.ts`). On a working run the core asks for a handoff; after 10 minutes, or an ending with none, it
stores one of reason `none`. The run ends as a stop does (work kept, slot freed, nothing pushed) and the task is `paused`.
A pause in triage or delivery waits for the step; if it ends in a wait, the task keeps that wait and is told it did not
pause. Refused once the code is pushed. On a queued task it drops the start. A task waiting for answers or for a plan's
approval pauses with no handoff; one waiting on its budget, a confirmation or a push keeps that wait, and the pause is
refused.

**Resume** starts a run from the kept branch with no triage (a correction when abox's change is open), with the direction
above the handoff; a busy slot queues it. A task paused while its plan waited for approval returns to that wait when the
resume has no words (no slot or budget needed; `budget=+N` raises only an approved plan's), and with words opens a
revision.

**The budget wait** (`daemon/budgetwait.ts`). A task has `budget: {limit_usd, spent_usd}`. A start, retry, correction or
triage answers set `limit_usd` to `limits.max_cost_per_run_usd` and `spent_usd` to 0. An approved plan has one budget for
all phases and gate changes; each run adds its cost when it ends, and a retry of a phase or gate change keeps both
numbers. When a run reaches the budget or the day's cap, the lead is asked to hand off (at most a quarter of the budget,
and at least $0.50, more may be spent) and the task waits on `budget`; a hit in triage or delivery blocks it. When nothing
is left, a next phase, a plan change, answers or a yes are kept (in `steers` or the decision log) and wait too.
`resume budget=+N` (1 to 100) raises it; a raise that leaves the limit at or below the spend of an approved plan is
refused with the least N that works. A task at its own budget resumes only with `budget=+N`; a resume is refused while the
day's spend is over the cap. `limit_usd` 0 is no limit. A restart counts a run's cost once, and a raise once. Retries and
resumes that would wait are refused when the plan's draft is closed. So a task is bounded by its budget, the day's cap,
`max_sessions`, `max_run_min` and, per turn, `timeout_min` and the watchdog.

**The handoff store.** Fields are masked like a trail into `handoffs/<task>/<N>.json` (`0600`, the service account's):
number, time, run, reason (`point`, `pause`, `budget`, `limit`, `answers`, `confirm`, `push`, `none`) and fields. The last 20 are
kept, and go with the record. A new task on the thread moves the earlier files to `earlier-<time>/` (3 kept). Never pushed,
never part of `run-state@1`.

### Conversations: engaged threads, questions and the explorer

A conversation is what people say beside the `/abox` commands: plain messages, answers and questions of their own. Code
decides what it can, and a small model only the rest. A message's text is data: no code path reads a verb from it
([security](security.md#untrusted-text-in-a-conversation)).

**Engaged threads and `follow`** (`daemon/engaged.ts`). A thread is engaged while `queued`, `working`, `waiting`,
`paused`, `review`, `blocked` or `done` and not closed; `/abox stop` quiets it until the next `/abox`. The core sends
`follow`: the engaged threads and their open changes, 200 names a request, most recent first (a GET query caps about 400
names). Past 200 it asks again with `follow_only`, which answers only plain messages and leaves the cursor. The source
sends each plain comment on a followed thread or change (GitHub: issue and change comments, inline and review bodies, never
the issue's body). Only a listed person's message is kept, masked, cut at 4,000 characters, in the thread's `inbox`; a
stranger's is dropped silently.

**Edits are not read again**, so an old command never acts twice. A listed person on an engaged thread is told once an
hour to post a new comment, but only if the text differs from a hash kept when it was read (GitHub repeats a comment at
each poll of its update time). An edited message abox never saw is read as new only if written after the point the source
was read to, less 10 minutes.

**The inbox and debounce.** A batch is 10 messages and 16 KiB, read after 60 s of quiet, at most 5 minutes after the first,
or when full. While the batch is with the interpreter the inbox grows to four batches, then one reply says so. A bare verb
goes at once. The batch goes to one reader:

- **A task waiting on answers**: the round's parser (`run/round.ts`), only when every message is by itself an exact form
  (`2: …`, `2) …`, `2 yes`, `2 b`, its continuation, a bare `yes`, or a lone option letter with one question open). Free
  text and numbered lists are never taken as an answer.
- **A task waiting on confirm**: `daemon/confirm.ts`, only when every message is a yes or no (`ok` and 👍 alone; `yes
  please`; `no thanks`).
- **Every other batch**, and a reply the parser cannot place: the interpreter.

**The interpreter** (`daemon/interpret.ts`, `intents.ts`) is the harness's `ask` with `purpose: "interpret"`
([the contract](../contracts/agent-harness@1/README.md)), on the task's harness and its small model. Its context is JSON:
state, phase, decisions, open questions and the batch, marked as people's words. The answer is one JSON object of at most
4 KiB, `messages: [{i, intent, suggest?}]`, intent one of `steer`, `answer`, `revise`, `correct`, `question`, `chatter`,
suggest a verb, plus the `answers` or `revise` entries. `interpret-read.ts` checks it, lenient where safe (an unknown
suggestion or log number is dropped, an empty answer or revise becomes a steer).

The call runs beside the loop, at most two at once, one a thread and one a harness, 60 s each; the batch stays in the
inbox until the result is taken, so a restart asks again. Its cost goes to the task, the day and a ledger line
(`stage: "interpret"`, no text). A check failure is retried once; a harness error or timeout is not. Then a working run
gets the batch as a steer, any other keeps it in `steers` (not a done task), and abox always says it could not read it
(naming the day cap when that stopped the call), so a listed person never meets silence, except on a closed thread. On a
round or confirmation it also says what is still open.

**What an intent does.** The batch is split first: questions go to the explorer, chatter is recorded, the rest act
together with the strongest intent (`revise`, `answer`, `correct`, `steer`), each carrying only its own text. An exact
round answer or yes is code's and never read as chatter.

- `steer`: to the run, or kept in `steers`; on `review` it starts a correction. On a task waiting on nothing (a label added
  by hand) it starts a triage, as do `correct`, `answer` and `/abox TEXT`. A kept steer on a paused or budget-waiting task
  gets one reply an hour that names the `resume`.
- `answer`: the open questions' answers; a steer if none.
- `revise`: holds for a confirmation; one naming no logged decision is a steer.
- `correct`: a correction on `review`, else a steer.
- `question`: the explorer, in any engaged state, while the run goes on.
- `chatter`: no reply. Who and when are recorded, never the text (20 at most). A batch that names abox gets one reply an
  hour.

On a `done` task a `steer`, `correct`, `answer` or `revise` starts a new task through triage. On a `blocked` task they
retry it with the text as guidance, unless a person closed its change unmerged: then they are kept, one reply an hour
names the closed change and `retry`, and `/abox retry` or `/abox TEXT` runs with them. A suggested `stop`, `pause` or `go`
is only asked back ("Did you mean `/abox stop`?") and never acts; a suggested `resume`, `retry` or `status` is asked back
once an hour while the message acts as its intent says, except that a suggested `retry` on a blocked task retries. On a
task waiting for approval, `steer`, `correct` and `answer` revise the plan.

**The decision log** (`daemon/decisions.ts`) is one masked file per task in `decisions/` (`0600`, 100 entries): number,
round, asker (triage or lead), topic, question, recommendation, options and the answer with how (`reply`, `yes`, `go`,
`revised`), who and when. Only the core writes it, and every new session's first prompt has it under "Decisions".

**The round** (`run/round.ts`, pure) is one comment: numbered questions with recommendations and options, then how to
reply, and a footer `questions · round N of M`. `N yes` takes the recommendation, `N b` an option, `N: text` free text,
a bare `yes` every open recommendation; only an exact reply is placed by code, others go through the interpreter. The round
always answers: what is still open, what it could not match, or that a message was kept. A task asks
`limits.max_question_rounds` rounds (5; 0 to 10, triage's and the lead's together). `go` takes the recommendations.

**`ask_people`.** The lead asks with the MCP tool. The harness keeps the questions and asks for a handoff (during a pause,
budget, confirm or last session it says to put them in the handoff instead). `rotate.ts` then stores the handoff, logs the
questions, posts the round and ends the run like a pause; the task waits on `answers`, resumes when the round closes and
the next prompt holds them. Triage's questions use the same round, and closing it re-runs triage.

**Contradictions** (`daemon/confirm.ts`). A `revise` of a logged decision posts "This changes decision 3 … Reply yes to
confirm, or no to keep …", and holds the task (a working run hands off with `ask: "confirm"`). `yes` writes the new answer
and carries the batch (resume with it as direction, a correction, or a plan revision; a failed host call retries with the
same `yes`). `no` keeps the log. Other messages go through the split and get the reminder.

**Closing and reopening** (`daemon/closed.ts`). A closed issue stops its explorer, drops its queued question and ends the
task `done`; nothing is posted. A prefixed message with no verb on a closed issue calls the source's `reopen`, else says to
reopen it. A batch of plain messages is first checked against the thread's and change's closure: on a closed thread nothing
is posted and acting messages are kept for the next session (not on a done task).

**The explorer** (`daemon/explore.ts`, `state-explore.ts`) answers a question (from triage, the interpreter or a command)
with no run: the question is kept on the thread (5 messages, 16 KiB, more gets a reply), and runs' store, cost meter and
slots never see it. Each tick starts the oldest per repository when no restart is owed, headroom and the day's limit
allow, whatever the slots. Its tree is `OWNER__REPO@explore`, detached: the task's kept branch, else its open change's
head, else the base. The session has the role `explorer` on the task's harness, with the question as people's words, the
issue, the task, the decisions and the last handoff (`config/prompts/explore.md`). A permission request ends the answer.
The final text is a new comment (cut at 6,000, inert), tried twice. Bounds: 10 minutes, $0.50 or the run limit if lower,
a 5-minute stall. A restart or a new harness instance wakes it or queues it once more, then fails. A stop drops it, and a
failure never blocks the task. Ledger: `explore_started`, `explore_finished`.

### Plan mode: planning, approval and phases

A plan-mode task plans first, waits for approval and builds phase by phase, all on one branch and draft pull request. The
record's `plan` holds the stage (`planning`, `approval`, `phases`, `done`), folder, draft link, current phase, each
phase's masked title and checkbox counts, gates, approval, `again`, why it is invalid, the estimate and `dropped`. Parsers
are `run/planfiles.ts`, prompts `run/plan-prompt.ts` and `phase-prompt.ts`; the daemon's side is `daemon/plan*.ts`,
`approve.ts`, `phases.ts`.

**Start.** `plan`, or a bare start with `plan_first` (the project's, else the repository's), starts it on an idle, done or
cancelled thread, with folder `<plan_folder>/<issue>-<slug>`. If the thread already has an open change, `plan` is refused
(a bare start corrects it instead). Triage runs first and is told not to ask questions; an actionable verdict or questions
start planning.

**The planning run** is a lead with no builders, from `config/prompts/plan.md`. It reads the repository, asks choices with
`ask_people` and writes the plan's files in that folder. No code checks what it asks: the plan is untrusted text. Rounds,
rotation, pause and budget work as in a build, with no checks gate, and a resume or closed round plans again. `plan.md` and
`phase.md` have no override.

**Delivery** (`plan-deliver.ts`). `export` takes `only: [folder]`; other changes stay in the tree. Paths are checked as
untrusted text (relative, no `.`, `..`, `.git` or leading `-` or `:`). The tests are skipped; the scan and push are the
build's. No output blocks the task. The draft's body states only what stays true, because no operation edits a body. Then
agentd reads the plan from the pushed commit in its own repository (`planread.ts`: `git ls-tree`, `cat-file`, regular
files of 64 KiB at most). It is invalid when a `phase-` file is not `phase-N-NAME.md` (N 1 to 12, no gap), a `README.md` or
phase is missing, or a phase has no checkbox or over 200. The task waits on `approval`, and one comment asks.

**Revisions** (`plan-revise.ts`). A message read as `steer`, `correct` or `answer`, or a `/abox TEXT` that is neither a
question nor a verb, opens a planning session on the draft with the words as direction; the commit is additive and the
task waits again. With the budget used up, or the draft closed, none starts.

**Approval** (`approve.ts`). `go` from a listed person, the CLI or web approves a plan or gate, refused when invalid, the
day's limit is reached or the draft is closed. The first sets the budget (`budget=N`, else the estimate, else the run
limit), the gates and starts phase 1 as a correction on the draft's branch. At a gate `budget=N` is a new total, so it must
be above what the task spent, and a `go` without it is refused once the budget is used up. When no run can start now, a
source's `go` is tried again at each pass, while one from the CLI or the web is refused and keeps nothing. No plan text, model answer or interpreter
suggestion approves.

**Phases** (`phases.ts`) are correction-style runs: a fresh lead with builders, from `config/prompts/phase.md`. After each
push agentd reads the plan at that commit again:

- all boxes ticked: the next phase, or with `gates: "phase"` the task waits;
- open boxes the first time: the phase runs once more;
- open boxes again: the task waits, and `go` moves on;
- the last phase: `done` and the task goes to `review`, with one delivery. With `keep_plan: false` the folder is removed
  (`export`'s `drop`), after one more run if items are open.

A wait for `go` is the stage `approval` with `approved` kept, so views and revisions treat it as a plan waiting. A project
keeps the plan in the issue's repository.

**A run's words** (`run/work-words.ts`): the commit subject's tail (`[plan]`, `[phase N]`, `[correction]`), the comment's
footer kind and the answer to `go`. A phase runs as `correcting` and a revision as `planning` in `run-state@1`. The plan's
text is untrusted ([security](security.md#plan-files)).

### The comments on a thread

abox keeps no status on a thread. Every comment goes through `daemon/post.ts`: redact, add the footer, check for
staleness, `reply`. The check (`daemon/stale.ts`) reads memory only and drops a reply that a newer command makes wrong (a
hint, a `Did you mean`, a round's or confirmation's reminder, a budget wait, a kept-steer reply, a refusal), logged as `a
reply was not posted: the thread moved on`. A run's outcome, help and status are never stale. A start posts one comment
("Working on it. Follow it: `abox tasks 'o/r#1'` or `abox web --open /tasks/…`"; a plan says "Planning first."); a
re-triage, retry and resume post none. `status` answers one line; `stop`, `pause`, `resume`, `retry` and an approving `go`
get one line. A merge or close posts nothing. The 👀 is the answer to a command.

### One unit, two layouts

A run's unit is a repository (flat, one member: `OWNER__REPO@k`) or a project (nested: members are folders in
`project.NAME@k`). One path claims, prepares, verifies and delivers both. An issue on a project's member runs in the
project's slot.

- **The slot** `project.NAME@k` (k 0 to 3) has a folder per member and a `scratch/` emptied at reset. The branch is
  `agent/<folder>-issue-N-slug`.
- **Records** hold `unit`, `project` and `changes[]`, one per member with its end.
- **Prompts** get a `{{PROJECT}}` section and each member's `AGENTS.md`, sharing 12,000 characters. The timeout is the
  project's. Public text may name and link members, and hides other repositories.
- **Areas** are compared across a project's run and its members' own runs.
- **A reload that removes a project** drains it: no new task.
- **Delivery** validates every changed member (setup, tests, secret scan) before any push, with every push credential asked
  before the tests and again before the first push. A refusal blocks and names each member, pushing nothing. Each changed
  member gets a draft (`Closes #N` for the origin, `Part of OWNER/REPO#N` for siblings, naming each other). After a push
  starts, failures are retried until `timeout_min`; a refused draft blocks at once. abox never deletes what it pushed.
- **Corrections** come from any of the task's pull requests or the issue; a sibling's mention is answered on the issue. A
  correction to a member whose pull request ended is blocked.
- **Done** is when every pull request is merged. One closed unmerged, with the others ended, blocks the task.

Whatever the layout, a run whose change or thread ended is stopped: `daemon/contexts.ts` asks each source once a tick which
of its runs' threads are closed, and the host at the discovery cadence for each run's change.

### A run's identity

A run is named by `source`, `thread` (the canonical one from `context`: a comment on a change is the issue's thread) and
`repo`. A change is the host's id (`OWNER/REPO#N`). The branch is `agent/THREAD_SHORT-SLUG`, recorded by the core, which
never parses a branch name; a change it never recorded is asked of the host (`Change.thread`), and one with no source is
left alone, said once. A thread with no number gets no `Closes #N`. `abox restore` merges a backup's ledger and state and
keeps the live source cursors ([reference](reference.md#files-and-units)).

### The core's words and the faces'

The core says **thread** and **change**; the faces say the provider's words (**issue**, **pull request**). agentd writes
text with `wordsOf` (`daemon/items.ts`), from the source's and host's `words`. The core's own words stay in the ledger's
outcomes and stages, the delivery step `change`, journal and back-off texts, and the flags `--thread THREAD`. Each face
maps them once (`web/src/lib/outcome.ts`, `box.OutcomeWords`); `--json` prints the ledger's words.

### git through the repo host

`git.ts` names no host. Before each clone, fetch and push it asks `RepoHost.credential({slug, use})` and gives it to
git's helper as environment for that command only (`ABOX_GIT_USERNAME`, `ABOX_GIT_PASSWORD`), never an argument. On an
authentication failure it asks once with `renew: true`. The remote is `RepoHost.remote` (`https://`, no user), which the
workspace helper sets as the clone's `origin` (`ABOX_AGENTD_GIT_REMOTE` wins, for tests;
[what the helper refuses](security.md#credential-handling)). The core holds each password until an hour past `expires_at`
(a token's for as long as agentd runs) to keep it out of logs, ledger and posts. A git 429 or rate-limit words become a
`rate` error; other commands' 429s fail only their run. agentd clones repositories at start and after a reload.

### The core's cursor

The source keeps no state. The core keeps an opaque cursor per source in `state.json` (`daemon/cursor.ts`), passes it as
`after` and stores the advanced one with the pass. A source with no cursor starts from now, never history. After `skip`,
the core keeps the skip's time (when the socket read it) and sends it as `since` until the first acknowledgement; a held-back
source is asked later and the answer names when (`from`). GitHub stamps whole seconds, so its source compares at the
second. GitHub's cursor is versioned JSON with a `since` per repository; a held item keeps its repository's `since`, an
unreadable or older version starts from now, and the item at `since` comes again and is dropped by id.

### HostError

A failed contract operation is a `HostError` with a `kind` the core backs off for (`daemon/backoff.ts`): `auth` (401:
stop 5 minutes, the error stays in status), `rate` (429: `retry_after`, else the core's own, doubling from a minute, at
most 30 minutes, `ABOX_AGENTD_RATE_LIMIT_MAX_MS`), `transient` (503: next tick), `refused` (403, 404, 409, 422: will not
work). There is one window per provider (git failures are the host's). The host's stops discovery, runs and replies; a
source's only its own pass. A `hint` is shown as is. A `refused` error with `retry_after` (an App not installed or
suspended) skips that repository until then, for the host entirely, for a source only its own operations. A run's gates
(triage, delivery, queue, retry, context checks) read its source's and the host's windows, and a finished turn waits.

### What a pass asks GitHub

A pass runs about once a minute. Per idle repository:

- `prepare`: no call (cached 24 hours; asked again after a restart or a failed label write).
- `items`: three conditional lists (issue comments, review comments, issues); a changed pull request costs one more. A 304
  is free of the rate limit.
- `open`: one GraphQL call per 100 threads (a GET with them would be refused past about 430). `CLOSED` is closed; a merged
  change or an unresolved number is not.
- `changes`: pages of pulls updated since the **mark** (the newest reconciled, less 5 minutes; 90 days on the first pass),
  newest first, stopping at the first page older than it. The mark moves only after all reconciled.

Reading state by number would take one REST call each, the search API is slow and limited, and the pulls list has no
"updated since", so each of these is the cheapest call that misses nothing.

### The github extension

`extensions/github/` ([extensions](extensions.md#github)), installed by default, has no Go and imports nothing from
`runner/src`; its copy of the contracts is written by `scripts/dev/kit.mjs` and checked equal. `src/server.ts` serves both
contracts. Its service `abox-github.service` is `own` (dynamic user), with systemd holding both sockets. It reads the
option `auth` and `github_token` or `github_app_key`; without them it still serves and answers `auth` with the fixing
command. `abox ext op github use` or a new credential restarts it behind the stable sockets. Credentials are `supplied`
and kept by `ext remove`. It accepts `ABOX_GITHUB_API` only as `http://127.0.0.1:PORT` (tests).

It calls GitHub with Node's `fetch`: no `gh`, no packages. The token is only in the `Authorization` header. An answer is
read up to 32 MiB and never taken in part; a 401 is a rejected credential by status. API calls are not retried (but App
mode asks a new token once on 401); the App's own calls are retried twice on 408, 429, 500, 502, 503, 504, timeouts and
DNS failures. A repository that is not `OWNER/REPO` is refused. App tokens are signed in process (`auth/app*.ts`, held to
`cli/testdata/github-app-vectors.json`).

**The box's own reads** (doctor, `abox repos`, wizard, `--repos`) run as root and dial the `repo-host@1` socket with
`repos`, `repo`, `access`, `remote`, `files`, `checks` ([repo-host@1](../contracts/repo-host@1/README.md)); `checks` is the
provider's own diagnosis, bounded at 100 s.

## Trails

On each poll agentd reads the messages of a run's sessions whose updated time moved (all, at the end), masks each settled
line and appends it to `~abox/.local/state/abox/trails/<run_id>.jsonl`: prompts, model steps (preview, tokens, cost,
time), tool calls and changed files with line counts, every preview cut to 500 characters
([what is masked](security-web.md#run-trails-and-the-web-ui)). A file stops at 8 MiB and says so. A trail error never fails a
run: it is logged once and counted (`trail_errors`). A delivered run also has `<run_id>.diff`, made after the secret scan
and before the commit, masked, cut after the last whole file within 256 KiB, `0640`. Trails are pruned at start and daily
by age (`limits.trail_retention_days`, 30; 0 keeps) and by size (`limits.trail_max_mb`, 1024), never a run in flight.
`runs.jsonl` is never pruned. What the web pages read from them is in [architecture](architecture.md#the-web-ui).
