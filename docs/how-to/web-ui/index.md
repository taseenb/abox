---
title: Open the web UI
description: "Open the box's web UI through an SSH tunnel, log in and find your way around."
sidebar:
  order: 7
---

The web UI shows the box's runs and settings in your browser. It listens only on the box's own `127.0.0.1:49381`, so you reach it through an SSH tunnel that abox opens for you.

**Prerequisites:** a box and the client ([The client on macOS and Linux](/docs/installation/client/)).

## Open it

```sh
abox web
```

This opens the tunnel, asks the box for a login link, logs you in and opens your browser. Press Ctrl-C to close the tunnel again.

With several boxes, `abox web` opens the page of all your boxes, and a press on a box opens it. To open one box directly, name it: `abox -b BOX web`.

Variations:

```sh
abox web --print
abox web --no-login
abox web --detach
abox web --open /tasks/KEY
```

- `--print` prints the one-time login link instead of opening it.
- `--no-login` opens the tunnel and the page only.
- `--detach` keeps the tunnel in the background.
- `--open PATH` opens that page after the login, such as a task's page.

The login link works once and lasts 5 minutes. The login cookie lasts 8 hours. A restart of the web UI ends all logins, for example after an upgrade or a reboot.

A sensitive change needs a login from the last 10 minutes. Examples are a new credential, a switch of GitHub between the App and a token, a repository, the people list, a skill, the configuration file, and adding or updating an extension. Standby, the task controls, the limits, the models and removing an extension do not need one. The page then says "This needs a fresh login link" and offers **Log in again**. You can also run `abox web` again.

Each box you register gets its own local port, starting at 49390, so several boxes can be open at once. A box's local port is never one of the box's own ports, 49380 to 49389, which a VM on your computer can forward. A registration inside that range moves once, and `abox web` says so. abox closes a `--detach` tunnel on the old port itself and says so.

## Open it again

If the tunnel is already open, in another terminal or in the background, run the same command, without `--detach`:

```sh
abox web
```

abox opens no second tunnel. It asks the box for a fresh login link, logs you in through the tunnel that is already there, opens your browser and exits. Use it when the login expired or you closed the tab. `--print` prints only the link, and `--no-login` opens the page without logging you in.

## See what is open

```sh
abox web status
```

It first shows what holds the box's local port. Here, it is an `abox web` of yours in another terminal. It then shows the web UI's unit, port and installed UI:

```
  Open at     http://127.0.0.1:49390/
  Held by     abox web (pid 5151), in another terminal, since 10:02
  Open it     abox -b prod web (a fresh login link, through this tunnel)
  Stop it     Ctrl-C in its terminal, or: abox -b prod web close
```

The block above is for a box named `prod`.

With no tunnel open, it shows `Tunnel none open` and the command that opens one. `--json` adds a `tunnel` field. The field is `null` when no tunnel is open.

## Close it

Press Ctrl-C in the terminal where `abox web` runs, or from any terminal:

```sh
abox web close
```

`abox web close` closes a `--detach` tunnel, stops that box's own `abox web` in another terminal, and cleans up a tunnel that abox left behind. It never stops anything else.

## When the port is held by something else

If the box's local port is held by another box's session or by a program that is not abox, `abox web` opens nothing. It prints the same block, which names who holds the port, and then exits with an error:

```
  Port        127.0.0.1:49390, prod's local web port
  Held by     limactl (pid 55210), not abox
  Move it     abox remove prod, then abox add prod admin@box.example.com --web-port 49391
```

abox never stops a program that is not abox. Give the box the free port that the `Move it` row names:

```sh
abox remove BOX
abox add BOX DESTINATION --web-port 49391
```

## When the page does not open

- The page says "login failed": the link was used already, is older than 5 minutes, or was cut when you copied it. Run `abox web` again. After five failures in a minute, wait a minute.
- The tunnel is open but the browser cannot connect: run `abox web status`, then `abox doctor`. The doctor names a unit that is down.

## From the box itself

