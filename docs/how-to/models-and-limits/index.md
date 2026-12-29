---
title: Choose a model and limits
description: "Set the default, small, abox and per-role models, manage provider keys, cap what a run and a day can cost, and stop stalled runs."
sidebar:
  order: 3
---

abox needs a default model to start work. You can add a small model for session titles and for reading plain messages on a task's thread, a model for `abox ask`, give each role its own model, and set limits on cost and on stalled runs. Provider keys are sealed on the box, one for each provider, as `provider_<id>`.

**Prerequisites:** a box ([Install a box](/docs/installation/install-a-box/)) and an API key or a subscription for the models you want to use. Claude takes an Anthropic API key or your own Claude subscription sign-in. OpenCode takes one key for each provider, including the key of a subscription plan, and no subscription sign-in ([Harnesses](/docs/how-to/harnesses/)).

## Pick models on a terminal

```sh
abox model
```

`abox model` opens on a table of eight rows (`default`, `small`, `abox`, `triage`, `lead`, `builder`, `reviewer`, `explorer`). Each row shows the role's model, variant, price and key: `sealed`, `sign-in` or `no key`. A row with no model of its own reads `= default`.

Move with Up and Down, and press Enter on a role to search the harness's models by reference, name or alias. The models of providers whose key you have sealed come first. Each model in the search results shows the price, the context, the key and the number of variants. Pressing Enter on a model with variants (Claude's effort levels, OpenCode's variants) asks you to choose one, with `no variant` first.

The change is staged and marked `●` in the table. You can stage as many roles as you like. Press `c` to clear a role, which goes back to the default (for `small`, to none). Press `s` to show the changes, one line each, and press Enter to save them. abox saves each change as `abox model set` does, in the table's order. If one change fails, the changes before it stay saved and the rest are not saved. Press `q` to leave, and abox asks first when changes are unsaved. Press `?` to show the keys. Esc goes back one step.

Ctrl-C leaves from anywhere with `abox: cancelled` (exit 130). With unsaved changes, it first asks whether to discard them, and a second Ctrl-C leaves. A search that failed chooses nothing: `! nothing was chosen, because the search failed. Press enter to search again`.

Without a terminal, `abox model` prints the first page of `abox model list` and how to set a model. From your laptop the view runs on the box, and afterwards your `~/.abox/config.json` is brought up to date with the box's configuration ([Edit and sync the configuration](/docs/how-to/configuration/)). The web UI's Settings, then Models, is the same page. It has the roles table, a search panel beside it, the variant, then Review and save.

## See and choose models

```sh
abox model show
abox model list --search <text>
abox model list --provider <provider> --all
abox model set default <provider>/<model>
abox model set small <provider>/<model>
abox model set small --clear
abox model set abox <provider>/<model>
abox model set abox --clear
abox model set --role reviewer <provider>/<model>
```

- The **default model** is required, so `--clear` is refused for it. Only the small model, the abox model and a role's model can be cleared. To change the default model, replace it with `abox model set default`.
- The **small model** is optional, and abox recommends setting one. It writes session titles. It also reads the plain messages on a task's thread ([Talk to a task](/docs/how-to/talk-to-a-task/)). Memory uses it too, unless you gave Memory a model of its own ([Memory](/docs/reference/extensions/hindsight/)). With no small model, each plain message is a call on the default model. `--clear` removes it.
- The **abox model** is the abox agent's model, and it answers `abox ask` ([Ask abox a question](/docs/how-to/ask/)). It is optional. With none, `abox ask` uses the default model. An abox model that cannot be used never stops the runs. `abox ask` tells you why it cannot answer, and `abox doctor` reports it. `--clear` removes it (`✓ abox cleared · abox ask uses the default model`). To use a model for one question only, run `abox ask --model REF`.
- A **role** is `triage`, `lead`, `builder`, `reviewer` or `explorer`. Its agents use that model instead of the default. The explorer answers questions about a repository ([Ask a question](/docs/how-to/talk-to-a-task/#ask-a-question)).
- Each of these commands acts on the harness of runs that name none ([Harnesses](/docs/how-to/harnesses/)). `--harness ID` names the harness (an id or its alias, such as `claude`). A harness that is not installed is refused, with `sudo abox ext add ID` to add it. `abox model list`, `model show` and `model set` with `--harness ID` act on any installed harness's models, and `abox model show --all` shows every installed harness's, by name.
- A reference can carry a variant: `<provider>/<model>#max`.

`abox model set` shows what changed in a line or two (`✓ default → <provider>/<model>  $… in / $… out per 1M`, then `✓ Applied`), with a spinner while it tests the key and applies the change. Add `-v` (`--verbose`) to any command to see its details too: the files it wrote, the checks it ran and the services it restarted. When a command fails, the details are printed under `Details:` without `-v`.

`abox model list` shows the first 50 matching models unless you add `--all`. `abox model set` checks the model against the harness's catalog (or the provider's own block, below) before it changes anything. Then it writes the model to your configuration and applies it. If the model's provider needs a key and has none, `model set` asks for it, or reads it from `--secret-file PATH`. It then tests the key and seals it. `--no-test` skips the test.

If a model has no price, abox warns you. The harness may report no precise cost, for example for a model with no price or for Claude on a subscription sign-in. Then the run counts as unlimited. Its cost line says `cost not reported by the harness`, the cost limits do not apply to it, and it reserves nothing of the day's limit. Claude Code on an API key stays priced.

A run can use a different model from the box's. Write `/abox model=PROVIDER/MODEL#VARIANT` or `/abox variant=VARIANT` on the `/abox` line ([Start a task](/docs/how-to/run-an-agent/)).

## Where the models are kept

The model choice is an option of each harness's extension. For OpenCode, it sits under `extensions.opencode.models` in `~/.abox/config.json` (Claude's under `extensions.claude-code.models`):

