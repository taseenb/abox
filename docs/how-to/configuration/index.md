---
title: Edit and sync the configuration
description: "Edit the box's configuration, prompts and admin files, keep your laptop's copy and the box's the same, and see when a sync is owed."
sidebar:
  order: 10
---

One file, `~/.abox/config.json`, configures the box. Two folders sit beside it. `~/.abox/prompts/` holds your prompt overrides. The other folder holds your admin files for the box's harness: `~/.abox/opencode/` for OpenCode. These are your own agents, commands, plugins and settings (see [OpenCode](/docs/reference/extensions/opencode/)). The box deploys these files to `/etc/abox/`, and the deployed files are what runs. Claude keeps no admin files. On a box with Claude alone, only `config.json` and the prompts are synced. On a box with both harnesses, `~/.abox/opencode/` is synced too, whichever is the default.

`abox config sync` keeps your copy of these files and the deployed copy the same, in both directions, and then makes the box apply them. A change made on the box, in the web UI or with `abox model set`, comes to your laptop. It is not overwritten.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)). On the box itself, run the commands with `sudo` where they need root.

## Edit

```sh
abox config show
abox config show --deployed
abox config edit
```

`abox config show` prints the box's copy of your file, which is the admin's `~/.abox/config.json` on the box. It does not print your laptop's copy. `--deployed` prints the copy the box runs. `edit` opens the file in an editor on the box and checks the file when the editor closes. If there is a problem, abox offers to open the editor again or to discard your changes. From a client, the editor is the one you chose with `select-editor` on the box, or `vi`, and the sudo password is the one the client remembered, or one you type once on the client. On the box itself, the editor is `$VISUAL`, `$EDITOR`, `sensible-editor` or `vi`. On the box, without `sudo`, a valid file then goes through `sudo abox config sync` on the same terminal: sudo asks for your password, abox lists the file that moves and asks `Sync these changes? [y/N]`, and the box applies the change. From a client, and with `sudo` on the box, `edit` does not run the sync. It prints the plan itself and asks `Apply these changes? [Y/n]`.

`abox repos`, `abox project`, `abox ext` and `abox model set` change the same files for you. So does the web UI's Configuration page ([Open the web UI](/docs/how-to/web-ui/)). `abox config validate` checks the box's copy of your file and the harness's configuration without deploying anything. It does not read your laptop's copy. To check your laptop's edits, sync them first.

### The people list

The `people` key lists who may start, steer, stop or ask the status of a run. Each person has a name and one or more ids. An id is the source's name, a colon and the person's id in that source. For GitHub, it is `github:` and the login:

```json
"people": [{"name": "Alice", "ids": ["github:alice"]}]
```

A new box has an empty list, so nobody can start a run until you add yourself. `abox doctor` warns about this. The GitHub setup asks whether to add you. You can also manage the list with `abox people`, or in the web UI under Configuration, People:

```sh
sudo abox people list
sudo abox people add alice github:alice
sudo abox people remove alice
```

`add` asks GitHub for the account's number and stores it with the login, as `github:alice#583231`. Another account that takes the login later is refused. When a person renames their account, remove the old login and add the new one. If an entry has no number, `abox doctor` warns and names the command that adds it.

`add` and `remove` show a plan and ask `Apply the plan?`. `--yes` applies without asking. `add` with a listed name adds ids to that person. `remove` takes a name or an id. `sudo abox people remove github:alice` removes one id, and removes the person when no id is left. abox then also drops what that person asked for and has not started yet. A run at work goes on.

A project may have its own list, which replaces the box's list for the project's repositories. `--project NAME` changes it.

Each person who is not on the list gets one reply on a thread, and nothing starts. At each pass, abox sends at most 5 such replies, newest first. A closed thread gets no reply. `sudo abox people list` shows these refusals. Without root, the command prints the lists and says that the recent refusals need root. From a client, `abox people list` asks for sudo once on the box. The web page shows the refusals too, with an Add button.

When a person on the list opens an issue without `/abox`, abox replies once with a hint. To turn the hint off for a repository, run `abox repos set OWNER/REPO --new-thread-hint false`, or set `"new_thread_hint": false` on its entry under `repos`.

