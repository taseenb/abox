# Security of the web UI and `abox ask`

What the web UI, its admin helper and `abox ask` expose, and how each is checked. The accounts and credentials are in
[security](security.md), extensions in [security of extensions](security-extensions.md).

## Run trails and the web UI

agentd writes a masked trail of each run to `~abox/.local/state/abox/trails` (one file a run: steps, tool calls, previews of
500 characters). The web UI (`abox-web.service`) serves them with the ledger, and changes the box through the
[admin helper](#the-web-account-and-the-admin-helper).

### What it adds

- **No new secret.** The web unit loads no credential (`tests/telemetry.test.sh` fails on a `LoadCredential`), so a compromised
  web process yields no stored key, though a key typed in the page or an uploaded `.pem` passes through it
  ([below](#the-web-account-and-the-admin-helper)). What it serves was masked when agentd wrote it (`runner/src/mask.ts`): the
  exact values (of 8 characters or more) of agentd's credentials, every provider key and a repository's plain values, key shapes, secret-looking names with `=` or `:`, three or more
  `NAME=value` lines, `Authorization`/`Bearer` values, JWTs, URL user and password, PEM private keys and `curl -u`. It runs on a
  text's first 64 KiB **before** the preview cut. It does **not** mask a 40-hex commit SHA or other high-entropy strings, or
  `docker login -p X` and `mysql -pX`. **Known gap:** a secret the box does not know and no pattern matches can sit in a
  preview, hence short previews behind a login.
- **No new network exposure.** It listens on `127.0.0.1` only (`IPAddressDeny=any`; the doctor fails on any other), refuses any
  `Host` but loopback (DNS rebinding) and sends no CORS header but on the module scripts of an extension's sandboxed page
  (`Access-Control-Allow-Origin: null`, static only). Its only writes are the helper's operations.

### Login

- `sudo abox web` mints a one-time link, valid 5 minutes and once, carried in the URL fragment (never sent to the server or
  logged). It is a file in `/etc/abox/web/grants/` that only root creates, so an agent cannot mint one. Wrong, used and expired
  links get the same "login failed". Five failures a minute, from anyone, close the door for a minute: an agent can keep the
  admin out, never get in.
- The cookie (`HttpOnly; SameSite=Strict`, 8 hours) goes to every port of `127.0.0.1`, so it is no session alone. Login also
  gives the page a secret it keeps in its own port's storage and never sends; each request, reads included, carries a proof made
  with it. When `abox web` ends, a program may take its port and receive an open page's requests, each good once. A box's program
  on a VM cannot ([the firewall](security.md#the-firewall)). **Close a box's pages before giving its port to another program:** a page
  loaded from there would read the secret. Sessions live in the server's memory; a restart ends them.
- Every response has `nosniff`, `no-referrer`, a CSP allowing no foreign script, style or frame, and `X-Frame-Options: DENY`
  (an extension's page under `/x/` has `SAMEORIGIN` and [its own policy](security-extensions.md#a-page)). Only a hand-off form
  may post to another origin (its own). A `POST` must be JSON, and an `Origin` must be the page's own.

### Ports and files

- **The port is root's.** `abox-web.socket` holds `127.0.0.1:49381` and hands it to the server, so it is never free while the
  server is down (boot, upgrade, crash), or an agent could bind it, serve a page and read the login token from the admin's URL.
  The server serves only a socket on `127.0.0.1` at its port, and exits otherwise. The doctor fails when the socket is missing or
  elsewhere. `abox web disable` stops socket and server: the one window left, the admin's choice.
- **Agents cannot write the UI:** `/opt/abox/web` is root's, or they could ship script into the admin's authenticated page.
- **Who reads the trails:** the agents cannot read the service home (trails, `runs.jsonl`, `state.json`). The web's index is in
  `/var/lib/abox-web` (`0700`), rebuilt if corrupt. The managed policy denies the file tool and `read:` there, to fail fast. What
  is served is still untrusted: bounded, rendered as text under the CSP.

### What a run's drawing shows

Names and counts only, each in its own field, never file contents:

- **A tool call's file:** `read`, `edit`, `write` records have `member` (repository) and `path` from its root, written only for a
  path inside the run's folder in its repositories (`runner/src/run/trail-file.ts`); else, or if masking would replace
  something, no field. Text, never opened. Previews can name any path.
- **A run's files:** while it builds, agentd asks the helper which files changed since the base commit: name,
  added/edited/deleted, lines in and out, 150 at most plus a count; once a run, 96 of the repository's own names plus a count.
  Kept as `files` and `tree` records, not listed in the page's trail. No line or git text. A new file is read to count lines
  (regular, 1 MiB at most, never through a link). git runs with no external diff, text conversion or index write. A name masking
  would replace is only counted. agentd reads the answer as outside data (wrong type or longer list refused; names drawn as
  text).
- **Memory's use:** a `synthetic` record with `source: memory` and its length, never text. No record says what a session keeps.
- **The task:** `status.json` has each run's title (masked like a preview), the triager's description and a project run's
  changeable repositories. The page gets 80 characters of title on one line, drawn as text, and one of five types (other answers
  dropped).
- **Secret requests:** the proxy counts by secret name, binding host (`*.example.com` for a wildcard) and minute, last 10 minutes,
  50 rows. Never a value, path, method, header, size or requester. `/run/abox-secrets-proxy/requests.json` is readable by any
  local account, as are names and hosts in `/etc/abox/proxy/bindings.json`; it goes when the proxy stops. The proxy cannot tell
  processes of an account apart, so a request is drawn at the box's proxy, never in a run's lane.
- **Open sessions:** `/run/abox-sessions` (`root:abox-web`, `0750`) has a file (`0640`) a session with harness, repository or
  project and start time, no folder, title, cost or words; the unit removes it as root when it ends (dropped connections too). The
  server reads these with `O_NOFOLLOW`, 64 KiB at most, fields of the right form, 8 sessions at most.
- **The queue:** waiting threads and repositories, no words of the task.

### The delivered diff

Beside a delivered run's trail, agentd keeps `trails/<run_id>.diff`, the pushed change, made after the secret scan passed on the
same two commits (a refused change is never stored). `maskDiff` applies the trail's rules per line plus the repository's plain
values, masking a whole file when masking changed its line count; at most 1 MiB of `git diff` is read and 256 KiB kept, whole
files only, mode `0640`. The server opens it `O_RDONLY | O_NOFOLLOW`, reads 256 KiB, masks by pattern again (it holds no
credential or repository value) and draws text, never HTML. **The gap is the trail's:** an unknown, unmatched secret stays in the
diff as in the pull request.

## The web account and the admin helper

The web UI changes the box (pause, resume, stop, retry, credentials, models) and is still the least trusted face
([architecture](architecture.md#the-web-ui)).

- **Its own account.** `abox-web`: system, nologin, no home, marker `abox-web-account`. Its unit adds the service group, and the
  files it reads are group-readable (state dir and `trails/` `0750`; `runs.jsonl`, `status.json`, trails and diffs `0640`), and
  nothing else of agentd's: `state.json` and repositories stay the service account's, agents' and person's homes are
  `InaccessiblePaths=`. It writes only `/var/lib/abox-web` and holds no credential. The doctor checks the account and what else
  of the service home it can read; `--fix` removes group and other access.
- **The admin helper** (hidden verb `admin serve`) listens on `/run/abox-admin/socket` (root and the web group, `0660`);
  `Accept=yes` starts one root process per connection (`NoNewPrivileges=yes`, `PrivateTmp=yes`, 30 minutes). It reads the
  caller's pid (`SO_PEERCRED`) and unit (`/proc/PID/cgroup`) and answers **only `abox-web.service`**, refusing any other caller,
  root included, and naming it in the journal. It reads one line of 1 MiB at most, decoded strictly (unknown field, second value or
  bad id refused), runs one operation of the catalog (core's and extensions'), with no shell. An operation with a file name
  accepts only one that passes its own check, never a path outside its folder. Its log holds the operation, never an argument. A
  caller that leaves early (`EPIPE`, `ECONNRESET`) ends it with exit 0.
- **Freshness:** a sensitive operation needs a login of the last 10 minutes:
  - a credential;
  - adding or removing a repository; putting, importing or removing its values;
  - adding, changing, renaming or removing a project;
  - adding or removing a person on the people list (it decides who spends the box's keys);
  - replacing or restoring the configuration, or changing a repository field or a harness admin-tree file (they can reach the
    keys' server or a provider's address);
  - staging, adding, updating, restoring or purging an extension;
  - writing, resetting, restoring or keeping a prompt (every model call carries it);
  - `config.write` and `skills.write` (files into copies root deploys and agents read);
  - an extension operation its manifest marks `sensitive`.

  Limits, model, default harness, standby, `sources.skip`, task verbs (so the approval of a held CI or ownership change too),
  `ext.remove`, `ext.backup` and unmarked extension operations are not: any valid session uses them. The server checks first and the helper again before decoding arguments; a stale
  login is told to open a fresh link (`sudo abox web`).
- **The order of the web's checks,** for `POST /api/ops/<op>`:
  1. JSON content type (415), and an `Origin`, if any, the page's own (403);
  2. session cookie (401);
  3. proof `X-Abox-Proof` (401): HMAC-SHA256 of method, host, address, nonce, `X-Abox-Page`, `X-Abox-Via` and body, keyed by the
     32 random bytes the login gave the page once, compared in constant time, each nonce taken once (409);
  4. the operation in the allow-list (404): the core's operations and `/etc/abox/ext-ops.json`; no callbacks or streams;
  5. for a page's request (`X-Abox-Page`), that the page declares and may ask it (403): its own extension's operations and most
     core reads; a harness's page also its admin files and its subscription provider's key; no page another core write;
  6. for a sensitive one, a fresh login (403 `fresh_login`); for a harness's page, that the provider or harness in the arguments is
     its own (403);
  7. only then the helper.

  A refusal before the helper is **not** audited (the server log names only those refused to an extension's page); the helper
  records what it refuses. It never sees the session, only an 8-hex digest.
- **Keys typed in the page** travel once in one `POST` over the tunnel; the web server keeps nothing. The field is a password
  field, never prefilled, cleared once sent, outside the query cache. An App `.pem` is read into memory only (16 KiB). A GitHub key
  goes from the github extension's page to the broker once, with `github.set_token` or `set_app` (a `secret` argument). The helper
  decodes it straight into its secret type, wipes the request and copies once answered, gives the value on stdin to the operation
  only, which tests it with GitHub and answers `seal`; the helper checks and seals, after GitHub accepts a replacement. A
  provider key is the helper's (`provider.login`), sealed as the CLI does, a replacement probed first. A missing value is named by
  field, never content. No answer, log, audit or probe record carries a value (`/var/lib/abox/probes.json`, root `0600`,
  credential-shaped text "withheld"). An extension's credential is set only with `sudo abox auth set NAME`, never the web.
- **Configuration** changes to `~/.abox/config.json` and the harness admin tree go through the helper as the admin (same owner,
  `0600`), under `config edit`'s lock, the previous kept in `~/.abox/backups/` (last ten). Each is planned and applied only with
  the plan's digest, checked under the apply lock; a changed file is refused, never overwritten. `config.read` holds no secret
  (keys are sealed credentials; a base URL with user and password is refused). A repository's values travel once and are sealed as
  `abox secret set` does.
- **Importing a dotenv file** (`secret.import`, sensitive): the text is a secret all the way, decoded into the secret type, parsed
  on the box by the CLI's parser and wiped (256 KiB). `step: plan` answers names, line numbers and unreadable lines, never a value,
  plus an HMAC-SHA256 of repository and text under a root key (`/var/lib/abox/import.key`, `0600`), so a seen digest cannot test a
  guess. `step: apply` sends the text again; a different text or repository conflicts, and values go through `secret set`'s store
  under the apply lock.
- **Audit:** every write reaching the helper or a CLI verb, refused or not, is one line in `/var/log/abox/admin.jsonl` (root,
  `0640`): time, request id, operation, face, who (login, or session digest), non-secret arguments, outcome, duration
  ([the audit trail](operations.md#the-audit-trail)). It names files, prompts, skills, repositories and fields, never contents or
  values. CLI changes (sync, apply, prompt, values, backup, restore) are lines too; a change accepted from `abox ask` has face
  `ask`. Only root writes it, and the box run records a `-b` client's.
- **agentd's control socket** (`/run/abox-control/socket`) is root's (`root:root`, `0600`, in `0700`); the agents and web account
  cannot connect. systemd holds and hands it to agentd. agentd reads 16 KiB at most with strict keys and takes only `stop`,
  `retry`, `steer`, `status`, `pause`, `resume`, `go`, `skip`, from `cli` or `web` (`start`, `plan` and `answer` come only from a
  source's mention). It serves `GET /tasks`, `/tasks/KEY`, `/tasks/KEY/handoffs[/N]`, `/tasks/KEY/decisions`, and only its loop
  acts. On standby it takes stop, status and skip only.
  - `skip` names no task: it drops every source's cursor, so comments made on standby are never read. It is the admin's act
    (`sudo abox standby skip`, `standby off --skip`, or the web's **Skip**), audited as `sources.skip`.
  - A `go` from the box approves only what waits: a plan, a phase gate, or a held change before its push (`change`, the id the
    admin read, so a change made since is not approved). Or it takes a waiting round's recommended answers. It is refused on
    others. A plan's options: budget (whole dollars 1 to 500) and `gates`. A `resume` may carry a budget (1 to 100). The admin's approval is as a listed person's `/abox go` is that person's.
- **A steer is untrusted text:** a person's `/abox` text, admin's `abox steer`, web's **Steer**, retry message or resume
  direction reaches agents as data from a maintainer, never a change of abox's rules; 4,000 characters, 20 a task, admin's marked.
  The audit names task or run, and the `control` ledger line verb, way, person, answer and reason; neither holds the text.

### Several boxes

The client's switch service (while a foreground `abox web` runs) is a loopback HTTP server on a random port with a 32-byte token
in the page's fragment.

- It answers `GET /switch/<token>/<box>` and `/fresh/<token>/<box>` for registered boxes, and `/boxes/<token>/<from>`,
  `/remove/<token>/<from>/<box>`, `/purge/<token>/<from>/<box>`. It refuses a request whose `Sec-Fetch-Mode` is not `navigate`,
  compares the token in constant time and redirects. The token is never in the opener's arguments.
- **A box's page cannot remove a box or delete data:** its links only open a question on the service's page; a `GET` changes
  nothing; the `POST` answer must come from that page (`Origin`, `Sec-Fetch-Site: same-origin`, a one-use value valid 5
  minutes). The page cannot be framed, and the way back carries no login grant.
- **What a page learns of other boxes:** the link names them, which answered and when, and whose data this computer keeps; its
  policy still lets it talk only to its own box. The client checks a box by reading the SSH port's first line and sending nothing.
- **The page of all the boxes** (`abox web`, several boxes, none named) is served by the client at `/all/` from files in the
  `abox` binary. It has no box login and no route that changes one; a press on a box follows a switch link to its own page and
  login.
  - `GET /all/state` wants the exact `Host`, `Sec-Fetch-Site: same-origin` and a 32-byte token of its own (`X-Abox-Token`). No
    CORS header and no cookie (cookies do not separate ports), so another site, a name pointed at `127.0.0.1` or a box's own page
    gets nothing, and another account has no token. `Cross-Origin-Opener-Policy: same-origin`, not framable, no inline script or
    other origin.
  - A box says names, states and counts only: repositories, projects, each run's phase, type and roles, sessions' harness, queue
    length and day's spend. No title, link, path, branch, model or run cost. `box.glance` is a read for a client (`admin op`)
    only, never the box's web server or a page.
  - A box's words are outside data: 65 KiB a line at most, known fields of name, state or time form within list limits,
    rewritten; a longer or other line ends the read. Text is drawn as text.
  - One box learns nothing of another: the question is the same for all.
  - It asks nobody: ssh in batch mode (no passphrase or new host key), a sudo password only if already known, else "not read yet"
    and a press asks in the terminal.
  - It ends itself: reads go on only while the page is visible and asks, end 20 s after its last question, stop after 15 idle
    minutes; a box silent 15 s is drawn as an outline; when the page stops it says so.

## The hidden verb `admin op`

A client asks box operations through `admin op NAME` (`abox -b BOX ask`). Root only, under sudo; one JSON line of arguments on
stdin, decoded strictly and wiped; it runs the helper's catalog with the CLI's audit line (`via` `cli`, or `ask` for a proposed
change), refuses callbacks and test-only operations, and never prompts.

## Streams and the journal

The web's Logs and Doctor use the reads `journal.read`, `journal.follow`, `logs.list`, `logs.read` and `doctor.report`: root,
not sensitive, not audited.

- **A stream is a read.** `journal.follow` and `abox.ask_stream` stream. The journal's ends after 25 minutes or with its login.
  4 streams at most, 2 per login. It is a `GET` with cookie and proof, cross-site refused (`Sec-Fetch-Site`).
  `abox.ask_stream` is a `POST`, checked as a write (JSON type, matching `Origin`, cookie and proof 401, same-site 403,
  an extension's page 403, a JSON object of 64 KiB at most: 413, 400); a `GET` is 405, so a question is never in an address and
  nothing reconnects to re-ask. A logout ends streams. `admin op` writes events as lines.
- **The journal is masked in the helper:** `cli/internal/mask` masks message and identifier with `runner/src/mask.ts`'s patterns
  (one fixture, `cli/testdata/mask-vectors.json`): the first 16 KiB, cleaned for a terminal, then cut at 4096 bytes, so server and
  page see only masked lines. A bare value with no shape or name passes, and as journald writes one line an entry, the
  three-`.env`-lines rule does not apply to a printed `.env`. `sudo abox journal` is unmasked, as root reads it. The proxy's and
  helper's own lines carry counts, names, hosts and ids, never a value. `logs.read` opens `/var/log/abox` as an `os.Root` (no
  name leaves it, no link followed), takes only a name `logs.list` answers and masks the whole text.
- **Nothing of a request reaches `journalctl` but checked values.** Units are a fixed list: each harness's, agentd, web,
  `abox-secrets-proxy.*`, `abox-admin@*.service`, `abox-gateway.*`, and sessions' `abox-dev-*`. `sudo abox journal --ext ID`
  (root, CLI) reads one installed extension's units (services, sockets, transient hook, op, export and check units, user units
  pinned to the agents' `_UID`) by abox's own matches, never another account's lines, words of the request or a pattern over other
  extensions. A cursor is checked for shape and length first.

## What `abox ask` sends

`abox ask` sends a question and a context to the abox agent's model, so that model's provider reads both. The root operation
`abox.ask_stream` (`abox ask` and the web's Ask) builds the context on the box,
read-only (`cli/internal/ops/ask.go`, `cli/internal/ask`):

- **The skills:** the binary's `abox` skill with its command and configuration references and, when the question names extensions (`extension`, `hook`,
  `page`, `service`, …) or `--ext` is given, the extension developer's skill as `abox skills export` writes it. All release
  text; the box's skills store is not read.
- **The box's facts,** each an allow-listed field read by a typed accessor: abox's version; the harness's id and how its runs
  sign in (a phrase, with ids of providers that hold a key); each slot and role's model (past `box.ValidModelRef` and the mask);
  each extension's id, version, state and whether outside; each repository's `OWNER/REPO` and whether disabled; the limit
  numbers and stall nudge; the states of the harness, agentd and web units (one `systemctl show`); the last doctor run's time;
  standby; and the `[warn]` and `[fail]` lines of the last stored doctor log, cut and masked (`cli/internal/mask`). Bounds:
  100 entries, 40 doctor lines of 240 bytes, 32 KiB for the box's part, with the omitted counted. **No credential or value, no
  provider setting, extension option, repository command or value, `status.json`, run trail or journal.** It does not call
  `diag.Collect` (that writes the catalog). `TestTheContextHoldsTheFactsAndNoSecret` plants a secret in every field a fact
  could read and fails if one reaches the context.
- **The client's facts,** if it asks: abox version, system, box names and the box asked, each a plain word of 64 characters at
  most (64 boxes at most) or the request is refused. From the web UI (`via: web`, no client facts) a fixed text says it was
  asked there and what its pages do. No fact about the browser is sent.

The context is 256 KiB at most; past that, skill references go (last first), never a `SKILL.md`. The question is never on a
command line: from a client it is one JSON line on the hidden `admin op abox.ask_stream`. The audit line holds the model and
cost (or `unpriced`), the count of masked values and the count of proposals. It never holds the question, context or answer.

**A value that looks like a key is masked,** on the client (or in the browser) before the question leaves, and again on the box.
The shapes: a PEM or PGP private key block; a run after `sk-` (`sk-ant-`, `sk-proj-`), `gsk_`, `xai-`, `hf_`, `pplx-`,
`ghp_`, `gho_`, `ghu_`, `ghs_`, `ghr_`, `github_pat_`, `glpat-`, `xoxb-`, `xoxp-`, `xoxa-`, `xoxr-`, `xoxs-`, `sk_live_`,
`rk_live_`, `AKIA` or `AIza`, long enough that prose never matches. A key glued to a name by `_` is masked too, and each becomes
`[masked]`. An AWS secret
access key (40 characters, no prefix) is masked only right after its name (`aws_secret_access_key`, `AWS_SECRET_ACCESS_KEY`,
`SecretAccessKey`, then `=` or `:`) or after an `AKIA` id; a lone commit id is not. `cli/internal/mask/question.go` is the
list; `web/src/lib/mask.ts` is written from it and a test keeps them equal.

**The streamed answer is masked on the box** (`mask.Stream`) however the harness splits it: what is sent is always
`mask.Text` of the text so far. A `name=value` line is sent when it ends, a PEM block at its END line, `KEY=` lines when there
are three or the answer ends (tests split short vectors at every byte). The answer ends with a count of masked values, and
`--json` has it as `masked`.

**This is a net for a pasted key, not a promise.** A password or an unlisted token shape is sent as typed.

**A cancelled question stops.** Ctrl-C, the web's Stop or Clear, a sign-out or a closed tab end the harness's turn (a sign-out
from any tab cancels that session's questions; an expired session ends at the next piece or within 15 s; closing the panel does
not, it keeps the thread). Claude's query is aborted; OpenCode gets `session.interrupt` and the session removed. Then the next
question is not refused as busy. A client's Ctrl-C ends ssh without signalling the box, so the hidden `admin op` writes a space
a second (a beat line for a stream) and cancels when the write fails. The stream is `POST /api/stream/abox.ask_stream`, with
session, proof and matching `Origin`; a sign-out ends it. The audit outcome is `cancelled`.

### The session that answers

It is not a run's. The harness's `ask` ([harness drivers](harness-drivers.md#the-ask)) gives it **no tool and no subagent**, one
turn, an empty private folder (`0700`) and no kept session; a tool call is refused. So a prompt injected through the question or
a fact (a repository name, an extension id) can change the answer's words and nothing else.

- **Claude's ask** reads no settings source and has no tool, MCP server or hook, in a folder made and removed for the question.
  Its system prompt is the ask's instructions and context. Nothing from a run reaches it; the managed deny list and locks do.
- **OpenCode's ask** is its hidden `ask` agent (denies every action) in a second `opencode serve` of the harness's unit
  (`127.0.0.1:49385`), started on the first question and stopped after 10 idle minutes. Its configuration
  (`/etc/abox/opencode/ask/`) has no instructions, skills, plugins or MCP servers. It works in one private folder per box
  (`ask/question`), emptied before and after each ask; a link put there is removed, never followed. It still reads the
  instruction files of that folder's parent directories (abox writes none) and OpenCode's built-in plugins, which the provider
  reads too. About 500 MB while running.

A test per harness pins what each ask is sent; Memory is off for both. A person reads the answer; abox runs nothing it says
unless the admin applies a [proposal](#what-an-answer-proposes). **The answer is the harness's text**, and the harness runs as
the agents, so a compromised run can write the whole answer: **check a command before you run it, most of all as root.** The web
draws it as elements with no raw HTML (`web/src/lib/markdown.tsx`); a link is an element only for `http` or `https`, with
`rel="noopener noreferrer"`.

Bounds: question 4,000 characters, one question per harness at a time, 120 s. Claude runs with
`CLAUDE_CODE_MAX_OUTPUT_TOKENS` 4096; an answer over 64 KiB is cut (OpenCode 2.4 has no output limit of its own). The ask's
instructions keep it to abox's subjects and short. Cost is the harness's estimate, not counted in run budgets. abox's refusals
are `refused` (403 in the web): no harness, not answering within 5 s, signed out, no model or one it cannot run, another
question in flight. An empty or too long question is a 400. `failed` (502, CLI exit 1): no answer in time, provider error,
empty answer, a tried tool, or OpenCode's ask server not starting.

### What an answer proposes

**A proposal is offered, never applied by being read.** A code block that holds one abox command alone (`ext add ID [--model
REF]`, `model set [default|small|abox] REF [--harness ID]`, `model set --role ROLE REF`, `model set … --clear`,
`harness default ID`, `repos add OWNER/REPO [--base B] [--setup CMD]… [--test CMD]…`), or a skill's whole `SKILL.md`, front
matter first, is read on the box as a proposal (`cli/internal/ops/propose.go`), at most three an answer, in `abox.ask_stream`'s
last event (`proposals`).

- The CLI's parser turns a command into its operation's arguments with only the flags above declared. Outside quotes a shell
  expansion (`$`, backtick), operator (`;`, `|`, `&`, `<`, `>`, parenthesis, brace), glob or continued line refuses the block,
  as do a `-b` that names another box than the one asked and any other flag (but `-v`). In single quotes text is plain; in double quotes too, except `$`, backtick or `!`.
- A proposal of `repos add` can hold any setup or test command (`--setup 'npm ci && npm test'`), which the agents run. **Read
  them in the plan before you apply.**
- A proposal never carries `--yes`, `--allow-root-equivalent`, a digest, staged tree, `--set`, secret or key file. A skill is
  checked by `skills.Check` and stored with source `abox ask`.
- **In the CLI** the proposals are listed. Without a terminal it prints the commands. On a terminal the admin picks by number
  (none by default); each is planned (a skill's plan is each file's text or the diff against the stored one) and applied only
  after `Apply this change? [y/N]`. There is no `--yes`. A root-equivalent extension is never added from an answer: `ext.add`
  refuses at plan and names the `ext add` to run; a root-equivalent or refused consent ends the offer. Every string is cleaned
  before drawn.
- **In the web** each has **Review**, the operation's own dialog (plan first, apply only on **Apply**, the same fresh login and
  consent rules; no Apply for root-equivalent or refused extensions). The browser draws words as text. Plan and apply carry
  `X-Abox-Via: ask`, taken only on `POST /api/ops/<op>`, only the value `ask`, only for an operation the allow-list marks
  `proposed` (`ext.add`, `model.set`, `harness.default`, `repos.add`, `skills.write`) and never with `X-Abox-Page`; any other
  use there is a 400 (`/api/stream/` ignores the header). It sets `actor.ask`.
- On the box, a request marked `ask` for any other operation is refused, from the web, `admin op --ask` and in process. Audit
  lines say `via: "ask"` with the admin as actor. **The mark only labels; it grants nothing:** the operation still needs
  session, proof, fresh login and plan digest.
