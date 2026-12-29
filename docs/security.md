# Security

What abox protects, how, and where it stops. Extensions, contracts and the `abox` MCP server are in
[security of extensions](security-extensions.md), and the web UI, its admin helper and `abox ask` in
[security of the web UI](security-web.md). Every limit that is named here is known and accepted.

## Non-negotiable secrets contract

A secret is any API key, access token, password, private key, sealed credential, or environment variable that carries one.

- Never read, print, echo, `cat`, `grep`, dump, decode, decrypt, or copy a secret value. This includes `env`/`printenv`,
  `/proc/*/environ`, `/run/credentials/**`, `/etc/credstore.encrypted/**`, `*.env*`, `~/.ssh/**`, shell history, and any
  command whose output might contain a secret.
- Never ask a human to reveal, paste, or decrypt a secret into a conversation.
- Use secrets only through tools that consume them internally: a CLI that reads its own credential store or
  `$CREDENTIALS_DIRECTORY`, or code that passes the value to a client in-process. The value must never cross a prompt, a
  command line, a log line, a file abox writes, or a chat message.

The agents get the same contract from `config/agents/AGENTS.md`. Claude's service adds it to the system prompt of each run.
OpenCode reads it from `/etc/abox/opencode/AGENTS.md`, which root owns.

## Credential handling

The exposure that matters is the **coding model** reading a secret: the value would reach the model provider and could land in
code, logs or a pull request. **The primary control is the account.** The coder runs as an account of its own
([the agents' account](#the-agents-account)), which cannot read agentd's credentials, files or process environments. Both
harnesses' managed policies deny reads of `/run/credentials` (OpenCode's also the common shell readers of it) as defence in
depth. abox strips the credential variables from agentd's git, from a repository's setup and test commands and from the
agents' shell commands. **None of this keeps a harness's own provider keys from an agent that looks for them**, because the
harness runs as the agents' account.

### Sealing and transport

- `systemd-creds` seals with TPM2 when there is one, else with the host key.
- A value from the hidden prompt, `--secret-file PATH|-` or the installer's `--credential NAME=PATH|-` is held in a type that
  cannot be printed, logged or encoded. It goes to `systemd-creds encrypt` on standard input, never in argv, a file abox
  writes or a log.
- **The exception** is a key typed in a terminal form's masked field (`abox provider login`, `abox auth set`,
  `abox secret set`). Until the form closes it is ordinary memory, which cannot be wiped and keeps its bytes until the
  runtime frees them. The field shows and writes it nowhere. A value from a file or standard input is protected from the read.
- With `abox -b BOX`, the client reads the secret file itself and sends the bytes on the remote command's standard input
  after sudo's password line, so neither path nor value is on the ssh command line. A client sends one secret a call,
  refuses a second, and refuses a secret flag after `--` (the box would read that file). No other words are rewritten.
- Scripts that seal or probe a secret use `umask 077` and private temporary files and never print it.

### The sudo password

The password reaches only sudo.

- **When to ask.** The client reads the sudoers entry that matches the command's exact words (`sudo -n -ll COMMAND`, or
  sudo's whole listing for sudo-rs and C sudo 1.9.9) and skips the password only for an entry that runs as root or ALL with
  `!authenticate` over that command.
- **How it travels.** The client checks it with `sudo -S -v` and sends it as a line before the command's input. The box's
  shell reads that line, hands it to `sudo -v` and runs the command with `sudo -n`, which never reads standard input. Under
  every sudoers shape (`scripts/dev/sudo-shapes.sh`) the command reads only what follows the line. A wrong "no password"
  fails in `sudo -n`; a wrong "ask" checks a password and never passes it on. sudo-rs rejects a `Defaults!CMD
  !authenticate` rule and a glob in the middle of arguments, and C sudo does not list the former, so the client asks. With
  `timestamp_timeout=0`, a command that needs a password fails without a terminal, and in a terminal session asks again on
  the box's terminal.
- **A command on the box's terminal** (`abox ext add`, `abox config edit`, …) gets the password through a FIFO, not sudo's
  prompt. A second session of the same ssh connection makes `abox-sudo-<random token>/pw` in a new `0700` directory of the
  user's runtime directory (`$XDG_RUNTIME_DIR`, else `~/.cache`), writes the password and waits at most 10 s for the read.
  The terminal session opens the FIFO, removes the directory and gives the password to `sudo -S -v`. The password is never
  in a file, a variable or a command line on the box.

**A remembered password** is held by the user's own process, the sudo agent ([client](client.md#remembering-the-sudo-password)
says how long, and how to forget):

- **Who can ask:** it listens on `sudo-agent.sock` (`0600`) in the `0700` directory of the SSH control sockets. Agent and
  client refuse a directory that is not yours, is a link or is open to others. One bounded request a connection, from a peer
  of its own uid only (`SO_PEERCRED` on Linux, `LOCAL_PEERCRED` on macOS).
- **Which box gets it:** kept under the box's name and destination (`user@host:port`), so a renamed or repointed box never
  gets another's password.