### Bindings

A source that has no repositories, such as a chat, names a channel. The `bindings` key links a channel to a repository, or to a project:

```json
"bindings": [{"source": "chat", "channel": "C1", "repo": "acme/web"}]
```

Give `"project": "NAME"` instead of `repo` to link a project. A channel is bound once for each source. A signal from a channel with no binding gets one reply that says the thread is not linked to a repository.

### Projects

The optional `projects` key groups configured repositories under a name: `abox project add shop acme/api acme/web`. agentd reads a project, and a change to it reloads agentd. An issue on a member starts one task for the whole project, delivered as one draft pull request for each repository that changed. See the [reference](/docs/reference/cli/project/).

### Keys that no other page explains

| Key | Default | Meaning |
|---|---|---|
| `schema_version` | none | required: the version of the file's format, `4` |
| `admin_user` | none | required: the account that owns `~/.abox/config.json` |
| `limits.max_fix_loops` | 2 | the review rounds after which the lead must stop. `0` turns the limit off. abox then delivers with a warning, or blocks the run when the tests fail |
| `limits.max_builders_per_run` | 1 | how many builders a run's lead may run at once, 1 to 6, on parts that touch different files. The doctor warns when slots times this value exceed the box's cores |
| `limits.trail_retention_days` | 30 | the days a run's trail is kept. `0` keeps trails for ever. The run history is never pruned |
| `limits.trail_max_mb` | 1024 | the size of all trails together. The oldest go first. `0` is no limit |
| a project's `timeout_min` | the largest of its repositories' | the most minutes one session's turn may take |

## Sync the configuration

```sh
abox config sync --dry-run
abox config sync
abox config sync --prefer box
abox config sync --yes
```

