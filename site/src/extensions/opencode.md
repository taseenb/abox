## Why and how

This extension holds the OpenCode harness, for runs and for your own sessions. In a run, it is OpenCode's server, run as the agents in its own sandbox, serving the `agent-harness@1` contract to agentd on a local socket. The OpenCode binary is a pinned npm tarball, checked against its integrity before it is unpacked, and the consent lists it.

It has its own service, `abox-opencode.service`, and that service alone holds the server's password, which abox generates when the extension is added. agentd holds none: the server masks the password in every answer it gives.

The service runs as the agents. It restarts after a failure with no limit on the tries, 5 seconds apart, waits for the network and stops within 30 seconds. It sees the skills store read-only at `~/.agents/skills` (an optional mount: a missing store fails no service, and the doctor says it). It is told the box's port, as `ABOX_HARNESS_PORT`, so a box installed with another port binds that one, and `opencode` is on the agents' `PATH`.

## Choosing it

Choose it at install (the installer asks, or `abox install --harness opencode`; with no terminal and no `--harness`, the installer adds it as the flag's fallback), or add it later with `abox ext add opencode --model REF`. [Claude](/docs/reference/extensions/claude-code/) is the other harness, and a box may hold both. `--harness none` installs a box with no harness. If you remove it, nothing adds it back. Without a harness agentd waits for `agent-harness@1` and starts no work, and `abox doctor` warns about it. `abox harness default ID` names the harness of runs that name none. The other stays installed. Once removed, OpenCode's data stay on the box until `abox ext purge opencode`. See [Harnesses](/docs/how-to/harnesses/).

```sh
abox ext add opencode
abox ext remove opencode
```

The harness's journal is `abox journal --unit harness`. See [Add, remove and purge an extension](/docs/how-to/extensions/).

## Models

Which model each role uses is this extension's option `models`, so it is `extensions.opencode.models` in your configuration: `default`, `small`, `abox` (the model that answers `abox ask`) and `roles.ROLE`, each a `provider/model` (or `provider/model#variant`). `abox model set` writes it after it checks the model against OpenCode's catalog, and `abox model list` searches that catalog (providers with a sealed key first); see [Choose a model and limits](/docs/how-to/models-and-limits/). A configuration that still holds the earlier top-level `opencode` object is refused as an unknown key (`opencode: unknown key`): move it to `extensions.opencode` by hand.

abox bounds MCP in the agents' `opencode.jsonc` (`mcp.timeout`): a server's start and its tool list 60 seconds, one call 10 minutes. Your own `mcp.timeout` replaces it. The shell tool keeps OpenCode's own bound.

Each role's agent has the tools its role says (`tools` in `config/roles/`). Triage (`tools: none`) has no tool at all. The lead and the reviewer (`tools: read`) have no editing tool and keep the shell: they run the setup and test commands, and a command can write, so the reviewer reads the diff. Only the builder edits files. The explorer (`tools: read`), which answers questions, has no subagent, web or abox tool.

## Your admin files

Your own OpenCode agents, commands, plugins and MCP servers are your admin files for this harness. They live in `~/.abox/opencode/` on the box, in OpenCode's own layout (`agents/NAME.md`, `commands/NAME.md`, `plugins/NAME.js` or `.ts`, and `opencode.jsonc` for MCP servers and the other settings), and `sudo abox config sync` sends them to the box, checks them and merges them with abox's. They are yours: you can edit them with any editor and sync them.

In a terminal, `abox harness files [list|new|edit|remove]` edits them with the guided flow: your editor opens, the files are checked when it closes (a problem offers to edit again or discard), then `sudo abox config sync` lists what moves and asks:

```sh
abox harness files                         # abox's pieces, the extensions' and yours, with their state
abox harness files new command review      # a valid skeleton, opened in your editor
abox harness files new plugin notify       # a plugin starts from its skeleton too
abox harness files edit agent docs-writer  # open a piece that is there
abox harness files edit config             # opencode.jsonc: MCP servers and the other settings
abox harness files remove command deploy   # asks, deletes, then the plan
```

`abox opencode files` is the same command for OpenCode, `abox harness files --harness opencode`, and it answers while the box holds OpenCode. `abox harness files` alone takes the harness of runs that name none when it keeps admin files, else OpenCode. `new` takes `agent`, `command` or `plugin`; `edit` opens a piece that already exists, and `edit config` starts `opencode.jsonc` when it is not there yet. On a box with no harness that keeps admin files, `abox harness files` says so. Skills are not OpenCode's: every agent reads the box's skills store, which `abox skills` manages ([Add and sync skills](/docs/how-to/skills/)). `ask` is a reserved agent name, as `triage`, `lead`, `builder` and `reviewer` are: abox renders the agent that answers `abox ask` itself, with every tool denied, so an agent of yours cannot take the name ([Ask abox a question](/docs/how-to/ask/)).

Its page is the OpenCode tab of Settings in the web UI: the same files, each change planned before it is applied. The page asks abox's own `harness.files_list`, `harness.files_read`, `harness.files_write` and `harness.files_remove`, the admin tree that `abox opencode files` edits too. Only a harness's page may ask those writes, and the consent lists each operation it may ask. `abox doctor` has an `admin files` row that checks the deployed copy the way every apply does.

## Its data

OpenCode's sessions are this extension's data folder, `~/.local/share/abox/opencode` in the agents' home. The folder has two databases: `opencode.db` holds the sessions of the runs, and `ask.db` holds the sessions of `abox ask`. The backup hook copies both while OpenCode runs, so `abox backup` and the nightly backup hold them. A restore stops the service and puts back each database that the archive holds. It keeps each one that it replaced as `opencode.db.before-restore` or `ask.db.before-restore`. A database that the archive does not hold stays as it is. See [Back up and restore](/docs/how-to/backup-and-restore/).

## Rules for your admin files

abox checks the files before it deploys them, and refuses them whole, naming the file and line but never a value.

- A name has lowercase letters, digits and dashes, at most 64 characters. abox's agents (`triage`, `lead`, `builder`, `reviewer`, `explorer`, `ask`, `title`), OpenCode's own (`plan`, `build`, `general`, `explore`, `summary`, `compaction`) and abox's and the extensions' plugins are reserved.
- Front matter is plain `key: value` lines. An agent may set `color`, `description`, `disabled`, `hidden`, `mode`, `model`, `steps` and `system`. A command may set `agent`, `description`, `model`, `subagent` and `subtask`. `permission`, `permissions`, `tools`, `allowed-tools` and an agent's `request` are refused, because the box's permissions apply to every agent.
- `opencode.jsonc` may hold only `mcp`, `commands`, `instructions`, `formatter`, `lsp` and `references`. An MCP server is `local` (with `command`) or `remote` (with `url`). A remote server's `headers` and `oauth` are refused, so a server that needs a token does not work there. A server name that an extension uses is refused.
- `instructions` are your own files, or https addresses.
- A file that looks like it holds a credential is refused. A file has at most 256 KiB, and the tree 8 MiB. Links are refused.
- A JavaScript plugin is checked with `node --check`. The deployed copy is readable by the agents, so keep keys in `abox secret` or a provider's login.

A changed command, plugin or `opencode.jsonc` restarts the OpenCode server between runs. A changed agent restarts nothing: OpenCode reads agents at each session. The repository's own `.opencode/` is ignored, because the agents can write it.
