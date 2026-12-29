# Harness drivers

This page is for people who change abox or write a harness. A harness is an extension that provides `agent-harness@1` (Claude and OpenCode are two). A
harness works in both modes: agentd drives its service for a run (autonomous mode), and a session opens its terminal
program (direct mode). Its entry (`main.ts`) exports functions that the core calls outside any service. The core holds no harness's name. It builds one
request, asks the harness that the request is for and writes the answer. A third harness needs no core change, which
`cli/internal/ext/testdata/stubharness/` proves.

## The exports

| Export | Asked | Needed | Answer |
|---|---|---|---|
| `catalog`, `models` | before any service runs (wizard, `model set`, `provider login`, `config sync`) | for a catalog | its providers and models |
| `render` | every apply, the plan, `config validate`, the doctor, an admin tree's check and listing | no | `{ files, home, problems, notes, admin?, restart? }`, the whole configuration |
| `smoke` | after `render` and before the write; also `config validate` and the doctor | no | `{ problems, notes }` |

For a harness with no `render`, the core writes only its provider file: `/etc/abox/provider-env` for the default
harness, `/etc/abox/provider-env.ID` for another. Claude and OpenCode both have a `render`, and Claude's writes its
managed policy. Only OpenCode has a `smoke`. The core asks only for the exports that the entry has. The manifest lists
no exports, so `node extmain.ts exports - main.ts` names them. An entry that cannot be imported is an error, never
"no render".

## `render`

The core sends one request, the same for every harness, on stdin as snake_case JSON:

