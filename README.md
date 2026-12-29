<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/marks/gen/wordmark-dark.svg">
    <img src="brand/marks/gen/wordmark-light.svg" alt="abox" width="360">
  </picture>
</p>

<h2 align="center">
Give your agents a box.<br/>
Hand over a GitHub issue, or drive the harness yourself.
</h2>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/marks/readme/box-dark.svg">
    <img src="brand/marks/readme/box-light.svg" alt="A box with a lane for each run. In each lane is the code of one repository, at the agent that works on it. One run waits and one is blocked. Issues come in from GitHub on one side, and draft pull requests go out to it on the other. A person's session is apart from the lanes." width="830">
  </picture>
</p>

**abox** brings the coding agents you already use, Claude or OpenCode, to any computer or VM
running Ubuntu or Debian: a mini PC at home, a spare desktop, a VM in the cloud. It has two modes,
and you can use one, or both at once:

- **Autonomous mode.** Comment `/abox` on a GitHub issue. Your harness plans the change, builds it and tests it, and
  abox opens a **draft pull request** for you to review.
- **Direct mode (aka vibe coding).** Run `abox claude` or `abox opencode`. The same harness opens on the box, in your
  terminal, and you drive it. `abox push --pr` opens a draft pull request with your work.

In both modes, the harness never sees your project's secrets.

