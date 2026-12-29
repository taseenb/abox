---
title: Work on several repositories as a project
description: "Group repositories into a project, move or add one, rename it, read its limits and runs, and open its session folder."
sidebar:
  order: 16
---

A project groups configured repositories under one name. An issue on any member starts one task for the whole project, and each repository that changed gets its own draft pull request.

**Prerequisites:** a box with the repositories already added ([Add a repository](/docs/how-to/add-a-repository/)).

## Make a project

```sh
abox project add shop acme/api acme/web --max-parallel-runs 2
```

The command shows the plan and asks `Apply the plan?`. `--yes` applies without asking. Without a terminal, the command changes nothing and prints the command to run again with `--yes`. Your laptop's copy of the configuration follows at its next sync.

The name has 2 to 32 characters: lowercase letters, digits and hyphens, starting with a letter. It cannot be an abox command or taken by another project.

In the web UI, open **Configuration**, then **Projects**, then **Add a project**.

## Add or move a repository

```sh
abox project set shop --add acme/docs
```

A repository is in one project at most. When `acme/docs` is in the project `tools`, the command asks `acme/docs is in the project tools. Move it to shop?`. Answer yes, or run it again with `--yes`, to move it.

The move is refused when it would leave `tools` with no repository. Run `abox project remove tools` instead. It is also refused while a run of `tools` works on the repository. Wait for the run, or run `sudo abox stop TASK`.

To add a repository that the box does not serve yet, run `abox repos add OWNER/REPO` first. In the web UI, **Edit** on a project lists the repositories of other projects too, and ticking one moves it. **Add a repository** inside the dialog runs the wizard of the Repositories tab, and comes back. **Move to a project…** in a repository's `⋯` menu opens the chosen project's dialog with the repository ticked.

To take one out, run `abox project set shop --remove acme/docs`. The repository stays configured.

## Rename it

```sh
abox project rename shop store
```

The new name follows the same rules as a new one. The command is refused while a run of the project is in flight. A thread of the project keeps working under the new name, and the run history keeps the old name. In the web UI, **Rename** is in the project's `⋯` menu.

A renamed project keeps its Memory. abox keeps the newest 100 renames, and while a name is among them, no other project can take it. The members' `AGENTS.md` files share 12,000 characters, at least 3,000 each. Members past that are named only, and the agents read their file in the folder.

## Its limits

```sh
abox project set store --max-parallel-runs 3 --timeout-min 90
abox project show store
```

A limit of 0 removes it. Without `--max-parallel-runs`, a project runs one task at a time. A member's limits are the project's. `abox repos set` warns when you set a member's limit that the project's replaces, and the Repositories tab says `limits: the project's (store)` on its row. `abox project show` names each member whose own `max_parallel_runs` differs from the project's. When the box does not have the project yet, it ends with `not applied yet. Run abox project set NAME --yes to apply it.` In the web UI, **Apply** on that project does it.

## Its harness

```sh
abox project set store --harness claude
```

On a box with two harnesses, a project may name the harness its runs start on (an id or its alias). A task's own `harness=` comes first, then the repository's harness, then the project's, then the box's default. `--harness ''` goes back to the default, and a harness that is not installed is refused. `abox project show` names it, and in the web UI the project's **Edit** dialog has a Harness field when more than one harness is installed.

## Its people and plan

A project can have its own list of people. It replaces the box's list for the project's repositories:

```sh
abox people add alice github:alice --project store
```

A project can also set `plan_first` ([Plan first, then build](/docs/how-to/plan-first/)) and `handoff_tokens` ([Long tasks](/docs/how-to/control-a-task/#long-tasks)) in the configuration. For the project's tasks, they replace the values of its repositories.

## Its runs

```sh
abox history --project store
```

The name is matched without case. In the web UI, the **Runs** page has a **Project** filter, and a run's project badge links to it.

## Open tasks when the project changes

A task keeps the repository or the project that it started in. If its repository joins a project later, the task stays that repository's own.

A run at work keeps the members it started with, and delivers a member's work even when you remove that member meanwhile. The task's next run takes the project's members as they are then. It also keeps each repository that still has an open pull request of the task.

A disabled member is left out of the project's tasks. If you remove the project, its open tasks cannot run again: abox answers `/abox` there with one reply, and you open a new issue for more work.

The task is done when every one of its pull requests is merged. If one was merged or closed, a correction cannot change that repository again: open a new issue for that work.

## Its session folder

In direct mode, open a session in the project, on the box or from your computer. Give the project's name for PROJECT. With Claude, use `abox claude PROJECT`.

```sh
abox opencode PROJECT
```

When the work is done, push it:

```sh
abox push PROJECT -m "Add the checkout" --pr
```

A session opens the folder `~abox-dev/work/project.NAME`, with one folder for each member inside it. A member has no folder of its own outside it. `abox opencode acme/web` opens the project and starts the harness in the member's folder, and `abox push acme/web` pushes that member only. `abox push PROJECT` pushes each repository that changed. After `abox project rename`, the next open moves the folder to the new name. A removed member's folder is kept, and the next open says where it is. See [Work in direct mode](/docs/how-to/sessions/).

## List and remove projects

```sh
abox project list
abox project remove store
```

`list` shows each project with its repositories. `remove` removes the project. Its repositories stay configured.
