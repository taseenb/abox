# Memory (Hindsight)

Self-hosted long-term memory for the agents: how it works inside. One bank per repository, shared by every agent that
works in it, and one more per project. It is off on a new box. Adding it needs Docker, so it also adds `docker`:
`sudo abox ext add hindsight --set llm.provider=P --set llm.model=M`. `ext remove` keeps its data and database password,
and `ext purge` deletes them after asking.

| Part | What it covers |
|---|---|
| [The extension](#memory-is-an-extension) | what it is made of |
| [What it runs](#what-it-runs) | the containers, ports and data |
| [API and UI](#the-api-and-the-ui) | who reaches it |
| [Model and secrets](#its-model) | the model rules and credentials |
| [Plugins and banks](#the-opencode-plugin) | how the harnesses use it |
| [Health, backup, restore](#health-and-the-doctor) | running it |
| [Troubleshooting](#troubleshooting) | known failures |

## Memory is an extension

`extensions/hindsight/` has a manifest, a `compose.yaml` and `main.ts` (check, backup, restore). It has no Go code. Its
hooks run in the extensions' [sandbox](extensions.md). `provider login` and `model set` never turn it on: they re-apply
the configuration, which converges Memory when it is installed (a new model or key restarts it). The plan refuses it
when no model resolves or its provider has no sealed key. Its options are `extensions.hindsight`: `llm`, `ports.api`
(8888) and `ports.ui` (9999), which must differ ([reference](reference.md#configuration)).

## What it runs

- `abox-hindsight.service` is a oneshot unit that stays active, running as root in the extension's sandbox with Docker's
  socket. Its `run` and `stop` are in `compose.ts`. `run` does `docker compose up -d --remove-orphans` with the
  credentials read from `$CREDENTIALS_DIRECTORY` into Compose's environment only. `stop` stops the API's container only,
  so the database stays up for a restore.
- The Compose project `abox-hindsight` has `db` (PostgreSQL 18 with pgvector, **no published port**), `db-init` (creates
  the `vector` extension, and the API waits for it) and `hindsight` (the API and UI on `127.0.0.1:8888` and `:9999`).
  It is a real PostgreSQL, not the upstream embedded pg0. Neither unprivileged account is in the `docker` group.
- The containers are on the bridge abox names (`ABOX_BRIDGE`), which abox's firewall keeps off the box and the local
  network ([the project's network](extensions.md#the-projects-network)). They reach the internet and each other.
- Images are pinned by digest in the manifest: abox's slim Hindsight image (about 2.1 GB, the upstream image plus
  `transformers`) and `pgvector/pgvector:pg18`. abox pulls a missing image before the service starts. A new image needs a
  new release of abox.
- Data is in `/var/lib/hindsight` (root's, `0700`). `postgres/` (uid 999) keeps a major-version subfolder, which allows
  `pg_upgrade --link`. `hf-cache/` (uid 1000) holds models downloaded by name at the first start, not pinned. Each is set
  to its owner `0700` at every apply.
- Resources: 2 GiB of memory are kept from the agents' runs, and the installer warns under 16 GiB of free disk.

The static settings are in `compose.yaml`, never a secret. Hindsight's live sessions and knowledge banks are off, because
nothing of abox uses them. Changing the embedding model or its dimensions needs an export
and import of each bank, so old and new vectors do not mix.

## The API and the UI

Memory provides `memory@1` ([the contract](../contracts/memory@1/README.md)), which is Hindsight's HTTP API unchanged,
as the URL `http://127.0.0.1:8888`: a oneshot service has no process to hand a socket to
([contracts](extensions.md#contracts)). Neither the web server nor agentd calls it.

**The API and the UI have no access key and no group.** Any local process, the agents' runs included, can use every route,
and Hindsight has no key per bank ([security](security-extensions.md#memory-and-its-contract)). Reach the UI from your computer
with `ssh -N -L 9999:127.0.0.1:9999 ADMIN@BOX`.

## Its model

The manifest declares one model (OpenAI, Anthropic and Gemini APIs). abox takes `extensions.hindsight.llm` (`provider`,
`model`, optional `base_url` and `reasoning`), else the small model, else the default, when Memory speaks that
provider's API. An OpenAI-style provider runs on the OpenAI class with its base URL, and reasoning is `none` unless set.
Anthropic and Google run on their own classes. A `#variant` belongs to the harness, so Memory gets the base model.

The unit sets `HINDSIGHT_API_LLM_PROVIDER` to the model's provider id when the API is `openai` and Hindsight knows the id
as OpenAI-compatible (`groq`, `ollama`, `ollama-cloud`, `lmstudio`, `minimax`, `deepseek`, `volcano`, `openrouter`,
`requesty`, `zai`, `opencode-go`, `atlas`, `fireworks`, `meta`), else to the API class. Hindsight then applies that
provider's rules: DeepSeek refuses the strict `json_schema` of a reflect turn, and only its own `deepseek` provider drops
it. A custom provider with one of those names gets those rules. `llamacpp` is left out: it needs a binary that the image
lacks.

**A model server on the box or the local network does not work**, because the containers cannot reach it. An install and
a change of model refuse one. abox refuses a local provider for the agents too. When only the lookup of a public name
shows that the server is local, Memory gets no answer and `sudo abox doctor` fails with the reason. On an installed
Memory whose model stops being usable, the doctor warns, the unit keeps its model and an update waits.
`provider logout` refuses to remove the key Memory uses.

Memory's model calls belong to no run, so the cost limits, `abox status` and the ledger do not count them. The
provider's own spend limit is the control. Set a small model or `llm` to keep it cheap.

## Its secrets

Only `abox-hindsight.service` loads its model's `provider_<id>` key and `hindsight_db_password`, and passes them to
`docker compose` in its environment. No file, unit or argument holds them. The password is generated once (64 hex
characters) when `postgres/` is empty. If the folder holds data but no password is sealed, the apply fails and names
`sudo abox auth set hindsight_db_password --secret-file FILE`: abox never makes a new one over data. The password is kept
with the data.

## The OpenCode plugin

The plugin is `@vectorize-io/hindsight-coding-agents`, the manifest's `harness.opencode.plugins` entry
`hindsight-opencode2` (the name is reserved). It is one npm tarball with no dependencies, pinned by sha256. abox fetches
it into `/var/lib/abox/extension-cache/hindsight/`, checks it, unpacks and imports it as the agents, then swaps the
folder into `~abox-agent/.hindsight/coding-agents`. The rendered `opencode.jsonc` lists it, and a new entry restarts the
server between runs ([operations](operations.md#what-restarts-when)).

Its configuration, `~abox-agent/.hindsight/coding-agent.json` (`0600`), is abox's and is written at every render:
self-hosted, `autoUpdate: false`, `sessionsApi: false` (each turn is saved as a memory, and no whole
transcript is kept), and `optInPaths` with the enabled repositories' trees. Add a repository with `abox
repos`, not by editing it. Before a session's first prompt, the `opencode` extension waits up to 10 s for the session to
list its plugins, so the recall is in that prompt. To check that the plugin loaded, read OpenCode's log line (`sudo grep
'loading plugin' ~abox-agent/.local/share/opencode/log/opencode.log`), not `opencode plugin list`.

### A project's bank

A project's bank is `coding-agent::project.NAME`, used at the project's slot roots (`project.NAME@k`), where the lead
works. Each member folder keeps its repository's bank, `coding-agent::OWNER__REPO`, so a repository's memory is the same
alone and in a project. abox writes these as `mapPathToBank`. OpenCode picks the bank once, at the session's folder. Claude
follows the folder each turn.

A project's bank is that of its first name. A rename keeps it, and the old name stays refused for another project while
the renames file (the newest 100) holds it. A removed and re-added name shares its bank. A disabled member's folder maps
to none. Your own sessions load no Memory. `sudo abox doctor` lists the project banks.

## The Claude plugin

With Claude installed, the same package is `harness.claude-code.plugins`. Claude's render puts its hooks and the
`hindsight` MCP server in `/etc/abox/claude-code/managed-plugins.json` (root's), never in a repository's settings:
`SessionStart`, `UserPromptSubmit` (recall) and `Stop` (retain), with `codebaseSurvey: false`, because the survey would
start `claude`. The hooks belong to the root session, and no `SubagentStop` is wired, so a builder's or reviewer's
transcript is retained only through what it returned to the lead. OpenCode's plugin sees every session.

## Health and the doctor

After a start or restart the apply asks `GET /health` every 2 seconds for up to 900 seconds, because the first start
downloads the models. On a timeout it fails with the URL and the unit's last 40 journal lines, and the next apply
resumes. The doctor checks the unit, `/health`, the pinned images, `pg_isready`, pgvector's version and the plugin (an
unprivileged doctor skips the last two). The web UI's Memory page shows the same through `ext.status`. To check the
provider and key end to end with one real call:

```sh
curl -sS -X POST http://127.0.0.1:8888/v1/default/banks/<bank_id>/health/llm -H 'content-type: application/json' -d '{}'
```

## Backup

The `data.backup` hook runs in every `sudo abox backup`, the nightly one, the upgrade's snapshot and the final backup at
removal ([operations](operations.md#export-backup-and-restore)). It waits up to two minutes for `pg_isready`, runs
`pg_dump -Fc` in `abox-hindsight-db` (safe while the API writes, and restorable across a PostgreSQL major upgrade),
checks the `PGDMP` header and writes a `.sha256` line. With the database down, the archive has no Memory part. `sudo abox
ext backup hindsight` backs up Memory alone.

## Restore

`sudo abox ext restore hindsight [ARCHIVE|DIR]` takes the newest `hindsight-*.dump` in what it is given (on a terminal it
asks when several archives hold Memory). Without a `.sha256` line it warns and checks the header only. The database must
be running, else nothing changes and it names `sudo abox config sync`. abox stops Memory's service (the API's container,
not the database). The hook restores the dump into a new database, which then takes the old one's place, starts the API
and waits up to ten minutes for it to be healthy. If the restore fails, Memory is as it was.

What Memory learned after the dump is not in it. abox first backs up the database that it replaces
([operations](operations.md#backup-and-restore)) and prints the command that undoes the restore.

## Upgrading

Memory updates with abox, because the release pins its images and plugin. The upgrade takes a logical dump first and
restores it when it fails. A database migration runs at the API's start and only goes forward: when you go back to an
older release, its Hindsight runs on the newer database and keeps every memory.

## Troubleshooting

- **Unreachable although the container is healthy.** Check that both ports are published and that no firewall or DNAT
  rule redirects loopback (`sudo ss -ltnp | grep -E '8888|9999'`). If another process holds a port, the container cannot
  start and the journal says which: change `ports.api` or `ports.ui`.
- **`memory@1` does not answer.** `sudo docker logs --tail 20 abox-hindsight`, then `sudo systemctl restart
  abox-hindsight`. No outbound network: [docker](extensions.md#the-projects-network).
- **The database container prints nothing and a `gosu postgres` process spins.** The image re-runs itself through `gosu`,
  which hangs under `no-new-privileges`. So `db` does **not** set it, and the other services do. Do not add it.
- **The API never becomes healthy.** It starts only after `db` is healthy and `db-init` exited 0. Read the logs of
  `abox-hindsight`, `-db` and `-db-init`. Causes: data of another PostgreSQL major version (the pin is `pg18`, so
  `pg_upgrade` or a fresh folder), `postgres/` not owned by uid 999 (`sudo abox config sync` restores it) or a password
  that does not match the database (`sudo abox auth set hindsight_db_password`). Open the database with `sudo docker exec -it
  abox-hindsight-db psql -U hindsight -d hindsight`.
- **Last resort, an empty database.** Only when it holds nothing you need. Stop `abox-hindsight.service`, move
  `/var/lib/hindsight/postgres` aside (never delete the only copy), start it again. If it held memories,
  [restore](#restore) a backup.
