# Install

How install, upgrade and uninstall work inside. The steps for an operator are on the site:
[install a box](https://abox.my/docs/installation/install-a-box/) and
[upgrade and uninstall](https://abox.my/docs/installation/upgrade-and-uninstall/). The box's parts are in
[architecture](architecture.md).

| Part | What it covers |
|---|---|
| [Contract](#contract) | what install and uninstall promise, what they need |
| [Install](#install-flow) | the steps in order, idempotency, credentials |
| [Upgrade](#upgrade) | refusals, snapshot, rollback |
| [Uninstall](#uninstall) | what goes, what stays |

The code is in `cli/internal/life/` (install, upgrade, uninstall, backup, restore) and `cli/internal/engine/`
(extensions). Each step runs through one step runner (`life.Steps`). A step that fails or panics runs its own undo and
the undos of the steps before it, newest first.

## Contract

`sudo ./install.sh` takes a supported fresh host to a working box. `sudo abox uninstall` reverses exactly what the
instance manifest records. The checkout can be deleted after the install: `/opt/abox` holds the CLI, templates, units
and runtimes.

`abox` is one Go binary. `./install.sh` runs `abox install` with the tree's `dist/abox_<version>_linux_<arch>`. In a
checkout on the box, run `bash scripts/build.sh --host` first (Go and Node). With the web UI built and no binary, the
installer builds the binary with a Go that is already on the box. It never downloads a toolchain. Without a built web
UI, or without a binary and a Go, it changes nothing and names the command.

The tree must be readable by every account and lie outside `/home`, `/root` and `/run/user` (`/opt` or `/tmp`, say).
The extensions' code reads it from a sandbox that hides those. Install and `upgrade --source` refuse a tree that the
sandbox cannot read, before any change, and name the file that blocks it.

### Supported hosts

Ubuntu 24.04 or 26.04 LTS, or Debian 12 or 13, on x86_64 or aarch64, with systemd, apt and a kernel with nf_tables.
The preflight refuses anything else before a change. It also refuses a host whose systemd drop-in empties
`LoadCredential=` for every service (an LXC container's default), because abox's services read their sealed keys as
systemd credentials.

The installer adds the `nftables` package when it is missing, for abox's [own table](security.md#the-firewall). It never
enables the package's `nftables.service`. Docker is installed only when an extension needs it. An existing Docker CE is
reused and never replaced. The distribution's `docker.io` stops the install.

## Install flow

```
preflight (read-only, before any log, tree or account) → log → instance record → accounts → record what is made
  → host packages → runtimes and the harnesses' pinned npm packages → credentials → agentd's unit and linger → web unit
  → admin configuration and the apply (units, then extensions) → finalize the record → credential tests → doctor
```

The preflight's rows are `plan`, `warn` and `fail`. `--check` runs it alone: it creates no log, account, directory or
config.

What a new box gets:

- the service, agents', person's and web accounts ([accounts](architecture.md#accounts-and-privileges));
- `/opt/abox`, `/usr/local/bin/abox`, `/etc/abox`, `/var/log/abox` and `/var/lib/abox`;
- the sealed credentials and the units that load them;
- `~/.abox/config.json` (the admin's, `0600`, no secrets) and its deployed copy;
- agentd, the workspace helper's socket, the [git gateway](architecture.md#the-git-gateway) and the web UI
  ([architecture](architecture.md#the-web-ui)). A web UI that cannot start is a warning, never a failed install;
- once per box, the `github` extension and the chosen harnesses (`defaults_added` in the record, so a later run never
  adds back one you removed).

`extensions/install.json` in the release holds these choices: `github` is added by default, `harness` lists the
harnesses (Claude, OpenCode) and the fallback, and each optional extension has a question. A harness is `elevated`:
root unpacks an npm tarball and the service runs as the agents. With `--harness none --ext none` the box passes its
doctor with warnings and starts no work until you add a harness and a repo host.

### Flags

Every flag is in [the install reference](https://abox.my/docs/reference/cli/abox/#abox-install). Rules that are not
obvious from it:

- `--credential NAME=PATH|-` takes the value alone, 64 KiB at most, never copied or logged. `NAME` is a supplied
  credential of an extension that the install adds, or `provider_<id>`. An unknown name is refused before any step.
- `--option ID.KEY=VALUE` is the only way the install sets an option. The core has no GitHub mode: the `github`
  extension's `auth` is `app` unless you pass `--option github.auth=token`. An option that contradicts a kept
  configuration is refused, because the install does not change that file's extensions.
- `--repos` asks the repository host about each slug once the configuration is applied. One refusal refuses the list.
  With no host to ask, each slug gets base `main` and no commands. Nothing is cloned.
- Without `--harness`, a terminal is asked. Without a terminal, the install adds the fallback (OpenCode) and says so.
  An upgrade or repair keeps the box's harnesses.
- `--ext none` adds no extension but the harness, not even the defaults.

### The GitHub App at install

The extension's default is `app`. A key file holds the line `app_id=N` and then the PEM. Pass it with
`--credential github_app_key=PATH`. With no key or token the install completes, agentd waits and says why, and no work
starts. Connect later with `abox github setup`. An interactive install from a client asks each added extension's setup
question before it asks for a repository. The key or token goes to the box only on the standard input of the
extension's operation, which tests it and seals it.

A repository host refuses a repository that the App is not installed on. So install the App before `--repos`.

### Idempotency and accounts

A second install reuses the recorded accounts, tree, sealed credentials, database password, configuration and record.
It overwrites no admin configuration, seals no existing credential and rotates no password. Only `updated_at`, rendered
files whose content changed (with a backup) and log times change. The preflight fails when the record does not read.
The account name is generated (`abox`, `abox-2`, … `abox-99`). The install never adopts an account without both the
marker and the record.

### Credentials and validation

- The core asks for no extension's credential. An install with none completes and agentd waits.
- A credential given with `--credential` is tested with the extension's `test` operation before it is sealed. A rejected
  one is not sealed, and the message names the command that seals another. A test that fails for another reason (no
  network, a missing permission) still seals. A credential that the options do not use is sealed untested.
- A model key is optional at install. It is sealed per provider (`provider_<id>`). When abox can test the provider's API,
  each model the key serves gets one tiny request. A key the provider refuses is not sealed. A refusal is a 401, or a
  4xx whose words say that the key is bad. A 401 that names a missing scope or the box's address, or a 403 that does not
  name the key, is not one. A provider that lists models without a key is refused only when a model's request is refused
  and no other model answers. When the test cannot tell, the key is sealed. An account with no balance is a warning.
- Sealing prefers TPM2 and falls back to the host key, and the record says which.
- A unit gets one `LoadCredentialEncrypted=` line for each provider key that is sealed and used by a model, because
  systemd refuses a unit whose credential file is missing.
- Without a model, or without the default model's key, the box stays up, warns in every command and answers a mention
  with one static reply.

The install ends with the doctor. A code host that is not connected, or a box with no harness, is only a warning. Any
other failure fails the install. A GitHub that does not answer or limits requests is a warning too, and the doctor fails
until it answers.

### A credential the box refuses

The install runs `abox auth test ID` for every installed extension that has a `test` operation. A refusal is a warning:
the box is whole and its daemon stays paused. Replace the credential (`sudo abox github token` or `app`, or `sudo abox
auth set NAME` for another extension), then run the test again. `auth set` takes `NAME=value` lines, and `--credential`
takes the value alone.

### Prompts

The installer asks on a terminal only for: the harnesses, the models, the key of each provider that those models use
(Enter skips it) and each extension's question. It asks nothing that a flag answered. Claude on your own subscription
needs no key: skip it and run `sudo abox claude login`. With no repository it ends with the `repos add` wizard. From a
client that question is asked on the client once the box is registered.

### What it prints and logs

One line per step, a summary, and the log's path. A step that needs you is a `!` line with the command. A failed step
prints its details, the log's path and how to repair. Every run that changes the system logs to
`/var/log/abox/install-<timestamp>.log` (and `latest.log`). `-v` also prints every line. xtrace stays off, because it
would trace secrets.

A release tree copied to a box by a Mac's `tar` carries `._NAME` files. The catalog skips them, and
`COPYFILE_DISABLE=1 tar` leaves them out.

## OpenCode

OpenCode 2.4.1 is pinned: the `opencode` extension's `packages.npm` pin and, for the client library, a second pin of
`@opencode/client` (in `/opt/abox/opencode/client/`). The installer fetches both with the tool tree, checks the SHA-512
and unpacks into `/opt/abox/opencode/`. The doctor accepts only that build.

The managed configuration is `/etc/abox/opencode/opencode.jsonc` (root's). abox never writes the service account's
`~/.config/opencode`, and the next apply removes what you put there by hand. Your own agents, commands, plugins and MCP
servers go in `~/.abox/opencode/`. Validation is a JSONC parse plus the pinned upstream schema, offline and with no
model key. `opencode debug config --standalone` is not a validator: it exits 0 for invalid JSON.

The server, `abox-opencode.service` (`127.0.0.1:49380`, Basic auth), gets the sealed provider keys and its password as
per-unit credentials, and never a GitHub token. Each key is exported only under the variable names of that provider
(`/etc/abox/provider-env`, not secret). `provider login` refuses a provider that needs more than a key or that reads a
reserved variable. Its version must be 2.4.x, else agentd stops with an error. Its default model must be
`extensions.opencode.models.default` and every role's override must be in its list, else no work starts: abox never
falls back to a free model silently.

## Telemetry

The installer turns off third-party telemetry and the doctor fails when any of it drifts. The one exception is in
[security](security.md#telemetry-boundary).

## Upgrade

`sudo ./install.sh` on an installed host is a repair. To move to another release use `sudo abox upgrade --source DIR
[--dry-run]`, or `abox update` from a client. `sudo abox update [--version V]` downloads the release on the box, checks
it against its `SHA256SUMS`, unpacks it into a directory of root's and runs `upgrade --source` on it. The archive may
hold only files and folders: a link, device, `..` path or duplicated name is refused, as is one over 128 MiB packed,
256 MiB unpacked or 10,000 entries. Modes are `0755` or `0644`.

`abox upgrade` hands over to the target release's upgrader when that release declares an `UPGRADE_API` at least as new.
It runs that tree's binary from `dist/` (a checkout without one is built first).

**Refusals, before any change:**

- a release too old to update from, or a target too old to go down to (the error names the versions);
- an instance or configuration schema newer than the target reads;
- a record that does not read;
- a run in flight (any run of an active agentd that is not waiting), for a dry run too;
- a `--source` that another account could change (it runs as root): in the service account's home, owned by an account
  other than root and the admin, writable by others or by a group of the service account, or with a link leading out of
  the tree. A sticky directory above it (`/tmp`) and the admin's private group are fine;
- a source the extensions' sandbox cannot read (under `/home`, `/root` or `/run/user`, or unreadable);
- an outside extension that the new tree's own `ext validate --installed` would not pass;
- a failed preflight of the target release.

**Steps.**

1. Preflight of the target release. A failure ends with no snapshot, no log and nothing stopped.
2. Snapshot in `/var/lib/abox/upgrades/<UTC-stamp>/`: `etc/` (`/etc/abox`), `tree/` (`/opt/abox`), `units/` with their
   enablement links, the admin configuration, `state.json`, the modes of abox's directories, the outside extensions
   (`ext/`), each extension's data (`data/<id>/`, as `abox backup` makes it) and which units were active. A failed backup
   stops the upgrade. The last three finished snapshots are kept.
3. Stop agentd and the server (runs are recovered at start), then run the target's installer with the recorded admin. It
   converges the extensions and ends with the doctor (up to 30 minutes). A missing server password is generated. Then
   `systemctl reset-failed 'abox-admin@*'`.
4. Start each harness's unit and agentd, then the other units that were active. A web UI you turned off stays off. A tab
   opened before the upgrade may need a reload.

From the snapshot until the rollback has finished, Ctrl-C and a closed terminal do not stop the upgrade half way. The
upgrade restarts the git gateway when its binary changed. After an upgrade or downgrade the web index is rebuilt from the
ledger when the index version differs. agentd retires the folders of a project removed from the configuration once it has
no run.

**A failed upgrade** first undoes what the failed apply added for the extensions that had started to converge (packages,
apt sources, accounts, credentials, plugin files, images: what restoring files cannot undo). It then restores the tree,
the configuration and the units, including the agents' user manager's drop-in, and starts exactly the units that were
active. Template instances are stopped, and a template the new release added is only disabled. Last it restores those
extensions' data. When a data restore fails it prints the command (`sudo abox ext restore ID <snapshot>/data/ID`).
Memory's migration only goes forward, so its rollback is the pre-upgrade dump. When the rollback itself cannot finish,
it lists the folders to copy back. `snapshot.json` records `status`, `rollback`, the units and the versions. The
upgrade's log is `/var/log/abox/upgrade-<time>.log`, and `latest.log` points at it.

The install makes the providers' groups (`abox-trigger-1`, `abox-repo-host-1`, …) and reuses one that exists. A member
that is not an account of abox's is a warning (`sudo gpasswd -d NAME GROUP`), because a member reads the providers'
sockets.

## Uninstall

`abox uninstall [--dry-run]` removes exactly what the instance record lists, and nothing that it cannot read the record
of. Order: read the record, confirm or copy the workspace, remove the extensions through their engine (dependents first,
with final backups), units, secrets that abox created, files, paths, data and logs, accounts, `retained.json` and the
kept credentials, groups, packages, `/etc/abox` last, then verify. Unsafe or unrecorded paths are refused, and an adopted
or shared credential is never removed.

The accounts and their homes go, and so do the workspace clones and your work in `~abox-dev/work`. `--keep-workspace DIR`
copies both first (your work to `DIR/person`), and `--keep-account` keeps them. Without a terminal, deleting clones or
data needs `--yes`.

By default it keeps the extensions' data and the credentials stored with them (Memory's database password), the
backups, the upgrade snapshots, the logs, `~/.abox` and abox's own packages, and records them in
`/var/lib/abox/retained.json`. The `--purge-*` options remove them ([reference](https://abox.my/docs/reference/cli/abox/#abox-uninstall)).
`--purge-packages` removes only the base packages and apt sources that abox created. A Docker that abox installed goes
with the `docker` extension, and its data only with `--purge-data`. `purge-retained` removes what an uninstall kept. It
is refused while a box is installed, and the CLI is gone by then, so run `sudo ./uninstall.sh --purge-retained` from a
release tree. That also works around a broken installed binary.
