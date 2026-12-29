---
title: Harnesses
description: "Choose the coding agents a box runs, Claude, OpenCode or both, choose the one for runs that name none, and sign Claude in with an API key or your own Claude subscription."
sidebar:
  order: 4
---

A harness is the coding agent that abox runs in both modes. In autonomous mode, it does the work of a run: it takes the lead, builder and reviewer roles, edits the code and runs the tools. In direct mode, it opens in your terminal, and you drive it ([Work in direct mode](/docs/how-to/sessions/)). abox has no coding agent of its own. It runs two, Claude and OpenCode, and each is an extension of abox, so more can join. A box holds one or both, as you choose:

| | Claude | OpenCode |
|---|---|---|
| Extension | `claude-code` | `opencode` |
| What it is | Claude Code, driven through the Claude Agent SDK | OpenCode's server |
| Models | Anthropic's models only, `anthropic/MODEL` | any provider OpenCode knows, and your own endpoints |
| Credentials | an Anthropic API key, or your own Claude subscription sign-in | one key for each provider, including the key of a subscription plan; no subscription sign-in |
| Cost shown | the SDK's estimate on an API key; not reported on a subscription sign-in | what OpenCode reports |
| Memory | wired | wired |
| Your admin files (`abox harness files`, `abox opencode`) | none | yes: agents, commands, plugins, MCP servers |

For a run, everything else is the same on both harnesses: the roles, the run prompts, the box's skills store ([Add and sync skills](/docs/how-to/skills/)), the cost limits, the review before delivery, and the agents' account, which holds no GitHub credential. The run prompts are `run/triage`, `run/build` and `run/correct`. Your `agent/*` overrides work with OpenCode only (see [Change the prompts](/docs/how-to/prompts/)). The agents never merge.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)). For Claude, an Anthropic API key, or a Claude subscription that is yours. For OpenCode, a key for each provider, including the key of a subscription plan.

## Choose at install

On a terminal, the installer of a new box asks which harnesses it runs, Claude, OpenCode or both, and with both, which one a run uses when its `/abox` line names none ([Install a box](/docs/installation/install-a-box/)). `--harness` gives the answer ahead:

```sh
abox install admin@box.example.com --harness claude-code
abox install admin@box.example.com --harness opencode
abox install admin@box.example.com --harness claude-code,opencode
```

The installer adds each harness's extension once. With a list, runs that name no harness use the first. On a terminal, the installer asks each harness for its default model; with no answer, it has none until you set one (below). With no terminal and no `--harness`, the installer adds the flag's fallback, `opencode`, and its closing line says how to add the other. `--harness none` installs no harness, and the box runs no work until you add one with `abox ext add`.

## The harness of runs that name none

```sh
abox harness default
```

The configuration's `harness` key names the harness that a run starts on when nothing names another: the one you chose. A session always opens the harness you name, `abox claude` or `abox opencode`. `abox harness default` prints it, such as `Runs that name no harness use OpenCode (opencode).`, and each other installed harness with the command that makes it the one. `--json` lists the release's harnesses with `installed` and `default`. `abox harness default ID` sets it to an installed harness. It shows the plan and asks, unless you give `--yes`, and it removes nothing. A harness that is not installed is refused: `claude-code is not installed. Run sudo abox ext add claude-code`. So is one with no default model, which would run nothing: `claude-code has no model, so the runs that name no harness would run nothing. Run sudo abox model set --harness claude-code default PROVIDER/MODEL first`.

In the web UI, Settings, then Models, lists the harnesses under the roles table: `runs that name none` on the one you chose, **Use for runs** on another installed one (it shows the plan first), `No model, so it runs nothing` for an installed one with none, and the `ext add` command of one that is not installed. With two harnesses installed, a switch above the roles table shows and saves each one's models.

## Add a harness later

```sh
abox ext add claude-code --model anthropic/MODEL
abox ext add opencode --model PROVIDER/MODEL
```

The box keeps the harness you chose for runs that name none, and holds the one you add too. `--model` sets the added harness's model. On a terminal, without `--model` and `--yes`, the add asks for it; an empty answer adds the harness with no model, and the doctor warns of it. Claude runs on a sealed Anthropic key or on your own Claude subscription (see below).

Each harness gets its own configuration folder, plugins, MCP servers and provider keys. A wall keeps each harness out of the other's own files and processes: Claude's tools cannot read OpenCode's keys or data, and OpenCode's cannot read Claude's sign-in. The wall also covers the workspace helper, a plugin's import and what the agents' user manager starts, such as their user services and containers. Both harnesses still run as the agents' account, so the workspace, the repositories and the rest of the agents' home are both harnesses'. The doctor checks the wall on the rows `claude-code isolation`, `opencode isolation`, `workspace helper isolation` and `user manager isolation`. If the last one fails, `sudo abox upgrade` writes its file again. Memory holds both harnesses' entries. The upgrade stops and starts both.