> **Status: early alpha (0.44.0).** abox
> works on real hosts today, but it is a work in progress. Expect breaking
> changes. See [what works and what is next](#status) and the [ROADMAP](ROADMAP.md).

## Security

- **The secrets proxy.** Your agents call an outside service, such as a payment API, without ever seeing your project's key. They get
  a placeholder, and a proxy on the box swaps in the real key on the way out, only for the hosts you choose. It works in
  both modes: `abox secret set` seals a key on the box ([secrets](https://abox.my/docs/how-to/secrets/)).
- **The agents are kept apart.** They run under an account of their own, which holds no GitHub credential, and your
  sessions run under another, which holds none either. A trusted daemon decides every push, pull request and comment of a run
  ([docs/security.md](docs/security.md#the-agents-account)).
- **CI changes wait for you.** A run may change a CI or ownership file, such as a GitHub workflow, but abox pushes nothing until a person
  approves it with `/abox go`. The pull request then opens with those files and who approved them
  ([approve a change](https://abox.my/docs/how-to/control-a-task/#approve-a-security-sensitive-change)).
- **Credentials are sealed.** abox encrypts the keys you give it with `systemd-creds`, with the box's TPM2 chip when
  systemd can use one. Without it, [encrypt the box's disk](https://abox.my/docs/security/what-you-should-do/#encrypt-the-disk-of-a-box-without-tpm2).
- **It has limits.** The agents can use a secret on its hosts, so give test keys, and they can read the model provider's key, which the
  harness needs ([risks and responsibilities](https://abox.my/docs/security/risks-and-responsibilities/)).

## Why abox

Coding agents can take real issues now. Running them is the hard part. They need a computer that stays on, a distance
from your credentials, a limit on what they spend and a record of what they did. abox is that box, set up in one
command.

- **Easy to start.** One installer and one command line. The box starts slim, and each addition shows its plan first.
- **GitHub, or your terminal.** In autonomous mode, issues are tasks, `/abox` comments steer, and pull requests are the
  output. In direct mode, you type. A web UI, reached over an SSH tunnel, shows what the runs did and what they cost.
- **You stay in charge.** abox opens draft pull requests. It never merges and never pushes to your default branch.
- **Your harness, in both modes.** Claude, OpenCode or both: the installer asks which. Each harness is an extension of
  abox, and more can join. abox has no coding agent of its own.
- **Spending has a ceiling.** A limit per run and a limit per day ($2 and $15 by default) are enforced on a model that has a price,
  and each comment about a run shows the cost so far. A model with no price, or Claude on a subscription sign-in,
  has no cost limit. Neither does a session.
- **Yours, fully.** Self-hosted, with your own API keys, or a subscription that you already pay for. No abox cloud and no
  telemetry (`abox doctor` checks this).

## How it works

### Autonomous mode: an issue becomes a draft pull request

```
 you comment /abox on an issue
              │
              ▼
   ┌─────────────────────┐   not actionable   ┌──────────────────────┐
   │  triage (no tools)  │ ─────────────────► │ agent:waiting        │
   │  plan or questions  │ ◄───────────────── │ /abox reply          │
   └─────────────────────┘   re-triage        └──────────────────────┘
              │ actionable
              ▼
   ┌─────────────────────┐
   │ lead  ─►  builder   │  edits the working tree, runs tests
   │       ─►  reviewer  │  no editing tools, loops on changes_requested
   └─────────────────────┘
              │ changes left uncommitted
              ▼
   ┌─────────────────────┐
   │ agentd verifies     │  setup + tests, secret scan, CI files
   │ commit, push, PR    │  the repo host hands the push its credential
   └─────────────────────┘
              │
              ▼
     draft PR  ·  agent:review  ·  an /abox comment starts a correction
```

A comment line that starts with `/abox`, written by a person on the box's people list, starts work. `/abox plan` plans
first: the plan is a draft pull request that you change by comment and approve with `/abox go`. After the start, the
thread is a conversation: abox reads a listed person's plain comments, and an explorer answers questions about the
repository. Four roles do the work: the triager, the lead, the builder and the reviewer. agentd verifies the result and
decides every push, pull request and comment. The box needs no inbound port
([start a task](https://abox.my/docs/how-to/run-an-agent/)).

### Direct mode: your own session on the box

```bash
abox opencode acme/web                           # with Claude: abox claude acme/web
```

Without a name, it lets you pick a project or a repository, and `-c` after the name continues the last conversation there.
When the work is done, push it:

```bash
abox push acme/web -m "Fix the login page" --pr  # commit, push a branch, open a draft pull request
```

A session is the harness open on the box, in your terminal, under an account of your own (`abox-dev`). The work leaves
through the box's git gateway, which never accepts a push to a default branch or a tag. agentd runs no tests, scan or
review on it, and no cost limit applies: you check the work ([work in direct mode](https://abox.my/docs/how-to/sessions/)).

## Quick start

A box is an Ubuntu 24.04/26.04 or Debian 12/13 host where you are an admin with `sudo`. You can install it from your
laptop, or [on the box itself](https://abox.my/docs/installation/install-a-box/).

The client is one small binary for macOS and Linux. It runs a box's commands over SSH, opens the box's web UI through a tunnel, and
installs and upgrades boxes from where you sit. It holds no token and no key.

```bash
curl -fsSL https://github.com/taseenb/abox/releases/latest/download/install-client.sh | sh   # checksum-verified, no root
abox install admin@my-box.example              # a fresh Ubuntu or Debian box: your user there, with sudo, not root
abox default my-box                              # the first box you add is the default already: commands go to it
abox github setup                                # connect the box to GitHub, if you said no at the install
abox repos add                                   # the wizard: a repository, its commands, its values (also offered after install)
abox doctor                                      # the box's own commands, over SSH (-b NAME is needed only for another box)
abox standby off                                 # the box starts on standby on purpose
abox web                                         # the web UI through an SSH tunnel; Ctrl-C closes it
abox update                                      # this machine's client, then the default box, to the newest release
```

You answer the installer's questions in your laptop's terminal. The client asks for sudo's password, hands it to sudo
on the box, and keeps it in memory for 48 hours by default (`abox lock` forgets it). The model's keys go straight to the
box, and the client never sees them ([the client](https://abox.my/docs/installation/client/)).

**GitHub.** Connect with the box's own GitHub App (recommended) or a token. The App acts as `<app>[bot]`, so you can
approve its pull requests, and it reaches only the repositories you install it on
([App or token](https://abox.my/docs/installation/github-app-or-token/)).

**A model.** Claude takes an Anthropic API key or your own Claude subscription sign-in. OpenCode takes one key for each
provider, including the key of a subscription plan, and no subscription sign-in. abox ships no default provider. A box
with no model starts no work.

**Extensions.** The box starts slim. Add `mise` (language runtimes), `docker` (rootless Docker for the agents) or
`hindsight` (Memory) as your repositories need, each shown as a plan first ([extensions](https://abox.my/docs/how-to/extensions/)).

Then add yourself to the people list, and comment `/abox` on an issue:

```bash
abox people add you github:YOUR_LOGIN            # only a listed person can start a run
abox status                                      # the agents at work, runs, spend, then any problem
```

## Status

**Works today (0.44.0):** the installer, upgrade with rollback, backup, restore and uninstall; autonomous mode from issue
to draft pull request, with plans, questions, corrections, parallel runs and cost limits; direct mode and the git gateway;
two harnesses, Claude and OpenCode; the secrets proxy; a web UI; the client; extensions, from abox or from outside, with a
sandbox and a consent screen. No use of your local network by the agents, your sessions or the extensions.

**Not yet:**
- **Agents cannot file issues.**
- **Repository secrets cover HTTP headers only.** Not request signing, values in a body or URL, other protocols or
  containers. Use test or sandbox keys, because during a run the agents can use a secret on its hosts.
- **An outside extension is root code you choose to run.** abox shows it in full and sandboxes it, and cannot judge what it
  does. abox fetches only public git repositories.
- Only GitHub, with a token or an App. Only Ubuntu and Debian.
- **Assignment starts nothing.** Start work with a comment that begins with `/abox`.

See the [ROADMAP](ROADMAP.md) for the order and the reasoning.

## Requirements

Ubuntu 24.04/26.04 LTS or Debian 12/13, systemd and apt, x86_64 or aarch64. There is no Windows or macOS box, and none is
planned. Anything else fails preflight before abox changes the system. The client runs on macOS and Linux.

## Documentation

Read [abox.my/docs](https://abox.my/docs/), or run `abox docs` on your laptop to read it offline. The references for
operators and developers:

- [docs/operations.md](docs/operations.md): what an operator checks and repairs
- [docs/reference.md](docs/reference.md): configuration keys, credentials, files, log lines and environment
- [docs/architecture.md](docs/architecture.md): the box: accounts, units, configuration and credential flow
- [docs/agentd.md](docs/agentd.md): the daemon: runs, states, conversations and plans
- [docs/security.md](docs/security.md), [docs/security-web.md](docs/security-web.md) and [docs/security-extensions.md](docs/security-extensions.md): trust boundaries and limits
- [docs/install.md](docs/install.md) and [docs/client.md](docs/client.md): install, upgrade, uninstall and the client
- [docs/extensions.md](docs/extensions.md), [docs/harness-drivers.md](docs/harness-drivers.md) and [docs/hindsight.md](docs/hindsight.md)
- [Third-party software and terms](https://abox.my/docs/security/third-party/): what abox installs or calls, and Anthropic's policy on a Claude subscription sign-in

## Development

[CONTRIBUTING.md](CONTRIBUTING.md) says which changes help and how to send one, [DEVELOPMENT.md](DEVELOPMENT.md) is the guide
to the code for people and coding agents, and [SECURITY.md](SECURITY.md) how to report a vulnerability.

Copyright 2026 taseenb. abox is under the [Apache License 2.0](LICENSE). [NOTICE](NOTICE) names what it carries from others.
