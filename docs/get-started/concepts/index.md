---
title: Concepts
description: "The words the rest of the site uses: box, autonomous mode, direct mode (aka vibe coding), client, accounts, harness, task, run, session, trail, standby, extensions, sources and hosts."
sidebar:
  order: 3
---

A short glossary. The rest of the documentation uses these words the same way every time.

**Prerequisites:** none, but [What abox is](/docs/get-started/) gives the picture these words fit into.

## Box

The computer or VM, running Ubuntu or Debian, that abox is installed on: a mini PC at home, a spare desktop, a VM in the cloud. You register a box on your laptop with `abox add NAME DESTINATION`, for example `abox add prod admin@box.example.com`. The registry is `~/.config/abox/boxes.json`, or `$XDG_CONFIG_HOME/abox/boxes.json` when that variable is set. It holds each box's name, address and local web port, the default box and how long a sudo password is remembered. It holds no password and no key. The first box you add becomes the default.

When you run a box command, abox picks the box in this order:

1. `-b NAME` on the command line;
2. the `ABOX_BOX` environment variable;
3. `ABOX_BOX` in a `./.env` file;
4. the default box, set with `abox default NAME`.

On a box itself, a box command with no box chosen acts on that box.

## Autonomous mode

You hand over a task with `/abox` on GitHub, and agents do it with nobody at the keyboard. The agents are your [harness](#harness), Claude or OpenCode, at work in several roles. Its unit is a [run](#run), and several runs can go at once. abox runs the repository's tests, scans the change for secrets and opens a draft pull request. The cost limits are for this mode. Use it for work that you can describe and leave. See [Start a task](/docs/how-to/run-an-agent/).

## Direct mode

You drive the harness yourself, on the box, in your terminal. It is also known as **vibe coding**. Its unit is a [session](#session), which `abox claude` or `abox opencode` opens. You check the work, and `abox push --pr` opens a draft pull request with it. A session has no cost limit. Use it for work that you want to shape as you go. See [Work in direct mode](/docs/how-to/sessions/).

abox ranks neither mode, and you can use both at once on the same box. Both need the box's connection to GitHub.

## Client

The same `abox` program, running on your laptop. It runs box commands over SSH and shows the box's own output. When the output contains a hint such as `sudo abox doctor`, the client shows it as the command to type on your laptop: `abox -b BOX doctor`, or `abox doctor` for the default box.

## Accounts on the box

- The **service account** (`abox`, or `abox-2` and so on) runs the daemon, `agentd`.
- The **agents' account** (`abox-agent`) runs the harness (Claude or the OpenCode server), the agents, and your repositories' setup and test commands. It holds no GitHub credential; the harness's process holds the provider keys.
- The **person's account** (`abox-dev`) runs your own [sessions](/docs/how-to/sessions/) (`abox claude`, `abox opencode`). Its pushes go through the box's git gateway.
- The web UI runs as `abox-web`.

## Harness

The harness is the coding agent that abox runs in both modes: it does a run's work, and it opens in your session. abox has no coding agent of its own. A harness is an extension that provides `agent-harness@1`. There are two, Claude (`claude-code`) and OpenCode (`opencode`), and each is an extension of abox, so more can join. A box holds one or both, each walled off from the other. You choose them at install (the installer asks, or `--harness`), add one later with `abox ext add ID --model REF`, and sign in to one with `abox harness login [ID]` (`abox claude login` does the same for Claude). Claude takes an Anthropic API key or your own Claude subscription sign-in. OpenCode takes one key for each provider, including the key of a subscription plan, and no subscription sign-in. The box's harness is the one you chose for runs that name none: `abox harness default [ID]` shows it or changes it. A run, a session (`abox claude` or `abox opencode`) and a sign-in (`abox harness login ID`) can each use either harness. A run that names none takes its repository's harness, else its project's, else the box's. See [Harnesses](/docs/how-to/harnesses/).

## Task

A task belongs to autonomous mode. It is the work on one thread: an issue, with the pull request that abox opened for it. `/abox` starts a task. It can have many runs: a retry, a resume and a correction each start a new one. `abox tasks` lists the open tasks. See [Control a task](/docs/how-to/control-a-task/).

## Run

The unit of autonomous mode: one start of a task's work, done by your harness's agents. A first run goes through three stages:

1. **Triage**: abox looks at the issue first.
2. **Build**: a lead, a builder and a reviewer agent make the change.
3. **Delivery**: abox runs the tests and a scan, pushes the branch and opens a draft pull request.

![One run in its lane. The code goes from the triager to the lead, the builder and the reviewer, then to GitHub as a draft pull request. Here two builders write the code.](/docs/art/run-light.svg)

A correction is a later run on the same branch. It adds a commit and never force-pushes.

## Session

The unit of direct mode: the harness open on the box, in your terminal, with `abox claude` or `abox opencode`. It runs as the person's account. It belongs to no task, and abox runs no tests, scan or review on its work. A session needs its terminal, and `-c` continues its conversation. An agent's conversation inside a run is also called a session, as in `abox history RUN`. See [Work in direct mode](/docs/how-to/sessions/).

## Trail

The record of one run's steps: the prompts, the model's steps and the tool calls, with secrets masked. The web UI shows it on the run's page. abox keeps trails for 30 days by default. The **audit trail** is another record: every change made to the box.

## Standby

A box on standby starts no new run and reads no comments. A new box is on standby. `abox standby off` ends it.

## Extensions

Everything beyond the core is an extension. Each extension has a manifest (`extension.json`) and a risk level: `low`, `elevated` or `root-equivalent`. `abox ext list` shows the level, and the consent of an extension from outside shows it before anything installs. The official extensions are `claude-code` (Claude), `docker`, `github`, `hindsight` (Memory), `mise` and `opencode`. See [Official extensions](/docs/reference/extensions/). Extensions from outside abox follow the same rules as the official ones, because there is one privilege model.

List them with `abox ext list`.

## Sources and hosts

The core reads work from a **trigger source** (`trigger@1`) and talks to a **repository host** (`repo-host@1`). The `github` extension provides both. A session clones and pushes through the repository host too. Without a repository host, the box starts no work. `abox status` then shows `This box has no repo host, so no work starts.` To add one, run `abox ext add github`.

**Next:** [Requirements](/docs/installation/)