On the box, run `sudo abox web`. It prints the tunnel command and a login link. The tunnel command has the form `ssh -N -L 49390:127.0.0.1:49381 you@box`, and the link opens on port 49390 of your computer.

## See all your boxes

With two boxes or more, run it without a box:

```sh
abox web
```

This opens one page of all your boxes. Each one shows its projects and repositories, the agents at work in them, and your open sessions. Press a box to open its web UI. Press Ctrl-C in the terminal to end the page.

- A box on standby has a lid over it.
- A box that doesn't answer is an outline, with the time it last answered.
- A box that is "not read yet" needs your sudo password or a key's passphrase. Press it, and the terminal where `abox web` runs asks for it.
- A box that says "its abox needs an update" has an older abox than your computer. Update it with `abox -b BOX update`.

The page asks the boxes only while you look at it, and rests after 15 minutes without use. If you set `ABOX_BOX`, a box is named, so `abox web` opens that one.

## What is in it

The header has a box switcher, which changes to another box you registered. The boxes that answer come first. A disconnected one is muted and has an unplugged icon. With a `--detach` tunnel, it names the commands to run instead. The header's search field searches runs and trails. The header also shows the box's live status, and **Sign out** ends your login.

The header's Standby switch turns standby on and off. After more than an hour on standby, turning it off asks "Turn standby off?": **Cancel**, **Skip** (skip the comments made meanwhile) or **Read** (read them). The Overview's "Cost per day" stacks the cost of runs and the cost of the explorer and the interpreter ("Runs" and "Explorer and interpreter"). Its Cost card adds both, and "Cost per model" and Statistics count the explorer's and the interpreter's spend with the model that spent it.

The sidebar has two groups. The **Monitor** group has Overview, Swarm, the runs (each with a timeline and its changes), the tasks (each with its state, its plan, its runs, its handoffs, its decisions and its controls), Statistics, Search and Logs. The **Box** group has Health (with the harnesses, the doctor and the audit trail), Configuration, Settings and Ask. A run's page writes each stage's fields in words (a plan as a list, tokens and costs as numbers), and **Raw** shows them as stored. Each page opens with its title and what it is for. Its parts are sections with a header, and lists whose statuses and actions line up in columns.

Overview, Swarm and a run's page draw the runs as lanes. Each run has a lane, which opens when the run starts and closes when it is over. The code stands at the station of the agent at work, and goes to the end of the lane while agentd tests or delivers the change. A run that waits has a ring over it, and the page says why it waits. A panel at the bottom left says what goes on: green for an agent at work, amber for a run that waits for you, red for a blocked run. Point at anything in the figure to see what it is. On a phone, tap it: the next tap opens it.

When a run is over, its page shows how it ended, and you can play it again. Press **Play**, or drag the bar under the figure to any moment. The colours of the bar are the agents that had the run. A long wait is short on the bar, and the clock beside it shows the real time. **What happened** lists the events: press one to go to it. If the trail of the run was deleted, the replay does not show which files the agents were on.

Press a run to see it near by. On Overview, that opens the run's page. In Swarm, the figure goes to the run, with the words of its task, and Escape or **All runs** goes back. **From the corner** and **From above** change the view, and each run lists its agents with their models and costs. The page of a run that ended shows where it ended: the draft that it left, or the step that blocked it.

Near by, the figure links to the pages of the run, each in a new tab. The bubble on the way in and the number on its card open the issue, the icon on the way out opens the draft pull request, and the name of the repository opens the repository.

