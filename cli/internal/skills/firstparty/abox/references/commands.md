# abox's commands (abox __VERSION__)

Every command, grouped as `abox help all` groups them: its words and arguments, where it runs and what it does. WHERE: `box` runs on the box (from a client: `abox -b BOX COMMAND`, or the default box), `client` on this machine, `both` on this machine then the box, `anywhere` here or on the box named. Every command takes `--json` (one JSON object) and `-v` (the details); `abox COMMAND -h` prints its options and examples. Generated from the command registry.

## Box

| Command | Where | What |
|---|---|---|
| `abox install DESTINATION` | client | install abox on a computer or VM over SSH and register it |
| `abox update` | both | update abox here, then the box, to the newest release |
| `abox upgrade` | box | upgrade the box, rolled back if it fails |
| `abox status` | box | show the box: harness, agents, runs, spend, models, extensions |
| `abox doctor` | box | check the install, and repair safe drift with --fix |
| `abox logs` | box | tail the newest install, upgrade or doctor log |
| `abox journal` | box | show the journal of abox's units or an extension |
| `abox audit` | box | show the audit trail of changes |
| `abox uninstall` | box | remove abox from the box, keeping its data unless purged |
| `abox purge-retained` | box | remove what a default uninstall kept |
| `abox ask [QUESTION...]` | box | ask abox a question about abox or this box |
| `abox push [OWNER/REPO\|PROJECT]` | box | push your session's work |

## Runs

| Command | Where | What |
|---|---|---|
| `abox history [RUN]` | box | list the runs, or show one run |
| `abox tasks [TASK]` | box | list the tasks, or show one task |
| `abox tasks go [TASK]` | box | approve a plan, push or recommended answers |
| `abox run` | box | run one cycle of the daemon now |
| `abox stop [TASK]` | box | stop a task |
| `abox retry [TASK]` | box | retry a blocked or stopped task |
| `abox steer TASK TEXT` | box | send a message to a task's agent |
| `abox pause [TASK]` | box | pause a task |
| `abox resume [TASK] [TEXT]` | box | resume a paused or out-of-budget task |
| `abox standby [on\|off\|skip]` | box | no new work while on standby |

## Models

| Command | Where | What |
|---|---|---|
| `abox model` | box | choose each role's model and variant on a terminal |
| `abox model show` | box | show each role's model, its key, price and variants |
| `abox model set [default\|small\|abox] [PROVIDER/MODEL[#VARIANT]]` | box | choose a model, asking for its key if needed |
| `abox model list` | box | list the models the harness knows, with their prices |
| `abox provider list` | box | list the model providers and their keys |
| `abox provider test [PROVIDER]` | box | test the providers' sealed keys |
| `abox provider login [PROVIDER]` | box | seal or replace a provider's API key, tested first |
| `abox provider logout [PROVIDER]` | box | remove a provider's unused key |
| `abox harness default [ID]` | box | show or set the harness of runs that name none |
| `abox harness status [ID]` | box | show each harness: version, service, credential, activity |
| `abox harness login [ID]` | box | sign the harness in with its own account |
| `abox harness logout [ID]` | box | sign the harness out |
| `abox harness files [list\|new\|edit\|remove] [KIND] [NAME]` | box | list or change your files for a harness |
| `abox probe llm` | anywhere | test a sealed provider key |

## Extensions

| Command | Where | What |
|---|---|---|
| `abox ext list` | box | list the extensions: installed, added, available |
| `abox ext status [ID]` | box | show the installed extensions' health |
| `abox ext add [ID]` | box | add an extension and apply it |
| `abox ext update [ID]` | box | update an outside extension |
| `abox ext set [ID] [KEY=VALUE...]` | box | change an extension's options and apply them |
| `abox ext remove [ID]` | box | remove an extension, keeping its data |
| `abox ext purge [ID]` | box | remove an extension and delete its data |
| `abox ext backup [ID]` | box | back up one extension's data |
| `abox ext restore [ID] [ARCHIVE\|DIR]` | box | restore one extension's data |
| `abox ext validate [PATH]` | anywhere | check an extension before you add it |
| `abox ext schema` | anywhere | print the extension manifest's JSON Schema, for editors |
| `abox ext types` | anywhere | print the TypeScript types of an extension's main.ts |
| `abox ext init DIR` | anywhere | create an extension folder |
| `abox ext run DIR op\|check\|service NAME [KEY=VALUE...]` | anywhere | run an op, check or service on this machine |
| `abox ext preview DIR` | anywhere | preview an extension's page on this machine |
| `abox ext dev DIR` | box | add or update an extension from DIR, then follow its journal |
| `abox ext ops [ID]` | box | list an installed extension's admin operations |
| `abox ext op ID NAME [KEY=VALUE...]` | box | run an installed extension's admin operation |
| `abox ext setup ID` | box | walk an installed extension's guided setup |
| `abox ext words` | box | list installed extensions' command words |
| `abox skills add [PATH \| GIT-URL[#SUBDIR]]` | box | add skills from a folder here or a git repository |
| `abox skills remove [NAME]` | box | remove one of your skills from the box |
| `abox skills list` | box | list the box's skills with their owner and sync state |
| `abox skills sync [DIR]` | box | sync ~/.abox/skills/ with the box's skills, both ways |
| `abox skills export [NAME]` | client | write abox's own skills for your coding agent |
| `abox auth status` | box | show which credentials are sealed and their last test |
| `abox auth test [ID]` | box | run the extensions' own tests of their credentials |
| `abox auth set [NAME]` | box | seal a credential an installed extension declares |

