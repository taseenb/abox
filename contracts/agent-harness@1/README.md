# `agent-harness@1`

The agents' harness (Claude Code, OpenCode): agentd creates sessions, prompts them, polls their state, reads their
messages, pending permissions and cost, and interrupts them; root asks it a question about abox (`ask`, `abox ask`),
and reads the answer as it comes (`ask_stream`). No harness's own type crosses it: `types.ts`, the one source of its
shapes, holds the neutral types and `AGENT_HARNESS_OPERATIONS` (one method per route), `ask.ts` the ask's bounds and
checks, the same for every harness, and the stream's events, `idle.ts` its idle exit and `activity.ts` the bound on one
tool or MCP call (10 minutes) and the rule for `cost`'s `activity`.

**Revision 2;** `ask_stream` is its one optional operation (`contract.json`'s `optional`), added by revision 2. A
provider built for revision 1 (`provides.agent-harness@1.revision` absent or 1) is warned of at `abox ext add`, update
and the doctor; it still works: it answers `POST /ask/stream` 404, and root asks `ask` and shows the answer whole.

- **Binding:** `multi`: a box may hold several harnesses, and the configuration's root `harness` names the default.
  A run uses the harness that its command names (`harness=ID`), else its repository's, else its project's, else the
  default, and it stays on that harness until it ends. agentd reaches each one on its own socket; `ABOX_HARNESS` tells
  it the default's id. Root's `ask` uses the default. Each harness's service hides the other harnesses' files from it.
- **Provider account:** `agents` (`"provider_account": "agents"`): the only contract an `as: "agents"` service may
  provide. Only one of the release's own extensions (`claude-code`, `opencode`) may provide it, because its unit holds
  the harness's provider keys. abox refuses an outside extension that declares it. Its service renders as a system unit
  run as the agents, its socket handed by systemd in group `abox-agent-harness-1` (agentd is in it).
- **Socket:** `/run/abox-svc/agent-harness-1/ID.sock`.
- **Risk:** providing it is `elevated`: "runs the agents".
- **agentd polls** (`session`, `messages`), as its run loop does; the one stream is root's `ask_stream`.
- **Started on use, ended when idle:** the harness's service has no `[Install]`: systemd starts it at the first
  connection to its socket. It ends itself once idle (`idle.ts` `watchIdle`, the same rule for every harness): no
  connection open, none for 60 minutes (fixed; `ABOX_IDLE_MINUTES` shortens it for tests only) and no session at work
  (the harness's `busy`: a turn running, a prompted session or one under it busy), checked every 10 minutes. It
  then stops listening without cutting a connection (a client that comes meanwhile waits in systemd's queue and starts
  it again), stops what it runs and exits 0, which `Restart=on-failure` does not restart. A new `instance` follows.

The harness's entry exports `catalog` too (the core asks it before any service runs, installed or not): the request
`{query?, provider?, limit?, cursor?, online?, sealed?: [provider ids]}`, the same `Catalog` answer (`query` matches a
model's `provider/id`, name or `aliases`; the models of the `sealed` providers, the ones whose key the box holds, come first,
each group in the harness's own order). The core holds no catalog logic: it renders this answer, and its pickers (the
CLI's `abox model`, the web's model page, install's wizard) search by asking it.

Every answer is a JSON object, but `ask_stream`'s, which is a stream of server-sent events. A GET's argument is its
query, a POST's its JSON body. Times are ms since the epoch.

## Types

| Type | Fields |
|---|---|
| `Session` | `id`, `parent` (null for a root), `role` (one of `ROLES` in `types.ts`: `triage`, `lead`, `builder`, `reviewer`, `explorer`; `create` takes each), `directory`, `title`, `state` (`idle`, `busy`, `error`), `turns` (the completed-turn mark, which grows when a turn ends: the baseline agentd's completion check compares), `error` (a session-level error, or null), `agent`, `model` (`provider/model`), `variant`, `cost` (USD), `tokens`, `outcome` (`succeeded`, `failed`, `interrupted`, or null), `created`, `updated`, `busy`, `idle` (when its last turn started and ended, or null), `context` (the lead's context now: `{tokens, window}`, the last main-thread assistant message's input plus cache tokens and the model's window, which is null when unknown; null when the harness has none), `handoff` (the accepted handoff's fields, or null), `questions` (the accepted `ask_people` call's questions, or null) |
| `Handoff` | What a lead hands its next session: `goal` (text: the goal and what done means), `done`, `next` (lists of text, required); `decisions`, `findings`, `pitfalls`, `checks` (commands that prove the work), `questions`, `donts`, `unfinished` (lists of text, optional). At most 30 items a list, 2,000 characters an item and 32 KiB in all. `handoff.ts` holds the bounds and `checkHandoff`, the one check every reader uses |
| `Question` | One question a lead asks the people (`ask_people`): `topic` (at most 60 characters), `question` (500), `recommended` (the answer it recommends, 300), `options` (other answers, at most 4 of 200, optional). A call asks 1 to 5. A task asks at most `limits.max_question_rounds` rounds: the box sets it (5 by default, 0 to 10) and `MAX_QUESTION_ROUNDS` (5) is only that default. A harness refuses `ask_people` with "This task has no question rounds left." when `handoff.rounds` is 0. `handoff.ts` holds the bounds and `checkQuestions`, the one check every reader uses |
| `Tokens` | `input`, `output`, `reasoning`, `cache_read`, `cache_write` |
| `Message` | `id`, `session`, `kind` (`user`, `assistant`, `synthetic`, `idle`, `shell`, `other`), `role` (`user`, `assistant`), `text` (a user's or synthetic block's text; an assistant's text parts joined with a line break, untrimmed), `tools`, `time: {created, completed}`, `model`, `agent`, `finish`, `tokens` (or null), `cost` (USD, or null), `error` (`{type, message, status}`, or null); a synthetic block's `source` (`memory`, `other`), an idle message's `outcome`, a shell's `status`, `command`, `output` |
| `ToolCall` | `id`, `name`, `status`, `title`, `input` (its arguments, as JSON), `output` (parts `{type, text, name, uri, mime}`), `error` (or null), `child` (the session it started, or null), `time: {created, ran, completed}` |
| `MessagePage` | `messages`, `next` (the cursor for `from`, or null at the end) |
| `RunCost` | `runner/src/budgets.ts`' shape: `totalUSD`, `sessions` (a row per session, the root and every descendant: `id`, `agent`, `parent`, `model`, `costUSD`, `tokens`, `unpriced`, …), `unpriced`, optional `signature`, `updated` and `activity` (each session's last message, tool call or tool result, in ms; a call still running counts as now, up to the harness's bound on a call; without it the core reads `updated`) |
| `Permission` | `id`, `session`, `action`, `resource` |
| `Catalog` | `providers: [{id, name, key: {env: [VAR], sealed, extra?}, custom, api?, base_url?}]`, `models: [{provider, id, name, price?: {input, output}, context?, output?, tools?, variants?, default_variant?, aliases?}]` (price in USD per million tokens, none: unpriced; no `variants`: the harness does not say; `aliases`: other names the harness accepts, such as Claude's `opus`), `next` (the cursor of the following page, or null) |
| `Health` | `status` (`ok`), `harness` (`claude-code` or `opencode`), `version`, `instance` (changes on a restart: agentd's recovery keys on it), `ready`, `problems` (strings), `steer` (`now` or `turn`: when a steer, a `prompt` with `first: false` on a busy session, reaches the model: `now` at its next step in the current turn, `turn` after the turn ends), `reminder` (`tool` or `turn`: where abox's handoff reminder reaches the lead: `tool`, in the result of the lead's next tool call; `turn`, only when the turn ends, as the core's steer) |

## Operations

| Op | Route | Request | Answer |
|---|---|---|---|
| `health` | `GET /health` | — | `Health` |
| `catalog` | `GET /catalog` | `query?`, `provider?`, `limit?`, `cursor?` (`catalog.ts` `answerCatalog` filters and pages) | `Catalog` |
| `models` | `POST /models` | `{roles: {ROLE: "provider/model#variant"}}` (`default` and `small` beside the roles: the whole configuration, checked as the harness resolves it) | `{problems: [{role, ref, detail, cause?}], unpriced?: [REF]}` (`cause: "variant"`: the model lacks the variant; `unpriced`: the references asked whose runs the harness cannot give a precise cost for) |
| `create` | `POST /sessions` | `{role, directory, title, parent?, model, subagents?, handoff?: {point, rounds?}}` | `Session` (ready for its first prompt: the harness waits for its own plugins; `subagents`: the model every session it starts uses, a run's override, over the harness's own configuration; `handoff.point`: the context, in tokens, at which the harness reminds the lead to hand off; absent: the session never rotates; `handoff.rounds`: the question rounds the task has left, absent or 0: `ask_people` is refused) |
| `session` | `GET /session` | `id` | `Session` |
| `tree` | `GET /session/tree` | `id` | `{sessions: [Session]}`, the root first, then every descendant |
| `prompt` | `POST /session/prompt` | `{id, text, first, wake?}` | `{}`: accepted, the turn runs (poll `session`). `first`: the session's first prompt; else a steer; `wake`: the harness restarted under the turn, continue it |
| `messages` | `GET /session/messages` | `id`, `from?`, `context?` | `MessagePage`, oldest first (an empty page ends them); `context=true`: what the context window holds now, one page |
| `interrupt` | `POST /session/interrupt` | `{id}` | `{interrupted}` (false: it was not busy) |
| `permissions` | `POST /session/permissions` | `{id}`, or `{id, reject: MESSAGE}` | `{permissions: [Permission]}`, the session's pending ones (after the rejection, with `reject`) |
| `cost` | `GET /cost` | `root` | `RunCost` |
| `handoff` | `POST /session/handoff` | `{id, ask?, last?}` | `{}`: the harness keeps both on the session. `ask` (`pause`, `budget`, `limit`, `answers`: the lead asked the people, `confirm`: a contradiction holds the task): the core asks the lead to hand off now, and why; `last`: this is the task's last allowed session |
| `ask` | `POST /ask` | `{question, context, model, purpose?}` (the question, at most 4000 characters; the context, at most 256 KiB; the model, `provider/model` or `provider/model#variant`; `purpose`: none, abox's instructions, or `interpret`, the interpreter's) | `{text, model, costUSD, unpriced}`: the answer (Markdown, at most 64 KiB), the model that answered, its cost (0 when `unpriced`) |
| `ask_stream` | `POST /ask/stream` | `ask`'s | server-sent events: `delta` `{text}`, any number, then one `answer` `{model, costUSD, unpriced}` or one `error` (`HarnessErrorBody`); optional (revision 2) |

Abort is `interrupt`: a session that does not end within the run's bound is interrupted by agentd.

Root asks about abox (the web and `abox ask` reach it through root's `abox.ask_stream`); `ASK_INSTRUCTIONS` keeps the answer to
abox's subjects, and another subject gets one plain sentence and "How can I help you use abox for your project?". agentd
asks with `purpose: "interpret"`: what each of people's new messages means for a task, answered as one JSON object with
an entry for each message, `{"messages": [{"i": M, "intent": I, "suggest": V}], "answers": [...], "revise": [...]}`
(`INTERPRET_INSTRUCTIONS` says how). Its answer is untrusted text that agentd checks. The harness answers with one model
turn whose session has **no tool and no subagent** (every action is denied), in a private folder that is empty (Claude
removes it after the answer, OpenCode empties it), started with the purpose's instructions (`ask.ts` `askInstructions`:
`ASK_INSTRUCTIONS`, or `INTERPRET_INSTRUCTIONS`) and the context; it keeps no session (a run's `tree` and `cost` never
show one). Memory stays off. What else reaches the session is the harness's own, and nothing of a run's (a role, a
plugin, a repository's setting) does. Claude's has no settings, no hook and no MCP server. OpenCode's runs on a server
of its own, a second `opencode serve` that the first question starts and that stops after 10 minutes with no question.
Its configuration has no instructions, skills, plugins or MCP servers of the box's. One question at a time per harness:
another while one is answered is `unavailable`. A model the harness cannot run is `model_unusable`; an empty question,
one over 4000 characters, a context over 256 KiB or an unknown `purpose` is `rejected`, and so is the model's provider
refusing the box's sign-in or key. The model's own failure is `failed` (502): its provider's error, a rate limit, an
overload, no answer in 120 s, an empty answer, a tool tried. The cost is the harness's own estimate, never counted in
the run budgets (`unpriced` on a subscription sign-in, as its runs are).

**`ask` aborts when its request closes.** The handler gets an `AbortSignal` (`ask(body, {signal})`, `AskCall`): when root's caller
goes (a Ctrl-C, the web's cancel) the harness's socket connection closes, the signal fires, and the harness ends the model's turn at
once and answers; the next question may then come. Claude aborts its query; OpenCode interrupts the session
(`session.interrupt`) and removes it. An answer is short: `ASK_INSTRUCTIONS` asks for "a few short paragraphs at most", and a
harness that can cap the turn's output does (Claude's `CLAUDE_CODE_MAX_OUTPUT_TOKENS`); the 64 KiB cut is the last guard.

**`ask_stream` is `ask` read as it comes** (revision 2). The request, its checks, the session, the bound, the abort and
the errors are `ask`'s. What refuses the question before the model runs (the request, the model, another question being
answered) answers as `ask` does: its kind's status and `HarnessErrorBody`. Otherwise the answer is `200`,
`text/event-stream`, sent with its first event: a `delta` event (`{"text"}`) for each piece of the answer's text as the
model writes it, then one `answer` event (`{"model","costUSD","unpriced"}`: the text was the deltas) or one `error`
event (`{"error","kind","hint"?}`, the kinds of the table below). A piece ends on a space or a line break (`ask.ts`
`DeltaHold`), so a secret, a whole word, is masked whole in its event, as a JSON answer is. The harness neither trims
nor cuts the stream: its reader does. Root masks the text as it masks the journal (a value is never sent apart from the
name that masks it) and cuts it at 64 KiB by closing the request, which ends the model's turn as a cancel does. `ask.ts`' `serveAskStream` writes the
events for a provider's `askStream(body, {signal, delta})`. A provider without the operation answers its route 404, and
root asks `ask`.

```sh
curl --unix-socket /run/abox-svc/agent-harness-1/opencode.sock http://abox/health
curl --unix-socket /run/abox-svc/agent-harness-1/opencode.sock 'http://abox/session/tree?id=ses_1'
curl --unix-socket /run/abox-svc/agent-harness-1/opencode.sock -H 'Content-Type: application/json' \
  -d '{"id":"ses_1","text":"Go on.","first":false}' http://abox/session/prompt
```

## Errors

A non-2xx answer's body is `{error, kind?, hint?}` (`HarnessErrorBody`), `kind` one of:

| Kind | Status | What |
|---|---|---|
| `unavailable` | 503 | the harness is not serving now: ask again |
| `not_found` | 404 | no such session |
| `rejected` | 422 (or 409) | this request will not work again (for `ask`: also the provider refusing the box's sign-in or key) |
| `model_unusable` | 422 | the model asked cannot be used (`create`, `ask`): agentd's `ModelUnusableError` |
| `failed` | 502 | `ask` only: the harness asked and the model failed (its provider's error, a rate limit, no answer in time). Root reports it as `failed`, not a refusal: a harness must send it for a model's failure |

## The fake and the check

`node fake.ts SOCKET` serves the fixture: the root session `ses_fixture` (a lead, idle) with its builder child
`ses_fixture_builder`, a message of each kind (the lead's reviewer call holding its JSON verdict), their costs, and one
pending permission on the root. A prompted session is `busy`
for two reads of `session`, then `idle` with one more turn and an assistant message; `create` with the model
`fake/unusable` fails `model_unusable`; an unknown session is `not_found`, and a request without its id is about the fixture's root (a bare request
to each route answers 2xx). `ask` answers a canned text (`FAKE_ANSWER`, or the seed's `answer`) at $0.001, checked as a
harness checks it (`rejected`); model `fake/busy` is `unavailable`. `ask_stream` sends the same text a word at a time
(or the seed's `deltas`, as given), then its answer; a seed with `revision: 1` has no `ask_stream` (its route answers
404), as a provider built for revision 1. `fakeAgentHarness(seed)` is the same in
process (`busyPolls` sets the reads; `pageSize` the messages in a page of `messages`, 50 by default; `heldMessages`
are its messages, for a test to change between reads). A consumer's test can give the fake work:
`fakeAgentHarness({ work: (session, prompt) => ({ files, text }) })`. A prompted session then writes `files` (paths
relative to its folder, never outside it) and answers `text` when it turns idle (default `"done"`). The hook is off
unless the seed has it. The fake's `reminder` is `tool` (a seed's `health` sets `turn`); `create` keeps `handoff.point`
and `handoff.rounds` and the `handoff` op keeps `ask` and `last` (`handoffs`, per session); `session` reports the seed's
`context(session, held)`, `handoff(session, held)` and `questions(session, held)` when it has them (else the held
values, null at first). The seed's `asks` scripts `ask`'s answers: a list taken in order (an answer, or a `HarnessError`
thrown), then the canned answer; or a function of the checked request.

`node check.ts SOCKET [DIRECTORY] [MODEL]` asks every route at least once. It creates a session for each role of
`ROLES` (a lead, its builder child, which it looks for in `tree`, a triage, a reviewer and an explorer), prompts only
the lead, once, and interrupts it, and asks for a handoff three times (`pause`, `answers`, `confirm`). It asks one
question whole and one streamed (an interpret ask: the stream's events in their order, the deltas' text not empty),
and sends one ask that the provider must refuse (an unknown `purpose`: 422). It prints `ok agent-harness@1: 14 operations` (`, without
the optional ask_stream` for a provider that answers it 404) or the first mismatch. Ask a fake, or your provider with a
cheap model, never a box at work.