```json
"extensions": {
  "opencode": {
    "models": {
      "default": "<provider>/<model>",
      "small": "<provider>/<model>",
      "abox": "<provider>/<model>",
      "roles": { "reviewer": "<provider>/<model>#high" }
    }
  }
}
```

`default`, `small`, `abox` and each role under `roles` take the same reference as `abox model set`, and a role without one uses the default. You can edit them by hand (`abox config edit`) or let `abox model set` do it.

With Claude as the harness, the same keys are `extensions.claude-code.models`, and its references are `anthropic/MODEL` only. Each harness keeps its own models. See [Harnesses](/docs/how-to/harnesses/).

A provider that the catalog does not know, or a model you want to price, has a block under `providers`, beside `extensions`. The `cost` is in US dollars per million tokens.

```json
"providers": {
  "<provider>": {
    "settings": { "baseURL": "https://llm.example.com/v1" },
    "models": { "<model>": { "modelID": "<the provider's id for it>", "cost": { "input": 0.3, "output": 1.2 } } }
  }
}
```

The `baseURL` is on the internet, or on the box itself (`http://127.0.0.1:PORT/v1`). abox refuses an address or a name of the local network, because the agents and your sessions do not reach it.

A file from an earlier abox with a top-level `opencode` object is refused. Each key names its new place, and abox moves nothing for you:

| Earlier key | Now |
|---|---|
| `opencode.model` | `extensions.opencode.models.default` |
| `opencode.small_model` | `extensions.opencode.models.small` |
| `opencode.roles.ROLE` | `extensions.opencode.models.roles.ROLE` |
| `opencode.providers.ID` | `providers.ID` |

## Provider keys

```sh
abox provider list
abox provider login
abox provider login <provider>
abox provider test
abox provider test <provider>
abox provider logout <provider>
```

`list` shows each provider's key state: `key sealed`, `key MISSING` (with the `abox provider login` command to run), or `sign-in`. The state is sign-in when the box's harness runs the provider on its own sign-in and no extension's model needs the key. `login` seals the key, which you type in a masked line on the box's terminal or which abox reads from `--secret-file`. When abox can test the provider's API (an OpenAI-style one), it first probes the key and sends each model one tiny request. It cannot test an Anthropic key: it seals the key, says so, and a wrong key shows at the first run. Some providers list their models without a key. Choose a model of such a provider first, or abox seals the key and says `not tested`. An account without balance gives a warning. `--no-test` seals the key without testing it. From your laptop, the `--secret-file` path is read on your laptop. `test` probes a sealed key and answers pass or fail, or says that abox cannot test that provider. `logout` removes a key that no model or extension uses.

