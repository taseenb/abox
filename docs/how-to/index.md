---
title: How-to
description: "Everyday tasks on a box: starting, talking to and controlling a task, working in direct mode, repositories, models, harnesses, extensions, projects, secrets, the web UI, prompts, skills, the configuration, backups, the doctor, logs and questions to abox."
sidebar:
  order: 0
---

Each page does one task. Laptop commands go to your default box, which is the first box that you added. For another box, put `-b BOX` after `abox`: `abox -b BOX status`. On the box itself, the same command runs with `sudo` where it needs root.

**Prerequisites:** an installed box ([Install a box](/docs/installation/install-a-box/)).

## Autonomous mode: hand over a task

- [Start a task](/docs/how-to/run-an-agent/): the `/abox` comments, who may write them, what a mention does in each state, and what to do when nothing happens.
- [Talk to a task](/docs/how-to/talk-to-a-task/): plain comments on the thread, answers to abox's questions, a changed decision, and a question for the explorer.
- [Control a task](/docs/how-to/control-a-task/): stop, retry, pause and resume, the budget, long tasks, and the same from the box and the web UI.
- [Plan first, then build](/docs/how-to/plan-first/): `/abox plan`, the plan in a draft pull request, changing it, approving it and the phases.

## Direct mode: drive the harness yourself

- [Work in direct mode](/docs/how-to/sessions/): open a session with `abox claude` or `abox opencode` in a project or a repository, and send the work with `abox push`.

## The box, for both modes

- [Add a repository](/docs/how-to/add-a-repository/): tell the box which repositories to serve.
- [Choose a model and limits](/docs/how-to/models-and-limits/): the default model, per-role models, provider keys and cost limits.
- [Harnesses](/docs/how-to/harnesses/): Claude, OpenCode or both, swapping between them, and Claude's API key or subscription sign-in.
- [Add, remove and purge an extension](/docs/how-to/extensions/): the official ones and extensions from outside.
- [Give a repository secrets](/docs/how-to/secrets/): keys that the agents and your sessions can use without seeing them.
- [Open the web UI](/docs/how-to/web-ui/): the tunnel, the login and the pages.
- [Change the prompts](/docs/how-to/prompts/): your own text for the runs and the agents.
- [Add and sync skills](/docs/how-to/skills/): your own skills for every agent, from a folder or a git repository.
- [Edit and sync the configuration](/docs/how-to/configuration/): edit the configuration, and keep your laptop's copy and the box's the same.
- [Back up and restore](/docs/how-to/backup-and-restore/): archives, the nightly backup, restoring a box.
- [Read the doctor](/docs/how-to/doctor/): the box's health check and `abox status`.
- [Logs and history](/docs/how-to/logs-and-history/): the run ledger, the journal, the audit trail.
- [Ask abox a question](/docs/how-to/ask/): `abox ask`, what it sends to the model, what it costs, and the skills you can export.
- [Work on several repositories as a project](/docs/how-to/projects/): group repositories into one task, its limits, its runs and its session folder.

**Next:** [Add a repository](/docs/how-to/add-a-repository/)
