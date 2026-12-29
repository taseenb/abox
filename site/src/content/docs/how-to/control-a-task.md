---
title: Control a task
description: "Stop, retry, pause and resume a task, add to its budget, follow a long task, and do the same from the box and from the web UI."
sidebar:
  order: 2.2
---

You control a task with commands: on its thread, on the box and in the web UI. This page shows how to stop, retry, pause and resume a task, and how to follow it.

**Prerequisites:** a task that has started ([Start a task](/docs/how-to/run-an-agent/)).

## Stop a task and retry it

`/abox stop` cancels the task. A running task ends at once, and abox pushes nothing. abox keeps the run's work as one commit on its branch, in the box's own clone, and never pushes it. abox keeps the run's own branch only. If the agents moved the tree to another branch, abox keeps nothing for a retry, and its log says so. abox replies on the thread with "Stopped." and the commands to go on. When it kept some work, the reply adds "The work is kept for a retry." A stop from the box or the web UI says "Stopped by an admin." While abox is delivering a task and has already pushed the change, a stop is refused. Close the pull request to end the task.

A stop works on a task with no run too. It takes a queued start out of the queue, and it cancels a task that waits, is paused, is in review or is blocked. The box and the web UI do the same. A stop on a task in review ends the task, and its pull request stays open. Only a task with nothing to stop is refused: a stopped task or a done task. On the thread, the answer is "Nothing is running for this issue, so there is nothing to stop." The box and the web UI say "Nothing is running or waiting for this task."

