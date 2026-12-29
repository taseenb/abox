---
name: abox
description: Use and operate abox __VERSION__, which turns a machine reached over SSH into a box that runs coding agents around the clock on a repository's issues and pull requests, driven by `/abox` comments. Use when the user asks how to install, configure, operate or troubleshoot abox (boxes, repositories, models and provider keys, the harness and its sign-in, roles and runs, extensions, skills, secrets, prompts, limits, backups, updates, the web UI) or which `abox` command does something.
metadata:
  abox-version: "__VERSION__"
---

# abox (abox __VERSION__)

abox turns an Ubuntu or Debian machine reached over SSH into a **box** that runs coding agents 24/7 on your
repositories, driven by the repository host's issues and pull requests (GitHub, through the `github` extension). An
owner, member or collaborator comments a line starting with `/abox` on an issue or a pull request; the box triages it, does
the work and opens or updates a draft pull request. You drive abox with the `abox` CLI on your own machine (the
**client**) or on the box itself (`sudo abox …`).

This skill is abox __VERSION__'s. [references/commands.md](references/commands.md) lists every command and
[references/config.md](references/config.md) every configuration key; `abox COMMAND -h` prints a command's options
and examples, and is the judge when this skill and the binary differ. Name only commands that exist; never invent an
option.

## The model

