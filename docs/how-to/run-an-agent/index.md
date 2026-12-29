---
title: Start a task
description: "Start a task with a /abox comment on an issue or a pull request: who may write, the commands, what a mention does in each state, and what to check when nothing happens."
sidebar:
  order: 2
---

This is how you use autonomous mode: you hand over a task, and your harness, Claude or OpenCode, works on it with nobody at the keyboard. To drive the same harness yourself, use [direct mode](/docs/how-to/sessions/).

You start a task with a comment line that starts with `/abox`. This page shows who may write, what you can write, and what each state of a thread does with it. Then you can [talk to the task](/docs/how-to/talk-to-a-task/) and [control it](/docs/how-to/control-a-task/).

**Prerequisites:** a box with a repository added ([Add a repository](/docs/how-to/add-a-repository/)).

## What you can write

A comment must be written by a person on the box's people list, on an issue or on a pull request abox opened. Add yourself first. The GitHub setup asks whether to add you. You can also add yourself on the box, with your GitHub login:

```sh
sudo abox people add you github:YOUR_LOGIN
```

A project can have its own people list. For the project's repositories, that list replaces the box's list. Add yourself to it with `sudo abox people add you github:YOUR_LOGIN --project NAME`. From your laptop, `abox people add` does the same on the box.

`sudo abox people list` shows the list and the recent refusals, and `sudo abox people remove you` removes a person. Without root, `abox people list` prints the lists and `The recent refusals need root: sudo abox people list shows them.`

Anyone else who writes `/abox` gets one reply for each person and thread, and nothing starts. Each time abox reads the comments, it answers at most 5 of these people, newest first. The others get no reply. A person on a closed thread gets no reply. `sudo abox people list` shows who was refused, when and where, under `Recent refusals`. For a comment or an issue body that was edited, the author is whoever last edited it. So if you edit someone else's comment to add `/abox`, you become its author. Write your own comment instead. When GitHub cannot name the editor, the author is `github:ghost`. abox always refuses it, and no people list can hold it.