On the box itself, the command is `sudo abox config sync`. Every option is in the [`abox config sync` reference](/docs/reference/cli/config/#abox-config-sync).

### The two sides

Each side holds three kinds of file:

| Your side | The box's side (the deployed copy) |
|---|---|
| `~/.abox/config.json` | `/etc/abox/config.json` |
| `~/.abox/prompts/` | `/etc/abox/prompts/` |
| `~/.abox/DIR/` (your admin files: `opencode` for OpenCode) | `/etc/abox/DIR-admin/` |

Your side is the `~/.abox/` of the machine where you run the command. With `-b BOX`, this is your laptop. On the box itself, it is the admin's home. From your laptop, the box's side also includes the admin's own `~/.abox/` on the box, which holds what the next apply deploys. A change made there and not yet applied settles in one sync. A file you send from your laptop also replaces the admin's own copy under `~/.abox/` on the box, and the box deploys it. Every file must be a plain file of 4 MiB at most. A link is refused, and the message names it. Skills are separate: see [Add and sync skills](/docs/how-to/skills/).

### What a sync does

abox keeps a record of what both sides held at the last sync, and decides each file against that record. The record is `~/.abox/state/BOX/config.json` on your laptop and `/var/lib/abox/config-sync.json` on the box.

| This file, since the last sync | What a sync does |
|---|---|
| the same on both sides, or changed the same way on both | nothing |
| changed or removed here only | sends it to the box |
| changed or removed on the box only | brings it here |
| changed on both sides, differently | a conflict (`config.json` is merged first, below) |

When `config.json` changed on both sides, abox merges it key by key. If you changed one key here and another key on the box, they merge with no question (`config: config.json changed on both sides, so its keys were merged one by one`), and the merged file goes both ways. Only a value changed differently on both sides is a conflict, and the question names its keys (`keys changed on both sides: mentions.prefix`). The merge works against the `config.json` of the last sync. Each side keeps that file beside its record: `~/.abox/state/BOX/config-base.json` on your laptop and `/var/lib/abox/config-sync-base.json` on the box. If there is none, abox compares the whole file. A sync never removes `config.json`.

Before the first sync, a laptop has no record. A file that is on one side only goes to the other, and a file that differs is a conflict. On the box itself, until its first sync, the deployed copy counts as the last sync. Your edits in `~/.abox/` then go to the deployed copy without a conflict.

`abox model`, `abox model set`, `abox harness default` and a proposal of `abox ask` that you apply can change the box's `config.json`. After each of them, your laptop brings its copy up to date by itself. It does this when it has synced with that box before and your `~/.abox/config.json` has not changed since. The line says `~/.abox/config.json brought up to date with the box` and names the backup of the copy it replaced. If your copy changed too, abox leaves both copies and prints one `!` line that names `abox config sync`, which merges them. If abox cannot read the box's file, it prints `config.json was not brought here from the box: abox config sync brings it`.

After the files move, the box applies its configuration. It checks the files, deploys them, and asks the box's harness for its configuration. For OpenCode this is the managed config. The harness checks it first, and if the harness refuses it, the live files stay as they were. The box then renders the units, converges the extensions, and restarts or reloads only what reads the changed files. A sync applies the configuration even when no file moved. This makes it the command to run after a repair, or when the doctor tells you to. The box does not deploy a configuration that the apply refuses. A sync that would drop a harness is also refused while a run or an open session still uses it. Wait for the run to end, or stop it with `sudo abox stop TASK`, and then sync again.

### Conflicts

On a terminal, abox asks about each conflicting file: keep the local copy or keep the box's copy. For `config.json`, abox first shows the difference in its pretty JSON form. Answer `s` to skip, and the whole sync is cancelled: abox prints `nothing was synced`, exits with code 1 and changes nothing. An answer that is none of these asks the question again; after three questions in all, the sync is cancelled. Ctrl-D cancels it too, and Ctrl-C exits with code 130.

`--prefer local` or `--prefer box` settles every conflict that way and asks no questions. `--yes` alone does not settle a conflict. With no terminal and no `--prefer`, the whole sync is refused. It names the files and changes nothing.

### Asking, `--yes` and no terminal

When there is something to move and abox runs on a terminal, it lists the files it will send and bring, and asks `Sync these changes? [y/N]`. With `--yes`, it does not ask. With no terminal and no `--yes`, it changes nothing, says so and exits with code 1. A script must therefore give `--yes`, and `--prefer` if a conflict is possible. If there is nothing to move, abox asks nothing.

`--dry-run` shows what a sync would send and bring, and changes nothing. On the box, when there is nothing to bring, it also prints the apply's plan: the config diff, the repositories and admin files that change, and what each service does. A dry run that meets a conflict is refused, as a sync is. Give `--prefer` to see the result.

### Backups

A sync keeps a copy of what it replaces:

- On your side, in `~/.abox/backups/config-STAMP/`: the old files of what it brought here.
- On the box, in `/var/backups/abox/config-STAMP/` (root's): `admin/` holds the admin's copies that a write replaced or removed, and `box/` holds the deployed ones.

The STAMP is the UTC time. The apply also keeps the previous deployed `config.json` as `/etc/abox/config.json.bak.<UTC stamp>`, and keeps the last ten of these. If a backup cannot be made, the sync stops before it writes anything.

### Know when a sync is owed

From your laptop, `abox status` warns when the box and your files have drifted apart:

```text
! Config changed on the box. Run abox config sync
```

The line says `changed here`, `changed on the box` or `changed here and on the box`. The skills get a line of their own (`! Skills changed here. Run abox -b BOX skills sync`). For the default box, the command is `abox config sync`. abox compares the digests that the box sent in its status with your files and your last sync, so the notice needs no extra connection. With `--json`, the notice is the `sync.notice` field. `abox doctor`, `abox ext`, `abox model` and `abox skills list` print no notice.

The web UI's Configuration editor shows the same drift once a sync has run: `Changed on the box since the last sync: config.json. Run abox config sync on your computer to bring the changes to your copy.` You run the sync itself from a terminal. In the web UI, the two writes behind a sync, `config.write` and `skills.write`, need a login from the last 10 minutes, as replacing the configuration does.

**Next:** [Back up and restore](/docs/how-to/backup-and-restore/)