Each harness has its own models. `abox model show --harness ID` and `abox model set --harness ID ...` show and change another harness's, and `abox model show --all` shows every installed harness's, by name. The doctor checks each harness's models on rows named with its id, such as `claude-code model` when Claude has none.

A run starts on the harness its task names, with `/abox harness=claude` (or `harness=claude-code`) on the `/abox` line ([Start a task](/docs/how-to/run-an-agent/)). Without it, the run starts on its repository's harness (`abox repos set OWNER/REPO --harness ID`), else its project's (`abox project set NAME --harness ID`), else the box's (`abox harness default`). Every role of the run uses that harness's models, triage included. `abox history` and the web's Runs name each run's harness.

Your sessions, the sign-in and the aliases take any installed harness: `abox claude acme/web` opens Claude whichever harness runs use, and `abox harness login claude-code` (or `abox claude login`) signs Claude in. `abox harness files --harness ID` names the harness whose admin files you list or change; without it, the box's when it keeps them, else OpenCode's. `abox journal --unit harness` reads both harnesses' journals, each line named by its harness, and `--unit claude` reads Claude's alone.

A harness's service starts on its first use, a run or a check, and stops by itself after an hour with nothing to do. The next use starts it again. `abox status`, the doctor and the web UI say `idle (starts on use)` for a harness at rest. That is no problem, and looking does not wake it. If its socket is down, the doctor fails it and `sudo abox doctor --fix` starts it.

## See how each harness is doing

```sh
abox harness status
abox harness status claude-code
```

`abox harness status` shows a block for each installed harness, by name, the one of runs that name none marked `for runs that name none`: its version, its service (`idle (starts on use)` for one at rest, and the memory of an active one, such as `active, 312MiB`), the credential its runs use, its default model, and today's activity (the sessions open on it, its runs now and those that ended today, and what they spent). A harness with no model, a provider with no key, or a service that failed or is missing gets a line under the blocks with its fix, and `Next:` names the harness to look at. `abox harness status ID`, or `-v` for every harness, shows it in full: your sessions' server, each role's model, the packages it pins, the plugins and MCP servers it gets, and the doctor's rows about it that are not ok. The full view runs the doctor, so it can take up to two minutes. `--json` gives the same facts. Looking wakes no harness.

`abox status` names the installed harnesses on its Harness row, then the one of runs that name none and its credential, such as `Claude, OpenCode · runs that name none: OpenCode · key: deepseek`, and points to `abox harness status`. In the web UI, Health, then Harnesses, shows the same blocks, and **Run the checks** adds the doctor's rows for each harness.

## Change the harness of runs that name none

```sh
abox harness default claude-code
```

New runs that name no harness use it from then on, and a run in flight finishes on the harness it started on. The other harness stays installed. The harness of runs that name none is not removed while another harness is installed: give that role to the other one first, then remove it with `abox ext remove ID`. Its data, such as OpenCode's sessions, stay on the box until `abox ext purge ID`. The removal is refused while a session of the harness is open, while a run is on it or waits for a slot (for the harness of runs that name none, any run), or while a repository or project names it: close the session, wait for the run (or stop it with `abox stop TASK`), or clear the name with `--harness ''`, then remove it. The last harness may go: the box then runs no work until one is added, and the first harness added becomes the one of runs that name none.

From your laptop, `harness default` and `model set` also bring your `~/.abox/config.json` up to date with the box's, when you have synced with that box before. After `ext add` or `ext remove`, run `abox config sync` ([Edit and sync the configuration](/docs/how-to/configuration/)). Each harness keeps its own `models` option: `extensions.opencode.models` and `extensions.claude-code.models`. A removed harness's option goes with it.

`abox model set` writes the model choice of the harness of runs that name none, and `model set --harness ID` that of another installed one. With no harness it is refused: add one with `sudo abox ext add ID` first.

Only an extension of the release can be a harness, because a harness is a trusted extension. Today these are `claude-code` and `opencode`. An extension from outside that provides `agent-harness@1` is refused, whatever its id. The reason is that the harness's service runs as the agents' account, with the network and the box's provider keys. The harness's risk level is `elevated`, and `abox ext status ID` lists the reasons.

