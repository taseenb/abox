---
title: Plan first, then build
description: "Have abox plan a task before it builds: the questions, the draft pull request that holds the plan, changing it with a comment, approving it, and the phases that follow."
sidebar:
  order: 17
---

Comment `/abox plan` to have abox plan the work before it builds anything. abox reads the repository, asks you its open decisions, writes a plan in a draft pull request, and waits. It builds only after you approve the plan.

![A plan in its lane. The lead reads the code and writes the plan, and a draft pull request that holds it goes to GitHub. The builder and the reviewer have nothing yet.](/docs/art/plan-light.svg)

**Prerequisites:** a box with a repository added ([Add a repository](/docs/how-to/add-a-repository/)), and your name on the people list ([Start a task](/docs/how-to/run-an-agent/#what-you-can-write)).

## Start a plan

On an issue with no task, or a done or stopped one, comment:

```
/abox plan Add a settings loader, with tests
```

The text after `plan` is your request. On any other task, abox refuses `/abox plan` and names the command that applies. For example, `/abox stop` ends a working task, and then `/abox plan` starts a new one.

When a pull request of an earlier task is still open for the issue, abox refuses `/abox plan` and names that pull request. Close it, then comment `/abox plan` again. To correct it instead, comment `/abox` with your request, also with `plan_first`.

abox triages the issue first, and triage asks no questions. Then the lead reads the repository and asks only your choices, never facts it can find itself. These choices are yours: what is in scope and what is out, the name or the interface that a person sees (a command, an option, a file format or a public function), where new code goes when the repository has no convention, and a trade-off between two valid ways. While rounds are left, the lead asks each of them, unless your issue or an earlier answer settles it.

Each round is one comment with numbered questions and a recommended answer. Reply as you do to any round: `1 yes, 2 b, 3: use Postgres`, or `/abox go` to take every recommendation still open. On the box, `sudo abox tasks go TASK` does the same, and so does **Accept the recommended answers** in the web UI. On one line, a comma, a semicolon, or a full stop and a space may separate the answers: `1 yes. 2: length only. 3: a`. This works only on a line that starts with a number. A line that starts with words stays one answer, such as `Use port 80. 2 replicas`. The lead asks again until nothing is open. By default a task asks 5 rounds at most. When none is left, the lead decides, and writes "decided by abox" beside each choice it made. It never writes those words while rounds are left.

## Read the plan

The lead writes the plan in a folder on the task's branch. The folder is named from the issue's number and title, not from your request. For issue 12, "Add a settings loader", the folder is `plans/12-add-a-settings-loader/` by default. A title that is too long is cut at its last hyphen within 40 characters, so the name ends on a whole word. abox opens a draft pull request that holds only that folder. It also comments once on the issue with the link, the phases, the estimate and how to approve. The draft's description shows the plan as first written, and abox does not update it. `abox tasks` and the web UI show the plan's live state.

- `README.md` holds the goal, the decisions, the phases in order, and a line `Budget: $N`. That line is the lead's estimate, in whole dollars from 1 to 500. Without it, the plan has no estimate.
- `phase-1-NAME.md`, `phase-2-NAME.md` and so on hold one phase each. A phase file lists its work as checkboxes: `- [ ] item`. Its `# ` title names the phase. Without a title, the file's name does.

The task is `waiting for approval`, and the issue has the label `agent:waiting`. A plan is valid only when it follows these rules:

- It has a `README.md` and at least one phase file.
- Phase files are numbered from 1 to at most 12, with no gap and one file for each number.
- The NAME in a phase file's name has at most 40 characters: lowercase letters, digits and hyphens.
- Each phase has at least 1 checkbox and at most 200.
- No file is larger than 64 KiB.

When a plan is not valid, the comment says why ("The plan is not valid: … Reply to change it."), and `/abox go` is refused until a change fixes it.

When the lead wrote no file in that folder, abox opens no draft and blocks the task: "The plan was not written. abox found no file in `plans/12-add-a-settings-loader`, the folder this task names. `/abox retry` plans again." Comment `/abox retry` and abox plans again.

## Change the plan

Write a plain comment on the issue, on the draft pull request, or on a line of its diff. A `/abox TEXT` comment changes the plan too. For example: "Merge phases 2 and 3." The lead edits the files, abox adds a commit to the same branch, and the task waits for approval again. The commit's subject ends with ` [plan]`. abox posts the plan again as a new comment. Its first line is `Plan revised.` or `The plan did not change.`

A question gets an answer from the explorer, and talk between people changes nothing. `/abox stop` ends the task and leaves the draft open.

You can pause a task while its plan waits. `/abox resume` then runs nothing: the plan waits for approval again. A text after `/abox resume`, or a message you wrote during the pause, revises the plan.

## Approve the plan

Comment `/abox go`. Only a person on the people list can approve a plan. Two options are read on that line:

| Option | Meaning |
|---|---|
| `budget=N` | the task's budget in whole dollars, from 1 to 500. Without it, the budget is the plan's estimate, else the run limit (`limits.max_cost_per_run_usd`). The day's limit still applies |
| `gates=phase` | wait for another `/abox go` after each phase |

For example: `/abox go budget=12 gates=phase`. At a phase's gate, `/abox go` without `budget=` keeps the task's budget. When that budget is used up, abox refuses it: comment `/abox go budget=N`, with N a new total above what the plan spent. Anywhere else, abox refuses these options.

An approved plan has one budget for all its phases. Every phase, and a revision at a gate, counts against it. When the budget is used up, the task waits for budget, and `/abox resume budget=+N` continues it. The next phase waits in the same way when nothing is left. So does a change to the plan at a gate, an answer to abox's questions, and a yes or a no to a changed decision. abox keeps what you wrote, and the session that `/abox resume budget=+N` opens gets it. After a change at a gate, that session revises the plan, and the task waits for approval again. N must leave more budget than the plan spent. abox refuses a smaller N and names the least N that is enough. One resume adds at most $100. When the plan needs more than that, no resume can continue it, and abox says so.

`/abox retry` on a blocked or stopped phase runs that phase again from its kept work, with your text as a new direction. The retry spends what is left of the plan's budget. When nothing is left, nothing runs: the task waits for budget and keeps your text, and `/abox resume budget=+N` runs the phase again with it. When someone closed the draft, abox refuses the retry and a resume. Open the draft again and comment `/abox retry` to go on with the plan. Or comment `/abox stop` if the task is blocked, then `/abox` or `/abox plan` to start a new task.

`/abox retry` on a stopped plan that waited for approval runs nothing: the plan waits for approval again. With text, the text revises the plan. A plain `/abox` does not wait for approval. Without `plan_first`, it starts a correction on the open draft, which can build the plan. With `plan_first`, abox refuses it and names `/abox retry`. It refuses `/abox plan` too, until you close the draft. If you close the draft, a change, a retry and a resume start nothing. Open the draft again and comment `/abox retry` to go on with the plan, or end the task with `/abox stop`.

You can also approve from the box, or from the web UI. On the box, run `sudo abox tasks go TASK --budget 12 --gates phase`. In the web UI, open the task's page and press **Approve**. The page has fields for the budget and the gates. When no run can start, the approval from the box is refused and nothing is queued. Run the command again later. A `/abox go` on the thread needs no second comment: abox tries it again by itself.

## Follow the phases

abox builds one phase at a time on the draft's branch. Each phase is a new run with a fresh session. The agent ticks the checkboxes as it works, and each phase ends with a commit pushed to the draft. The commit's subject ends with ` [phase N]`, and abox posts the phase's full summary on the pull request, with `phase N of M` in its footer. The issue gets no comment while the phases run, unless you must say `/abox go`. The checkboxes are the progress, in the pull request. `abox tasks TASK` shows it too.

When all of a phase's boxes are ticked, the next phase starts. When some are open, the phase runs once more. If items are still open, the task waits: "Phase 2 ended with 3 items open. `/abox go` goes on to phase 3." With `gates=phase`, the task waits after each phase: "Phase 1 is done. `/abox go` starts phase 2." A `/abox go` gets one line, such as "@alice Approved, budget $12.00." While it waits, a comment changes the plan as before, and `/abox go budget=N` sets the budget again, to more than the task has spent.

`abox tasks TASK` prints the plan and each phase's items. The task's page in the web UI shows them too.

The last phase ends as any build does: the task is in review (`agent:review`). abox posts one delivery on the issue, with a line for each phase. You review the draft pull request and merge it. The plan's folder stays in the merged pull request unless the admin sets `keep_plan` to `false`. Then the last commit removes the folder once the phase ends. abox reads the open items before it removes the folder. With items open, the phase runs once more on its folder, and the delivery says how many items are open, as when the folder stays.

## Plan first by default

The admin can make planning the default. A bare `/abox`, or `/abox` with a message, then plans first. Set it in the configuration ([Edit and sync the configuration](/docs/how-to/configuration/)):

| Key | Default | Meaning |
|---|---|---|
| `repos[].plan_first` | `false` | plan first for this repository's tasks |
| `repos[].plan_folder` | `plans` | the folder for the plan's files on the branch |
| `repos[].keep_plan` | `true` | `false` removes the plan's folder in the last phase's commit |
| `limits.max_question_rounds` | `5` | the most rounds of questions a task may ask, from 0 to 10 |

A project has a `plan_first` too. It replaces its repositories' value for the project's tasks.

For a repository, you can also use `abox repos set OWNER/REPO` with `--plan-first true|false|default`, `--plan-folder PATH|default` and `--keep-plan true|false|default`. `default` removes the repository's own value. The repository's dialog in the web's Configuration sets the same keys ("Plan first", "Plan folder" and "Keep the plan").

```sh
abox config edit
```

A project's task plans in the issue's repository. abox treats the plan's files as untrusted text. It reads only their names, titles and checkbox counts, and nothing in a plan approves anything.

**Next:** [Start a task](/docs/how-to/run-an-agent/)