| Comment | Meaning |
|---|---|
| `/abox` | do what the issue asks |
| `/abox <message>` | the same, with your message as guidance; mid-run it steers the work |
| `/abox model=PROVIDER/MODEL[#VARIANT] <message>` | the same, on that model (and variant) for the lead and its builders |
| `/abox variant=VARIANT <message>` | the same, on the box's lead model with that variant (Claude's effort, OpenCode's variant) |
| `/abox harness=ID <message>` | the same, on that harness (an id or its alias) and its models |
| `/abox status` | reply in one line with the state, phase and cost so far, and how to follow the task (it must be the whole message) |
| `/abox stop` | stop the task: leave the queue, end a wait or a pause, or end the run; the work is kept (the whole message) |
| `/abox retry [message]` | run a blocked or stopped task again; the message goes to the agent as guidance |
| `/abox pause` | pause the task: its agent hands off, its work is kept and nothing is pushed (the whole message) |
| `/abox resume [new direction] [budget=+N]` | continue a paused task, or one that waits for budget; the text is a new direction, and `budget=+N` adds N dollars (1 to 100) to the budget |
| `/abox plan [message]` | plan the work first: abox asks its questions, writes a plan in a draft pull request and waits for your approval ([Plan first, then build](/docs/how-to/plan-first/)) |
| `/abox go [budget=N] [gates=phase]` | approve a plan that waits for approval, with a budget of N dollars (1 to 500) and optionally a wait after each phase. Approve the push of a [security-sensitive change](/docs/how-to/control-a-task/#approve-a-security-sensitive-change). Otherwise accept abox's recommended answers to the questions that are still open |
| `/abox help` | reply with the commands and the options (the whole message) |

A model override picks the run's model. It uses `model=` and `variant=`, at most one of each, as whole words anywhere on the `/abox` line itself. Examples are `/abox model=anthropic/claude-sonnet-5-5#high fix the flag` and `/abox variant=max`. The harness checks the override before anything starts, with the same check as `abox model set`. If the override is malformed, or the harness cannot run it, abox answers on the thread and nothing starts. The harness cannot run an unknown model, a variant that the model lacks, or a provider without a key. Whoever may start a run may override its model, and there is nothing else to configure. The override sets the lead's model and its builders' model. A reviewer keeps its own model, so the review stays independent. Triage keeps its harness's model. The run's cost line and ledger (`trigger.override`) name the override. The text below the `/abox` line never sets a model.

A box may hold two harnesses, such as Claude and OpenCode ([Harnesses](/docs/how-to/harnesses/)). A run starts on the harness that `harness=` names, as a whole word on the `/abox` line, beside `model=` if you like. It takes the harness's id, such as `claude-code`, or its alias, `claude`: `/abox harness=claude fix the flag`. Without it, the run starts on the repository's harness, else on the project's harness, else on the box's default. Every role of the run uses that harness and its models, triage included, and `model=` is checked against them. If the harness is not installed or has no model, abox answers on the thread with the fix and nothing starts. A steer goes to the run on its own harness, so `harness=` on a steer changes nothing.

An issue whose body holds a `/abox` line starts a run as a comment would. The text after `/abox` in the body is the request, and the same rules apply (who wrote it, and that it is not in a quote or code fence). abox reads the body when the issue is opened, and when an edit soon after adds `/abox` to it. Each issue's body starts one run at most, so editing it again does nothing. abox ignores an edit that adds `/abox` to an issue opened more than 10 minutes before abox's last read of the repository. Comment instead. A pull request's body never starts anything.

A review submitted on a pull request abox opened counts as a comment on it. A `/abox` line in the review's body starts a correction, under the same rules, whether the review approves, requests changes or only comments. A review with no body does nothing. abox does not read an edited review again.

Assigning the issue and `@`-mentions do nothing. Neither does `/abox` in a quote or code fence.

## What a mention does

The state of the task decides, not what you wrote:

| The task is | `/abox` does |
|---|---|
| new, done or stopped (no `agent:*` label) | triage it, then build, test and open a draft pull request. On a stopped task it starts over. If abox's pull request for the issue is still open, it starts a correction on that pull request instead. `/abox plan` plans first instead, and so does `/abox` when `plan_first` is set |
| queued or working (`agent:working`) | steer the task: abox adds a 👀 at once, and the agent reads your message at its next step or after it |
| `agent:waiting` | take your message as the answers to abox's questions (five rounds at most, unless the admin sets another limit); `/abox go` takes the recommended answers. If a plan waits for approval, your message changes the plan, and `/abox go` approves it. If a [security-sensitive change](/docs/how-to/control-a-task/#approve-a-security-sensitive-change) waits, your message changes the work, and `/abox go` pushes it. If the task waits for your yes or no to a changed decision, reply `yes` or `no`. If the task waits for its own budget instead, reply `/abox resume budget=+N`. If it waits for the day's limit, reply `/abox resume` after 00:00 UTC |
| `agent:paused` | nothing starts: reply `/abox resume` to continue, or `/abox stop` to end the task |
| `agent:review`, or you comment on the pull request | start a correction on the same branch |
| `agent:blocked` | try again, with your message as guidance |

When you ask a question, abox answers it and builds nothing ([Ask a question](/docs/how-to/talk-to-a-task/#ask-a-question)). abox never merges: the pull request is a draft and a human merges it.

A repository or its project can set `plan_first`. The project's setting wins. When it is on, a bare `/abox` that starts a task plans first ([Plan first, then build](/docs/how-to/plan-first/)).

After the start, write plain comments on the thread ([Talk to a task](/docs/how-to/talk-to-a-task/)). To stop, retry, pause or resume the task, or to add to its budget, use the commands in [Control a task](/docs/how-to/control-a-task/).

## The new-thread hint

When a person on the people list opens an issue without `/abox`, abox replies once: "Comment `/abox` to start, or `/abox plan` to plan first." Nobody else gets this reply. abox posts no hint when the same poll holds an `/abox` on that issue (anyone's), or when the issue is already closed. To turn it off for a repository, run `abox repos set OWNER/REPO --new-thread-hint false`, or set `"new_thread_hint": false` on its entry under `repos` ([Configuration](/docs/how-to/configuration/)).

## Several runs and the queue

Runs in different repositories go at the same time, up to `limits.max_parallel_runs`. A repository has one run at a time unless its own `max_parallel_runs` allows more.

![A box from above with several runs side by side, a lane for each. Two are active, one waits for a person, one has delivered its pull request, and two more are in the queue. A person's session is apart from the lanes.](/docs/art/map-light.svg)

A mention that cannot start now waits in a queue. The queue holds 20 mentions, and abox refuses the next one. A mention also waits when the runs in flight could use up the day's limit, or when the box is short of memory or disk. `abox tasks` shows `queued (#N)`.

A repository that allows more than one run gives each its own working tree. A new run builds beside the others only when the files that triage says it will change do not overlap theirs. It waits when either side touches a lockfile, a manifest or a `migrations/` folder, or when triage cannot name the files. A waiting run posts no comment, starts by itself, and `/abox stop` takes it out.

## When a run is blocked

A run that cannot go on stops, and its comment says why.

![A blocked run in its lane. The change is at the end of the lane, and a cross stands where the tests failed. Nothing goes to GitHub.](/docs/art/blocked-light.svg)

`/abox retry` continues it from the work it kept ([Control a task](/docs/how-to/control-a-task/)).

## When nothing happened

abox reads an idle repository about once a minute, so wait a minute first. Then check the box:

```sh
abox status
abox repos list
abox journal -n 100
abox run --dry-run --ignore-pause
abox config show --deployed
```

- `abox status` shows whether the box is on standby. On standby, no task starts and abox reads nothing new. Run `abox standby off` to end it. It also says when the box has no harness or repository host, or when agentd is not running, with the command that fixes it.
- `abox repos list` shows whether the repository is on the box and enabled. abox reads no other repository, and it gives no reply there.
- `abox run --dry-run` lists the waiting `/abox` mentions and what each would do, and it writes nothing. The `--ignore-pause` flag makes it run even on standby.
- If you are not on the people list, `sudo abox people list` shows your comment under `Recent refusals`. Run it on the box.
- On a box that uses a token, abox ignores the comments of the token's own account. Comment from another account, or use the box's [GitHub App](/docs/installation/github-app-or-token/). `abox doctor` warns with `same account` when the token's account owns the repository.
- abox reads a comment once. What you edit into a comment that it has read does nothing, so post it as a new comment.

abox sends no notification of its own. Its comments on the thread reach you through GitHub's notifications.

abox never replays comments older than the repository's first poll.

**Next:** [Talk to a task](/docs/how-to/talk-to-a-task/)