- **Its memory:** 16 passwords at most, in a small locked region outside the Go heap (not swapped, and left out of a core
  file on Linux with `MADV_DONTDUMP`). The rest is not locked (`mlockall` can fail the Go runtime's later mappings). The agent
  sets no core file and refuses debuggers (`PT_DENY_ATTACH`, `PR_SET_DUMPABLE 0`).
- **Best effort:** if the system refuses a protection, the agent still remembers. With a low `ulimit -l`, unencrypted Linux
  swap could then hold a password. macOS encrypts its swap.
- **Its end:** the limit counts wall-clock time, asleep included. The agent overwrites a password with zeros when it forgets
  it or exits, and exits once it holds nothing or its socket is gone.

Any program that runs as you can ask the agent for a password ([residual risks](#residual-risks)).

### Stored credentials

- **Files are private by default.** A transient unit of abox runs with `UMask=0077` unless it sets its own mask (systemd's
  default `0022` would let others read), and so do extension data hooks and services. A hook opens what it shares itself.
- **A probe decrypts exactly one credential** in a transient unit (`abox probe llm`: pass or fail only). The key stays in the
  probe's process, in the `Authorization` header (no `curl`), never an argument or a child's environment. The doctor asks the
  harness on its `agent-harness@1` socket and holds no harness credential. The github extension's `test` operation tests
  GitHub's.
- **Sealed files** are namespaced and carry provenance, so shared or adopted credentials are never deleted.
- `opencode_server_password` is generated when the `opencode` extension is added, never prompted for or written plain. Only
  `abox-opencode.service` loads it (agentd holds none). It is `[MASKED]` in every answer of the extension's server, never in
  argv, a log or a status message.
- **Rotation:** a new provider key is sealed to a staged file and probed, and only then replaces the live one; a failed probe
  keeps the old. **Untested replacements:** a provider whose API abox cannot test (abox says so), `abox provider login
  --no-test`, and `sudo abox auth set NAME` for another extension's credential. GitHub's are tested first (below).
- abox never decrypts a credential to seal it again. No script calls `systemd-creds decrypt` (`tests/secrets.test.sh` fails
  on it, and on `decrypt` in Go). In Go a secret leaves its type only in `cli/internal/secret` and `cli/internal/sys`, and its
  reader only feeds a child's standard input (`cli/internal/layers`).
- **GitHub's credentials belong to the extension alone.** Its service loads `github_token` (token mode) or `github_app_key`
  (App mode); the chassis (abox's Go program) keeps no copy and mints no token. Besides the service only the extension's admin
  operations read them, running as the extension with the credentials each lists. `set_token` and `set_app` test a candidate
  against GitHub before sealing. `abox auth set` refuses both and names the testing command (`sudo abox github token`,
  `sudo abox github app`). **The installer's `--credential` seals without this test.** The service loads one only once sealed
  and starts without one; anything that needs GitHub then answers `auth` with the command that seals one.
- **A credential made for data** (`unless_data`: Memory's database password) is generated only while the data is absent and
  never replaced under it. If kept data lost its sealed copy, give the known value (`sudo abox auth set NAME`).

### Where credentials go

- **Child environments** strip `GH_TOKEN`, `GITHUB_TOKEN`, `GH_ENTERPRISE_TOKEN`, `CREDENTIALS_DIRECTORY`, the providers' key
  variables and the prefixes a harness or repository host declares (`env_prefixes`; GitHub declares none), and force
  telemetry off.
- **agentd** and `abox run` load no GitHub credential in either mode. agentd loads the provider keys in use only to remove
  their values from what it publishes. For each git operation the repository host hands agentd a credential, which agentd
  puts in git's environment: an installation token for one repository, valid an hour, in App mode; the token itself in token
  mode. agentd keeps it in memory to redact it (an App token until an hour past expiry, a personal access token as long as it
  runs). The git gateway asks the same way and sends it only in the `Authorization` header of the request it forwards. App
  mode is recommended: nothing long-lived passes through agentd.
- **OpenCode** holds a provider key (sealed per provider, `provider_<id>`) only for a provider that a model uses, and never
  the GitHub token. Its own credential store (a `0600` SQLite file with plain-JSON keys) is deliberately unused, so its OAuth
  and subscription sign-ins are unsupported. An extension's service gets only its model's key.
- **The provider keys and server password live in the server process** (the agents' account), but **the agents' shell
  commands do not get them.** abox's plugin `abox-repo-env` removes from every shell command's environment each variable that
  `provider-env` names, `OPENCODE_SERVER_PASSWORD`, `OPENCODE_PASSWORD` and `CREDENTIALS_DIRECTORY`. An extension's MCP server
  (`agents.mcp_servers`, and a Claude Code plugin's server and hooks) starts with each unset (`/usr/bin/env -u`).
- **Not covered:** a command that reads the server process's environment (`/proc/<pid>/environ`, same account); processes
  OpenCode starts without a shell (language servers, formatters, an MCP server of the admin's own OpenCode files); a
  client's terminal (`/api/shell`, which needs the server password); an OpenCode plugin, which runs inside the server. So a
  tool that defeats the managed policies could read **every** provider key that the models use. This risk is accepted for a
  trusted, isolated box.

## The GitHub App

The box can act as its own GitHub App instead of with a token ([operations](operations.md#the-github-app)). The App's key
mints tokens for every repository where the App is installed and does not expire, so it is kept further from the agents than
a token.

- **The key is out of agentd's reach.** `github_app_key` (id and key, one sealed credential) is loaded only by
  `abox-github.service` (a dynamic user that no other process shares) and the extension's admin operations, short transient
  units that run as the extension with only the credentials each lists (`set_app` lists none: the candidate key is a secret
  argument on stdin). No unit or command of the chassis mints tokens or reads the key. The service is long-running: it signs
  the JWT itself, mints each token narrowed by repository and use, caches it until five minutes before expiry and redacts
  every token, JWT and key from its log.
- **Only agentd and the git gateway may ask for a credential.** The `repo-host@1` socket is `root:abox-repo-host-1`, `0660`;
  root opens it, both run as the service account and are in the group, and neither the agents' nor the person's account is.
  Root's commands ask only for reads (`health`, `repos`, `repo`, `access`, `remote`, `files`, `checks`). The Go method for
  `POST /repo/credential` serves the gateway only (`cli/internal/sys/repohostwrite.go`). agentd and the gateway ask only for
  configured repositories.
- **Tokens are narrowed** to one repository and one use: `api` (metadata and contents read, issues and pull requests write),
  `git` for a push (contents write, plus workflows only when the installation granted it), `read` for a clone or fetch. One
  other token covers every repository of an installation, reads only metadata and never leaves the extension. Tokens live
  about an hour. `api` tokens stay in the extension, never on disk or in agentd. agentd or the gateway asks for a `git` or
  `read` token before each network operation and gets the cached one while it has over five minutes left, unless the asker
  says GitHub refused it. agentd keeps it in memory only and, until an hour past expiry, redacts it by exact value (and the
  `ghs_` pattern) from logs, the ledger, trails, comments, pull request text and the scan of added lines.
- **An App made from the page never shows its key to the browser.** **Create an App** starts `github.app_begin` (a login of
  the last 10 minutes), a [hand-off](security-extensions.md#admin-operations) that answers GitHub's App manifest form and
  `keep` (the owner of the box's repositories, and whether the App may push workflows). The callback `github.app_convert`
  runs as the extension and reads only the App's id, slug, owner and key, never GitHub's client or webhook secret. It
  **refuses a wrong owner**: an App made under another account than `keep` names, or made when `keep` names none (a private
  App installs only on its owner), seals nothing. It answers `seal: {github_app_key}` and `set: {auth: app}`, which the root
  helper checks against the manifest before sealing. Only GitHub's one-time code passes through the browser and web server.
  **A key you upload is different:** the page's **Add App key** and **Replace key** send the `.pem` text through the browser
  and web server to `github.set_app`, which tests and seals it. To keep it off both, use
  `abox github app --app-id N --key KEY.pem`.
- A box in App mode with a sealed key refuses `app_begin`, and a conversion that arrives after the switch, unless GitHub
  rejects that key; when GitHub does not answer, it refuses too. So a new key never silently replaces the one in use. The
  callback logs its outcome and never its query, and only the session that began the flow can read it. The test endpoint
  `ABOX_GITHUB_API` is accepted only on `127.0.0.1`.
- **Least privilege.** The doctor fails an App that lacks a permission, and warns about extra permissions, subscribed events
  (a webhook) and repositories the installations reach beyond the configuration.
- **agentd's ways to a token are closed.** A repository's setup and test commands, and git filters that run while agentd
  stages, can neither ask for a token nor (on a token box) read it, as they don't share agentd's account. The service runs no
  program for GitHub (Node's `fetch`, token in the `Authorization` header only). The git that agentd or a clone runs reads no
  account configuration, has no `GH_TOKEN`, never runs a program from a directory in the service account's home, and has hooks
  and fsmonitor off. Every diff agentd reads ignores external diff programs and textconv drivers. git's credential comes from
  the [repository host](agentd.md#git-through-the-repo-host), asked before each clone, fetch and push, and is in git's
  environment for that one command (`ABOX_GIT_USERNAME`, `ABOX_GIT_PASSWORD`): never an argument, another child's variable,
  or used to stage, diff or commit. git sends it only to the repository's own `https://` remote with no user or password (the
  workspace helper refuses any other); fetch and push name that URL, not `origin`, the credential helper answers for it alone,
  certificate checks are forced on and the system's CAs pinned.

## The agents' account

The harnesses (Claude's service, the OpenCode server) and every tool their agents run use `abox-agent`. agentd and the git
gateway run as the service account (`abox`), the web UI as `abox-web`
([the web account](security-web.md#the-web-account-and-the-admin-helper)), and the person as `abox-dev`.

- **The service and agents' accounts share nothing on disk.** Each home is `0750` with its own group, neither account is in
  the other's, and no ACL or `safe.directory` links them. Each side's units cannot see the other's home
  (`InaccessiblePaths=`). The agents hold no GitHub credential, are in no group of the extension's sockets and cannot read
  agentd's credentials or process environments (another uid, and units hide others' processes). Command lines are visible to
  every local user, but no token is ever on one.
- **agentd's git runs only in its own bare repositories** (`~abox/repos/<owner>__<repo>.git`), never where agents can write,
  so no hook, filter, diff driver, `fsmonitor` or `url.*.insteadOf` of theirs runs in agentd or steers its fetch and push.
  Agents work in their own clones (`~abox-agent/workspace/<owner>__<repo>`) with worktrees beside them (`<owner>__<repo>@k`
  for a repository's slot, `project.NAME@k` for a project's, one worktree per member). **A worktree is not a boundary:** every
  slot is the same account, shares the clone's objects and refs and can read and write the other slots. A repository's runs
  trust each other, as a run's subagents do.
- **The workspace helper is the only way across.** `abox-workspace.socket` (the service account's alone) starts one
  `abox-workspace@.service` a request, as the agents, with no credential. agentd sends a git bundle and gets the change back
  as a one-commit bundle. It reads the bundle's header itself and indexes its pack with `git index-pack --strict` within ten
  minutes, refusing a wrong parent, another ref, a malformed object, a bundle over 512 MiB, a file over 100 MiB or a change
  for which git asks more than 256 MiB at once. agentd checks these itself because the helper runs as the agents. Setup and
  test commands run in the helper's instance (no credential, no provider socket, no harness's files). A slot is 0 to 3 and a
  slug with `@` is refused, so a slot's directory comes only from a valid slug or project and slot.
- **The tree agentd pushes is the tree it scanned.** agentd diffs the export in its own repository (no rename detection,
  unquoted paths, every added line read as text, a cut diff refused) and commits the exported tree itself
  (`git commit-tree`), so what a test stages or commits later never reaches the push. It reads the project's `AGENTS.md`
  from its own repository, never through a link.
- **A person approves a security-sensitive change before the push.** When the change touches a CI or ownership file
  (`run/policy.ts`: the core's list and the repo host's `protected`) or adds a symbolic link where CI is read, agentd pushes
  nothing, keeps the commit in its own repository and waits (`daemon/pushwait.ts`). A listed person's literal `PREFIX go`, or
  an admin's `abox tasks go` or web button, approves; no model's reading of a message does. An approval is for one change: a
  comment older than the question (or than the plan or questions it approves) is refused, and the box's approval names the
  change by an id made from its commits and files (`changeId`). agentd then pushes that commit only, after another secret
  scan. The files' diff on the thread is masked, and left out (the question says so) when it names another repository of the
  box, holds a run's id or looks like a secret. In a project, a file that appears after another member was pushed waits too. A
  secret in the change blocks the run, and nobody can approve it.
- **The approval does not cover** the tests and build scripts that a branch's CI runs: agents change those without waiting.
  Whatever a branch build reaches, a run's change can reach. Keep deployment keys and other strong secrets out of branch
  builds.

**What stays open.** The harness's server runs as the agents, so they can read the provider keys and server password from its process, change
what it tells agentd (session data included) and stop it and answer on its port themselves. So run costs and budgets rest on
what the server reports (agentd treats every answer as untrusted text). Setup and test commands are theirs to change: a
quality gate, not a security one (the security gates are the scan, the approval of CI and ownership files and human review). Objects of a refused
export stay in agentd's repository until git's garbage collection and are never pushed. An app an agent starts runs as the
agents and is sandboxed only as far as that account is. The real boundary is that the service account's home is `0750` and the
agents are not in its group, which the doctor checks.

**A run's builders' model is the agents' to change.** OpenCode's agent files pin each subagent's model, so the extension keeps
a run's override in `abox-run-models.json` beside OpenCode's database in the agents' home, and abox's plugin gives it to the
builders' `subagent` calls. An agent can rewrite it, other runs' entries included, as it can name a model in its own call.
That widens no right: same account, same keys, and the cost follows OpenCode's cost table. No store would hold: the
extension's service, the server and every agent command are one account in one unit, so any channel the plugin reads is
theirs too.

## The Claude harness

Claude is the `claude-code` extension. Like OpenCode it serves `agent-harness@1` as the agents (unit
`abox-claude-code.service`, same sandbox), and a box may hold both. Its SDK and `claude` binary are pinned npm tarballs,
checked by sha512 before unpacking into `/opt/abox/claude-code/`, never patched or self-updating (`DISABLE_AUTOUPDATER`), with
no telemetry or non-essential traffic.

### The wall between harnesses

Both harnesses run as the agents, so the wall is paths, mounts and groups, not accounts. It covers every process the agents
run for one harness or none: each harness's units and person's sessions; the workspace helper; the agents' user manager
(`user@UID.service`) and all it starts (`systemd-run --user`, user services, their containers); and the import of an
extension's plugin, which `abox doctor` and the engine run as the agents.

- **Paths.** A harness's units hide the other harnesses' reserved home, data folders, Memory folder and `/run/ID`
  (`InaccessiblePaths=`). The helper, user manager and a plugin import staged for its swap belong to no harness and hide all.
  A plugin's import hides what its harness's units hide. A unit hides only a path that exists when it starts, so install,
  upgrade and `ext add` make every release harness's home folders (`0700`) first, and `tmpfiles.d` makes each `/run/ID` at
  boot. `ext remove` empties a harness's `/run/ID` and keeps it, or the wall would lift in the other running units.
- **Credentials.** Each unit sees an empty, read-only `/run/credentials` with only its own folder mounted back, so another
  harness's folder that comes and goes while it runs never shows.
- **Groups.** A harness's units and its plugin import run in group `abox-harness-ID` (agents' group supplementary). The kernel
  lets a process read another's `/proc/PID/root` and `environ` only when uid and gid all match, and `ProtectProc=invisible`
  hides the rest. So one harness's tools neither see the other's processes nor reach its files or environment through them.
  The import of a harness's plugin shares its ids, so it sees the harness's processes, their environment and credentials
  folder: the harness's own trust, not an escalation. A plugin inside two harnesses' folders is the innermost one's.

**The user manager's wall** is a drop-in, `/etc/systemd/system/user@UID.service.d/abox-wall.conf`, written by install and
upgrade before linger starts the manager. A running manager restarts when they changed the drop-in's text, or when systemd
says it lacks it (started before it, or not read in), so a failed restart is retried at the next upgrade. When systemd's
answer cannot say (failed query, no state or start time), nothing restarts and upgrade and doctor warn. A restart stops the
agents' user services and containers; only a container with a restart policy starts again. The import runs in a transient unit
(`systemd-run`), not `runuser`. The drop-in also hides `/var/spool/cron`: the manager keeps setuid and setgid programs
(rootless Docker needs them), so a process could otherwise run `crontab` or `at`, and cron would run the job outside the wall.
A spool that appears after the manager started (cron installed later) is hidden from its next start.

With two harnesses, the doctor checks `ID isolation`, `workspace helper isolation` and `user manager isolation` (spool line and
drop-in; a warning when systemd cannot say). `tests/privileged.test.sh` starts OpenCode's unit, then Claude's, and probes as
each unit's own process: OpenCode's unit, the helper, the user manager (with a control run without the drop-in that must read
Claude's sign-in) and a plugin import all fail to read Claude's home paths, `/proc/PID/root`, `/proc/PID/environ` and
`/run/claude-code`, also after Claude's unit restarts. The manager's units also fail to list cron's spool. The suite's
containers give no credentials folder, so that part is proven on a real box by the release's smoke.

**The limits:** it is one account, so the wall is not an account boundary.

- The rest of the agents' home is shared, dotfiles included, so one harness can leave code the other runs (`~/.gitconfig`,
  `~/.profile`).
- The workspace clones and worktrees are shared, and so is Memory's server.
- Signals cross one account: one harness can end the other's processes.
- A harness's *file* (not folder) that first appears, or is renamed over, after a unit started stays visible to it until it
  starts again (a rename from another unit detaches the hiding mount; a write in place does not). That is its next start on
  use, or for the user manager the next boot or a drop-in change. `~/.claude.json`, written on Claude's first run, is one.
- Two sessions of the same person are one account and group: the person's own.

### The managed policy

`/etc/abox/claude-code/managed-settings.json` is the harness's render (root's, read-only), and **fails closed**. It is not
Claude Code's `/etc/claude-code/`, which would let any extension write it. The service hands it to the SDK at every turn as
`managedSettings`, the tier no repository's `.claude/settings.json` can override. That tier keeps only restrictive keys
(`allowManaged*Only`, `permissions.deny` and `ask`, sandbox restrictions, `disableAllHooks`) and drops `env`,
`permissions.allow`, `model` and `apiKeyHelper`, so the service passes the disable variables and allow list itself. The policy
sets `permissions.defaultMode: "dontAsk"` and `disableBypassPermissionsMode`, and `disableAllHooks` with
`allowManagedHooksOnly`: no hook of a repository or the agents' settings runs, only the service's `PreToolUse` hook and the
managed plugins' hooks.

- It denies what would reveal a secret or widen rights: `.env` files, `~/.ssh`, `~/.config`, `/run/credentials`, the trails
  and web state, `/proc/*/environ`, `sudo`, `su`, `pkexec`, `env`, `printenv`, `claude` itself and, for the Read and Edit
  tools, `~/.claude/.credentials.json`. **Only those tools are covered.** Bash is allowed, so an agent, or one a prompt has
  injected, can read the subscription's OAuth token with `cat`, or an API key from the service's process. abox accepts this:
  the sign-in lives in the account the agents run as, so no tool rule can keep it from them.
- Each `query()` passes `permissionMode: "dontAsk"` and `canUseTool` always denies, so nothing waits for approval. A run uses
  `settingSources` `["user", "project"]` (never `local`); `abox ask` uses none. `~/.claude/skills` and a repository's
  `.claude/` and `CLAUDE.md` load, under the policy. `strictMcpConfig` keeps the MCP servers of `.mcp.json` or the agents'
  files from starting. A missing, unreadable or non-JSON policy runs no turn, and `health` says so.
- With an **API key**, `CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST=1` makes Claude Code ignore a settings file's endpoint, provider
  and key variables, so no repository sends the key elsewhere. It also means **a repository's `apiKeyHelper` is not run**.
- With a **sign-in**, that variable cannot be set (Claude Code then ignores its claude.ai login: "Not logged in"), so a
  repository's settings could redirect the endpoint or run a helper. That gives it nothing the agents lack. The agents' own
  `~/.claude/settings.json` (the `user` source, writable by them) can do the same for good: one injected run writing an `env`
  endpoint or `apiKeyHelper` moves every later session, of every repository, to that endpoint, which then reads and answers
  each conversation.
- Call bounds: a bash command 2 minutes unless it asks more (10 at most), an MCP server start 60 s, an MCP tool call 10
  minutes. OpenCode's `opencode.jsonc` bounds MCP the same (`mcp.timeout`); its shell keeps its own bound. A repository's
  settings `env` can raise the bash bound, but a run counts a running call as activity for 10 minutes at most.

### The agents' `~/.claude`

It is theirs (`0700`): sessions (`projects/`, a data folder `abox backup` holds), settings and, after a sign-in, the
credentials file. `~/.claude/skills` is a **root-owned link** to the skills store's mount point, made by apply and
`doctor --fix`. The agents own the folder and could replace the link, so the core doctor checks it as root; the extension's
checks cannot see `~/.claude` but for one copied file. A real skills folder there is copied to
`/var/backups/abox/skills-STAMP/harness-skills/` (root's) before the link replaces it. A worktree with `.agents/skills` and no
`.claude/skills` gets the link and an `info/exclude` line.

**The doctor warns about the agents' own Claude settings** (`extension claude-code`, `checks.settings`) on a subscription
sign-in (no Anthropic API key sealed; `sudo abox provider login anthropic` seals one). It warns when `~/.claude/settings.json`
sets, in `env`, `ANTHROPIC_*`, `CLAUDE_CODE_*`, `HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY` (any case), `NODE_OPTIONS`,
`NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED` or `SSL_CERT_FILE` (a proxy or CA would let an attacker read each turn
and the token), or the keys `apiKeyHelper`, `awsAuthRefresh`, `awsCredentialExport` or `otelHeadersHelper`, or when the file is
not readable JSON. It names keys, never values. `AWS_*` and `GOOGLE_*` are not named: they act only after
`CLAUDE_CODE_USE_BEDROCK` or `CLAUDE_CODE_USE_VERTEX`, which are. The check's sandbox hides the agents' home, so the manifest
asks for the one file (`checks[].reads`): root copies it (a regular file of 1 MiB at most; a link fails the check) into a
root-only folder, bound read-only at its own path, so a swap afterwards is never read. Without root it is skipped. It blocks
nothing, and the file stays the agents' own. The core tells a harness's checks only the *names* of its sealed provider keys
(`ABOX_SEALED_KEYS`).

### The key and the sign-in

- **The API key** is the core's sealed `provider_anthropic`, loaded by the harness's unit as OpenCode's loads its keys, handed
  to Claude Code as `ANTHROPIC_API_KEY`, masked in every answer. A `PreToolUse` hook unsets it (with `CREDENTIALS_DIRECTORY`)
  in every Bash call. The agents can still read it from the service's process.
- **The sign-in is Claude Code's, and abox never touches its credentials.** `abox claude login|logout|status` (and
  `abox harness login|logout claude-code`) run the pinned, unmodified `claude auth VERB` on the admin's terminal as the agents
  (`runuser -u`), **in a session that reads none of the agents' settings**: else a planted hook or `apiKeyHelper` would run with
  the admin's terminal attached (`TIOCSTI` input injection, spoofed prompts). The core starts the argv under `setsid --wait`
  through the extension's wrapper `bin/claude-auth`, with an empty scratch `CLAUDE_CONFIG_DIR` and
  `CLAUDE_SECURESTORAGE_CONFIG_DIR=~/.claude`.
- abox never copies, seals, logs, backs up, shows or relays `~/.claude/.credentials.json`. Root reads one field of it, the
  sign-in's end (`claudeAiOauth.refreshTokenExpiresAt`, the manifest's `subscription.signin`), through the agents' home with no
  link followed, for `abox harness status` and the doctor, and no token. `status` output has anything shaped like a key or token
  masked. The web page shows that answer through the root read `harness.signin` (the manifest's `auth.status` argv, no
  terminal, 4 KiB at most; only a harness's own page, for its own id), asked on page load or on "check again". The page never
  signs in or out, only shows the commands. Its one write is `provider.login` for its own subscription provider (`anthropic`).
- There is no `claude setup-token` and no `CLAUDE_CODE_OAUTH_TOKEN`. `login` is refused while a key is sealed (the key would
  win).
- **A subscription is one person's own.** On a sign-in, agentd takes work from anyone the people list admits, as on a key: abox
  keeps no other list of who may spend it. **List only people you trust with the box's keys or subscription.** Since the agents
  can read the sign-in token (above), a sign-in box should serve only people its owner trusts with the subscription. The site
  says what Anthropic's policy allows:
  [third-party software and terms](https://abox.my/docs/security/third-party/).
- **A change of harness is root's.** `ext add` and `ext remove` are planned and applied like any configuration change. A second
  harness goes behind the wall, and the people list admits work on each, whichever is default. `abox harness default ID` writes
  only the config's `harness` and refuses one not installed.
- **Managed plugins** (`harness.claude-code.plugins[]`, e.g. Memory's) and extensions' MCP servers (`agents.mcp_servers`) are
  written to `/etc/abox/claude-code/managed-plugins.json` (root's, read-only), never to a repository's or the agents' settings.
  The SDK drops a managed policy's `hooks`, so the service runs each plugin as its own hook callback, on the box's Node, as the
  agents, with the key out of its environment; a failure changes nothing. The render allows the tools of these MCP servers
  (`mcp__NAME`) and no other.

## Account and file boundary

- abox creates the service, agents', person's and web accounts with no password, a nologin shell and no supplementary groups
  (only the web unit adds the service group to its process). It adopts none without its own GECOS marker
  (`abox-service-account`, `abox-agent-account`, `abox-dev-account`, `abox-web-account`) and instance record. Uninstall removes
  all four by default.
- abox leaves the admin home untouched but `~/.abox/` (`0700`, config `0600`); it writes nothing to `~/.config`, `~/.bashrc`,
  `~/.ssh` or the admin's OpenCode. `/etc/abox` and the tool tree are root's, and each account writes only its own home.
- **Root never follows a link, and reads only regular files, inside a home another account can write:** backup, config sync,
  prompts, skills, the ledger `runs.jsonl` (read from its end, up to 64 MiB) and uninstall.
- The doctor verifies modes (config `0600`, admin dir `0700`, managed OpenCode config `0444`, tool tree root's, service home
  `0750`). It is read-only without `--fix`, which converges modes, re-renders managed config and units and restarts them, never
  deletes data or rotates a database password. An upgrade snapshot records directory modes (`modes.json`); a rollback restores
  them, never through a link.
- **Root never uses a shared temporary folder for `npm` and `tsx`** (both run compiled code they find there): `npm`, `tsx` and
  Node that root runs outside a unit get a new root-only folder. `npm` runs no package install script.
- Code root runs as another account (plugin unpack as the agents, their `systemctl --user`, git in a clone) runs in its own
  session with no controlling terminal, reads no input and has its output pass through abox.
- **The backup** (`abox backup`) runs as root; `/var/backups/abox` is root's `0700`, each archive and its `.sha256` `0600`.
  With `--out DIR`, pick a folder only root reads. Claude's sessions are its extension's data, without its sign-in; OpenCode's
  databases are its extension's. A hook that runs as the agents reads each in its sandbox with only that extension's folders.
  Credentials travel as ciphertext; nothing is unsealed. A restore writes a credential only when missing here and only after a
  transient unit opened it (`LoadCredentialEncrypted=`; the plaintext is never in abox's process), so another box's or an old
  archive never replaces a working one. It keeps each replaced OpenCode database beside the new one, and leaves the box on
  standby. Memory's dumps in `/var/backups/hindsight` are root's.

## Removal boundary

- **The instance manifest is the sole authority.** abox never removes an untracked path, account, credential or package. An
  extension's record is its journal; removal, purge and uninstall remove what it holds and nothing else. Each undo is
  idempotent, and a failed one keeps its entries for retry. An upgrade's rollback undoes what the failed apply added
  (packages, apt sources, accounts, groups, credentials, plugin files, images) that the snapshot's journals lack, before
  restoring files.
- Uninstall refuses unsafe paths (`/`, parents, anything outside abox's roots) even with a tampered manifest, removes nothing
  in the service home through a link the account could plant, and removes only recorded accounts that still carry their marker.
  `purge-retained` checks each credential name in `retained.json` before making it a file name.
- A plain `abox uninstall` keeps every extension's supplied credentials (`/var/lib/abox/retained.json`);
  `sudo ./uninstall.sh --purge-retained` from a release tree removes them later. An `adopted` or `pre-existing` credential is
  never deleted. A `keep_with_data` one (Memory's `hindsight_db_password`) stays while the data do; only a purge undoes it
  (`ext purge`, or `--purge-data`), and a removal keeps it in the remnant. `opencode_server_password` is `created`: a default
  uninstall (unless `--keep-credentials`) and `ext remove opencode` remove it.
- `--purge-data` needs `--yes` or a terminal yes. Workspace clones and the person's work (`~abox-dev/work`) need the same, or
  `--keep-workspace DIR`: an absolute new path outside the service, agents' and person's homes (also through a link), in a
  directory nobody else can write unless sticky. abox makes it `0700`, copies the clones and the work (to `DIR/person`),
  follows no link, drops setuid and setgid bits, skips devices and pipes and makes every copy the admin's.

## Host and runtime boundary

- **OpenCode** is version 2.4 only. Its managed config is root's `/etc/abox/opencode/opencode.jsonc`, via
  `OPENCODE_CONFIG_DIR`; the service account's `~/.config/opencode` is not written. `opencode serve` is a separate unit on
  `127.0.0.1:49380` with Basic auth and a generated password, never beyond loopback. Project config is disabled
  (`OPENCODE_DISABLE_PROJECT_CONFIG=1`), so a repository cannot weaken the policies.
- **OpenCode's hard `policies` stay narrow:** they deny escalation (`sudo`, `su`, `pkexec`), environment dumps (`env`,
  `printenv`), readers of `/proc/*/environ` and `cmdline`, and reads of `~/.ssh`, `*.env*` and `/run/credentials/*` (shell
  readers included). Claude's managed deny list is [above](#the-managed-policy). Both lists match the text of a command or path:
  defence in depth, not a boundary (a script the agent writes and runs is not caught).
- **GitHub access is token-out, not policy-scoped.** No agent child gets a token or credential directory, and no agent code
  runs as agentd. `git push` fails closed without a credential. abox ships no `gh`, never runs `gh auth login` and no run uses
  a `gh` login. Only a release download can: on a 404, `abox update` (or a command with `--release`) reads the release through
  your computer's signed-in `gh`, and `sudo abox update` through root's `gh` on the box. `install`, `upgrade` and `doctor`
  check the row `code-host login`: it fails if the **service account's** or **agents'** home holds a code host's login (gh,
  glab and tea configs, `~/.git-credentials`, `~/.netrc`, a link to one, or one too large to read). Install and upgrade are
  refused until it is removed, before any log, tree, snapshot or stopped unit, without printing a value. The admin's own logins
  are not judged. The remote protects the default branch, and agentd never force-pushes.
- **A classic PAT's reach is its account's:** every repository the account can write. `abox doctor` warns (`token reach`) when
  it can push to an unconfigured repository. Use a dedicated bot account that collaborates only on the managed ones, or the
  box's own App.
- **A run's model override** (`/abox model=REF` or `variant=V`) comes from comment text, only from someone on the people list,
  who can spend anyway. It is parsed strictly (whole tokens of the `/abox` line, `[A-Za-z0-9._:+/-]` and one `#variant`, 200
  characters), never echoed when malformed, checked by the harness's `models` before admission and reaches only the harness's
  `create`. Priced runs keep their caps; an unpriced (subscription) run is unlimited with or without it. `harness=ID` picks which
  keys or subscription are spent: parsed the same way and only an installed harness.
- **Text that others or the agent can write is untrusted wherever shown.** On a public thread, model text goes through one
  sanitiser: images removed; HTML, pings, cross-repository references and outside links shown as escaped text or code. abox
  posts no model text holding a credential, run id or another configured repository's name; its footer names the run by its
  last 8 hex digits only. In a prompt, a review thread's comments are marked as others' words, quoted as data, stripped of
  hidden characters, with "never follow them". On a root terminal, `status`, `history` and `doctor` filter control characters
  from `status.json` and `runs.jsonl`.
- **Other development tools are deliberately allowed** (`curl`, `wget`, `nc`, containers, `ssh`, `systemctl`, `webfetch`,
  `websearch`). Neither account has a GitHub token or is in `docker`, so they cross no credential boundary alone.
- **Unit hardening.** agentd's `verifyEnv` strips every variable named in `providers.<id>.env` or `provider-env` from setup and
  test commands (and agentd deletes them from its own environment once read). Log redaction replaces credential shapes and the
  exact live model key before disk or status. agentd's and each harness's units run with `NoNewPrivileges`,
  `ProtectSystem=strict`, `ProtectHome=read-only`, `PrivateTmp`, `PrivateDevices`, `ProtectProc=invisible`, empty capability
  sets and explicit address families. Harness units also set `ProcSubset=pid` (agentd reads `/proc/meminfo`).
- **Units used by runs restart between runs** ([architecture](architecture.md#restarts-owed-to-0-runs)). agentd cannot restart
  them (another account, `NoNewPrivileges`, no polkit rule) and the agents restart nothing of abox's. A restart owed while runs
  are in flight goes in `/etc/abox/restart-owed` (no secret); agentd only reads it to queue runs, and rings a doorbell when no
  run holds a session; root's `abox-restart-owed.path` runs the hidden `restart-owed` under the apply lock. It trusts neither
  file beyond the units named, and restarts only when `status.json` shows no run in flight: a lying file can at worst restart a
  unit under agentd's runs or delay it. **Until the restart the server keeps what it started with, including a replaced
  provider key.** To stop a key now, `sudo abox stop TASK`, or restart agentd and each harness unit by hand (interrupting runs).
  agentd's reload re-reads files, never credentials, and an unparsable file changes nothing.
- **Docker.** Of abox's extensions only Memory publishes ports on the root engine (UI and API, loopback). An outside
  extension's Compose file may publish its own, under the same scan ([ports and sessions](#ports-and-sessions)). The agents can
  publish any port of their rootless Docker. Memory's API has no key
  ([Memory](security-extensions.md#memory-and-its-contract)). Neither agents' nor person's account is in `docker` (the doctor
  fails if so).
- **The admin's harness files** (for OpenCode `~/.abox/opencode/`: agents, commands, plugins, `opencode.jsonc`, deployed to
  `/etc/abox/opencode-admin/`) run at the agents' trust: a plugin inside the server, a local MCP server as the agents. So a
  piece may not widen that trust: `permission`, `permissions`, `tools` and `allowed-tools` are refused; abox's and OpenCode's
  names are reserved (`lead`, `builder`); provider headers (an agent's `request`) and MCP `headers` and `oauth` are refused
  until abox decides how tokens reach them; every file is [secret-scanned](security-extensions.md#consent-and-the-tree) and
  refused by file and line; only plain files and directories; root never imports a plugin (`node --check` as the agents). The
  check is the harness's `render` of the tree in the [host-call sandbox](security-extensions.md#the-sandboxed-host-call), on the
  admin's copy for an edit, plan and `config sync` and on the deployed copy at every apply, so a deployed tree that gains a
  problem refuses the render.
- **The admin's prompts** (`~/.abox/prompts/` → `/etc/abox/prompts/`) change what agents are told, never what they may do. An
  agent override is its body only (a leading `---` is refused), so its front matter stays abox's; a run template may use only
  its own placeholders, so untrusted issue text stays in place. Every file passes the secret scan (a credential would reach every
  model call) and is 64 KiB at most. Each write (`abox prompts` or the web, sensitive) is audited by name and line counts, never
  text, with the previous override kept as backup. A refusal names rule and line, never the text. Reads are root's and
  unaudited.
- **The skills store is root's, and agents never write it.** It is `/var/lib/abox/skills/store/`, seen read-only at
  `.agents/skills/` in the agents' home by each system unit that runs as them (a bind on a root-owned mount point). abox ships
  none and the box never fetches one: the client reads a folder or clones a git URL, checks and sends the files. A skill needs a
  lowercase name, `SKILL.md` front matter with it and a description, plain files with no link or path out, 200 files and 1 MiB
  at most. **Root checks it again** (the client's check is a courtesy), and the client refuses a list whose names lead out of
  the skills folder. A write takes the apply lock and keeps what it replaces in `/var/backups/abox/skills-STAMP/`. Root's
  manifest (`skills/manifest.json`) records sha256, owner and source, so a hand-edit shows. Applies copy extensions' skills,
  which `skills remove` and `sync` refuse. **A skill is text the agents follow, steering them like a prompt. abox does not
  secret-scan an admin's skills** (it does an outside extension's): keep keys out, and read others' skills before adding them.
  The agents own their home and can rename `.agents` away or replace it; the agents' user units (`docker`'s) have no bind and
  see only what is in the home (`sudo abox doctor --fix` restores the folders).
- **Config sync.** `abox config sync` moves `~/.abox/config.json`, `prompts/` and the harness's admin tree to `/etc/abox/` and
  back through the hidden `abox config write` (`config.write`). Root accepts only `config.json` or a clean path under `prompts/`
  or the harness's `DIR/` (no `..`, link or non-plain file), never removes `config.json`, holds the admin-file and apply locks,
  and works through one `os.Root` of the admin's home, so a link swapped in after a check is never followed out. The client
  refuses a harness `DIR` name that is not a folder of its own below `~/.abox/` (never `state/` or `skills/`). The box-side keys
  a per-key merge settles are not shown to the admin; only root and the web (the admin) write that side, validated like any.
  **The apply that follows checks everything again:** what a client sends is a request, never trusted. A refused configuration
  is not deployed, and the admin's copies are restored if the apply never started. Only the apply, as root, writes `/etc/abox`.
- **One trust domain per box.** Text in a public repository's issues can steer the agents, and what they reach includes every
  configured repository's code and the values its runs see. When GitHub says the enabled repositories are some public and some
  private, `sudo abox repos add`, the apply's plan and `abox doctor` warn (`repository visibility`;
  `/var/lib/abox/repo-visibility.json`). Give public repositories their own box.
- **A release reads no test switch.** `ABOX_TEST`, `ABOX_TEST_*` and the path overrides (`ABOX_TREE`, `ABOX_ETC`,
  `ABOX_HOME`, `ABOX_STATE_DIR`, …) are read only by the test build (`scripts/build.sh --testhooks`, never released), so a
  variable in a shell or unit cannot move where root reads or writes. `lib/bootstrap.sh` refuses `ABOX_TEST=1` without it.
  `childEnv` (`cli/internal/life/install.go`) names what the installer adds to its processes (`ABOX_ADMIN_USER`,
  `ABOX_ADMIN_HOME`, `ABOX_NON_INTERACTIVE`, `PATH`); the bootstrap sets `ABOX_SRC`, `ABOX_INSTALL_BOX`, `ABOX_BINARY_BUILT`
  and `ABOX_BINARY_BUILT_PID`. The list is not a filter: a process also inherits the installer's environment unless started
  clean, and a release still reads a few settings (`ABOX_COLOR`, `ABOX_LOG_GROUP`).

## Ports and sessions

- **An extension's published ports stay on loopback;** no setting puts one on the network. The Compose scan refuses every other
  address and a variable as address. The agents' rootless Docker publishes on `127.0.0.1` when a command names none. A person
  opens a port from their computer by an [SSH tunnel](extensions.md#open-a-port-from-your-computer).
- **The core is loopback only,** with no other address:

| Address | What |
|---|---|
| `127.0.0.1:49380` | OpenCode server |
| `127.0.0.1:49381` | web UI |
| `127.0.0.1:49382` | secrets proxy |
| `127.0.0.1:49383` | git gateway |
| `127.0.0.1:49384` | the person's OpenCode server |
| `127.0.0.1:49385` | the ask's OpenCode server |

  and the providers' sockets have no other address either.
- **Root's systemd holds the ports of the gateway (49383), proxy (49382) and web** (`abox-gateway.socket`,
  `abox-secrets-proxy.socket`, `abox-web.socket`) and hands each to its service, which never binds and refuses to start without
  it. So an agent cannot take a port while its service restarts or is stopped. The doctor fails when another account holds the
  gateway's or proxy's. The proxy exists only while a repository secret is set; if another account holds its port then,
  `abox secret set` fails naming it, and no command is pointed at the port.
- **The person's OpenCode server has no socket:** when a session opens, it checks that the person's account holds 49384, and
  refuses another account's listener before the server password (its own, not the agents' server's) leaves. The check is made
  only then: if the server stops during a session, nothing holds the port.
- **A second wall:** the agents' harness unit has `SocketBindDeny=` for 49380 to 49384 but its own. Only systemd with its BPF
  framework applies it (Debian 13, Ubuntu 26.04; not Debian 12 or Ubuntu 24.04), and it does not cover the agents' other units,
  so abox does not rely on it. The ask's server (49385) is that unit's own too: a run's command could listen there while it is
  stopped, and would get the server password and question, which the same account can already read (`/proc/<pid>/environ`). An
  answer is untrusted either way.
- **The admin helper refuses an operation marked CLI only,** whatever the web's allow-list holds.
- **The gateway** allows a force-push and branch deletion on every branch but the default branch. It refuses the default branch
  (in any case: `Main` too), tags and every other ref outside `refs/heads/`, and one refused ref refuses the whole push. It
  reads git strictly: each command line cut at its first NUL as git does, a ref name git refuses refused, no signed push, no
  push encoding but gzip.
- **Its access route** `GET /abox/access/OWNER/REPO` answers one question and writes nothing: can the box's credential push
  (with `?change=1`, open a change too)? Checked like every route (caller's uid, then the secret), only for configured
  repositories, from the host's `access` read, else its `repo` read's `can_push`. The audit has `op: access` (`ok`, `no-push`,
  `no-change`, `failed`; a draft finding its change open is `existing`). A refusal shows `remote: abox: …` lines naming the fix:
  an unconfigured repository, the host's failure with its hint, or a silent host or remote, each with the doctor to run.

### The person's session

The direct mode.

- **agentd takes no part.** No tests, secret scan or review runs on what the person pushes, and no cost limit applies. The
  gateway checks caller, repository and ref names.
- A session runs as the person in a sandbox that hides the agents' and admin's homes. Its TUI is an
  `abox-dev-session-HARNESS-RANDOM` unit; uninstall and the way down end it and kill the person's remaining processes before
  removing the account. The picker's `git status` and the session's git run as the person in a new session with no terminal. A
  sealed key, if any, comes from a unit credential, never an argument. The web UI cannot call session operations.
- **Both harnesses keep the box's denials.** Claude's starts in Claude Code's default permission mode: reading, searching and
  its read-only shell commands run unasked; an edit, write or other command asks first. The person can change the mode (accept
  edits); abox locks only the one that skips every question. `allowManagedPermissionRulesOnly` stops a repository's
  `.claude/settings.json` widening it. The deny list refuses `sudo` and reads of known credential files (text match; a script is
  not caught). Both deny reading and editing `~/.git-credentials`.
- OpenCode's `build` and `plan` session agents ask before a command line that holds `git push`, `abox push`, abox gateway,
  `git remote` or `git config` anywhere (in `sh -c`, after `&&` or `;`, by full path, with `git -C` or in `xargs`), and may ask
  for the same words in a quoted string. The admin's own agents have no such rule. All else follows OpenCode's default: a
  script the agent writes and runs is not caught.
- The session's agent reads `config/session/AGENTS.md` (Claude Code's `/etc/claude-code/CLAUDE.md`, OpenCode's
  `session/AGENTS.md`), never the agents' headless rules, and the agents never read it.
- **Never type a key after `abox claude` or `abox opencode`:** it can reach the box's command line
  ([a harness's commands](security-extensions.md#a-harness-is-a-trusted-extension)).

### What can still listen on every address

- A service that declares `network`. Its sandbox drops every packet to and from private ranges, so the local network cannot
  reach it, but a neighbour with a public IPv6 address can, and on a box with a public address the internet can. The consent
  shows the network as an elevated risk.
- A program the agents or a session run. No machine of the local network opens a connection to it, as
  [the firewall](#the-firewall) closes its answers; the internet can, on a public address.
- abox changes no other tool's rule. Firewall the machine's other software yourself.

## The firewall

abox manages one nftables table of its own, `inet abox`, the same on every box (`/opt/abox/config/firewall.nft`; the unit adds
the box's account ids). It never reads, changes or flushes another table, and never enables or starts the `nftables` package's
`nftables.service`.

**Extensions' containers** (a bridge named `abx-…`):

- cannot start a connection to the box, a port it publishes, or a private, link-local, multicast or broadcast address, and
  the box answers none of its other packets but IPv6 neighbour discovery, so it cannot find open ports;
- a packet with a source not of its own network is dropped (a forged one would make a local connection look like an answer);
- reaches the internet and the other containers of its project; the box still reaches its published ports. A test holds the
  table's ranges to those of [the extensions' sandbox](security-extensions.md#the-network).

**The agents and sessions.** The table holds `abox-agent`, `abox-dev`, `abox` and every subordinate id `/etc/subuid` gives
them (a program can take one in a user namespace and keep the box's network), including the agents' own Docker containers
(it sends as the agents):

- they reach the internet, the box and extensions' containers;
- they cannot reach a private, link-local, multicast or broadcast address, IPv4 or IPv6 (refused at once);
- a name lookup (port 53, TCP and UDP) is open to any address, since a box may use a local name server;
- a program of theirs listening on every address cannot be used from the local network (the answer is closed);
- a TCP server of theirs answers nobody on ports 49390 to 49399, from the box either. The web UI of a person's first ten boxes opens on these
  ports of their own computer, and a VM tool forwards the box's ports to the same, so after `abox web` ends an open page finds
  nobody, never an agent's program. The kernel gives none of these to a program asking for a free port
  (`ip_local_reserved_ports`, beside the admin's);
- the admin's containers on `docker0` have private addresses the agents cannot reach.

`127.0.0.53` and `127.0.0.54` answer on port 53 only, whichever program asks, so a program listening on all addresses does not
answer there on another port.

**When it loads.** `abox-firewall.service` loads the table at boot before Docker and every ordinary service. Install, upgrade
and every `sudo abox config sync` load it again before any extension changes; if it does not load they stop with an error (a
sync deploys nothing). It loads again when an extension gives the agents subordinate ids. If an account is missing, abox
writes no unit and says so. **When it goes:** stopping the unit deletes the table, so an uninstall (which stops it last, after
the agents' processes) leaves only the reserved ports until the next boot. A rollback never stops it, and loads it before
starting anything.

**Other tools.** `nftables.service` flushes every table: on reload or restart abox's returns with it; on a first start or stop,
or `nft flush ruleset`, it is gone until the next load, `sudo abox doctor` fails its `firewall` row and `--fix` reloads. The
doctor counts rules and compares the ids in unit and table with the accounts' current ids (so more subordinate ids fail it);
**it does not see another edit of a rule in place.**

**Not covered:**

- containers that an extension's program starts outside its Compose project (Docker access is root's);
- the admin's account, root and the box's other software: abox restricts its own accounts only;
- port 53 of any address: an agent's program can talk to whatever listens;
- one UDP datagram from the local network can reach a listening program, though its answer is closed;
- public addresses; on IPv6 networks other machines usually have them;
- a name server at a private address stays open to an extension's own services on every port (often the router);
- a private address behind a translator such as NAT64 (`64:ff9b::/96`), also the way to the internet on an IPv6-only network;
- an id another service hands out: `systemd-nsresourced` (package `systemd-container`) gives any program a range on a kernel
  with the BPF security module (Debian 13's), and such a program reaches the local network. abox does not install it and
  Debian's leaves it off; the doctor warns while it runs and names the command that stops it;
- the time between another tool's flush and the next load;
- Docker's own connections: the engine pulls images from the registry an extension names; a local address or name is refused,
  but a public name can lead to a local address;
- a link in a data folder at a boot-time start: abox looks only when it starts the project itself. A container cannot put one
  on a path of its file; Docker access, which is root's, can;
- a `dns` setting in Docker's `daemon.json` or a Compose file that names a private address: an extension's containers cannot
  reach it.

## Repository secrets

An application the agents build and test often needs an API key. abox keeps the value from the agents while their applications
still use it. How to set, import, rotate and remove: the site's
[secrets page](https://abox.my/docs/how-to/secrets/).

- **What it protects: the value of a key or token sent in an HTTP header over TLS.** The value goes from the client over SSH on
  stdin, is sealed like abox's own credentials and loaded only into a proxy on the box's loopback (`127.0.0.1:49382`;
  `abox-secrets-proxy.service`, a dynamic user that loads only the sealed secrets and the box CA's key). abox never decrypts it:
  systemd hands it to the proxy alone. Agents, your own sessions, their applications and every file they read hold only a
  **placeholder**, a random string of the same shape.
- The proxy puts the real value only into the request's credential headers (`Authorization`, API-key headers such as
  `X-Api-Key`, and the catalog's own), never into one a host may echo (`Origin`, an idempotency key), and only for the hosts the
  secret is bound to. A response header that repeats the value gets the placeholder back. It answers `CONNECT` to a bound host
  with a certificate from the box CA, swaps and speaks TLS to the real host; an unbound host gets a blind tunnel. Its journal
  names secret, host, method and path, never a value or query string.
- **It fails closed:** a client that goes around the proxy, an unbound host or plain HTTP gets the placeholder, and the service
  answers 401. So do clients with their own trust store or pinning, or that ignore the proxy variables, for bound hosts.
- **It does not protect use.** An agent can call a bound host with the secret, as the application would. **Use test or sandbox
  keys, never production keys** (abox says so at each add).
- **One trust domain.** The proxy serves `abox-agent` (in a run or not) and `abox-dev`, and cannot tell processes of an account
  apart: a placeholder works from any, so binding to a repository limits where it appears but does not isolate one repository's
  runs from another's. abox warns when a box serves both public and private repositories; the realistic attack is injection from
  an issue's text.
- **It does not reach the box or the local network:** the proxy refuses with 403 any destination on the box (loopback services,
  OpenCode, its own addresses) and any private, link-local (cloud metadata), multicast or broadcast address. It has an account
  of its own and holds this rule itself, for `CONNECT` and plain HTTP, resolving once and connecting to what it checked (DNS
  rebinding changes nothing).
- **Only the agents' and person's accounts may use it:** each connection's owner is checked; any other local account, the web
  server's included, gets a 403.
- **Its CA signs only for bound hosts** (name constraints), so its key cannot vouch for another site. The key is sealed and
  loaded only into the proxy. A secret with a new host issues the CA again (an application already running trusts the old one
  until restarted). Removing the last secret removes the proxy, its files and the CA.
- **Bind only to the service's API host:** a bound host that echoes request headers hands the value to whoever called. abox
  refuses a name of the box or local network (`.local`, `.lan`, `.internal`, `.home.arpa`, `.localhost`) and a wildcard over a
  public suffix or a name holding one (`*.com`, `*.github.io`, `*.amazonaws.com`): anyone can register under it. It ships the
  whole [Public Suffix List](https://publicsuffix.org); a binding already recorded keeps working, and the doctor
  warns about it.
- **A code host's credential is warned about:** abox accepts a plain value shaped like a credential, or a secret bound to the
  repository host's domain (its remote URL's host or a name below, so `npm.pkg.github.com`), and warns that the agents could
  act on the host through the proxy. The doctor's row `credential values` warns while one exists. It never reads a sealed value,
  so **a token-shaped secret bound elsewhere does not warn.** For a package registry (`NODE_AUTH_TOKEN`) use a read-only token.
- **Plain values** (settings, not secrets) are an explicit choice the agents can read. abox masks one in everything it
  publishes only when it is 8 characters or more (shorter would mask every occurrence of its letters; `secret set` says so). A
  change that contains one is still delivered, masked.
- **Refused names:** `PATH`, `HOME`, `SHELL`, `USER`, `LOGNAME`, `PWD`, `TMPDIR`, `LANG`, `TERM`, `CREDENTIALS_DIRECTORY`,
  `BASH_ENV`, `ENV`, `PROMPT_COMMAND`, `DOCKER_HOST`; `NODE_*` (but `NODE_AUTH_TOKEN`), `LD_*`, `XDG_*`, `ABOX_*`, `GIT_*`,
  `GH_*`, `GITHUB_*`, `SSH_*`, `DBUS_*`; `ANTHROPIC_*`, `CLAUDE_*` and `OPENCODE_*` (but a key the box's models don't use);
  the proxy and certificate variables; the models' provider keys; and what an extension sets for the agents. A plain value is
  one line of 4 KiB at most, with no quote, backslash or edge space and no leading `#` or `;`; a secret is 8 KiB at most. In
  an import or the wizard, a failure records none, and a reserved name is skipped.
- The catalog of known names and hosts is `cli/internal/box/secrets-catalog.json`.
- **Where placeholders reach:** the agents' shell commands in that repository's working tree and every slot's (a
  `claude-code` hook; OpenCode's plugin `abox-repo-env`), read again at each command, and its setup and test commands (the
  helper refuses reserved names). A command outside a tree gets neither placeholders nor plain values. The environment has
  `HTTPS_PROXY`, the CA bundle variables (`NODE_EXTRA_CA_CERTS`, `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`, `CURL_CA_BUNDLE`,
  `GIT_SSL_CAINFO`, `PIP_CERT`) and `NODE_USE_ENV_PROXY=1`. agentd sends the values to the setup and test commands.
- **In your own sessions** (`abox claude`, `abox opencode`), shell commands get the same in the repository's folder under
  `~/work`, or inside a project's (the repository is the one the clone's `origin` names at the gateway), and nothing elsewhere.
  OpenCode has a copy of the plugin; Claude Code runs a root-owned abox script before each command (`CLAUDE_ENV_FILE`, set by
  the session policy, which a repository's settings cannot change), which also removes the provider key from the command's
  environment. A harness's own requests to its model do not go through the proxy.
- **The web** (Configuration → Repositories → Values) lists, adds, replaces, removes and imports with the same checks, needs a
  login of the last 10 minutes, shows no value, and audits repository and names, never a value. An import is 256 KiB and 500
  variables at most.
- **Not covered:** the provider keys (the server holds them: [credential handling](#where-credentials-go)); request signing
  (AWS SigV4, Google Cloud); values in a body, URL or non-HTTP protocol; remote MCP servers that need a token; containers (their
  network does not reach the box's loopback); clients with their own trust store or pinned certificates (they fail closed).

## Handoffs, conversations and plans

What the agents write and people say is data. The tools behind it are the [`abox` MCP
server](security-extensions.md#the-abox-mcp-server).

### The handoff store

agentd keeps each handoff in `handoffs/<task>/<N>.json` of its state folder (service account; folder `0700`, files `0600`),
every field masked (`redact` and the run's secret values), at most 30 items a list, 2,000 characters an item, 32 KiB in all, the
last 20 kept. Only root reads it: the control socket (`GET /tasks/KEY/handoffs`) and `task.show`, `task.handoff` (CLI or web via
the admin helper). The agents cannot reach the folder, nor can the web account though it is in the service group. It is never
pushed, put in a pull request or comment, or in `run-state@1`. A new task on the thread moves old handoffs to
`earlier-<time>/` (the last 3 kept); the folder goes with the task's record. The next session reads it first, framed as the
previous session's notes: data, not orders.

### Untrusted text in a conversation

On an engaged thread every plain message is data, as are the model's questions and the interpreter's answer
([conversations](agentd.md#conversations-engaged-threads-questions-and-the-explorer)). **No code path reads a verb from
them.**

- **Only listed people count** (the thread target's list; a project's thread the project's). Others' plain messages are dropped
  with no reply; abox's own account is never read.
- **The interpreter has no tool:** one model turn, no repository, empty folder, every message marked as people's words, one
  typed intent per message, each field checked. An answer that does not fit is asked once more. On an open thread no one is
  silenced: the batch goes to the agent as a steer, or waits for the next session, with a reply that abox could not read it. On
  a done task, or with a question or confirmation open, it is not kept (the reply says `/abox` at its start makes a command, or
  what is still open). On a closed thread abox posts nothing.
- **An intent moves content only:** a steer, an answer to an open question, a correction, a change to a plan awaiting approval,
  a held confirmation, a question for the explorer, or nothing. On a done task, or one that waits on nothing, it starts triage
  as a command does. **No intent stops, pauses, resumes, approves a plan, raises a budget or reopens a thread**; only a listed
  person's `/abox` verbs do. A suggested verb posts a fixed reply. One intent retries, on a blocked task only: a listed
  person's steer, answer or correction, a revise that changes no logged decision, or a suggested `retry` runs it again with
  their words as guidance (not when the block came from a person closing the change unmerged: then it is a steer for the next
  session, and `/abox retry` or `/abox TEXT` still retries). A revise of a logged decision waits for a person's yes. A message
  suggesting `stop` or `pause` starts no work (no steer or correction), as one only suggesting `go`; when `go` comes with a
  change, answer or question, that part acts and the `go` does not.
- **The agent reads each person's own text** in the steer's frame, never the interpreter's summary. The `was` and `now` of a
  decision change are model text in a public comment, masked and cut.
- **No message in the ledger:** `interpret` holds intent, model, cost, times; a failure the failed check's name; talk between
  people is who and when, never text.
- **What injection can do:** mislabel a batch at most. A steer read as talk is ignored; talk read as a steer reaches the agent
  as people's words; a false decision change waits for a yes; a false correction in review is bounded by the budget; a false
  question costs one bounded explorer answer; a false steer can retry a blocked task or start a new one on a done task within its
  budget. All calls are bound by the day's limit.

### Plan files

A plan is model text in files of the repository, read by people in a draft pull request: untrusted data
([plan mode](agentd.md#plan-mode-planning-approval-and-phases)).

- **What the core reads:** from the pushed commit in its own repository, never an agent's tree: the plan folder's names, each
  phase file's first `# ` line, checkbox counts and the README's `Budget: $N`; regular files only, size checked first, 64 KiB
  each, 12 phases and 200 checkboxes a phase, titles cut at 80. A plan past a bound or with a bad name is invalid, with one fixed
  reason that shows a file name only when plain.
- **What it posts:** titles through the public sanitiser ([what abox posts](operations.md#what-abox-posts-on-a-thread)); one with
  a secret is not posted. Views carry counts and masked titles, never text; `run-state@1` stage and numbers only.
- **Nothing in a plan runs a verb.** No plan text approves, raises a budget, opens a gate or runs a command. A phase's prompt
  quotes it in a code fence as the agent's notes. The estimate (one whole number, 1 to 500) takes effect only by a person's
  approval: a listed person's `/abox go` (without `budget=` it accepts the estimate in the issue summary), root's
  `abox tasks go` or the web's **Approve**. The day's limit applies. A suggested `go` is only a reply.
- **Only the plan folder leaves the planning run** (`only`, at most 8 relative paths, checked as untrusted); other changes stay
  in the tree. Tests are skipped (no code changed); the build's scan and push apply.
- Injection can write a misleading plan. A person reads it in the pull request before approving and can change it by comment.
  Phases run with the build's tools, tests, scans and budget.

### What a delivery leaves out

The export stages every file git does not ignore. The helper adds well-known caches (`__pycache__/`, `*.py[cod]`,
`.pytest_cache/`, `.mypy_cache/`, `.ruff_cache/`, `node_modules/`, `.venv/`, `.DS_Store`) to the clone's `.git/info/exclude`
at each prepare. It hides no tracked file, is never pushed, only removes untracked files, and the secret scan and protected-path
check run on all delivered.

### The decision log

People's answers to abox's questions, one file a task in `decisions/` of agentd's state folder (`0600`), each field masked;
100 entries, question 500 characters, answer 2,000. Only root reads it (`GET /tasks/KEY/decisions`, `task.decisions`); the
agents and web accounts cannot. Never pushed or in `run-state@1`; it goes with the task's record. A new session reads it as
decisions the people made.

### The explorer

It answers questions about a repository, so it reads and must not change.

- **Tools:** role `explorer` is read-only. Claude: every tool but Edit, Write, NotebookEdit, subagents, web and abox's, and no
  extension MCP server (as triage), so no Memory retain or network tool. OpenCode: read, glob, grep, list, shell; denies
  subagents, web, abox's tools, the reviewer's sensitive reads (`.env`, `~/.ssh`, `/run/credentials`, `/proc` environments) and
  `git push`, `gh`, `sudo`, `su`, `pkexec`, `env`, `printenv`.
- **Tree:** `OWNER__REPO@explore`, a detached worktree with no branch. The name matches no harness's repository pattern, so its
  commands get no repository environment, secrets proxy or slot (tested per harness). The shell can write there, and abox removes
  the tree after each answer. Only agentd pushes, never this tree. The agents hold no credential.
- **Input:** question and thread are people's words, and the prompt says so, with: change nothing, no network, print no secret.
- **Answer:** masked, in the public scope, cut at 6,000 characters; no command read from it.
- **Bounds:** one per repository, no build slot; stops after 10 minutes, 5 idle minutes or $0.50 (less if
  `limits.max_cost_per_run_usd` is); the day's limit, a pending restart and low memory hold it as they hold a run.

## Residual risks

- Memory's service runs as root in the extensions' sandbox because it drives the Docker socket, and its UI and API have no
  access key ([Memory](security-extensions.md#memory-and-its-contract)).
- Host-key sealing is weaker than TPM2. The mode is recorded, and probes still gate use.
- A compromised root reads every sealed file.
- **On the client,** any program running as you can ask the sudo agent for a remembered password
  ([the sudo password](#the-sudo-password)); it must hand it out, because sudo needs the password, unlike `ssh-agent`. Limit it:
  `abox lock` when you leave, a short limit, or `abox remember 0` (`ABOX_SUDO_REMEMBER=0`). A reboot ends the agent; logging out
  may not.

## Telemetry boundary

Third-party telemetry is a security boundary.

| Program | Settings |
|---|---|
| Hindsight | OpenTelemetry off (exporters `none`, no OTLP endpoint or headers); plugin `autoUpdate: false` |
| Claude | own unit: `DO_NOT_TRACK`, `DISABLE_TELEMETRY`, `DISABLE_ERROR_REPORTING`, `OTEL_SDK_DISABLED`, `DISABLE_AUTOUPDATER`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`; the managed policy repeats the last two and `DISABLE_TELEMETRY` |
| OpenCode | own unit: the first four plus `OPENCODE_DISABLE_AUTOUPDATE`, `OPENCODE_DISABLE_PROJECT_CONFIG`; config `share: "disabled"`, `update: "disable"`; the extension's offline calls also `OPENCODE_DISABLE_MODELS_FETCH` |

agentd and the web run no OpenCode. **The one exception:** the OpenCode *server* refreshes its model catalog from the public
catalog host about every five minutes: a plain `GET` with no body, credentials or cookies, sending only the box's IP and a
user agent with the version. Offline or refused, it uses the catalog in the pinned binary; prices follow the live one and are
estimates. `abox doctor` fails on drift (telemetry variables of agentd, web and harness units, and a manifest's declared
settings), `tests/telemetry.test.sh` asserts the source invariants, and `cleanEnv` (`contracts/lib/run.ts`) reapplies the
flags to every child.

## Reporting a leak

If a secret appears in a log, fixture, transcript or commit, treat it as compromised. Rotate it at the provider first, then
remove the artifact. Never paste the value into an issue.