`/abox retry` continues the kept work, on the base it started from. A plain `/abox` on a stopped task starts over: abox forgets the kept work and the decisions. If the task's pull request is still open, a plain `/abox` starts a correction on that pull request. To start from the beginning, close the pull request first. On a blocked task, both run the task again. Text after `/abox retry` goes to the agent as guidance. A retry takes no `budget=` ([Add to a task's budget](#add-to-a-tasks-budget)). `/abox retry` works on a blocked or stopped task only. On any other task it refuses, and its answer names the command that applies. The box and the web UI follow the same rule. A retry is refused when the day's budget is spent, until 00:00 UTC. A retry of a blocked or stopped phase runs that phase again, and a retry of a stopped plan that waited for approval runs nothing ([Plan first, then build](/docs/how-to/plan-first/)). Any other retry is a correction when abox's pull request is open. With none open, triage runs again.

![A correction in its lane. It starts at the lead, with no triage. The builder makes the change, the reviewer reads it, and one more commit goes to the pull request.](/docs/art/correction-light.svg)

The task keeps its work until abox delivers a change or a new task starts. If you pause or stop a retried run before it changes a file, the next retry or resume still continues from that work.

If someone pushes to abox's pull request after you stop or pause a correction, the kept work cannot continue. The task blocks and says so. Run `/abox stop`, then comment `/abox` to work from the pull request as it is now.

## Pause and resume a task

`/abox pause` asks the agent to hand off, then ends the run: the work is kept as a local commit, the slot is freed and nothing is pushed. abox replies "@alice Paused. The work and the handoff are kept." The task shows `agent:paused`, spends nothing, and stays paused through a reboot. A pause during triage or delivery waits for that step to end. If the step ends the task's run, for example with a delivered pull request, the task does not pause, and abox says so. Once the change is pushed, a pause is refused. An agent that does not hand off within 10 minutes is interrupted, and the task pauses without a handoff.

`/abox resume` starts a new run from the kept work and the last handoff. Text after it is a new direction, and it replaces the handoff's next steps where they differ. `/abox stop` ends a paused task instead. When you paused the task while its plan waited for approval, a resume runs nothing: the plan waits for approval again ([Plan first, then build](/docs/how-to/plan-first/#change-the-plan)).

## Add to a task's budget

A run of a task has a budget (`limits.max_cost_per_run_usd`), counted across its sessions, its pauses and its resumes. A retry, a correction, an answer to triage's questions and a change to a plan that is not approved yet each start a new budget of one run's limit. So a task can cost more than this limit in total. Only the day's limit caps the total. An approved plan has one budget for all its phases, and a revision at a gate counts against it too. A retry of a blocked or stopped phase spends what is left of that budget. When nothing is left, the task waits for budget ([Plan first, then build](/docs/how-to/plan-first/)).

When a planning run, a build or a correction reaches its budget, the agent hands off and the task waits (`waiting for budget`, `agent:waiting`). Reply `/abox resume budget=+10` to continue with $10 more. `budget=+N` adds N dollars, from 1 to 100. It works on a resume only: abox refuses it on `/abox retry`. A resume never refills the budget. When a paused task's approved plan has no budget left, a plain `/abox resume` is refused too. For an approved plan, N must leave more budget than the plan spent. abox refuses a smaller N, adds nothing, and names the least N that is enough. If the budget has no limit, `budget=+N` adds nothing. A task that waits for the day's limit needs a plain `/abox resume` after 00:00 UTC ([Cost limits](/docs/how-to/models-and-limits/#cost-limits)). A task also has a limit on its sessions ([Long tasks](#long-tasks)).

## Approve a security-sensitive change

A change to a CI or ownership file needs a person's approval before abox pushes it. A code host can run a changed CI file as soon as its branch is there, with the repository's secrets, so a warning on the pull request would come too late.

The security-sensitive files are:

- GitHub's `.github/workflows/`, `.github/actions/` and `CODEOWNERS`;
- the CI files of GitLab, Forgejo, Gitea, Woodpecker, CircleCI, Travis CI, Jenkins and Azure Pipelines;
- any path that the repository host adds.

When a run's change touches one of them, and its tests and the secret scan pass, the run ends and the task waits. Nothing is pushed. The comment "**This work needs your approval before abox pushes it.**" names the files and shows what changes in them, and says so when it leaves something out. In a project, a file in another repository is named but not shown: read it on the run's page in the web UI. A person on the people list, or an admin, has three answers:

- **`/abox go`** approves it. abox pushes that exact change, with no new session and no new test run. It looks for secrets once more. The pull request opens with "Security-sensitive changes": the files, and who approved them.
- **A reply** asks for a different change. The agent goes on from the work that abox kept, and the new change waits for approval again. Words that only agree, such as "looks good", push nothing: abox answers that `/abox go` approves.
- **`/abox stop`** ends the task. The work is kept for a retry.

If the push fails, the comment says why, and the change is kept. Fix the cause, then comment `/abox go` again. A GitHub App with no permission for workflows, or a classic token with no `workflow` scope, cannot push a change to `.github/workflows/`. abox says so when it asks.

From the box, `abox tasks TASK` shows the files and the command that approves them, `abox tasks go TASK --change ID`. The id names the change that you read, so an approval never pushes another one. For the same reason, abox refuses an `/abox go` written before its question. In the web UI, use **Approve and push** on the task's page. A correction of a pull request follows the same rule. What you push from your own session does not wait: you are its author.

Other risky files do not wait. When a change touches dependencies, containers, or release and deploy scripts, the pull request lists them near its top under "High-risk changes".

The approval covers the files that it names. Tests and build scripts can run in a branch's CI too, and an agent can change them with no wait: [keep strong secrets away from branch builds](/docs/security/what-you-should-do/#keep-strong-secrets-away-from-branch-builds).

## Long tasks

A planning run, a build or a correction can run longer than one agent session holds. When the lead's context grows past the handoff point (300,000 tokens by default, and never more than 70% of the model's window), abox reminds it to hand off. abox counts a Claude model's window as 200,000 tokens, so a Claude lead hands off at 140,000 tokens at most, whatever the setting says. The lead writes what is done, what comes next and what the next session must know, and abox opens a fresh session, with a fresh lead. In a build or a correction, abox first runs the repository's `setup` and `test` commands, and the next prompt starts with their result. The branch, the budget and the task stay the same.

A task may use `limits.max_sessions` sessions, 50 by default. After the last one, the task pauses, and `/abox resume` gives it as many more.

A new task on the same issue starts its own count, and abox sets the earlier task's handoffs aside, so the new task never reads them. `abox tasks TASK` shows the session (`session 3 · 182k of 300k`), the budget and the handoffs, and `abox tasks TASK --handoff N` prints one. The task's page in the web UI lists them too. Once a run has handed off, the web UI names its session (`session 3`) beside its phase. In a finished run, `abox history RUN` and the web UI show each handoff (`handed off to session 3`) and number the leads (`lead, session 3`). The handoffs stay on the box, masked, and abox never pushes them. The admin sets the point with `handoff_tokens` on a repository or a project ([Cost limits](/docs/how-to/models-and-limits/#cost-limits)).

## Following a task and the labels

abox keeps no status on the issue. A task's start gets one comment, "Working on it." ("Planning first." for `/abox plan`), with the commands to follow it: `abox tasks` and `abox web --open /tasks/…`, which opens the task's page in the web UI after the login. `abox tasks` shows the state and the phase, such as `working (building)`, `queued (#2)`, `waiting for answers`, `waiting for approval`, `waiting for approval to push`, `waiting for confirmation`, `waiting for budget`, `paused`, `review`, `blocked`, `stopped` or `done`.

`/abox status` answers in one line with the same state, such as `Working · building · $0.31 so far.` abox writes a new comment only when it needs you or when a command changes the task's course: its questions, the delivered change, a failure or a limit, a refusal, and a one-line reply to `stop`, `pause`, `resume`, `go` and `retry`. It also replies to `/abox status` and `/abox help`. It answers a question too, and says when it kept a message or could not use it ([Talk to a task](/docs/how-to/talk-to-a-task/)). Each command from a listed person gets a 👀 reaction.

Every comment ends with one footer line in small text, for example `<sub>abox · delivered · PR #12 · $0.31 · run 4f2a9c1e</sub>`. It names the kind of comment, the pull request, the task's cost so far and the run. A delivery says `Draft PR #12 is ready for review.`, up to 5 lines of summary and how to ask for a change. A block is one line: "abox cannot continue: REASON." and who acts. When triage blocks on questions, up to 5 of them follow as a list. A reply to it, with a fix, a decision or an answer, runs the task again. The steps to fix it are on the box: `abox history 4f2a9c1e` prints them, and the web's run page shows them.

abox also sets one label on the issue, `agent:working`, `agent:waiting`, `agent:paused`, `agent:review` or `agent:blocked`. A stopped task and a done task show no label. The labels show the state. They are not commands: a mention starts what the task's state allows ([Start a task](/docs/how-to/run-an-agent/#what-a-mention-does)).

## Control a task from the box

```sh
abox standby on
abox standby off
abox standby skip
abox tasks
abox tasks TASK
abox stop TASK
abox retry TASK --message "use the v2 API"
abox steer TASK "add a test"
abox pause TASK
abox resume TASK "add a test" --budget 5
abox tasks go TASK --budget 12 --gates phase
```

`abox tasks` lists the tasks with their state, cost and how long they have been in it. On a terminal of 80 columns or more, a running task also shows [its lane](/docs/how-to/doctor/). `abox tasks TASK` shows one task, its runs, its session, its budget, its handoffs and its decisions. `TASK` is `SOURCE:THREAD` (`github:acme/api#12`), the thread alone when only one task has it, or a run id (in full, or its last 8 hex digits). `abox stop`, `abox retry`, `abox steer`, `abox pause` and `abox resume` each print agentd's answer in one line: `Accepted:`, `Queued:` or `Refused:`, and why. A refusal exits 1. `abox steer` sends your message to the task's agent. Its answer starts with `Accepted (applied now):` or `Queued (for after this step):`. It works only while the task runs or is queued, and it is refused on any other task. Use `abox retry TASK --message TEXT` on a blocked or stopped task, `abox resume TASK TEXT` on a paused one, and a comment on the thread for the others. `abox retry --message` directs the retry. `abox stop` does what `/abox stop` does, and `abox retry` does what `/abox retry` does. `abox tasks go TASK` approves a plan, or a phase's gate, that waits for approval, as `/abox go` does, and the push of a security-sensitive change. On a task that waits for answers, it takes the recommended answers instead ([Plan first, then build](/docs/how-to/plan-first/)).

`abox pause` asks the agent to hand off, then pauses the task. Its work is kept, and nothing is pushed. `abox resume` continues a paused or out-of-budget task. A text gives a new direction, and `--budget N` adds N dollars to the task's budget. `abox tasks TASK` shows the session, the budget and the handoffs. `abox tasks TASK --handoff N` prints one handoff.

On a terminal, `abox stop`, `abox retry`, `abox pause`, `abox resume` and `abox tasks go` without a `TASK` offer the tasks to choose from. Without a terminal, as in a script, a `TASK` is required. `abox steer` always needs a `TASK` and a text.

On the box itself, write `sudo abox` in place of `abox`. `abox status` lists the runs in flight, and `abox history` lists the ended ones. Like the web UI's Runs page, they list runs only: an explorer's answer or a read of your plain messages is no run ([Logs and history](/docs/how-to/logs-and-history/)).

## Standby

`abox standby on` stops new work but does not interrupt a task that is already running. That task keeps working and spending. abox does not check its budget and delivers nothing until you run `abox standby off`. While the box is on standby, abox reads no comments. Use `abox stop TASK` to end a running task, on standby too. abox refuses `retry`, `steer`, `pause`, `resume` and `tasks go` on standby: `The box is on standby. Run sudo abox standby off first.`

When you turn standby off, abox reads the ones made meanwhile. Under an hour, `abox standby off` just turns standby off. After more than an hour, it asks `The box was on standby for 5 h. Read the comments made meanwhile, or skip them? [read/skip]`. `--read` and `--skip` answer the question, and with no terminal and no flag, the command changes nothing.

`abox standby skip` skips the comments made meanwhile and prints `Skipped the backlog: every source reads from now.` Each source reads from the moment abox received the skip, so a comment made right after it is read, even in the same second. A source that a wait holds back is asked later and may read from then, and the output says when: `held back, it is asked in 2m and may read from then`. `abox standby on` while standby is already on keeps the start of that standby.

## Control a task in the web UI

A task's page in the web UI has a button for each command, and a form to steer. The header's Standby switch turns standby on at once. After more than an hour on standby, turning it off asks "Turn standby off?" with **Cancel**, **Skip** and **Read**, as `abox standby off` does. A button on a task's page shows only where its command applies to the task's state. Each button asks you to confirm, and then shows agentd's answer. When agentd refuses, the page shows the reason.

- **Stop** asks "Stop the task on THREAD?" and says what a stop does in the task's state. On a working task it interrupts the run and keeps the run's work on its branch. On a queued task it removes the start that waits in the queue. On a task that waits for answers it stops waiting and cancels the task. In any other state it cancels the task and keeps its work.
- **Retry** runs a blocked or stopped task again. Its dialog has an optional message for the new run.
- **Pause** asks the agent to hand off, then ends the run. A queued task pauses at once, and so does a task that waits for answers or approval. A task that waits for budget, for a yes or no to a changed decision, or for approval to push, cannot be paused.
- **Resume** continues a paused task, or a task that waits for budget. Its dialog has an optional new direction and a field to add to the budget, from 1 to 100 dollars. The budget is optional on a paused task. It is asked for on a task that waits for budget.
- **Approve** approves a plan, or the next phase, that waits for approval. Its dialog has an optional budget, from 1 to 500 dollars, and a box for gates: wait for approval after each phase.
- **Approve and push** pushes a [security-sensitive change](#approve-a-security-sensitive-change) that waits. The page names the files and links to the change.
- **Accept the recommended answers** takes the recommendation of every open question, on a task that waits for answers. It does what `/abox go` does on the thread.
- **Steer** sends a message to the agents on a task that runs or is queued.

The page also shows what the task waits on: answers, a yes or a no to a changed decision, its budget, approval, or its turn in the queue ([Open the web UI](/docs/how-to/web-ui/#what-is-in-it)).

**Next:** [Work in direct mode](/docs/how-to/sessions/)
