---
title: Change the prompts
description: "See, change, keep and restore abox's seven prompts: the run templates and the agents' own text."
sidebar:
  order: 8
---

abox has seven prompts: three templates that a run is built from, and the text of four agents. You can replace any of them with your own. Your versions live in `~/.abox/prompts/`.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)).

## The seven prompts

| Kind | Names |
|---|---|
| Run templates | `run/triage`, `run/build`, `run/correct` |
| Agents | `agent/lead`, `agent/builder`, `agent/reviewer`, `agent/triage` |

The explorer's text and the templates of a plan, a phase and a question are abox's own. You cannot change them.

An agent override is the agent's body only. It has no front matter, and a first line of `---` is refused. abox keeps each agent's front matter. The front matter holds the role's description and tools (the roles are abox's own `config/roles/` files) and the `opencode` extension's mode and permissions.

## Look first

```sh
abox prompts list
abox prompts show run/build
abox prompts show run/build --default
abox prompts diff run/build
abox prompts backups run/build
```

On a terminal, you can leave the name out and abox asks which prompt, each with its state. `show` offers all seven, `diff` offers yours, and `backups` offers the ones that have backups. abox asks the question on the box, in your terminal. Without a terminal, a missing name is a usage error.

`list` shows each prompt's state:

| State | Meaning |
|---|---|
| `default` | abox's own text |
| `yours` | your text, written against abox's current default |
| `yours, default changed` | a release changed the default since you wrote yours; `abox prompts diff NAME --change` shows what |
| `yours, base unknown` | your text, but abox does not know which default you wrote it against; `abox prompts keep` records the current default |

## Change one

```sh
abox prompts edit run/build
abox prompts keep run/build
abox prompts reset run/build
abox prompts restore run/build STAMP
```

`edit` needs a terminal. It opens an editor, checks your text, shows the plan and asks before it applies it. `keep` records that you read the new default and want to keep yours. `reset` goes back to abox's default. `restore` puts a backup back (`abox prompts backups` lists the STAMPs). Each of them first keeps your previous text as a backup. The backups are in `~/.abox/backups/prompts/`, the newest 10 for each prompt.

If abox refuses your text, you can edit it again or discard it. abox keeps text that was not applied, and the next `edit` offers it again.

If you leave the name out, abox asks for it, on the box, in your terminal. `edit` offers all seven prompts, and `reset` and `keep` offer yours. `restore` asks for the prompt and then for the backup, newest first, each with its date and size. Without a terminal, a missing name or STAMP is a usage error.

The apply step prints one line, such as `Applied · agentd reloaded`. `edit`, `reset` and `restore` show the plan and ask first. With `--yes` they do not ask, and the plan is in the log (`-v`).

The next run uses a template change. A change to an agent's body restarts nothing, because the OpenCode server reads it for each session.

With Claude as the harness, the four `agent/*` overrides are not used. Its agents take abox's own role text. The three run templates apply to both harnesses.

## Placeholders

A template writes `{{NAME}}` where abox fills in a value.

| Template | Placeholders |
|---|---|
| `run/triage` | `REPO`, `ISSUE_JSON`, `MAINTAINER_INSTRUCTION`, `PROJECT_AGENTS_MD`, `PROTECTED`, `DECISIONS`, `MAX_ROUNDS`, `PLAN_MODE`, `PROJECT` |
| `run/build` | `REPO`, `BRANCH`, `BASE`, `ISSUE_JSON`, `MAINTAINER_INSTRUCTION`, `TRIAGE_JSON`, `SETUP`, `TESTS`, `SLOT`, `TEAM`, `CHANGE_WORD`, `PROTECTED`, `PROJECT` |
| `run/correct` | `REPO`, `BRANCH`, `BASE`, `CHANGE`, `CHANGE_WORD`, `ISSUE_JSON`, `CHANGE_DIFF`, `FEEDBACK`, `SETUP`, `TESTS`, `SLOT`, `TEAM`, `PROTECTED`, `PROJECT` |

- `{{PROJECT}}` is the project's section. It is empty for a repository outside a project. A template without it gets the section before its text.
- `{{ISSUE_JSON}}` is required in all three templates, and `{{FEEDBACK}}` is required in `run/correct`.
- abox refuses an unknown placeholder. It warns when you leave out a placeholder that abox's default text uses, except `{{PROJECT}}`.
- abox refuses an empty prompt, one over 64 KiB, one that is not UTF-8 text, and one with a line that looks like a credential.
- In `run/correct`, the pull request's reference (`#7`, or an id) is `{{CHANGE}}` and its diff is `{{CHANGE_DIFF}}`. There is no `{{PR}}` or `{{PR_DIFF}}`. abox refuses a `run/correct` that holds them, and the message names the replacement.
- `run/triage` must keep its JSON output contract.

## In the web UI

Configuration, then Prompts, does the same. See [Open the web UI](/docs/how-to/web-ui/).

**Next:** [Add and sync skills](/docs/how-to/skills/)