- **Client and box.** The client keeps a registry of boxes: `abox install user@host` installs abox on a machine and
  registers it, `abox add NAME user@host` registers a box that has abox, `abox list` shows them, `abox default NAME`
  picks the default. A box command run on the client goes to the box over SSH: `abox -b NAME status`, or the default
  box (`ABOX_BOX` or a project's `./.env` name it too). On the box itself, `sudo abox …` acts on that machine.
- **The configuration** is `~/.abox/` on the client: `config.json` (the keys: [references/config.md](references/config.md)),
  `prompts/`, `skills/` and your files for the harness. `abox config sync` sends it to the box and applies it, and
  brings back what changed there (the web UI, `abox model set`). Most commands that change the box apply the change
  themselves and say what restarted.
- **The harness** is the coding agent the box runs, an extension (`abox status` and `abox harness default` name the
  default). A box may hold a second harness beside the default (`abox ext add ID --model REF`), each with its own
  configuration, keys and files, neither able to read the other's; a run, a session or a sign-in may name either, and
  the default answers otherwise (`abox harness default ID` changes it). It runs on a model provider's API key (`abox
  provider login PROVIDER`) or, when it has one, on its own sign-in (`abox harness login [ID]`, on a terminal; its
  alias's status verb shows it). `abox harness status [ID]` shows how each harness is doing: its version, service,
  credential, models and activity. Your own agents, commands and plugins for it: `abox harness files`, `abox harness
  files new`, `abox harness files edit` (`--harness ID` for the other).
- **Roles and runs.** A `/abox` comment starts a **run**. The **triage** role reads the request (it may answer or ask
  a question, and never runs a command), the **lead** plans it in the repository's clone, one or more **builders**
  write the change (`limits.max_builders_per_run`), the **reviewer** checks it. abox then runs the repository's
  `setup` and `test` commands, scans the diff for secrets and blocked paths, pushes a branch and opens a draft pull
  request. Labels show the state: `agent:working`, `agent:waiting`, `agent:review`, `agent:blocked`. On the thread,
  `/abox` plus words corrects the work, `/abox stop` stops it, `/abox status` reports, `/abox help` lists the commands.
  abox posts a start comment with the commands that follow the task (`abox tasks`, `abox web`); a reply unblocks a
  blocked task. Only a person on the people list can use `/abox`
  (`abox people add`). The agents run as their own account with no credential of the repository host.
- **Models.** A model is `provider/model`, or `provider/model#variant`. The slots: `default` (every role without its
  own; no work starts without it), `small` (session titles, an extension's model; unset: the default), `abox` (the abox
  agent's, used by `abox ask`; unset: the default) and one per role (`triage`, `lead`, `builder`, `reviewer`). A
  provider's key is sealed on the box (`abox provider login`), unless the harness runs on its own sign-in. `abox model
  show` lists each slot's model, its key and price.
- **Extensions** add what the box runs beside the agents: the harness, the repository host (`github`), Memory
  (`hindsight`), `docker`, `mise`, and ones from outside (a folder, a zip or a git URL). Each declares in its
  `extension.json` what it installs; abox shows its **risk level** (low, elevated, root-equivalent) and asks before an
  outside one runs. Its options live in `extensions.ID` of `config.json`. Writing one: the
  `abox-extension-developer` skill (`abox skills export abox-extension-developer`).
- **Skills** are instructions the agents read, kept in the box's store: yours (`abox skills add`, synced with
  `~/.abox/skills/` by `abox skills sync`) and the ones extensions bring. abox's own two skills (this one and the
  developer's) are never installed on a box: `abox skills export` writes them for your own coding agent.
- **Secrets and credentials.** A repository's secrets are sealed on the box and sent only to the hosts you name; its
  plain values the agents may read (`abox secret set`, `abox secret import` from a dotenv file). Extensions'
  credentials (the repository host's token or App key, a database password) are sealed too (`abox auth status`,
  `abox auth set NAME`). No command ever prints a secret's value.
- **Limits** (`limits.*`): the most a run may cost (`max_cost_per_run_usd`, 2 by default) and a UTC day
  (`max_cost_per_day_usd`, 15), review rounds, runs at once, builders per run, trail retention. A model the harness
  cannot price (a harness on its own sign-in) is unpriced: the spend limits cannot hold it.
- **The web UI.** `abox web` opens the box's web UI through an SSH tunnel and logs you in (runs,
  timelines, settings, extensions' pages; its **Ask** page, or the header's **Ask abox** button, asks a question as
  `abox ask` does, one conversation per tab). With several boxes on a laptop and none named, `abox web` shows them
  all on one page, and a press on a box opens it.

## Task -> command

From the client, a box command takes `-b BOX` (or uses the default box); on the box, prefix `sudo`.

| Task | Command |
|---|---|
| Install abox on a new machine and register it | `abox install user@host` |
| Register a box that already runs abox; pick the default | `abox add NAME user@host`, `abox default NAME` |
| See the box: harness, agents, runs, spend, models, extensions | `abox status` |
| Check the install, repair safe drift | `abox doctor`, `abox doctor --fix` |
| Ask about abox or this box | `abox ask "how do I add a repository?"` |
| Add a repository | `abox repos add` (a wizard on a terminal), `abox repos add OWNER/REPO --test 'make test' --yes` |
| Change or remove a repository | `abox repos set OWNER/REPO`, `abox repos remove OWNER/REPO`, then `abox config sync` |
| Choose the models on a terminal | `abox model` |
| Set the default, small or abox agent's model | `abox model set default PROVIDER/MODEL`, `abox model set small PROVIDER/MODEL`, `abox model set abox PROVIDER/MODEL` |
| Set one role's model | `abox model set --role reviewer PROVIDER/MODEL` |
| List the models the harness knows, with prices | `abox model list` |
| Seal or test a provider's API key; remove one | `abox provider login PROVIDER`, `abox provider test`, `abox provider logout PROVIDER` |
| Sign the harness in with its own sign-in | `abox harness login`, then its alias's status verb |
| See how each harness is doing | `abox harness status`, `abox harness status ID` for one in full |
| Name the default harness; change the harness | `abox harness default`; `abox ext remove ID`, then `abox ext add OTHER` |
| Add a repository's secret or plain value | `abox secret set OWNER/REPO NAME`, from a dotenv file `abox secret import OWNER/REPO` |
| List a repository's values (names only) | `abox secret list OWNER/REPO` |
| Seal an extension's credential; test them | `abox auth set NAME`, `abox auth test` |
| Connect the repository host, or give it a key or token | `abox ext setup ID`; the extension's own word (`abox ext words`) |
| List the extensions | `abox ext list` |
| Add an extension (abox's own, or one from outside) | `abox ext add docker`, `abox ext add --from ./my-ext` |
| Change an extension's options | `abox ext set ID KEY=VALUE` |
| Update an outside extension | `abox ext update ID` |
| Remove an extension (data kept), or delete its data too | `abox ext remove ID`, `abox ext purge ID` |
| Run an extension's admin operation | `abox ext ops ID`, `abox ext op ID NAME` |
| Say who may use `/abox` | `abox people list`, `abox people add NAME ID...`, `abox people remove NAME\|ID` |
| Give the agents a skill | `abox skills add ./my-skill`, `abox skills list` |
| Change the agents' prompts | `abox prompts list`, `abox prompts edit NAME`, `abox prompts reset NAME` |
| Put the box on standby (running tasks go on), then end it | `abox standby on`, `abox standby off` |
| List the runs; read one run | `abox history`, `abox history RUN` |
| List the tasks; stop one, retry a blocked one, send it a message | `abox tasks`, `abox stop TASK`, `abox retry TASK`, `abox steer TASK TEXT` |
| See what is waiting, change nothing | `abox run --dry-run --ignore-pause` |
| Read the logs | `abox journal` (`-f` follows, `--ext ID` an extension's), `abox logs` (install, upgrade, doctor), `abox audit` |
| Show, check or edit the box's configuration | `abox config show`, `abox config validate`, `abox config edit` |
| Send `~/.abox` to the box and apply it | `abox config sync` (`--dry-run` says what would move) |
| Update abox here, then the box | `abox update` |
| Back up or restore the whole box; one extension's data | `abox backup`, `abox restore ARCHIVE`, `abox ext backup ID` |
| Write the non-secret configuration to a file | `abox export` |
| Open the web UI; the documentation | `abox web`, `abox docs` |
| Export abox's skills for your coding agent | `abox skills export` |
| Remove abox from a box (data kept unless purged) | `abox uninstall` |
| Which abox this is | `abox version`, `abox self version` |

## Changes an answer can propose

`abox ask` reads a code block of its answer that holds one of these commands alone, or a skill's whole `SKILL.md`
(front matter first), as a **proposal**. abox shows its plan and applies it only when the admin says yes; nothing
applies it by being read. A command with any other flag (`--yes`, a secret) is not read as a proposal.

- `abox ext add ID [--model REF]`
- `abox model set [default|small|abox] REF [--harness ID]`, `abox model set --role ROLE REF`, or `--clear` for a reset
- `abox harness default ID`
- `abox repos add OWNER/REPO [--base BRANCH] [--setup CMD]... [--test CMD]...`
- a skill: its whole `SKILL.md` in one code block; abox saves it as the skill its front matter names

## Configuration keys

`~/.abox/config.json` (then `abox config sync`), or the box's copy with `abox config edit`. The commands above write
most keys for you. Every key, its type and meaning: [references/config.md](references/config.md).

| Key | What |
|---|---|
| `repos[]` | the repositories: `slug`, `base`, `setup`, `test`, `timeout_min`, `enabled`, `max_parallel_runs` |
| `extensions.ID` | an installed extension and its options |
| `extensions.HARNESS.models` | the harness's models: `default`, `small`, `abox`, `roles.ROLE` |
| `providers.ID` | a custom provider's endpoint, models and prices; a catalog provider needs none |
| `limits.*` | spend per run and per day, review rounds, runs at once, builders per run, trails |
| `mentions.prefix` | the comment prefix, `/abox` by default |
| `backup.scheduled` | the nightly whole-box backup, on by default |

## Troubleshooting

Start with `abox status` (on standby? a warning?) and `abox doctor`: each line is `ok`, a warning or a failure, named by
its check. What a failing family means, and what fixes it:

| Doctor says | Means | Fix |
|---|---|---|
| `units active`, `units enabled`, `agentd`, `heartbeat`, `progress` | a core unit is down, or agentd stopped making progress | `abox doctor --fix`, then `abox journal -n 200` |
| `config drift`, `manifest drift`, `deployed config`, `restart owed` | the box runs another configuration than `~/.abox` | `abox config sync` (or `abox config validate` for what is wrong) |
| `model`, `model small`, `provider PROVIDER`, `model price`, `unpriced model` | no default model, a model without its key, or one with no price | `abox model set default PROVIDER/MODEL`, `abox provider login PROVIDER`, `abox model show` |
| `harness`, `server credential` | the harness's service or its sign-in | `abox harness status`, `abox harness login`, `abox journal --unit harness` |
| `repo host`, `github credential`, `github auth`, `github token expiry`, `github app permissions`, `token reach`, `installation reach` | the repository host's credential is missing, rejected, expiring, or does not reach a repository | `abox repos host`, the host's setup command (`abox ext words`, `abox ext setup ID`), `abox ext status ID` |
| `same account` | the comments are written by the account abox acts as, so they are ignored | comment from another account, or use a GitHub App |
| `repositories`, `repo OWNER/REPO`, `repository visibility`, `slot trees` | a configured repository the box cannot clone, or its working trees | `abox config validate`, `abox repos set OWNER/REPO` |
| `budget` | the day's spend limit is reached: nothing new starts until 00:00 UTC | `abox status` (Spend); `limits.max_cost_per_day_usd`, then `abox config sync` |
| `capacity` | the box's measured capacity is stale, or the limits ask more runs or builders than it carries | `abox config sync`; lower `limits.max_parallel_runs` or `limits.max_builders_per_run` |
| `extension ID`, `outside extension ID`, `packaged units`, `extension notes` | an extension's unit, check or contract is not healthy | `abox ext status ID`, `abox journal --ext ID`, `abox ext update ID` |
| `secrets proxy`, `secret bindings`, `credential sealing`, `credential values` | the sealed secrets or the proxy that sends them | `abox secret list OWNER/REPO`, `abox auth status`, `abox doctor --fix` |
| `web UI`, `web port`, `web bind`, `web credentials` | the web UI's unit or port | `abox web status`, `abox web enable` |
| `skills store`, `skills link` | the agents' skills store | `abox skills list`, `abox doctor --fix` |
| `prompts`, `prompts drift` | a prompt of yours fails its check, or abox's default changed under it | `abox prompts diff NAME`, `abox prompts keep NAME` or `abox prompts reset NAME` |
| `backup` | no recent archive of the nightly backup | `abox backup`; `backup.scheduled` turns the nightly one on or off |

- **A `/abox` comment did nothing:** the line must start with `/abox` and its author be an owner, member or
  collaborator; comments written before the box first saw the repository are never replayed; the box may be on standby.
  `abox status`, then `abox journal -n 100` (its `mention` lines) and `abox run --dry-run --ignore-pause`.
- **A run is blocked** (`agent:blocked`): `abox history RUN` says why (a limit, a failed `test`, a timeout); fix the
  cause, then comment `/abox` on the thread or `abox retry TASK`.
- **A change did not apply:** the configuration on the box is what it runs; `abox config sync` sends yours and says
  what restarted; `abox config show --deployed` prints the box's copy.
