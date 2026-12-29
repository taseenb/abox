# Security of extensions

What an extension can and cannot do on a box, how abox checks one from outside, how services reach each other, and the
`abox` MCP server. The accounts, the credentials, the agents and the web are in [security](security.md). How extensions
work is in [extensions](extensions.md).

## Extensions

### Who decides

- **The admin chooses.** The catalog is the release's own (`/opt/abox/extensions/`, root's) and the outside extensions
  that the admin added with consent ([below](#extensions-from-outside)). The engine refuses any other id. Only the admin
  installs one (`sudo abox ext add`, or the config's `extensions`). An agent can only suggest it.
- **One privilege model,** for abox's extensions and outside ones alike. A manifest declares what it needs, and abox
  writes, runs and filters it:
  - abox writes every unit from the manifest's `services`, so no unit text of an extension reaches systemd;
  - a data hook or a command check runs in [the hook sandbox](#the-hook-sandbox);
  - abox computes a risk level (`low`, `elevated`, `root-equivalent`) and the consent lists its reasons.
    `packages.apt_repository` and `capabilities.docker` are root-equivalent. `packages.units` is elevated.

### A harness is a trusted extension

This is the one named exception. Only an extension of the release (origin `abox`, `ext.Trusted`) is trusted, because
root owns the release tree and a digest pins it. Only such an extension may:

- provide `agent-harness@1` (its unit runs as the agents, with the provider keys and the subscription sign-in);
- claim an alias word (`abox claude …`), never one of abox's own commands, and never one that another harness claims;
- declare an admin tree;
- have its exports and its `auth` argvs run by the core.

The same manifest from outside is refused at `ext validate` and at add. Every reader of the harness set takes it from the
validated trusted catalog of the release folder, never from raw manifests.

The harness's commands:

- `abox harness login` runs the `auth` argvs as the agents, with a clean environment, in a session of its own
  (`setsid --wait`). `login` is refused while the key of the harness's `subscription` provider is sealed.
- The output of `status` is always masked (`sk-` keys, long base64, hex or JWT runs, and `Bearer` and `token=` values).
- The client knows the aliases of its own build. An alias alone, or followed by a repository or a project, opens a
  session. Followed by `login`, `logout` or `files`, it runs that `abox harness` command. `status` shows the harness's own
  sign-in. None grants anything that `abox harness …` does not.
- Before anything goes over ssh, the client refuses:
  - a word after `login`, `logout` or `status`;
  - a mistyped verb with a word right after it (`logn` and then a key). A verb is mistyped when one letter is wrong,
    missing or added, two neighbours are swapped, or the case differs. With a flag right after it, the line is sent;
  - a word with the shape of a known kind of key. An `OWNER/REPO` passes when neither part begins with such a shape.
- **Never type a key after an alias.** Everything else after it (a repository or project, then the harness's arguments)
  goes to the box's command line, where sudo's log shows it. A key of an unknown shape goes too.
- An unknown first word that is no alias is not sent: the client asks the box for its extensions' words and compares them
  itself.

A session runs as the person's account ([ports and sessions](security.md#ports-and-sessions)).

### Environment variables

- **A harness's env prefixes are its own:** `ANTHROPIC_`, `CLAUDE_` and `OPENCODE_`. A harness reads such names as
  configuration (`ANTHROPIC_BASE_URL`, `CLAUDE_CONFIG_DIR`), so a name under one is refused in another extension's
  `agents.env`, in a provider's `env` and as a repository value. No configuration can then redirect a harness's traffic
  or folder. The exception is a key variable: a provider's own `ID_API_KEY`, and a repository's `PREFIX_API_KEY` or another
  key name that the secrets catalog lists under the prefix (the repository's own code's key, sent through the secrets
  proxy).
- **A repository host's env prefixes are its credential's.** A `repo-host@1` provider may declare `env_prefixes` for the
  variables that carry its credential. They add to the fixed names (`GH_TOKEN`, `GITHUB_TOKEN`, `GH_ENTERPRISE_TOKEN`; a
  repository value may not start `GIT_`, `GH_`, `GITHUB_`, `SSH_` or `DBUS_`) and never replace them. No provider variable
  and no repository value may use one, with no key exception. agentd scrubs them from every run.
- **A variable that an extension sets for the agents** may not be `PATH`, `HOME`, `USER`, `SHELL`, `BASH_ENV`, `ENV`, a
  proxy variable or a CA variable. It may not start with `LD_`, `ABOX_`, `NODE_`, `BUN_`, `GIT_`, `XDG_`, another
  extension's harness prefix or another repository host's. The agents' environment reaches the harnesses' services, which
  hold the provider keys.

### What a manifest can declare

- **Hooks.** The only hooks are data hooks (`backup`, `restore`). They run in [the sandbox](#the-hook-sandbox) as root,
  Memory's too (TypeScript that reaches Docker, never the credential store or systemd). A hook whose data folders are in the
  agents' home runs [as the agents](#data-in-the-agents-home). An install or an update runs no hook. A removal runs only
  the backup hook, for a final backup. All else is declarative (services, files, packages, `compose.yaml`, `ops`): a root
  escape hatch would be the widest grant a manifest could make, and the Compose checks could not read it. Nothing of a
  repository or an agent runs as root. Prepare commands (mise's `mise install`) run as the agents through the workspace
  helper, with no credential.
- **Strict decoding.** A file goes only under `/etc/abox/ext/<id>/`, `/opt/abox/tools/<id>/` or the agents' home, never
  through `..` or a link. abox's own names are reserved: units, credentials, data, the agents' home paths it uses, and
  skills. An id whose names would cover abox's (`github`, `run`) is refused. No two extensions may declare the same unit,
  user unit, credential, file or skill, or a data directory inside or around another's. A string option refuses control
  characters.
- **A provided contract's URL** (`provides.NAME.url`), whose `/health` abox asks, is `http://127.0.0.1:PORT` only.
  `ext status` is a read that anyone may run, and it never runs a command as root. A doctor's `command` check runs only
  under a root doctor, in the hooks' sandbox.
- **The gate.** Adding or updating an outside extension whose level is root-equivalent requires typing its id (CLI or
  web). A script's `--yes` also needs `--allow-root-equivalent` (`allow_root_equivalent` on the web API). An update that
  changes the level says so.
- **Clearly dangerous is refused** for every extension, with the rule it broke: a set-uid, set-gid or sticky mode; a
  service command in abox's tree or state; a service variable that systemd or the loader reads; a socket on abox's ports;
  and the paths of another extension or of abox.

### The record decides removal

The instance manifest keeps, for each extension, the manifest that was applied, its folder's digest and its journal. The
journal holds every effect of its applies, and each entry is written before the effect. An update removes only what an
older version made and the new one does not. A removal and a purge undo only what the journal holds, even when the folder
is gone. The plan's digest covers the extensions' folders, so a folder that changes between plan and apply makes the apply
stale.

### Pinned content

- **Downloads.** Node's archive is checked against a sha256 in abox itself. A file that an extension downloads (mise's
  binary) names an https URL and a sha256 per architecture. It is fetched beside its target, checked, and only then moved
  into place, root's, so the agents can run it but not replace it. A mismatch installs nothing. **Memory's two models are
  the exception:** Hindsight downloads them from Hugging Face by name at its first start, so nothing pins their content.
- **Apt repositories.** The key is a pinned download (SHA-256 in the manifest), and another key is refused with nothing
  written. Key and source files are written only when a package is missing, recorded under the extension and removed after
  its packages. An existing file is adopted and never removed, and an existing key is checked against the pin. A
  distribution that the repository does not list is refused. The packages' scripts run as root, now and at every upgrade,
  and come from the repository's owner. This is why the level is root-equivalent.
- **Images and plugins.** An image is `REPO:TAG@sha256:…` in the manifest and on the consent. A harness plugin (Claude or
  OpenCode) is an npm tarball pinned by sha256. It is fetched as root into the extension's cache and checked, unpacked as
  the agents into `~/.<id>` (`0700`) with no link, absolute path or `..`, and imported as the agents before the harness's
  root-owned rendered configuration (`0444`) lists it. It runs at the agents' trust, with what the harness's service holds
  (elevated). No npm runs on the box. A `packages.npm` pin is by sha512 integrity, checked as root before anything is
  unpacked, then unpacked as root into `/opt/abox/<id>/`, read-only to every other account (elevated).

### Models and their keys

Only the system services that list an extension's model load its provider's key (`LoadCredentialEncrypted=`), and only
that key. Hooks get the model's name, API, provider id and the key's credential name (`ABOX_EXT_MODELS`), never a key.
`abox provider logout` refuses a key that an installed extension's model uses. A model is elevated because it uses a key.

### Rootless Docker

The agents' daemon (`as: agents`) runs in their user manager with their uid mapped into the containers. Nothing of their
units' hardening is relaxed. The root engine's socket is never theirs: the agents' account is not in the `docker` group,
and the doctor fails if it is. Published ports bind `127.0.0.1` by default. A container cannot reach the box's loopback
services.

### A page

A page ([extensions](extensions.md#a-page)) is sandboxed, and asks only what its manifest says. The web server serves its
static files with no session, because a page holds no secret, and never runs them. Each answer carries `X-Frame-Options:
SAMEORIGIN` (the UI's own answers keep `DENY`) and:

```
sandbox allow-scripts allow-forms; default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:;
connect-src 'none'; form-action 'none'; frame-ancestors 'self'; base-uri 'none'
```

`sandbox` gives the page an **opaque origin** wherever it is opened. It has no cookie, no login secret, no `fetch`, form
post or popup, and cannot reach the UI's window or storage. Its only way to the box is the UI's **broker**
(`web/src/lib/page-broker.ts`), which answers only that frame's window, and only:

| Request | Limit |
|---|---|
| `op` | A name in the page's `web.ops`, through the UI's own op client: session, proof, allow-list and fresh-login rule apply |
| `poll` | Only the operation that the page's address names |
| `handoff` | The broker names the return path |
| `openLink` | See below |
| `copy` | One line of 1 to 1,000 plain characters, copied only on the admin's click. The frame has no clipboard access |
| theme | |

- **Other sites open only on the admin's click:** an `https` URL with no user or password, one at a time, its host named in a
  dialog (Cancel has the focus), opened with `noopener,noreferrer`. After a Cancel, the next link is refused for 2 seconds.
- **What a page may ask.** `ext validate` refuses a page that lists a write of abox's own, a stream, a callback or another
  extension's operation. So a page that is not a harness's cannot install code, replace the configuration or seal a core
  credential. A page that may ask for a write of its own makes its extension `elevated`.
- **A harness's page** may also write its admin tree (`harness.files_write`, `harness.files_remove`, which can hold plugins
  and configuration), seal the key of its own subscription provider (`provider.login`; `anthropic` for Claude) and read its
  own sign-in (`harness.signin`). The engine marks these rights from the trusted manifest, and the web server checks each
  request against them.
- **The page's bound is `web.ops`.** `connect-src 'none'` stops a request but not a navigation, so a page can send what its
  operations answer to anyone, by navigating its own frame to an address that carries the data. The consent lists the
  operations.
- **The server holds the bound too** (`X-Abox-Page`). A request for another extension's operation, or for one the page does
  not declare, gets a 403, and a callback a 404. A page that got round the broker still asks only for its own operations.

### Admin operations

[Admin operations](extensions.md#admin-operations) run as the extension, and their effects are typed. The consent lists
each with what it seals, sets and reaches.

- **Never root.** The command runs in a transient unit as the extension's account, in its services' sandbox, with the network
  only for `network: true` (never the box's loopback) and **only the credentials that the operation lists**. Its timeout is
  `RuntimeMaxSec=` (1 to 900 s), and an answer of a stopped command is not applied. The request is its stdin and the answer
  its stdout (1 MiB at most), so a secret argument never reaches argv, the audit or a log. It runs only for an installed
  extension whose folder is the one its consent was given for.
- **Typed requests, checked by root.** The answer holds `result`, `seal`, `set` and `handoff`, and no other key. The helper
  checks each against the manifest and refuses the whole answer on one miss:
  - `seal` names only credentials in the operation's `seals`;
  - `set` names only options in its `sets`, with a value the option accepts;
  - a hand-off's action is an https URL at one of its `origins`, with no `state` of its own;
  - an answer that holds a secret argument's value (4 bytes or more) outside `seal` is refused. This is a literal,
    best-effort check.
- Only then does the helper seal through the credential store's own path, write the options into the admin's configuration
  and apply once under the apply lock. A sealed value never reaches the answer, the audit, a log or the web server. Every
  write, seal or set is audited as `ID.NAME`.
- **Refused for every extension:** running as root; reading or sealing another extension's or abox's credentials; setting
  abox's configuration or another extension's options; an `ext.*` write; a stream; a callback asked by anything but the
  hand-off route; an `http:` or wildcard hand-off origin; a shell as the first word of `run`; more than 16 operations; and
  an id that is the first word of one of abox's operations.
- The web server's allow-list is the helper's catalog plus `/etc/abox/ext-ops.json` (no command, no credential). A
  `sensitive` operation needs a login from the last 10 minutes.

**The hand-off is generic, and the state is abox's.**

1. A begin operation answers `action`, `fields` (hidden form fields) and `keep` (JSON, 4 KiB at most, not a secret).
2. The helper creates a 32-byte state and adds it to the action. The web server keeps the form, state, `keep` and the digest
   of the session that began the flow in memory for 15 minutes. The browser gets only a random flow id.
3. The server serves the form to that session alone, under a CSP whose `form-action` is the action's origin. `return_path`
   may be only `/settings/x/<id>`; anything else is a 400 that never reaches the helper, so there is no open redirect.
4. The other site returns to `http://<the page's own Host>/api/handoff/callback` (set by the server, loopback only). This is a
   cross-site navigation with **no session cookie** (`SameSite=Strict`), so the one-time state is the match.
5. The callback checks the shapes of `code` and `state`. It answers 5 a minute for the pending flow's state and, separately,
   5 a minute for every other callback together. It takes the flow once, in constant time, before it asks anything. Then it
   asks the callback operation, as the session that began the flow, with `{code, kept}` and never the state.

`POST /api/ops` refuses a callback, so a page cannot ask for it.

## Extensions from outside

**Treat an outside extension as root code that the admin chose to run.** With a package repository or Docker access
(root-equivalent) it can reach everything: abox's sealed credentials and state (instance manifest, configuration, ledger,
audit trail, web login links), its code and units, and the agents' environment. Without them [the hook sandbox](#the-hook-sandbox)
and [the services' units](#the-services-units) hold it, but its data hooks still run as root there, and what it gives the
agents runs at their trust. The admin's machine reads and clones the source. abox does not judge the code. It makes what the
code can do visible, narrow and bound to what was approved ([extensions](extensions.md#extensions-from-outside)).

### Consent and the tree

- **Consent before root.** Nothing of an outside tree runs before the admin has seen its consent screen: the risk level and
  reasons, what it does as root, what it gives the agents, every data hook in full, the other files with their sizes and the
  apply's plan. Source strings are drawn with control characters replaced. The default is no, and `--yes` needs the tree's
  digest.
- **Text only, so the consent is the whole tree.** A data hook could copy a binary payload of its tree into its data folder
  and run it out of the reviewer's sight. So every file but the icon is text (UTF-8, no NUL), refused otherwise when
  validated, staged and loaded. The icon is a 256 × 256 PNG of 64 KiB at most, holding only its image (no metadata, nothing
  after its end), and no `files[]` entry may install it. A binary that an extension needs is a `files[]` download with an
  https URL and a SHA-256 per architecture, which the consent names. Text that a person cannot review (over 256 KiB, or a
  line over 1,000 characters) is flagged, not refused. A hook's language sets no bound; the sandbox does. `node_modules/` is
  left out of every tree read.
- **Bound by digest.** The tree (paths and contents) is digested when staged. The add installs only a staged tree that
  still has that digest, under the configuration's lock. Every load of the outside catalog checks the tree against the digest
  in `source.json`, and leaves a changed tree out. The plan's digest covers the tree, and the doctor compares the installed
  tree with both. A git source is pinned to its commit. A moved tag or a force-push is seen only through `ext update`,
  which shows the diff of the manifest and of each changed text file, names every other file with its size, and asks again.
  The outside catalog and staging folder are root's, `0700`.
- **Skills and the secret scan.** An outside extension's skills are refused, by file and line, when anything looks like a
  credential (Go `cli/internal/secret` and the runner's `secretscan.ts`, one rules file and shared vectors, 378 rules: abox's
  8 shapes and Titus's). Each rule has a keyword, an entropy floor and placeholder words, and is kept only when both engines
  agree on its examples (`scripts/secret-rules.sh`). A gate test scans first-party skills. Skills that an admin adds with
  `abox skills add` are not scanned, because the admin reads them.

### Getting a tree

- **git with no credential.** The clone (client or box) has no credential helper, no prompt and no global or system
  configuration; https only, with no redirects, submodules, LFS or hooks; the variables that would point git elsewhere are
  unset; a URL with a user name or password is refused. git's HTTP layer answers a 401 with the `$HOME/.netrc` login
  whatever git's settings say, so each step's `HOME` and `XDG_CONFIG_HOME` are an empty private folder beside the clone, and
  `NETRC` and `CURL_HOME` are unset. For a private repository, the admin clones it and adds the folder.
- **The web adds from a URL only.** `ext.stage` takes a public `https` git URL and a ref, parsed as `ext add --from` parses
  them. It refuses a path, an `ssh://` or scp-like address, a user or password, a query or a fragment, so no request names a
  file on the box. The operation is sensitive. Its plan clones and stages as root. Its install takes only the id and the
  plan's digest, and installs that staged tree or nothing. The audit line names the URL's host, never the URL.
- **Trees as data.** A folder, zip or tar is read with its entries checked first: no link or device, no `..`, absolute path,
  backslash or control character in a name, no two the same name. At most 1,000 entries, 16 MiB in all, 4 MiB a file. The
  read is bounded, so a zip whose header lies about a size cannot inflate. A listing over the limit is refused, never cut.

### The hook sandbox

A data hook or command check (`cli/internal/ext/sandbox.go`; what a hook sees, as a table:
[extensions](extensions.md#what-a-hook-can-do-the-sandbox)) runs as root in a transient unit with the full systemd
hardening set. A data hook of folders in the agents' home runs [as the agents](#data-in-the-agents-home).

- **Capabilities:** only `CAP_CHOWN`, `CAP_DAC_OVERRIDE`, `CAP_DAC_READ_SEARCH`, `CAP_FOWNER`, `CAP_FSETID` and
  `CAP_NET_BIND_SERVICE`.
  - No `CAP_SYS_ADMIN` or `CAP_SYS_PTRACE` (the bounding set is what closes `/proc/1/root`; a test pins it).
  - No `CAP_SETUID` or `CAP_SETGID`: a hook with an account's uid could read its processes, environment and root.
  - No `CAP_KILL`: it could signal agentd or the OpenCode server.
- **Processes:** on systemd 257 and later, `PrivatePIDs=yes` hides the box's other processes. abox reads the version with
  `systemctl --version`; if that fails twice or does not answer as systemd, abox stops with an error and writes or starts no
  unit or hook.
- **File system, allow-listed:** `/run`, `/etc/abox`, `/var/lib`, `/var/backups` and `/var/log/abox` are empty. Bound back:
  only the hook's own tree and folders, the package database (`/var/lib/dpkg`, read-only) and four systemd sockets (journal,
  notify, resolver, user database). A harness's check also reads the harness's config folder. So no systemd manager, D-Bus
  or abox helper socket is reachable (Docker's socket only with `capabilities.docker`), and abox's state and final backups,
  `credential.secret`, the web's state and other extensions' data are not there.
- **Hidden:** the credential stores, `/etc/shadow`, `/etc/ssh`, the sudoers files, `/home` and `/root` whole
  (`ProtectHome=yes`), and the homes of the service, agents and admin accounts by name, wherever they are. A host whose
  accounts come from SSSD is out of scope. Two exceptions, each with an otherwise empty `/home` and `/root`
  (`ProtectHome=tmpfs`):
  - a backup or restore hook gets the extension's own data folders in the agents' home (`data.dirs` below `~/`, such as
    `~/.claude/projects`);
  - a check may name up to 4 files of the agents' home in `reads` (plain paths: letters, digits, `.`, `_`, `-`, `/`), which
    root copies in, read-only.
- **No network** (Unix sockets only): no box loopback and nothing link-local (a cloud's metadata endpoint). No provider's
  socket.
- **Bounds:** a data hook has 30 minutes, a check its `timeout` (10 s by default, 30 at most). Both run with `UMask=0077`
  and an environment of names and ids, never a secret.

`tests/privileged.test.sh` probes the sandbox on a real systemd. **Limits:** without `PrivatePIDs=` (systemd 252 and 255)
the box's process table stays in view. Without the four capabilities, a hook cannot read or signal another account's
process, but as root it still reaches a root process whose capabilities are a subset of its own. No abox root process is
one (Memory's backup runs inside `abox backup`, with root's whole set).

### <a id="data-in-the-agents-home"></a>Data in the agents' home

The agents own these folders and those above them, so they can put a link in their place. A root hook would read and write
where the link leads. Therefore:

- the hook runs as the agents' account, never root (a harness's in its own group, as its service does); a manifest with data
  hooks and data folders both in the agents' home and outside it is refused;
- abox runs no hook when a data folder, or a folder above it in the home, is a link; before a restore it makes the missing
  folders as the agents';
- the hook writes a backup into a folder of its own, below one that only root enters. abox then makes it all root's before
  reading it. A link or special file fails the backup;
- a restore gets a copy and never changes the source. abox refuses a source folder reached through a link that root did not
  make.

**What stays open.** The hook has the agents' account, so it can signal their processes. A hook that is not a harness's also
shares their group, so through `/proc` it reads what the agents' processes outside the harnesses can read. The agents can
swap a folder for a link between abox's check and the hook's start. The hook then reads and writes there with the agents'
own permissions, but a closed folder above it does not stop it.

### The services' units

abox writes every unit from the manifest's `services` ([extensions](extensions.md#its-services)). A command's first word is
a plain absolute path (never in abox's tree or state), `{{node}}` or a file of the tree. Every other word is quoted for
systemd, so no `+`, `!` or `-` prefix, specifier or variable expansion reaches it. A manifest cannot declare a condition, a
path unit, a dependency on another extension's unit, a start limit, `Type=forking` or `file:` output, because PID 1 would
act on them as root, outside the sandbox. The account is never the manifest's choice:

| `as` | Account |
|---|---|
| `own` | `DynamicUser=yes`: writes only `/run/<id>` and its state folder, reads and signals no other account's processes. A `data.dirs` entry at or below `/var/lib/private` is refused: a hook that bound it would reach every other extension's state |
| `root` | Root in the same sandbox (elevated) |
| `agents` | A user unit at the agents' trust |

### The network

A system service has `PrivateNetwork=yes` unless it declares `network`. With it, a service reaches the internet and resolves
names, but nothing on the box's loopback, link-local or multicast addresses, in `10.0.0.0/8`, `172.16.0.0/12`,
`192.168.0.0/16`, `100.64.0.0/10`, `fc00::/7` (the local network, Docker's containers, the box's own private address) or at
`255.255.255.255`. The filter works both ways. An operation with `network` has the same limits. Data hooks and checks have
no network.

- **A manifest cannot open the private ranges:** there is no key and no box setting.
- **The name servers stay open.** abox reads `/etc/resolv.conf` and opens systemd-resolved's stubs (`127.0.0.53`,
  `127.0.0.54`) and each private-range name server it names, by address. systemd's filter knows addresses, not ports.
  [The firewall](security.md#the-firewall) closes every port of the stubs but 53. A name server at a private address stays
  open on every port. When the box is its own name server at a private address, a networked service reaches every program
  there that listens on all addresses, such as SSH: give each a key or password, or make it listen on `127.0.0.1`. After the
  name servers change, `sudo abox config sync` writes the units again.
- **Closed name servers:** one on another loopback address (the consent says so), and a link-local one (`169.254.0.0/16`,
  `fe80::/10`, where a cloud's metadata service can sit). A box with no other gives the service no DNS.
- **Compose containers** belong to Docker, not to a unit of abox. [The firewall](security.md#the-firewall) holds them by
  their project's one network. The Compose scan refuses any other ([the project's network](extensions.md#the-projects-network)),
  and the doctor fails when an installed extension's network is not on its bridge.
- **Not covered:** a container that an extension's program starts outside its project (Docker access is root's) can use any
  network. Public addresses, the box's own and its neighbours', are not closed; on a network with IPv6, other machines
  usually have public IPv6 addresses.

### The Compose scan

`compose.yaml` (the only name; it implies Docker access) is read as text, line by line, at every check, and refused for
anything that reaches the host, another extension, the local network or content the scan cannot read with certainty. The
list is [the Compose scan](extensions.md#the-compose-scan). The project is `abox-ID`. A manifest command that names another
project or publishes a port is refused, so containers do not outlive the removal and ports stay where the scan binds them.

**The scan filters what is clearly dangerous; it is not a boundary.** A script that a command runs can still name another
project or publish a port, and a hook or service with the engine's socket can start any container. Docker engine access
stays root-equivalent.

### Namespaced

- An outside id is not abox's. Root files go only under `/etc/abox/ext/<id>/` and `/opt/abox/tools/<id>/`, data only under
  `/var/lib/<id>` and `/var/backups/<id>`.
- An existing folder that no record of the id owns is refused, so a purge cannot delete `/var/lib/dpkg`. The exception is a
  package's own folder, `/var/lib/X` when `packages.apt` installs `X` or `X.*`. A folder that was there before the extension
  is refused, so no extension gets the data of a service the box already runs; it is deleted only when the extension
  installed the package.
- Credentials are `<id>_<name>`, and one that another extension left sealed is refused. Units are `abox-<id>…`. abox never
  installs a unit file of a tree's `systemd/` or `user/` folder.
- **Accounts and folders are its own** ([extensions](extensions.md#its-services)). systemd runs an own-account service as the
  static account of its name when one exists, so an account the extension did not make would be the one its services run as.
  The record keeps the accounts and groups its packages made. Staging refuses every other name in the namespace (root's and a
  person's always). Each apply refuses an account the record does not name, and the doctor fails it. A namespace folder
  (`/run/<id>`, `/var/lib/<id>`, `/var/cache/<id>`, `/var/log/<id>`, `/var/backups/<id>`) that the record does not own stops
  the converge and fails the doctor.
- `/var/lib/<id>`, `/var/backups/<id>` and the data folders below are root `0700` at every apply (root:`<id>` `0750` when the
  record names the group). A program that is not root owns its folder through `data.owners`, not a hook's `chown`: only that
  folder is set to `UID:UID` `0700` (uid 1 to 65533, strictly below those two), never recursively or through a link.

### Still the admin's trust

The consent names each:

- the packages' install scripts, which run as root (`elevated` for a package of the box's own sources, root-equivalent with
  the extension's own repository);
- Docker engine access (root-equivalent; the Compose scan filters only the files it names);
- what a service with the network sends out of what it can read;
- an extension's Compose containers, which reach the internet whatever the manifest declares;
- the prepare commands and the agents' services, at the agents' trust;
- `agents.mcp_servers`: code that the harness runs as the agents, with what they hold. abox unsets the providers' keys for it,
  but it can still read them from the harness's process (`/proc/PID/environ`);
- an extension's harness plugins, run as the agents with what the harness holds, the providers' keys included;
- text that the admin approved without reading it;
- a kernel exploit.

## The sandboxed host call

The core asks a harness's extension three things outside any service: its model catalog (`catalog`), its configuration
(`render`) and a check of a candidate configuration (`smoke`). It does so through one runner,
`cli/internal/ext/hostcall` ([harness drivers](harness-drivers.md#the-host-call)). When the caller is root (the apply,
`sudo abox config sync`, `sudo abox provider login`), the runner never runs the entry as root: it starts a transient unit
with the request on stdin and the answer on stdout. Another caller (the client, a test) runs it as itself.

- **The unit denies** more than a data hook's [sandbox](#the-hook-sandbox) does. It is a dynamic, unprivileged account that
  owns nothing, on a read-only file system. `/home`, `/root` and the service, agents' and admin homes are unreachable.
  `/run`, abox's configuration, `/var/lib` and `/var/backups` are empty and read-only, with only the release and installed
  trees bound back. The credstores, `/etc/shadow`, `/etc/gshadow` and the `ssh` and `sudo` configuration are hidden
  (`/etc/passwd` stays readable). Other accounts' processes are invisible. No new privileges, namespaces or setuid, only
  native `@system-service` calls. `PrivateNetwork=yes`: no box loopback, metadata address or internet (but for the online
  model list, below). `MemoryMax=2G`, `TasksMax=512`, `RuntimeMaxSec=` 30 s unless the caller gives another. The answer is
  capped at 16 MiB.
- **What reaches it:** the request and an environment of `PATH` and `TMPDIR` only (the networked call also gets
  `ABOX_CALL_LOOPBACK`, the loopback address it may use). The request holds the configuration's text, the names of the
  provider variables with their credentials' names (never a key's value) and each plugin configuration's resolved options,
  which can be sensitive: they travel on stdin only, and the plan never shows a home file's text.
- **The answer is data.** The core checks every path in it before writing anything
  ([what the core checks](harness-drivers.md#what-the-core-checks-and-writes)) and runs nothing from it. A file in the
  render's `files` is written `0444`, which every account reads, so a private value goes in `home` (the agents' `0600`),
  never in `files`.
- **The code is abox's.** Only a trusted harness's entry is asked, from the release tree, never an outside folder. The sandbox
  is a second wall: a render that wrote a file, started a process outside it or called out would fail.

**Known gaps:**

- **The sandbox's own test does not run in the gates.** `TestTheSandboxHoldsAsRoot` needs root and systemd, so it skips on a
  laptop and in the Linux gate; run it by hand on a box. If the sandboxed `catalog` fails it returns no catalog, and that is
  no error: `sudo abox provider login` and `sudo abox config sync` then find no models.
- **The online model catalog's call has the network** (`catalog` with `online`, a lookup for a model the bundled catalog does
  not know). It reaches the internet under the address rules of an extension's networked service ([the network](#the-network)):
  no loopback, link-local, multicast or private address but the box's name servers (one at the box's own address stays closed
  to this call). It also reaches `127.0.0.2`, where its private OpenCode listens. On Linux, a socket bound to `0.0.0.0` or
  `::` answers on every loopback address, so the call can reach every such listener on any port (an extension's compose port,
  sshd, a database bound to all addresses). A service bound only to `127.0.0.1` or to the box's interface addresses stays
  closed, as does the local network. `opencode serve` takes only a host and port, and a network namespace of its own would
  take its internet away. So this is the bound.

## The author's local runs

`abox ext run` and `abox ext preview` run an extension's code on the author's machine, with no box and no root. **They are not
the box's sandbox.**

- **Node's permission model:** the entry reads the extension's folder, writes only `TMPDIR`, and starts no process or worker.
- **Network:** on Node 25 or newer, only an op or service that declares `network` reaches it, as on the box. On an older Node
  any local run may, because its permission model does not cover the network.
- **The preview's listener:** `127.0.0.1` on a random port; a request naming another host is refused; the printed link carries
  a random token, without which `/call` answers 403 and runs nothing; `/call` takes a POST only, with a bounded body; a page
  may ask only the extension's own ops; a box's read answers only from `--answers`; a hand-off is refused.
- The permission model guards against mistakes, not against code you do not trust. Run only an extension you have read.

## An extension's word and setup

An extension may declare a word (`commands`) and a setup (`setup`). Neither adds power: each step is something
`abox ext op` does already.

- **The word.** `abox WORD` asks the box for its words, as the person. The box's answer names an op and arguments, which the
  client runs on the box.
- **What the answer may make the client ask and send.** A step may ask for a secret. The client reads it on this machine
  (file or masked prompt) and sends it on stdin to the box's op, never on a command line. An op takes one secret.
- **The setup's hand-off** opens the box's web UI on the op's form, with arguments filled in and never a secret. The op runs
  only when the person sends the form in the browser.
- A setup may end by asking whether to add you to the people list, so you can use `/abox`. The extension proposes the login,
  the question shows it, and abox adds it only when you accept. Check the login before you accept.

## Contracts and sockets

A service in abox's sandbox cannot open another extension's socket. Without the network it reaches no other extension. With
it, the box's loopback and private ranges are denied, so it does not reach the box's LAN address or Docker's containers. The
exceptions: a name server the box asks is open on every port ([the network](#the-network)), and so is a port that another
extension serves on every address (Memory's API and UI matter here, because they have no key:
[below](#memory-and-its-contract)). A public address of the box is not closed either. In the sandbox, `/run` holds only the
extension's own folder, the service's credentials and the journal, `sd_notify`, resolver and user-database sockets, so
`/run/abox-svc` is not in it. Outside this limit: an extension with Docker's socket has root's power, and an `as: agents`
service runs with the agents' rights ([extensions](extensions.md#contracts)). Only abox's own units and root open a
provider's socket, but for the read-only `run-state@1` (below).

- **A group is the permission.** systemd holds each provider's socket, `/run/abox-svc/<slug>/<provider>.sock` (root and group
  `abox-<slug>`, `0660`, in a `0750` folder with the same owner). Only root and the group's processes open it. The groups are
  `abox-trigger-1`, `abox-repo-host-1`, `abox-agent-harness-1` and `abox-run-state-1`, joined by a unit's own
  `SupplementaryGroups=`. agentd is in the first three. [The git gateway](architecture.md#the-git-gateway), also the service
  account, is in `abox-repo-host-1` only. The harness's server (so the agents and their children), the web server, the
  workspace and admin helpers and extensions' services are in none, except a `run-state@1` consumer. A socket carries no
  secret. There is no broker: no routing between providers, no state shared between sockets. An account someone adds to a
  group reads the sockets too: install, update and `abox doctor` warn about a member that is not abox's, and the uninstall
  keeps a group that has one.
- **The agents can open neither GitHub socket.** Their account is in no provider's group: no git credential from
  `repo-host@1`, no read or write through `trigger@1`. `tests/core-groups.test.sh` fails when a unit template that runs as the
  agents names a group. Nothing filters inside a group: agentd and the gateway reach every operation, including `credential`.
  Root's chassis (`abox doctor`, `abox repos`, the wizard, the installer's `--repos`) dials the repository host's socket and
  asks only for reads. The Go client also has calls that ask for a credential and open a draft pull request; only the git
  gateway makes them, as the service account. So root holds no push credential and posts nothing.
- **A consumer reads the box's runs and nothing else of the core.** `run-state@1` is agentd's
  (`/run/abox-svc/run-state-1/core.sock`, root's and `abox-run-state-1`'s, `0660`, held by agentd's own socket unit). Only the
  service that names it in `consumes` gets the group (for its own account; root needs none) and the folder bound read-only.
  The extension's other services, hooks and ops get neither, and the agents' account joins no group, so an `as: agents`
  service cannot consume. Every operation reads ids, phases and times, never a run's cost, prompts, thread text, agents' words
  or a block's reason (only its class). In `GET /tasks`, a task is its source, thread, repository and project, state and since
  when, phase and run id, what it waits on and, for a planned task, the plan's stage and numbers. A `task` moment holds only
  source, thread, repository, run id, state and the state it left. No message, kept branch, reason or cost. Consuming is `low`
  on the consent. agentd is not in this group: systemd hands it the socket, which starts and stops with agentd, so a consumer
  never starts it.
- **Only an extension of the release provides `agent-harness@1`.** Its unit runs as the agents, with the network and the
  provider keys, so an outside extension that provides it is refused ([a harness](#a-harness-is-a-trusted-extension)).
- **Who can start runs and who holds code-host credentials.** Providing `trigger@1` is `elevated` ("can start agent runs"),
  because its signals are what agentd runs. Providing `repo-host@1` is `elevated` ("holds code-host credentials"): agentd and
  the gateway get a git credential that can push from it, root a diagnosis with no credential.
- **Contract risk is on the consent:** a `risk.provide` above `low` counts in the provider's level. A second provider of a
  `single` contract (`repo-host@1`, `memory@1`) is refused.
- **A socket stays only while its provider does.** A removal stops, disables and removes the socket unit, and
  `RemoveOnStop=yes` deletes the file.

### Who may act is the core's

- A source names who said a signal (`person.id`, GitHub's login; an edited comment's last editor) and nothing about trust. The
  core takes that word, which is why providing the contract is `elevated`. The core's `admit` applies the people list
  (`SOURCE:ID`) to every source alike, to a command, a plain message and the new-issue hint; a project's thread uses the
  project's list. Anyone else is refused, once per person per thread and 5 a pass (newest first, none on a closed thread), and
  never acted on. The core makes a model's words safe (`publicText`).
- **Only the admin changes the list:** `sudo abox people add` and `remove`, or the web's People page through the admin helper
  ([the web account](security-web.md#the-web-account-and-the-admin-helper)).
- **A listed person is an account, not a login.** On GitHub anybody can take a login its owner gave up. So `abox people add`
  stores the account's number with the login (`github:alice#583231`), and a comment counts only when both match. Another
  account with the login is refused, and agentd's log says so. A listed person who takes another login is refused until the
  admin adds it. An entry with no number (written by hand) is checked by login only, and `abox doctor` warns with the fix.
- **A mention's author is whoever last edited it.** The `github` extension asks GitHub for the last editor of each comment,
  issue body or review it hands to agentd and names that login as the author (`ghost` when GitHub names no person). So someone
  who adds `/abox` to another's comment is checked as its author. A review's body is taken once, soon after submission. No
  people list may hold `github:ghost` (config check and `abox people add` refuse it, agentd leaves it out, the web offers no
  **Add** for its refusal), so an unnamed editor or a deleted account's comment is always refused.
- **A refusal makes no task state.** agentd keeps who it told, and where, in one list of the last 500, never in a thread's
  record, so commands from unlisted people cannot grow its state. It keeps the last 20 refusals in `status.json` (the service
  account's file): time, source's id, person's name, thread and repository, never the message's text. The web page shows
  them, as does `sudo abox people list` (without root it says they need root). A listed person's signal for a repository the
  box does not have is answered once per thread per hour.
- **Closing a thread ends its task,** whoever may close it on the host: on GitHub an issue's author can close it without write
  access, so an unlisted person can end a task that way, though never start or steer one.
- The `github` extension is the one first-party provider of both contracts. agentd and the chassis hold no code-host
  credential of their own.

### Memory and its contract

`memory@1` has a URL, not a socket: `http://127.0.0.1:8888` (`extensions.hindsight.ports.api`), published by Memory's Compose
project beside the UI, because a long-running service in abox's sandbox cannot listen on the box's loopback. **Memory's API
holds every agent's memory, and has no key and no group.**

- **Any local process reaches every route.** The harness's server and Memory's plugin for it, any command an agent runs, the
  service account, the admin and every other local account can read, change or delete any bank. Nothing filters what a caller
  sends. Memory's UI (`127.0.0.1:9999`) has no access key either, and its server side calls every route.
- **Hindsight has no per-bank key, and abox adds none.** This is accepted: treat Memory's contents as readable and writable by
  every local process. The web server and agentd read nothing of Memory.

## The abox MCP server

abox ships one MCP server, `abox` (`runner/src/mcp/abox-mcp.ts`); an extension's server may not be named `abox`. The harness
starts it as the agents, from their home. It has two tools: `handoff` (a lead ends its session and passes notes to the next:
[long tasks](agentd.md#long-tasks-rotation-pause-and-the-budget-wait)) and `ask_people` (a lead asks up to 5 questions:
[conversations](agentd.md#conversations-engaged-threads-questions-and-the-explorer)). **The server reaches nothing:** no
socket, file, network, environment or credential. It checks the call's fields and sizes and answers. The handoff does not
travel through it: the harness keeps an accepted call's input on the session, and agentd reads it from the harness's
`session` answer, as untrusted text, as it reads a cost.

In the same turn, before the call runs, the harness refuses: a subagent's call; a `handoff` below the handoff point that the
core did not ask for; and `ask_people` unless the caller is the lead, the session has not asked yet and the task has question
rounds left, and the core has not asked for a handoff (pause, budget, confirmation or the task's last session).
`handoff` takes a goal and nine lists of at most 30 items, 2,000 characters each and 32 KiB in all. `ask_people` takes 1 to 5
questions: a topic of at most 60 characters, a question of 500, a recommendation of 300 and at most 4 options of 200. The
subagents' definitions deny both tools.

**The threats it closes:**

| Threat | Why not |
|---|---|
| A new way into agentd or root | None opens: agentd pulls through `agent-harness@1`, and no socket opens to the agents |
| One run handing off another's task | A handoff is a call's input in a session's transcript, and agentd reads only the lead session of the run it drives. An agent could already prompt any session through the harness's API, which is theirs ([the agents' account](security.md#the-agents-account)) |
| A tool that controls more | The tools have no verbs. Pause, resume, stop and budget go only through the control API (root) and the people list. `ask_people` asks and never answers; only a listed person's reply closes a round |
| Questions that leak or flood | agentd checks their sizes, masks them and posts them in the thread's public scope, so a minted token shows as `[REDACTED]`. A task asks at most `limits.max_question_rounds` rounds (5 by default), triage's and the lead's together |
| A handoff that burns money | agentd acts on one only at the lead's idle, past the point or when it asked, within the session limit and budget |
| A handoff that leaks a secret | Masked before stored or shown; never pushed, never in `run-state@1` |
| A handoff that gains a right | The same task's agent writes to its next session, framed as notes, with the same tools and repository |

**What stays open.** The agents can rewrite the file where their harness keeps each lead session's handoff point and ask
(Claude: the session's file under `~/.local/share/abox/claude-code`; OpenCode: `abox-handoff.json` beside its database), as
with `abox-run-models.json`: one account with the extension's service. That widens nothing: agentd reads a handoff as the
agent's words, masks it, checks its fields and bounds again, and never takes it as an instruction. An agent can also pass a
misleading handoff: the same agent, task and rights.

**What bounds a task that rotates.** `repos[].timeout_min` and the stall watchdog bound each session's turn.
`limits.max_run_min` counts from the run's start, across sessions. The task's budget, the day's cap and `limits.max_sessions`
bound the task. While a lead hands off after a budget hit, it may spend at most a quarter of the task's budget (at least
$0.50) past the hit, then agentd stops the session.
