---
title: What abox is
description: "abox turns a computer or a VM that you can SSH into into a box for coding agents, with two modes: autonomous mode, from a GitHub issue to a draft pull request, and direct mode (aka vibe coding), in your terminal."
sidebar:
  order: 1
---

abox turns a computer or a VM running Ubuntu or Debian, which you can reach over SSH and which runs systemd, into a **box**: a mini PC at home, a spare desktop, a VM in the cloud. The box runs the harness you choose, Claude, OpenCode or both, and it does the work in both of abox's modes:

- **Autonomous mode.** You hand over a task with a comment on a GitHub issue. The harness works on it with nobody at the keyboard, and you review the draft pull request.
- **Direct mode (aka vibe coding).** You open the same harness on the box and drive it yourself, in your terminal. When the work is ready, you push it, as a draft pull request if you like.

**Prerequisites:** none. This page is the picture to have in mind before you install anything.

![A box from above. A border holds the lanes of one project, and each run has a lane with a border of its own. A person's session is apart from them, outside the agents' room. An issue comes in from GitHub through the event listener. A request to a service passes the secrets proxy at the end of the lanes. One lane is free.](/docs/art/map-light.svg)

## The two modes

Either mode is a whole way to use abox. Use one, or both at once.

| | Autonomous mode | Direct mode |
|---|---|---|
| You work in | a **run** | a **session** |
| Starts with | `/abox` on a GitHub issue | `abox claude` or `abox opencode` |
| Who works | your harness, as several agents, each in its role | you, with your harness |
| Several at once | several runs, on one or more repositories | one or more sessions, beside any runs |
| Checks | the repository's tests and a scan for secrets | none by abox: you check your work |
| Cost limits | per run and per day | none |
| Ends with | a draft pull request that abox opens | `abox push --pr`, which opens a draft pull request |
| Good for | work that you can describe and leave | work that you want to shape as you go |

abox has no harness of its own: a run and a session both use Claude or OpenCode, as you choose. For a run, abox adds the roles, the prompts, the limits, the tests and the draft pull request.

Both run on the box, under accounts that hold no GitHub credential. Both use the same projects, repositories and values, and both need the box's connection to GitHub.

## The one trigger

This section and the next one are about autonomous mode. The first run on an issue starts only from a **line that starts with `/abox`**, written by a person on the box's people list. The line can be in a comment on an issue, in the text of a new issue, or in a comment on a pull request that abox opened. Assigning the issue, `@`-mentions, and `/abox` inside a quote or a code fence do nothing.

After that, abox follows the thread until the issue closes or someone comments `/abox stop`. A plain comment from a listed person can then start more work, such as a correction ([Talk to a task](/docs/how-to/talk-to-a-task/)). An admin can also retry a task or approve its plan from the command line or the web UI.

On a pull request that abox did not open, `/abox` starts no run. abox replies that it works only on issues and on the pull requests it opened itself.

## What a run does

abox triages the issue, then builds the change, tests it and opens a **draft** pull request. abox never merges and never pushes to your default branch. A human merges.

A task ends in one of five ways:

| Outcome | What you see |
|---|---|
| A draft pull request | label `agent:review` |
| Questions for you, or a plan or a security-sensitive change to approve | label `agent:waiting` |
| An answer, no change | no label, no change |
| Blocked | label `agent:blocked` |
| Stopped | no label; the work is kept for a retry |

## What a session does

In direct mode, `abox claude` or `abox opencode` opens the harness in a project or a repository on the box. You type, and the harness works there, as an account of your own. A session needs its terminal. If the terminal closes, the conversation stays on the box, and `-c` continues it.

`abox push` sends the work to GitHub through the box's git gateway, which never accepts a push to a default branch or a tag. With `--pr`, it opens a draft pull request. abox runs no tests, scan or review on a session's work. See [Work in direct mode](/docs/how-to/sessions/).

## Cost limits

Two limits keep the spending of runs in check. `limits.max_cost_per_run_usd` defaults to 2 US dollars per run. `limits.max_cost_per_day_usd` defaults to 15 US dollars per UTC day, counted across all repositories. The harness cannot price some runs, such as a Claude run on your own Claude sign-in. These runs are not counted against the limits. A session has no limit, and it prints its cost when it ends. See [Choose a model and limits](/docs/how-to/models-and-limits/) to change them.

## One binary, two places

The same `abox` program runs on your laptop and on the box. On your laptop it is the **client**. It holds no agent code, no token and no key, and it runs the box's commands over SSH.

The agents run under their own account on the box, which holds no GitHub credential. Your sessions run under another one, which holds none either. In a run, the harness runs as that account and holds the model providers' keys, so the agents can reach those keys. A session's harness gets the keys in the same way ([Risks and responsibilities](/docs/security/risks-and-responsibilities/)). The GitHub credential is stored only for the service of the `github` extension.

## Ways to watch and steer

In direct mode, you steer the harness in your terminal. For the runs of autonomous mode, use:

- GitHub comments, the way you started the run.
- The web UI: `abox web`.
- The command line, for example `abox status`.

## What works today

The box is Ubuntu or Debian. GitHub is the only code host, because the `github` extension is the only code host extension. There are two harnesses, Claude and OpenCode, and each works in both modes. A box holds one or both, as you choose at install. A run takes the harness its task, its repository or its project names, else the one you chose for the box, which `abox harness default ID` changes. Each takes your API keys or a subscription: Claude takes an Anthropic API key or your own Claude subscription sign-in. OpenCode takes one key for each provider, including the key of a subscription plan, and no subscription sign-in. A session opens the one you name, `abox claude` or `abox opencode` (see [Harnesses](/docs/how-to/harnesses/)). Each harness is an extension of abox, and more can join.

**Next:** [A box in 10 minutes](/docs/get-started/first-box/)