## Configuration

| Command | Where | What |
|---|---|---|
| `abox config show` | box | print config.json, or the copy the box runs |
| `abox config validate` | box | check config.json and the harness's configuration |
| `abox config edit` | box | edit config.json on the box, then apply it |
| `abox config sync` | box | sync ~/.abox with the box, both ways, then apply it |
| `abox repos list` | box | list the repositories and their projects |
| `abox repos add [OWNER/REPO]` | box | add a repository (a wizard without OWNER/REPO) |
| `abox repos set [OWNER/REPO]` | box | change a repository's settings |
| `abox repos remove [OWNER/REPO]` | box | remove a repository from the configuration |
| `abox repos host` | box | show the repository host and each repository's access |
| `abox project list` | box | list the projects and their repositories |
| `abox project show NAME` | box | show a project's repositories, limits and whether it is applied |
| `abox project add NAME OWNER/REPO...` | box | add a project of one or more repositories |
| `abox project set NAME` | box | change a project's repositories or limits |
| `abox project rename NAME NEW` | box | rename a project |
| `abox project remove NAME` | box | remove a project (its repositories stay) |
| `abox people list` | box | list the people lists and recent refusals |
| `abox people add NAME ID...` | box | add a person or ids to a list |
| `abox people remove NAME\|ID` | box | remove a person or id from a list |
| `abox secret set [OWNER/REPO] [NAME]` | box | set a repository's secret or plain value |
| `abox secret import [OWNER/REPO]` | box | import a repository's values from a dotenv file |
| `abox secret list [OWNER/REPO]` | box | list the repositories' values: names and hosts, never values |
| `abox secret remove [OWNER/REPO] [NAME]` | box | remove a repository's secret or plain value |
| `abox prompts list` | box | list the prompts and which are yours |
| `abox prompts show [NAME]` | box | print your prompt's text, or abox's default when you have none |
| `abox prompts diff [NAME]` | box | diff your prompt against abox's default |
| `abox prompts backups [NAME]` | box | list the backups of a prompt of yours |
| `abox prompts edit [NAME]` | box | edit a prompt, check it, then apply |
| `abox prompts reset [NAME]` | box | reset a prompt to abox's default, then apply |
| `abox prompts keep [NAME]` | box | keep your prompt, written against abox's current default |
| `abox prompts restore [NAME] [STAMP]` | box | restore a backup of your prompt, then apply |

## Data

| Command | Where | What |
|---|---|---|
| `abox backup` | box | back up the whole box into one archive |
| `abox restore [ARCHIVE]` | box | put the whole box back from an archive |
| `abox export` | box | export the configuration without its secrets |

## Web

| Command | Where | What |
|---|---|---|
| `abox web` | box | open the box's web UI and log in |
| `abox web close` | box | close the box's web tunnel |
| `abox web status` | box | show the web tunnel and the UI's service |
| `abox web enable` | box | turn the web UI on and keep it on after reboots |
| `abox web disable` | box | turn the web UI off and keep it off after upgrades |
| `abox docs` | anywhere | serve the documentation and open it in a browser |

## Client

| Command | Where | What |
|---|---|---|
| `abox add NAME DESTINATION` | client | register a box this machine can reach over SSH |
| `abox list` | client | list the registered boxes (the default one marked *) |
| `abox show [NAME]` | client | show a registered box (without NAME, the default box) |
| `abox remove [NAME]` | client | forget a registered box (the box itself is untouched) |
| `abox purge NAME` | client | delete the data this machine keeps for a box |
| `abox default [NAME]` | client | show, set or clear the default box |
| `abox disconnect` | box | close the shared ssh connection to the box |
| `abox remember [DURATION]` | client | show or set how long abox remembers a sudo password |
| `abox lock [BOX]` | client | forget the remembered sudo passwords now (all, or BOX's) |
| `abox self version` | client | show this binary's version, platform and path |
| `abox version` | anywhere | print the version |
| `abox commands` | anywhere | list every command with where it runs and its options |
