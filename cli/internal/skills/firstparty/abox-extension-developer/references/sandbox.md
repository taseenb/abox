# What a hook and a service may do (abox __VERSION__)

abox runs every extension's hooks and services with less than root's whole power, abox's own included. These are
the rules it enforces; `abox ext validate` checks the parts a file can show.

## A hook

The hooks (`data.backup`, `data.restore`) are files of the extension's folder:
`NAME.ts`, `NAME.mjs` or `NAME.js`, which abox runs with the box's own Node 26 (`/opt/abox/node/current/bin/node FILE`;
Node strips the types, no build step), or a script with a `#!` line (`#!/bin/sh`; never `node`, which is not on the
box's PATH). Each runs as root in a transient systemd unit of its own, `abox-hook-ID_HOOK-…`, within 30 minutes, with:

| | |
|---|---|
| writes | only its own data folders (`/var/lib/ID…`, `/var/backups/ID…`, which abox makes before the hook runs, root's `0700`, or `0750` to the group `ID` when a package of the extension made it); the rest of the system is read-only |
| reads its own | its folder and `/etc/abox/ext/ID/`, read-only |
| hidden | abox's credential store, `/etc/abox`, `/var/lib/abox`, abox's backups and logs, `/home`, `/root` and the homes of abox's accounts and the admin wherever they are, `/etc/shadow`, `/etc/gshadow`, `/etc/ssh`, the sudoers files, every other extension's data |
| `/run` | empty but for the journal, notify, resolver and user-database sockets and `/run/ID`: no systemd manager, D-Bus or abox helper; the root Docker engine's socket only with `capabilities.docker` (root-equivalent) |
| system calls | the usual services' set only (`SystemCallFilter=@system-service`; another call fails with `EPERM`): no mounts, kernel modules, clock, reboot, swap or raw I/O |
| privileges | a fixed set of capabilities for its own files and a low port, never `CAP_SYS_ADMIN` or `CAP_SYS_PTRACE`, no switching to another account (a unit's `User=` runs it as its account) and no signal to another account's process; no new privileges, devices, namespaces, set-uid files, kernel tunables, modules, logs or clock |
| processes | on systemd 257 and later, a PID namespace of its own (`PrivatePIDs=yes`): the box's other processes are out of view, and a service's main process is PID 1 there, so it must handle SIGTERM (an unhandled one is dropped: each stop waits 90 s, then kills it); a service may not fork into the background (`type` is `simple`, `notify` or `oneshot`) |
| network | none (Unix sockets only): abox pulls the images `capabilities.docker.images` names before the services start |
| environment | `PATH`, `ABOX_EXT_ID`, `ABOX_EXT_DIR` (its folder), `ABOX_EXT_OPTIONS` (its options as JSON, defaults filled), `ABOX_HOOK` (`backup` or `restore`), `ABOX_AGENTS_USER`, `ABOX_AGENTS_UID`, `ABOX_AGENTS_HOME` (the agents' account), `ABOX_ARCH` (`amd64` or `arm64`) only; its folder, `/run/abox-hook/dump`, as its first argument |
| file modes | `UMask=0077`: what it creates is root's alone; it opens what it shares itself (`chmod`, `install -m`, `chown` of a folder for its service) |

So a hook cannot install packages (declare them in `packages.apt`), place files outside its data folders (declare
them in `files`), write or enable units (declare `services`, or a package's `packages.units`), or read a credential.
There is no hook that runs at an install or a removal: what an extension sets up is what it declares (a schema or a
migration goes in the image's entrypoint, a Compose init container or the service's own start). `backup` writes the
data into its folder (every backup runs it: `abox backup`, `abox ext backup`, an upgrade's, a removal's), `restore`
puts it back. Exit 0 is success; any other status fails the backup or the restore, and abox shows what the hook
printed.

A hook is text: valid UTF-8, no NUL byte, 256 KiB at most. In TypeScript, use erasable syntax only (no `enum`,
`namespace` or parameter properties: Node refuses them when the hook runs), import Node's standard library (`node:fs`)
and the folder's files by their `.ts` name (`./lib.ts`), and nothing from npm: the box never runs npm, and abox leaves
`node_modules/` out of the extension (vendor what you need, as text). A shell hook starts with `#!/bin/sh` and
`set -eu`.

The whole folder but the icon (the PNG the manifest's `icon` names) is text: abox refuses any other file that is not
UTF-8 or holds a NUL, so what the consent shows is all there is; a binary the extension needs is a `files[]` download pinned by its SHA-256. A file over 256 KiB or with a line over
1,000 characters (minified code) is flagged on the consent screen and by `abox ext validate`: the admin is told they
cannot review it.

## A service

There are no unit files: abox writes every unit from the manifest's `services` (a `systemd/` or `user/` folder is
refused), with the hooks' sandbox in the unit's own text (`systemctl cat abox-ID.service` shows it), without their
30-minute limit. abox quotes each word and value for systemd, so a `$`, `%`, `+` or `!` in a manifest is only text.

- **The command** (`run`, `stop`, and a command check): 1-64 words, no shell; the first a plain absolute path (letters,
  digits, `._/-`: a package's `/usr/bin/X`, a download under `/opt/abox/tools/ID/`), `{{node}}` (the box's Node, the
  `.ts` or `.js` file its next word) or `{{ext.dir}}/FILE` (a text file of the folder with a `#!` line, read as a hook
  is, which abox writes executable); never in abox's tree or state (`/opt/abox/` but `/opt/abox/tools/ID/`,
  `/etc/abox/` but `/etc/abox/ext/ID/`, `/var/lib/abox/`).
- **The account** (`as`): `own` (the default) is the extension's own account, `ID`, made by systemd
  (`DynamicUser=yes`): it writes only `/run/ID` (kept across restarts) and, when `data.dirs` holds it, `/var/lib/ID`,
  its state folder (`StateDirectory=`: systemd keeps it at `/var/lib/private/ID`, `/var/lib/ID` its link, which the
  hooks write through); the other data folders are root's. `root` is root in
  the same sandbox: it writes the data folders and reads most of the system (elevated). `agents` is a user unit of the
  agents' account, at their trust and with their powers, not sandboxed beyond what that account is; it takes no
  `network`, `credentials` or `models`, and an id starting `dev-` has none.
- **The network**: none but its own loopback (`PrivateNetwork=yes`) unless `"network": true` (elevated), which gives
  it the internet and names, but nothing on the box's loopback, link-local or multicast addresses or in the private
  ranges (the local network, the containers, the box's own address), and nothing from them reaches it. No key opens
  them. A service is served through a contract it provides
  (`provides`: a socket systemd holds and hands it, `abox-ID-SLUG.socket`), or through the ports a Compose project of
  its publishes (`capabilities.docker`).
- **The variables** (`env`): capital letters, digits and `_`; never `PATH`, `HOME`, `CREDENTIALS_DIRECTORY`,
  `NOTIFY_SOCKET`, `LD_*`, `LISTEN_*`, `SYSTEMD_*` or `ABOX_*`. Placeholders: `{{options.NAME}}`, `{{agents.home}}`,
  `{{agents.uid}}`, `{{ext.dir}}`, `{{node}}`.
- **Its credentials** (`credentials`): the extension's own, read at `$CREDENTIALS_DIRECTORY/NAME`; a system service
  only.
- **The restarts**: abox bounds them itself (5 starts in 5 minutes, 2 s apart).
- **The kind**: `type` `simple`, `notify` or `oneshot` (it runs to its end and stays active after).
- **Docker** (`capabilities.docker`, root-equivalent): its hooks and system services get `/run/docker.sock`, a service
  needs `docker.service`, and an own-account one gets the `docker` group. Its `compose.yaml` is read as text at every
  check and refused when it gives a container the host (`privileged`; `pid`, `ipc`, `uts`, `userns_mode` or
  `cgroup` `host`; a `network_mode` but `none` or `service:NAME`; `cap_add`; `devices`, `device_cgroup_rules`, `gpus`,
  `runtime`; `use_api_socket`; `provider`; `models`; `develop`; `external_links`; `volumes_from` `container:NAME`; a
  top-level volume's `external`, `name`, `driver_opts` or `driver` but `local`; a `security_opt` but `no-new-privileges` or `seccomp:builtin`; a bind mount,
  an `env_file`, a `label_file` or a secret's or config's `file` outside `/run/ID`, `/var/lib/ID`, `/var/backups/ID` and
  the extension's other root data folders, or a variable there), when it brings in what abox does not see (`include`,
  `extends`, `build`), or when abox cannot read it with certainty (anchors, aliases, merge keys, tags, tabs in the indentation, a second document, a
  multi-line flow or one holding those keys). Its project is `abox-ID` (`COMPOSE_PROJECT_NAME`, no `-p` but that one):
  the removal takes it down first (`docker compose -p abox-ID down --remove-orphans`).
- **The containers' network** is the project's `default` one, and the file names its bridge: `networks:`, `default:`,
  `driver_opts:`, `com.docker.network.bridge.name: ${ABOX_BRIDGE:?abox sets it}`. A file without the block is refused,
  and so are any other network, any other key there and a service's `networks` but `default`. By the bridge, abox's
  firewall lets the containers open connections to the internet and to each other, never to the box, a published port of
  it or a private address. A model server there cannot be used.

The folders named after the id, `/run/ID`, `/var/lib/ID`, `/var/cache/ID`, `/var/log/ID` and `/var/backups/ID`, are the
extension's alone: abox records the ones it made (its data folders, its packages', its services' `/run/ID`), and an
apply stops when another is there (a package of the box made it later); the extension runs on as it was until the
folder is moved away.

## A command check

`{"command": [...], "timeout": S}` in `checks` runs as a hook runs (root, the sandbox, its network and Docker access;
the data folders read-only), as a transient unit, within `timeout` seconds (10 by default, 30 at most); exit 0 passes
(`PROGRAM exits 0`), and a failure shows its exit code and the last 2 KiB of its output. Only a root doctor runs it
(`sudo abox doctor`); an unprivileged one warns `PROGRAM: not checked. Run sudo abox doctor to check it`.

## What the sandbox does not reach

The packages' install scripts, which apt runs as root (from the box's own apt sources, or from the extension's
`packages.apt_repository`: root-equivalent); a container the Docker engine starts (root-equivalent: the Compose scan
filters only what is clearly dangerous); what a hook or a service with the network sends out of what it can read; the
prepare commands and the agents' services, which run as the agents. The consent screen says so to the admin, with the
extension's risk level.

## Testing a hook

- `npm install && npm run check` (`ext init --typecheck`'s `package.json`) checks the entry's types; `abox ext
  validate DIR` with Node 26 on the machine imports it and names an export the manifest needs that it lacks. A shell
  hook: `sh -n hooks/backup`, and `shellcheck hooks/backup` if installed.
- Run it on your machine against a scratch copy of its paths only if it writes nothing else: the box's sandbox is the
  real test.
- On a box you can wipe: `abox -b BOX ext add --from DIR`, then read its output in the journal: `journalctl -u
  'abox-hook-ID_*'`. After a change, `abox -b BOX ext update ID --from DIR` installs the new tree (an unchanged tree is
  "nothing to update"); `abox -b BOX ext backup ID` runs `backup`.
