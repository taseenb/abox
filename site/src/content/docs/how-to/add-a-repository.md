---
title: Add a repository
description: "Tell the box which GitHub repositories to serve, with the wizard or with flags, and change one later."
sidebar:
  order: 1
---

A box serves only the repositories you add to it. The wizard lets you pick the repository, proposes its setup and test commands, takes its values and applies the configuration.

**Prerequisites:** a box with the `github` extension and a credential that reaches the repository ([The GitHub App or a token](/docs/installation/github-app-or-token/)).

## The wizard

```sh
abox repos add
```

The wizard asks these questions on your terminal, in order:

1. **The repository.** Choose among the repositories that the box's GitHub credential can see. Each row shows the repository's visibility and default branch. A repository the box already has is not offered. Type to narrow the list, and press Backspace to widen it again. The last row is always `(another…)`. Choose it, and it becomes a text input on the same screen, with the text you typed to narrow the list already in it. For a repository that the list does not hold, type `OWNER/REPO`, such as `acme/api`. If GitHub's list is cut at its first 500 repositories, the row says so.
2. **One form** with the base branch, the setup commands, the test commands and where the values come from. The form proposes the default branch and the commands. It reads the commands from the repository's files. It knows npm, pnpm, yarn and bun, Go, uv, poetry and a plain Python venv, and cargo. It proposes a Python test command only when the repository uses pytest. A Makefile `test` target, when present, becomes the test command. Each list of commands shows as one shell line (`a && b`). Leave a field as it is to keep the proposal, empty it for no commands, or type your own. For an empty repository, there are no commands to propose. When the commands need a tool that the box does not have, the wizard names it.
3. **Values:** none, from an env file, or typed one by one. See [Give a repository secrets](/docs/how-to/secrets/).
4. **The plan,** then one question, which asks whether to apply it. Answering yes does all of it, and answering no changes nothing.

The wizard prints one line for each change, and a final line such as `added acme/web with 2 values and applied the configuration`. Add `-v` to see the log of each step too.

If the repository pins its language runtimes and no installed extension installs them, the wizard suggests the `mise` extension. Without a terminal, the wizard cannot ask, so give the repository as shown below.

A new box is on standby and starts no work until you run `abox standby off`.

## With flags

For scripts, give every answer as a flag:

```sh
abox repos add acme/web --base main --setup 'npm ci' --test 'npm test' --yes
```

A setup or test command that you leave out is detected from the repository's files. The command shows its plan and asks `Apply the plan?`. `--yes` applies without asking. Without a terminal, give `--yes`. For values, use `--env-file FILE` with `--secret NAME@HOST` and `--plain NAME`. The [`abox repos add` reference](/docs/reference/cli/repos/#abox-repos-add) lists every flag.

`sudo abox repos add` checks that the box can push to the repository. It refuses one that the box cannot push to, and it names the account and the fix. When GitHub does not answer, the command changes nothing and says so. A box that is not connected to GitHub yet, or that has no `github` extension, adds the repository unchecked. The base branch is then `main` unless you give `--base`, and no commands are detected. Connect the box with `sudo abox github setup`, then run `sudo abox doctor`. On the box, the command needs `sudo`.

## Change one later

```sh
abox repos set acme/web --timeout-min 60
```

`abox repos set` keeps the fields you do not name.

| Option | What it sets |
|---|---|
| `--base BRANCH` | The base branch |
| `--setup CMD`, `--test CMD` | Replace the list of commands. Repeat the flag for several commands. `''` clears the list |
| `--enabled true\|false` | Whether abox serves the repository. abox does not read a disabled repository, and never reads later what was written there meanwhile |
| `--max-parallel-runs N\|none` | The repository's own limit on runs at the same time, from 1 to 4. `none` removes it, so the repository goes back to the default, one run at a time |
| `--timeout-min N` | The time limit of a run, in minutes. The default is 60 |
| `--harness ID` | On a box with two harnesses, the harness (an id or its alias) for runs that name none. `''` goes back to the box's default. A harness that is not installed is refused |
| `--new-thread-hint`, `--plan-first`, `--keep-plan` | `true`, `false` or `default` |
| `--plan-folder PATH\|default` | The folder for kept plans |
| `--handoff-tokens N\|default` | From 20,000 to 2,000,000 tokens |

For the last five options in the table, `default` goes back to the key's default. `abox repos list` shows a HARNESS column while a repository names a harness.

For a repository in a project, the project's limit on runs applies, and so does the project's time limit when it has one. `abox repos set` warns you and names the command that changes the project's limit: `abox project set NAME --max-parallel-runs N` or `--timeout-min N`.

The repository's dialog in the web UI sets the same fields. It shows the Harness field when more than one harness is installed. The five keys are "Hint on new issues", "Plan first" and "Keep the plan" (default, on or off), "Plan folder" and "Hand off at (tokens)". When the repository is in a project, the dialog shows this note under "Plan first" and "Hand off at (tokens)": "Its project's value wins on the project's tasks, when it has one."

On a terminal you can leave out the repository and the fields. `abox repos set` offers the configured repositories. Each row shows the repository's base, whether it is enabled and its own limit on runs. If you give no field, the command then shows a form with the base, the commands, whether the repository is enabled, the time limit and the number of runs at once, then the harness and the five keys ("Hint on new issues", "Plan first", "Keep the plan", "Plan folder" and "Hand off at (tokens)"; `default` or empty removes a key). Each field holds its current value. For a repository in a project, `repos set` says when the project's `plan_first` or `handoff_tokens` wins over the repository's own on the project's tasks. A field you leave as it is changes nothing. The box asks the question, in your terminal. Without a terminal, a missing repository, or a command with no field at all, is a usage error.

The command shows the plan and asks `Apply the plan?`. `--yes` applies without asking. Your laptop's copy of the configuration follows at its next sync. See [Edit and sync the configuration](/docs/how-to/configuration/).

To see or remove repositories:

```sh
abox repos list      # REPO, PROJECT, BASE and ENABLED
abox config validate
abox repos remove acme/web
```

On a terminal, `abox repos remove` without a repository offers the configured repositories in the same way.

A repository that is a member of a project is not removed. The message names the project. Run `abox project set NAME --remove OWNER/REPO` first. If the repository is the project's only member, remove the project instead with `abox project remove NAME`.

## One trust domain per box

Do not mix public and private repositories on one box. Text in a public repository's issues can steer the agents into the private repositories' code and values. The doctor warns you when you do. `abox repos add` also warns you when the repository you add makes such a mix.

**Next:** [Start a task](/docs/how-to/run-an-agent/)

## Ports when runs go side by side

Every command of a run has `ABOX_SLOT`: 0 to 3 for a repository, 4 to 7 for a project. Two runs can start the app or its tests at the same time, so derive ports from the slot, such as `PORT=$((3000 + ABOX_SLOT))`.