A task's page opens with the task's state and what it waits on: answers, a yes or a no to a changed decision, its budget, approval, or its turn in the queue. Under it are the controls **Stop**, **Retry**, **Pause**, **Resume**, **Approve**, **Accept the recommended answers** and **Steer**. **Approve** shows only for a plan or a gate that waits for approval. A [security-sensitive change](/docs/how-to/control-a-task/#approve-a-security-sensitive-change) that waits has a panel at the top, with its files and **Approve and push**. A control shows only where its command applies to the task's state ([Control a task](/docs/how-to/control-a-task/#control-a-task-in-the-web-ui)). The page has these sections: Summary (the state, the phase, the cost and the messages that wait), Kept work, Plan (the plan's stage, folder, gates, approval and phases), Runs, Handoffs (each one, field by field), Decisions (the questions, the answers and the open round) and "Read, no action: talk between people" (who wrote each message that abox read and did not act on, and when). The page shows Plan, Decisions and the talk only when the task has them.

Health shows the services, agentd, the agent server (that of the harness of runs that name none, shown by its name, with its id when you hover over it), the disk and the trails, the backups, and the models that each role runs on. Its Retention section shows how long trails are kept and their size cap, and **Change** sets both. Its Harnesses tab shows each installed harness, by name: its version, its service (with its memory while it runs), the credential and models its runs use, the packages it pins, its plugins and MCP servers, and today's sessions, runs and spend, with the fix for a harness with no model, a provider with no key or a failed service. **Run the checks** runs the doctor and adds its rows about each harness. Looking wakes no harness. agentd does not start an idle harness to check its models. Until the harness is used, the Models section shows the models as you configured them. On standby, it has a `standby` badge and the note "These are the configured models. The box is on standby, so its harness has not checked them yet." Otherwise it has an `unchecked` badge and the note "These are the configured models. The harness is idle (it starts on use), so agentd checks them at its first run."

Settings has a tab for each installed extension's page, such as Claude, GitHub, Memory or OpenCode, then Providers, Models and Credentials. Models also lists the harnesses and sets the one of runs that name none (**Use for runs**). A row's frequent action is a button. Its rarer actions (remove, purge, replace a key) are in its `⋯` menu. The Claude tab shows whether Claude is signed in, in Claude Code's own words, with **Check again**. abox never signs in for you, so the tab gives the commands that sign in and out on the box's terminal, each with a Copy button. It seals an Anthropic API key, which wins over a sign-in, and shows the models, the pinned Claude Code and Agent SDK, and the managed policy. The OpenCode tab is the page of the `opencode` extension. It shows your agents, commands, plugins and `opencode.jsonc`, and plans each change before it applies it. The Memory tab shows Memory's service and health, its model, a bank for each repository (a project has its own too) and the last backup.

Configuration has the repositories, the projects (groups of repositories), the people, the extensions, the limits, the prompts, the skills, the editor and your boxes. The skills are read-only: see [Add and sync skills](/docs/how-to/skills/). The editor also shows when the box's files changed since your last `abox config sync`: see [Edit and sync the configuration](/docs/how-to/configuration/).

The dialog of a repository turns its runs on or off. It sets the base, the commands, the limits, the harness, the timeout and the parallel runs (1 to 4). It also has five keys: "Hint on new issues", "Plan first", "Keep the plan", "Plan folder" and "Hand off at (tokens)", which takes 20,000 to 2,000,000. For a project's member, the project's "Plan first" and "Hand off at" win.

The Boxes page shows the boxes registered on your computer. **Check again** looks which ones answer now. **Remove** takes a box off the list, and **Delete data** deletes what your computer keeps for a box: its configuration and skills as they were last synced, and your sessions' preferences. The box itself does not change. You can also delete the data of a box that is no longer on the list. Your computer asks you before it does either.

The People page shows the box's list and each project's own list. **Add a person** and a person's `⋯` menu change a list. Each change shows its plan first, and then the box applies it. Under the lists, **Recent refusals** shows who wrote `/abox` without being on a list, with the time, the thread and an **Add** button that fills the add form. `sudo abox people list` shows the same refusals in a terminal. The button is missing for `github:ghost`, which no list can hold ([Start a task](/docs/how-to/run-an-agent/#what-you-can-write)).

The **Ask** page answers questions about abox and this box. The **Ask abox** button in the header, or the `?` key, opens the same conversation in a panel on any other page: [Ask abox a question](/docs/how-to/ask/#in-the-web-ui).

## Turn it off

```sh
sudo abox web disable
sudo abox web enable
```

`abox web disable` keeps the web UI off after upgrades. `abox web enable` keeps it on after reboots.

**Next:** [Change the prompts](/docs/how-to/prompts/)