A harness can have a command word of its own, called its alias. Only a harness of the release can have one: `claude` and `opencode`. Each harness has its own word, and a release in which two harnesses claim the same word is refused. The alias carries the harness's verbs, and it answers while the box holds that harness: `abox claude login` is the same as `abox harness login claude-code` (also `logout`), `abox claude status` shows Claude's own sign-in (`abox harness status claude-code` is the harness's overview, above), and `abox opencode files` is the same as `abox harness files --harness opencode` (also `files new`, `files edit` and `files remove`). The alias of a harness the box does not hold is refused, naming its `sudo abox ext add ID`. The admin files that a harness keeps are described in [OpenCode](/docs/reference/extensions/opencode/).

## Claude: sign in with a key or with your subscription

Claude runs in one of two modes, never both:

| Mode | Set up | Billed |
|---|---|---|
| **API key** | `abox provider login anthropic` | per token, to your Anthropic account |
| **Sign-in** | below | by your own Claude subscription |

In both modes, a person on the box's people list may start work.

### With an API key

```sh
abox provider login anthropic
abox model set --harness claude-code default anthropic/MODEL
```

The key is sealed like any provider key. The Claude service and your own Claude sessions load it. OpenCode and Memory load it too when they use an Anthropic model, and agentd loads it only to remove it from what abox publishes. abox takes it out of the environment of the agents' shell commands, but the agents run as the same account as the service and can read it from the service's process ([Risks and responsibilities](/docs/security/risks-and-responsibilities/)).

### With your own Claude subscription

A Claude subscription is yours alone. On a sign-in, every run that a listed person starts spends it, so list only people you trust with it.

```sh
abox provider logout anthropic
abox claude login
abox claude status
```

`abox claude login`, `abox claude logout` and `abox claude status` are Claude's own sign-in commands, on any box that holds Claude (`claude` is its alias; `abox harness login claude-code` and `abox harness logout claude-code` are the same). On a box that does not hold Claude, they are refused and name `sudo abox ext add claude-code`. A harness without a sign-in of its own, such as OpenCode, tells you to seal a provider key instead.

1. `abox provider logout anthropic` removes the API key, and the configuration is applied again, so the service stops loading the key. Skip this step if the box has no Anthropic key: the command then fails with `provider anthropic has no sealed key`. It is refused while a model of OpenCode or of an extension, such as Memory, uses the key. The refusal names them: give them a model of another provider first. While a key is sealed, `abox claude login` is refused, because the key would win over the sign-in.
2. `claude login` runs Claude Code's own sign-in, unmodified, on your terminal, as the agents' account, in a session of its own. The session has no controlling terminal of yours, and it reads none of the agents' own Claude Code settings. This way, a hook or helper that the agents planted there cannot run with your terminal attached. The command shows the address to open in your browser and a code, or any other method that Claude Code offers. abox does not offer a Claude login of its own, and it never copies or shows what Claude Code saves. It reads only the date the sign-in ends. See [Third-party software and terms](/docs/security/third-party/).
3. `claude status` prints Claude Code's own answer, and never a token. `claude logout` signs you out.

On a sign-in, `abox status` shows `Harness  Claude · signed in (subscription)`, and the doctor does not ask for a key. `abox harness status` also shows the date the sign-in ends (`signed in (subscription) until 2027-01-01`). Once that date has passed, or when Claude is not signed in, it says so, and the doctor warns: run `abox claude login` again.

To go back to a key, run `abox provider login anthropic`. A sealed key wins over a sign-in, so also run `abox claude logout` if you want the sign-in gone.

## What Claude costs

On an API key, the cost of a run comes from the SDK, not from a bill. Claude Code reports an estimate for each session, including its subagents, and a resumed session counts what it spent before. On a subscription sign-in, abox uses no estimate. The run's cost line says `Warning: cost not reported by the harness for MODEL: shown as $0, not counted against the cost limits.`

On an API key, the estimate is what the box's cost limits count ([Choose a model and limits](/docs/how-to/models-and-limits/)). On a subscription sign-in, a run is unpriced. It shows $0, the cost limits (`limits.max_cost_per_run_usd` and `limits.max_cost_per_day_usd`) do not apply to it, and it reserves nothing of the day's limit.

## What it does not have

- **Admin files.** Your own agents, commands, plugins and MCP servers belong to OpenCode. They are in `~/.abox/opencode/`, and you edit them with `abox harness files [list|new|edit|remove]`, or with `abox opencode files`, whichever harness runs use. On a terminal, `new`, `edit` and `remove` ask for a kind and a name if you leave them out. `abox harness files new` offers the kinds, then asks for the name. `edit` and `remove` offer your pieces. Claude keeps no admin files, and Claude does not read yours. `abox harness files --harness claude-code` says so. The skills store is shared.

## Check it

```sh
abox status
abox doctor
abox journal --ext claude-code
```

The harness runs as a service, `abox-opencode.service` or `abox-claude-code.service`. If the service fails, it starts again 5 seconds later, with no limit on the number of tries. It waits for the network at boot, and a stop takes 30 seconds at most. It sees the skills store read-only. The mount is optional, so a missing store makes no service fail, and the doctor's `skills store` check reports it. OpenCode's service is told the box's port (`ABOX_HARNESS_PORT`), and `opencode` is on the agents' `PATH`.

`abox status` names the harness on its `Harness` row, and `abox status -v` shows its server on the `Server:` line. The doctor checks the managed policy file that Claude runs under, the `claude` binary at its pin, and the link from the agents' `~/.claude/skills` to the skills store (`sudo abox doctor --fix` puts the link back). The doctor runs these checks for Claude whenever the box holds it. See [Read the doctor](/docs/how-to/doctor/). The extension itself is described in [Official extensions](/docs/reference/extensions/claude-code/).

**Next:** [Add, remove and purge an extension](/docs/how-to/extensions/)