On a terminal, you can leave out the provider and the command asks for it. `login` offers the providers with their key state, and `logout` offers those with a sealed key. `test` offers `every provider` first and then each provider on its own. Without a terminal, `login` and `logout` need the provider's name, and `login` reads the key from `--secret-file`. `test` tests every provider that a model uses. Each command prints one line for each step or provider (`✓ <provider>'s key works · sealed`, `✓ <provider>'s key removed`). It prints the probe's own lines only with `-v`, and a failure prints them under `Details:`. From your laptop these commands run on the box, so the question and the key stay on its terminal.

`login` and `test` reach the provider through `abox probe llm`. abox runs that command itself in a short-lived unit that holds only that key. You never type it, and it refuses to run anywhere else.

## Cost limits

Two limits live in your `~/.abox/config.json`. They are for the runs of autonomous mode. A [session](/docs/how-to/sessions/) has no limit, and it prints its cost when it ends.

| Key | Default | Meaning |
|---|---|---|
| `limits.max_cost_per_run_usd` | 2 | the budget of one run of a task, across its sessions and resumes, in US dollars. A retry or a correction starts a new budget. An approved plan has one budget for all its phases, and a retry of a phase spends what is left of it |
| `limits.max_cost_per_day_usd` | 15 | most all runs may cost per UTC day |

`0` turns a limit off. To edit the limits, review the plan and apply it in one go, run:

```sh
abox config edit
```

Or edit the file and then run `sudo abox config sync` on the box. See [Edit and sync the configuration](/docs/how-to/configuration/).

A planning run, a build or a correction that reaches its budget hands off and waits. The handoff costs money too: up to a quarter of the budget more, or $0.50 when that is higher. Reply `/abox resume budget=+10` to continue with $10 more. `budget=+N` adds N whole dollars, from 1 to 100. Triage or delivery over the budget is blocked with `run budget reached`. Comment `/abox retry` to run it again with a new budget. A retry of a plan's phase starts no new budget: the task waits, and `/abox resume budget=+10` continues it.

When the day's limit is reached, new work is refused with `daily budget reached` until 00:00 UTC. A task that is building hands off and waits. `budget=+N` does not help there. Comment `/abox resume` after 00:00 UTC, or after an admin raises `limits.max_cost_per_day_usd`. If the budget of an approved plan is used up too, that resume needs `budget=+N`, and the comment names it. The task does not continue by itself.

`limits.max_sessions` (50) is the most sessions a task may use: after its last, the task pauses and asks for `/abox resume`. `handoff_tokens` on a repository or a project (300000 by default, from 20000 to 2000000) sets the context size at which the agent hands off to a fresh session. See [Long tasks](/docs/how-to/control-a-task/#long-tasks).

In the web UI, the models are under Settings, then Models. The keys are under Settings, then Providers, and the limits are under Configuration, then Limits. See [Open the web UI](/docs/how-to/web-ui/).

## Stalled runs

An agent can go silent: no message, no tool call and no tool result. abox watches every agent turn of a run for this: triage, a plan, a build, a phase and a correction. Three more limits in `~/.abox/config.json` decide what it does:

| Key | Default | Meaning |
|---|---|---|
| `limits.stall_min` | 10 | how many minutes a turn may go with no agent activity before abox treats the run as stalled. Fractions are allowed |
| `limits.stall_nudge` | true | whether a stalled turn gets one nudge before abox blocks the run |
| `limits.max_run_min` | 0 | the most minutes one run may take from its start, whatever it does |

`0` turns `limits.stall_min` and `limits.max_run_min` off, so `limits.max_run_min` is off by default.

When a turn has been silent for `limits.stall_min` minutes, abox interrupts it and starts a new turn with one nudge. The nudge asks the agent to continue from where it left off and to end with a final summary. If the new turn stays silent for another window, abox blocks the run. So with the defaults, 10 minutes mean up to 20 before a silent run is blocked. With `limits.stall_nudge` set to `false`, the first window blocks the run.

The blocked comment names the phase, the time of the last activity and the setting. The web UI shows the run as blocked, `stalled`, and the run's page lists each step: interrupted, nudged and blocked. If the work has long silent steps, such as a long build or test run, raise `limits.stall_min`, then comment `/abox` again on the issue.

`limits.max_run_min` is checked during the agents' turns and before a waiting run would start again. A step under way (the tests, the review, the delivery) is not cut. A run past the limit is blocked with `timed out`. The tests and the delivery are not agent turns, so they keep their own time limits.

Change these limits as you change the cost limits above. In the web UI, they are under Configuration, then Limits, in the Stalled runs group.

**Next:** [Harnesses](/docs/how-to/harnesses/)