| Field | What |
|---|---|
| `tree` | the release tree (abox's roles and the agents' rules) |
| `config` | the deployed `config.json` as text (key order and numbers survive) |
| `overrides` | the deployed prompts' agent bodies, by role |
| `paths` | `config_dir` (`/etc/abox/ID`), `admin_dir`, `skills_dir`, `agents_home`, `workspace`, `repo_env_dir`, `proxy_env_file`, `provider_env_file` (the harness's provider file, which its plugins may read: `/etc/abox/provider-env` for the default harness, `/etc/abox/provider-env.ID` for another), `node` (the box's Node, which runs a plugin's hooks and MCP servers) |
| `plugins` | the recorded extension plugins: `{ name, dir, ext, hooks, mcp_servers }`; `hooks` and `mcp_servers` are left out when the plugin has none |
| `plugin_configs` | the plugin configuration of each configured extension (source text, target and resolved options) |
| `repo_trees` | the trees of the enabled repositories |
| `project_trees` | the projects' slot roots and member folders; left out without a project |
| `mcp_servers` | the MCP servers that the harness must give the agents, by name: abox's own (`abox`) and the configured extensions' `agents.mcp_servers`. Each `command` already unsets the provider keys |
| `provider_keys` | the names of the provider keys' variables in the harness's environment; left out when there is none. A harness that starts a plugin's hook or MCP server as a process unsets them for it, as Claude does. The core has already unset them in the commands of `mcp_servers` |
| `admin` | the admin tree, when the harness declares one ([below](#the-admin-tree)) |

The answer is `{ files, home, problems, notes, admin?, restart? }`:

- `files`: the whole set of files, by path under the config folder. The core removes a file that the answer does not name.
- `home`: files in the agents' home, by path under it (a plugin's configuration). When two harnesses render the same
  file, the core merges their JSON objects key by key, and the default harness's value wins.
- `problems`: the reasons why the configuration cannot render. Any problem refuses the apply, and nothing is written.
- `notes`: lines for the admin.
- `restart`: the paths under the config folder that the harness reads only at its start. With none, a change to any file
  of the folder restarts the harness ([below](#restart-by-digest)).

The core refuses an unknown field, a file over 8 MiB, or a render whose files total more than 16 MiB. **The core writes a `files` entry as `0444` in a folder that every account can read. It writes a `home` entry as the agents' own file, `0600`. Put a
secret option value, or any value that the admin would not show to every account, in `home` and never in `files`.** The core
cannot tell them apart.

### What the core checks and writes

The core checks everything before it writes anything. One refused path refuses the whole render.

- **Path rules, `files`.** A path must be non-empty, relative and local (no `..`). It must already be clean (no `./` and no `//`), have no backslash and have no `.bak.`
  in its name. No link may appear on the path or at its end. Each folder on the path must be a folder, and an existing file must be a regular file. The core refuses a
  path outside the config folder.
- **Written.** The core writes each file as root's, `0444`, atomically, in folders `0755`. When a file changes, its previous bytes stay as `FILE.bak.UTCSTAMP`
  (only the last backup is kept). The instance record lists each backup, so uninstall lists it too.
- **Pruning.** The core removes a file in the folder that the answer does not name, with no backup. Its own backup and record go with it, and other `.bak.` files stay. The folder belongs to the render alone. No extension may declare a file under `/etc/abox/ID/`, and no
  harness may use a core name under `/etc/abox` as its ID. The catalog refuses both.
- **Before the deploy.** `config sync` first renders the candidate, plans it and runs its smoke check. A render problem or a smoke refusal
  leaves `config.json`, the admin copy, the prompts and the units as they were.
- **The `home` rule.** A key is relative to the agents' home. It must be the `target` of a plugin configuration that a configured
  extension declares for this harness (`harness.ID.plugins[].config.target`). It must also lie inside that extension's own
  `~/.EXTENSION_ID/`. The core refuses anything else. It writes the file as the agents' own (`0600`), follows no link and makes no
  backup.
- **The digest** covers the bytes of every rendered path (a missing file is not an empty one) and the files to remove.
  If neither the folder nor the harness's provider file changed, the harness does not restart.

### Restart by digest

A box may have several harnesses, for example Claude and OpenCode. The core renders each one into its own folder, and
each harness's unit restarts on its own inputs. The inputs are the harness's provider file and the paths that its render
names in `restart`. If the render names none, the whole config folder is the input. A change to one harness's files
never restarts another harness. If runs are in flight, the restart is owed until they finish
([architecture](architecture.md#the-cores-units)). The core's settle step decides this once, and the write never does. A
harness that starts the MCP servers with itself and keeps them lists the file that names them in `restart`. Otherwise a
changed server's code is not picked up.

### The plan and the doctor

`sudo abox config sync --dry-run` shows what a render would do and changes nothing. It prints the plan's `harness` section. The `state` is `new`,
`unchanged`, `changed` or `invalid`, and the lines are `add|change|remove FILE` and `note: N`. The diff covers
only the changed files in the config folder. It never shows a home file, because a home file may hold an option's value. The doctor renders the
deployed configuration. It warns when a config-folder file differs or the render fails, and `sudo abox config sync` fixes it.

## The admin tree

A harness may declare the admin's own files: `"admin": { "dir", "kinds" }` in its `agent-harness@1` block. Only a
harness's key may hold it, like `alias`. `abox harness files` takes `--harness ID`, else the default harness when it keeps a tree, else the first installed harness that does; with none, it answers "keeps no admin files". A kind's value is its
file extensions (`".md"`, or `".js .ts"`, which means either, with the first one used for the skeleton) or one file's name at the root (`"config": "opencode.jsonc"`). The tree is kept in `~/.abox/DIR` and deployed to `/etc/abox/DIR-admin`. A piece is `KINDs/NAME<ext>`.
`abox harness files new` starts a piece from the extension's `skeletons/KIND<ext>`, fills in `{{name}}` and works only for kinds that have a skeleton.
`edit` starts a single file from `skeletons/FILE`. `abox backup` keeps `~/.abox/DIR` as `abox/admin/DIR`, and `abox restore` puts
back each one that is a release harness's `dir`. For the core's side, see [architecture](architecture.md#configuration-flow). For the operator's side, see
[operations](operations.md#your-own-opencode-agents-commands-plugins-and-mcp-servers).

The harness checks the tree in `render`. The request's `admin` is `{ root, entries, plugins, deployed? }`. It holds the deployed
copy for an apply and `~/.abox/DIR` otherwise (a plan, `config sync`'s check or the listing). An entry is `{ path, kind, content }`, and its kind is
`file`, `dir` or `other` (a link, which is never followed). The `plugins` are `{ name, ext }`. The `deployed` field (listing only) holds the deployed
files by path. Problems that name `root` belong to the tree. The answer's `admin` holds what only the harness knows. `rows` are
`abox harness files` lines that the files do not give: `{ kind, name, origin, state? }`. `reserved` lists the names that a piece may not
take, by kind, and `new` and `edit` refuse them. `hints` give a message for a word that is no kind: `abox opencode files new skill x`. Every render also checks the
deployed copy, so a tree that gained a problem refuses the render. The page of the harness whose tree
the box keeps may ask for the web's writes to it (`harness.files_write`, `harness.files_remove`). A harness's page
(`ext.IsHarness`) may also ask for `provider.login` for its own `subscription` provider, and for `harness.signin` for
itself. The web server and `abox ext validate` hold the rule ([security](security-extensions.md#extensions)).

## `smoke`

The harness checks a candidate after the plan's checks and before the write. The request is `{ files, config_dir, tree,
load }`. It holds the render's files by path, their folder, the release tree and whether the harness may run its binary on them
(never in the test build). The answer is `{ problems, notes }`. A problem refuses the candidate. The core prints the problem as
it is, with one warning, leaves the live folder untouched and makes no backup. Notes print as `ID: note`. `abox config validate` (and the
web's `config.validate`) ask with `load` off. So does the doctor, which checks only the live folder's regular files (no links, 8 MiB
each).

OpenCode's smoke (`extensions/opencode/src/smoke.ts`) checks `opencode.jsonc` against its pinned schema and checks the keys that abox
manages (`share` and `update` disabled, permissions and policies not empty). With `load`, it also loads a copy in a throwaway
home that has no `plugins/` and no `package.json`. An extension's plugin is never imported as root.

## The ask

Besides the sessions that agentd drives, the harness's service answers root's `ask` (`POST /ask`, a route of
[`agent-harness@1`](../contracts/agent-harness@1/README.md)) and, from revision 2, its optional `ask_stream`
(`POST /ask/stream`). The web UI and `abox ask` reach `ask_stream` through root's `abox.ask_stream`, which calls `ask`
when the harness has no `ask_stream`. agentd calls `ask` only for its thread interpreter
([operations](agentd.md#conversations-engaged-threads-questions-and-the-explorer)). The request is `{question, context, model, purpose?}`. The answer is
`{text, model, costUSD, unpriced}`. A harness must do the following.

- **Check the request** with `askRequest` (`contracts/agent-harness@1/ask.ts`, the same for every harness). It accepts a question of 1 to 4000
  characters, a context of at most 256 KiB, a model reference and a `purpose` (none, or `interpret`). Anything else is `rejected`.
- **Run one model turn with no tool.** The session has no tool and no subagent. The model is offered no tool, and the harness refuses any call that it makes. The model's first text is `askInstructions(purpose)`: `ASK_INSTRUCTIONS`, or `INTERPRET_INSTRUCTIONS` for `interpret`. Then come the context and the question. Memory stays off. Anything else that reaches the model depends on the
  harness. Claude's session has no settings, no hook and no MCP server, so nothing from a run (a role, a plugin or a
  repository's setting) reaches it. OpenCode's session is on the ask's own server, so the shared server's instructions (the run
  agents' `AGENTS.md` and the admin's layer-A instructions), skills, plugins and MCP servers do not reach it.
- **Work in an empty private folder** (`0700`, under the harness's own state), and remove the session when the answer is given or
  the question fails. A session left behind is a bug. A run's `tree` and `cost` never show an ask.
- **Answer one question at a time.** A question that arrives while another is being answered is `unavailable` ("ask again").
- **Say why a question failed by using the contract's kinds, never the harness's own words.** A model that the harness cannot run is `model_unusable`. A provider
  that refuses the box's sign-in or key is `rejected` (signed out). The model's own failure is `failed` (502). Such failures are an error, an overload, no answer in 120 s with the turn interrupted, an empty answer or a tool call. Root maps these kinds: `rejected` and `model_unusable` stay
  refusals, and `failed` is a failure.
- **Stop when the request closes.** `ask(body, {signal})` receives an `AbortSignal` that fires when root's caller goes away (a Ctrl-C or the web's
  cancel). End the model's turn at once, answer, and let the next question run. Claude aborts its query. OpenCode calls
  `session.interrupt` and removes the session.
- **Keep the answer short.** `ASK_INSTRUCTIONS` asks for "a few short paragraphs at most". Cap the turn's output where the harness
  can. Claude sets `CLAUDE_CODE_MAX_OUTPUT_TOKENS` (4096) for the query. OpenCode 2.4 has no per-agent or per-prompt output
  limit, so its ask has only the cut below and the 120 s limit.
- **Cut the answer** with `answerText`. It trims the text to at most 64 KiB, cuts at a character boundary and adds a last line that says the text was cut.
- **Stream the answer** (revision 2, `askStream(body, {signal, delta})`): the same checks, bound, abort and errors as `ask`, with each piece
  of text given to `delta` as the model writes it, and `{model, costUSD, unpriced}` at the end. The server writes the events with
  `serveAskStream` (`ask.ts`), which holds back the text after the last space or line break (`DeltaHold`), so each event ends on a whole word and the
  server's own secrets are masked in it. The harness neither trims nor cuts the stream: root masks it and cuts it at 64 KiB by closing the
  request. Claude streams the SDK's partial messages (`includePartialMessages`). OpenCode reads its ask server's events (`GET /api/event`, the session's
  `session.text.delta`) and sends the text past what it sent; its reads of the session each 500 ms find the turn's end, and carry the
  text alone when the events fail. A harness built for revision 1 has no `askStream`: its server answers the route 404, and root asks `ask`.
- **Give the cost as the harness's own estimate.** When it has none, as for a run on a sign-in, answer `unpriced` (with `costUSD` 0).

Each harness has its own implementation. Claude's `ask.ts` is one `query()` call with its own options. OpenCode's is a hidden `ask` agent
(`config/agents/ask.md`, every action denied, a name the admin's tree may not take) and a session of its own, because its prompt takes
no system prompt. OpenCode cannot drop a server's instructions or plugins for one session, so the session is on a second
`opencode serve` that answers the ask alone (`src/askserver.ts`). The service starts it at the first question, on `127.0.0.1:49385`
with the configuration folder's `ask/` and a database of its own, waits until it answers, and stops it after 10 minutes without a
question and when the service stops. Its end never stops the service. A server just started lists no model until its plugins
settle, so an ask that found the server cold (no ask has yet read the running server's whole model list) reads the list
again until the model is listed, for at most 30 s. An ask on a server that already runs reads the list once: a model it
does not list is refused at once, as on Claude (`client()` in `src/askserver.ts` reports `cold`). The contract's fake
and its check (`contracts/agent-harness@1/`) cover the route without a harness.

### The person's session

A session is the unit of direct mode. A harness declares how the person's session runs it in
`provides["agent-harness@1"].session` ([the keys](https://abox.my/docs/reference/manifest/#provides)). Only a trusted
extension may.

```json
"session": {
  "tui": { "run": "bin/my-tui-wrapper", "folder_arg": true, "env": ["MYHARNESS_NO_UPDATE=1"] },
  "server": { "run": "bin/my-server-wrapper", "binary": "/opt/abox/my-harness/bin/my", "reads": ["config.json"],
              "keys": true, "env": ["MYHARNESS_CONFIG_DIR={{config_dir}}/session", "MYHARNESS_DB={{home}}/.local/share/my.db"] },
  "prefs": [{ "path": ".config/my-harness/tui.json", "max": 16384, "json": true }],
  "cost": { "server": { "path": "/api/stats?tools=none", "user": "me", "at": ["data", "cost"] } }
}
```

| Key | What |
|---|---|
| `tui` | The terminal program, run as the person in the session's folder with their arguments. With `folder_arg` the folder is also its last argument. |
| `server` (optional) | The person's own server, which the TUI attaches to. abox restarts it when `binary` or a file of `reads` (in `/etc/abox/ID/session`) is newer than it, unless another session is attached. With `keys` it loads the box's sealed provider keys. |
| `bind` (optional) | `/etc/NAME`: the session folder, bound there read-only for the TUI. One folder under `/etc`, outside abox's own. `abox uninstall` removes it when empty. |
| `key` (optional) | The subscription's provider. When the box holds its sealed key the TUI loads it, else the session runs on the harness's own sign-in. |
| `prefs` | The person's files that the client sends to the box before the session: a path in the home and a size limit (64 KiB at most). |
| `cost` (required) | Where the session's cost is read: `server` (its stats), or `home_json` (a JSON file in the person's home, `{"file": ".my.json", "at": ["projects", "{folder}", "lastCost"]}`). |
| `env` | `NAME=VALUE` in order, after abox's own, each name under the harness's `env_prefixes`. `{{config_dir}}` is `/etc/abox/ID` and `{{home}}` the person's home. |

Each program is a file of the extension's folder or of its packages (`/opt/abox/ID/`). `abox ext validate` checks the
block.

The core keeps the rest, for every harness:

- The picker, and the prepare of the working copy.
- The sandbox, and `systemd-run --pty` as the person.
- The server's life (its unit, its restart and its port check) and its password folder.
- The audit, and the two cost readers.

The server's unit, credential and password folder are named from the harness's id (`abox-dev-ID.service`, `ID_server_password`, `/run/abox/dev-ID`). The client's harness table is `cli/internal/box/release-harnesses.json`. It is generated from the manifests: `TestTheReleaseHarnessTableIsTheManifests` (package `ext`) fails when it is stale, and `ABOX_GOLDEN_UPDATE=1` rewrites it. A harness's alias, name, preferences files and env prefixes need no Go change. The name that the session verb says is `session.tui.name` (the program as the person knows it) when the manifest sets one. With none, it is the manifest's `name`, as for Claude and OpenCode. On the box, `session.prefs` writes the files that the installed manifests declare. The client forwards only the aliases of its own build, so a harness that the build lacks is an unknown command there. A harness without the block gets the refusal "abox sessions for NAME are not built yet".

### The person's session text

A harness renders the session text (`config/session/AGENTS.md` in the core's tree) into its `session/` folder. The person's session reads it, and the agents' runs never do. The text is the same for every harness, and each harness gives it the name its own agent reads.

- **OpenCode:** It writes `session/AGENTS.md`, which OpenCode reads by name from its config folder. The person's server gets `OPENCODE_CONFIG_DIR=/etc/abox/opencode/session`. The folder's `opencode.jsonc` names no `AGENTS.md`.
- **Claude:** It writes `session/CLAUDE.md`. The existing bind makes it `/etc/claude-code/CLAUDE.md`, Claude Code's managed instructions.
- **Both:** A test holds that no `session/` file carries the agents' headless rules and that no file of the agents carries the session text.

### What each ask reads

One test per harness pins what the ask is sent (`extensions/claude-code/test/ask.test.ts`, `extensions/opencode/test/ask.test.ts`).

- **Claude:** It uses no settings source, no tool, no MCP server and no hook. It uses a private empty folder, made for the question and removed
  after it, and the system prompt only (the instructions and the context). The managed policy's deny list and locks still apply.
- **OpenCode:** It uses the hidden `ask` agent with every tool denied, in one private folder per box (`ask/question`). The folder is emptied before and after
  each ask, and a link put in its place is removed and never followed. The session is on the ask's own server, whose configuration
  (`/etc/abox/opencode/ask/opencode.jsonc`) is the agents' document without `instructions`, `skills`, `plugins`, `mcp`, `agents` and
  `references`, and whose `agents/` holds the ask agent alone. What still reaches the model: the ask's prompt, the ask agent's file,
  OpenCode's own prompt for an agent, its built-in plugins (they carry the providers), the managed policy's denials and the instruction
  files of the ask folder's parent directories (abox writes none there). `OPENCODE_DISABLE_CLAUDE_CODE` keeps `~/.claude/CLAUDE.md` out.
- **Both:** abox masks a value that looks like a key in the question before it reaches the harness ([security](security-web.md#what-abox-ask-sends)).

## Long tasks and questions

The contract holds the shapes and the routes ([agent-harness@1](../contracts/agent-harness@1/README.md)). This is
what a harness does with them.

**The hand-off.** A task runs across sessions.

- `health.reminder` says where abox's reminder reaches the lead: `tool`, in the result of its next tool call, or
  `turn`, only when the turn ends, as the core's steer. With `turn` the core sets the handoff point at 60% of the
  model's window at most, not 70%.
- `create`'s `handoff.point` is the context, in tokens, at which to remind the lead. Without it the session never
  rotates. The `handoff` op asks a live session to hand off now (`ask`), and `last` marks its last allowed session.
- After each of the lead's tool calls (never a subagent's) the harness adds the reminder to the result when the context
  is at or past the point and at least `MIN_SESSION_TOKENS` (20,000) past the session's first read, or when the core
  asked. A lead that ignores it is reminded every 30,000 tokens.
- The tool is abox's MCP server's `handoff` (`mcp__abox__handoff` on Claude, `abox_handoff` on OpenCode). The harness
  refuses a subagent's call, and one below the point that the core did not ask for. It keeps an accepted call's input,
  returns it in `session`, and refuses the lead's every later tool call. `checkHandoff`
  (`contracts/agent-harness@1/handoff.ts`) is the one check every reader uses. agentd reads the input as untrusted
  text.

**The questions.** `create`'s `handoff.rounds` is the question rounds the task has left.

- The tool is `ask_people` (`mcp__abox__ask_people`, `abox_ask_people`): 1 to 5 questions, each with a `topic`, a
  `question`, a `recommended` answer and up to 4 `options` (`checkQuestions`, in the same file). With no round left it
  is refused. A subagent's call and a second call in one session are refused.
- `session` returns the accepted questions. The call counts as an asked session: the reminder follows the next tool
  call, and `handoff` is allowed below the point.

**The interpreter.** An `ask` with `purpose: "interpret"` is framed with `INTERPRET_INSTRUCTIONS`
(`contracts/agent-harness@1/ask.ts`) in place of abox's own. It asks for one JSON object: an entry in `messages` for
each message (`{i, intent, suggest?}`), and `answers` and `revise` for the batch. agentd asks it with the harness's
small model, else its default, and reads the answer as untrusted text.

**The roles.** `create` takes every role of `ROLES` (`contracts/agent-harness@1/types.ts`). Import the list, and let
the tests create a session for each. The `explorer` is read-only: no write tool, no subagent, no web tool and no abox
tool. The fake (`fakeAgentHarness`) shows each part.

## What an extension gives a harness

An extension's `harness.ID` block holds its `plugins` for the harness ID, and no other harness reads it. A plugin is
`elevated`: the harness runs it as the agents, with what the harness holds, the model providers' keys included. On
Claude a plugin runs as commands (its `hooks` and `mcp_servers` name the package's scripts). OpenCode loads its
`entry`. The doctor imports each `entry` as the agents, and for OpenCode checks that `opencode.jsonc` lists the
plugin's folder. A plugin that calls a service of the box uses its URL. `extensions/hindsight/` shows both forms.

A harness's own profile (`reserved_home`, `env_prefixes`, `session`...) is in its `provides["agent-harness@1"]`
([the keys](https://abox.my/docs/reference/manifest/#provides)). `HarnessExport` (`abox:ext`) types its exports.
No other extension declares anything in a `reserved_home`, and no `agents.env` name starts with an `env_prefixes`
entry. The prefixes may not overlap the core's reserved names. The name `abox` is abox's own MCP server's
([security](security-extensions.md#the-abox-mcp-server)).

## The host call

`cli/internal/ext/hostcall` is the core's only way to call an extension's export outside the extension's ops and services. The call goes through a
`Host`.

- **The command.** The core runs `node TREE/runner/src/extmain.ts export NAME TREE/extensions/ID/main.ts` from the release tree, in the
  extension's folder. The environment is empty except for `PATH`, `TMPDIR` and what the call adds. The request is JSON on stdin,
  and the answer is `{"result": ...}` on stdout. The core keeps the end of stderr (4 KiB). A call has 30 seconds unless
  its caller gives another limit. `catalog` has 70 seconds, or 35 when it asks the online list. As root, a call with the
  network gets `ABOX_CALL_LOOPBACK` (`127.0.0.2`), the address on which it may run a server of its own.
- **The cache** key is made of the extension, the digest of its folder and of what it runs on (the runner's modules and the Node
  binary), the export, the caller's key and the request. The cache lives in memory for the life of the `Host`. With a `CacheKey`
  (the installer and the tests), it also lives in `${TMPDIR:-/tmp}/abox-hostcall.KEY`. That folder is `0700`, belongs to the caller, is never a link and is swept after two hours. **An error is never kept.** `render` and `smoke` (`apply.Box.CallExport`) never have a `CacheKey`, because a render may
  carry option values. The `exports` answers (function names) and the offline `catalog` answers (the model list) hold no
  secret. They are also kept across commands, for a root caller only, in `/var/lib/abox/hostcall-exports/`, as
  `ID.DIGEST.json` and `ID-HASH.DIGEST.json`. The core trusts these files only inside root's own `0700` folder and never
  follows a link. The core asks again when a kept `exports` answer is not a list of names, or a kept `catalog` answer is
  not JSON.
- **The sandbox.** A non-root caller (the client or the tests) runs the command as itself (`Direct`). As root (the apply,
  `config sync` and `provider login`), `Sandboxed` runs the command in a transient unit, `abox-call-ID_EXPORT-RANDOM`, with
  `ext.SandboxCallProfile`. This profile is at least as strict as a data hook's. It allows no network except the online model list's (`Call.Network`),
  and it sets `MemoryMax=2G` and `TasksMax=512`. The environment goes in with `--setenv`, and the request and the answer cross on the pipe. For what the sandbox
  denies and what stays open, see [security](security-extensions.md#the-sandboxed-host-call).

## Where it is in the code

- The host call is in `cli/internal/ext/hostcall/`, and its profile is `ext.SandboxCallProfile`.
- Render, plan, drift, write, smoke: `cli/internal/apply/harnessrender.go`, `harnessfiles.go`, `harnesssmoke.go`.
- The admin tree: `cli/internal/` `ext/contracts.go`, `adminfiles/`, `cmds/harnesscmd/`, `apply/admintree.go`, `configsync/`,
  `life/`, `ops/harnessfiles*.go`.
- OpenCode's exports and admin check: `extensions/opencode/` (`main.ts`, `src/`, `skeletons/`). Its table is
  `extensions/opencode/test/layera.test.ts`.
- The ask: `contracts/agent-harness@1/ask.ts`, `extensions/claude-code/src/ask.ts`, `extensions/opencode/src/ask.ts`. Root's side is
  `cli/internal/ask/` and `cli/internal/ops/ask.go`.
- The stub harness is `cli/internal/ext/testdata/stubharness/`. The bytes it pins are in `cli/testdata/render/` and
  `extensions/opencode/test/render.test.ts`.
