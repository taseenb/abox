# The client

The same `abox` binary runs on your laptop and on a box. On a laptop it is the **client**: it keeps a list of boxes,
runs their commands over SSH, opens sessions and the web UI's tunnel, and installs and updates a box. It holds no agent
code, no GitHub token and no model key, and it writes no password to disk. It runs on macOS and Linux (arm64, amd64)
and needs `ssh`, and `curl` for the one-line install. How to use it is on the site:
[the client](https://abox.my/docs/installation/client/). This page says how it works inside.

| Part | What it covers |
|---|---|
| [Install and update](#update) | how the client gets itself and checks it |
| [Boxes](#choosing-the-box) | the registry, choosing a box |
| [Running commands](#running-commands-on-a-box) | forwarding, sudo, what asks where |
| [The sudo password](#remembering-the-sudo-password) | the agent that keeps it |
| [The web UI](#the-web-ui) | the tunnel and the local ports |
| [Install a box](#install-a-box-upgrade-a-box) | the tree it sends |
| [Environment](#environment) | the variables |

The code is in `cli/internal/remote/`, the verbs in `cli/internal/cmds/`.

## Update

`install-client.sh` downloads `abox_<version>_<os>_<arch>` and `SHA256SUMS` from the same release, compares the SHA-256,
runs the binary once and installs it with no root. A binary already there is kept as `abox.prev`. `abox update` does the
same for itself, then upgrades the default box (or `-b BOX`) to the same release. With a `--version` older than the
client's, the box goes down first: if it refuses, nothing changes here. Nothing checks for updates by itself.

The checksum comes from the same place as the file. It proves that the download is intact, not who published it. To
avoid trusting the download, build the client yourself: `git clone https://github.com/taseenb/abox && cd abox && bash scripts/build.sh
--host`.

`abox docs` serves the release's documentation site, which the script puts in `PREFIX/share/abox/docs`, read-only on
`127.0.0.1` until Ctrl-C. A box refuses it.

## Choosing the box

`~/.config/abox/boxes.json` (`0600` in a `0700` directory) holds each box's name, destination, local web port, optional
`place`, the default box and the `sudo_remember` limit. It holds no password and no key. `abox add` contacts nothing.
Keys, agents, jump hosts and host keys are ssh's business. The client never turns host-key checking off.

A command takes its box from, in this order: `-b NAME`, `ABOX_BOX` in the environment, `ABOX_BOX` in a `.env` file in
the current directory, the default box (the client says so). The client reads only that key, from a plain file of at
most 64 KiB, with no search in parent directories, and says so on standard error. A name must be registered, never a
destination, so a project's `.env` cannot send a command to a host that you did not register. `abox add`, `list`,
`remove`, `default` and `version` stay local. On a box, a command with no box runs there.

`~/.abox/state/BOX` keeps the configuration and skills as last synced and your sessions' preferences. `abox remove`
keeps it. `abox remove NAME --purge` or `abox purge NAME` deletes it.

## Running commands on a box

The client forwards the arguments untouched and shows the box's output and exit code, with hints rewritten as this
machine's commands. Exit codes: 0 done, 1 failed, 2 used wrongly, 130 cancelled, 255 box unreachable.

A verb that asks or edits something runs through `ssh -t`, so the question and the key you type stay on the box's
terminal. With `--json` the verb runs without a terminal and prints the box's one JSON object. `auth set` and `provider
login` are refused there: pass the value with `--secret-file`. The verbs whose input is on this machine ask here
instead (`secret set`, `secret import`, `skills add|remove|sync`, `repos add`, `github app`, `ask`): they read the box's
choices over ssh and send what you answer, a secret on standard input. After `model`, `model set` and `harness default`
the client brings `~/.abox/config.json` up to date, unless your copy changed too.

`abox ask` sends the question on the standard input of `abox.ask_stream`, never on a command line, with this machine's
facts ([what it sends](security-web.md#what-abox-ask-sends)). It masks a value that looks like a key first. A change that
the answer proposes is planned and applied on the box by `admin op --ask`
([proposals](architecture.md#the-web-ui)).

`config edit` runs `sudo abox config edit` on the box. The editor opens as the box's admin, never as root.

`ext add --from` and `ext update --from` read the tree on **this machine** (a folder, zip or public `https://` git URL,
cloned with no credential of yours), check it and send it as a tar. The box stages it, asks for consent on this terminal
and installs exactly the staged tree ([extensions](extensions.md#extensions-from-outside)).

### Sudo

When sudo needs a password, the client asks on your terminal, checks it with `sudo -v`, and sends it as the first line
of standard input of that one process. It is never on a command line, in a file or in the registry. A tar that comes
with a command follows the line on the same stream. Three wrong passwords end the command. With no terminal, or with
`ABOX_NON_INTERACTIVE=1`, nothing is asked and a remembered password serves.

A verb that asks on the box's terminal and needs root gets the password through a named pipe: a second session over the
same connection makes a FIFO in a new `0700` directory (`$XDG_RUNTIME_DIR` or `~/.cache`) and writes the password into
it for at most 10 seconds. The terminal session opens it, removes the directory and gives the password to `sudo -v`,
then runs the command with `sudo`. If sudo refuses it, the client forgets it and asks once more.

## Remembering the sudo password

A password that you **type** is kept in memory by the sudo agent, a small process of yours that abox starts itself (`abox
sudo-agent`). It serves every later command to that box until the limit passes, `abox lock`, `abox remove`, a reboot or a
refused password. The agent locks that memory against swap, or remembers without the lock if the system refuses. A
password piped on standard input serves that command only and is never remembered. A password is keyed by the box's name
and destination, so it never serves another box.

The limit is 48 hours (`abox remember DURATION`, from 1m to 720h, or 0 for none; `ABOX_SUDO_REMEMBER` wins). A value that
does not parse remembers nothing. Any program running as you can ask the agent for a box's password, because sudo needs
the password itself ([security](security.md#credential-handling)).

## The web UI

`abox web` asks the box for its web status, checks the local port, asks the box for a one-time login link (5 minutes),
checks that it is exactly `http://127.0.0.1:<port>/#grant=…`, and holds `ssh -N -L` in the foreground (`--detach` in the
background, `web close` ends it). It opens the browser once the UI answers through the tunnel. Stopping it leaves
nothing listening. While the tunnel is open, any other user of this computer can reach its port, but the page shows
nothing without a login. On a machine without abox, `sudo abox web` on the box prints the tunnel command and a link.

While a box's tunnel is open, a second `abox web` opens no second tunnel: it gets a fresh link and uses it. `web`, `web
status` and `web close` describe what holds the port: your abox, a tunnel that abox left behind, another box's session
or something that is not abox. `web close` stops only that box's own `abox web`, `--detach` tunnel or left-over ssh, and
only a process that it confirmed holds the port.

Each registered box has a local port of its own, from 49390 (`--web-port` picks one). A port of 49380 to 49389 is a
box's own (harness, ask server, web UI, secrets proxy, gateway, your OpenCode server), which a VM on this machine can
forward here, so `abox add` refuses it and a registration inside that range moves once. A VM on this computer takes a
port from 49390 to 49399: the box's [firewall](security.md#the-firewall) lets no program of the agents answer there.

With two or more boxes and none named, `abox web` serves one page of all of them from this computer
(`cli/internal/cmds/webcmd/all.go`), which reads each box by `admin op box.glance` over ssh
([architecture](architecture.md#what-the-client-leaves-behind)). A box whose abox is too old for that read shows `its abox
needs an update`. Each box's place (this computer, your network or the cloud)
comes from the address that ssh connects to. For a box behind a jump host or VPN, set `"place": "here"`, `"network"` or
`"cloud"` in its `boxes.json` entry. The header's switcher lists the boxes, and the client looks at each box's SSH port
for at most 2 seconds, without logging in.

## Install a box, upgrade a box

`abox install user@host` takes a destination, checks that the box is Ubuntu or Debian with systemd, sudo and no abox,
sends the tree to a new `0700` directory that your account unpacks (never root), runs its `install.sh` as root over `ssh
-t` and registers the box. What you type at the installer's prompts goes to the box's terminal, and the client never
sees it. A failed install is not registered and can be run again.

The tree is a release (the same tag's `SHA256SUMS`, compared before anything is sent) or `--source`: in a git checkout,
what git tracks plus new files that are not ignored, plus `web/dist/`, never `.git` or `node_modules`. Symbolic links and
odd names are refused. It carries the box's `abox` binary, built with this machine's Go when `dist/` has none. `upgrade`
shows the box's plan and asks, `--yes` answers for scripts. If the connection drops while a root job runs, it may still be
running: the client says which directory it left and never deletes the source under it. On a bad connection, run `sudo
abox upgrade` on the box in `tmux`. The steps on the box are in [install](install.md#upgrade).

## The box's GitHub App

`abox github` is a word that the `github` extension declares, not a core command
([extensions](extensions.md#commands-and-guided-setup)). `abox -b BOX github setup` offers a new App (made on the box's
web page, so its key goes from GitHub to the box's sealed store and never to this machine), an App you have, or a token.
`--app-id N --key PATH` reads the key here and sends it on the ssh session's standard input
([install](install.md#the-github-app-at-install)).

## One connection per burst

The client shares one ssh connection between a command's short connections: a master stays open for 60 seconds after the
last, so a key passphrase is asked once. Tunnels never use it. With `ForwardAgent yes` your agent stays forwarded for
those 60 seconds. `ABOX_SSH_MUX=0` leaves nothing open and `abox disconnect` ends it. The control socket is in a
directory that only you can enter, with a path of 86 bytes at most. If that directory cannot be made safe, sharing is
skipped.

## Environment

| Variable | What it does |
|---|---|
| `ABOX_BOX` | the box a command acts on (also read from `./.env`) |
| `ABOX_SSH` | the ssh program (default `ssh`) |
| `ABOX_SSH_MUX` | `0` turns connection sharing off |
| `ABOX_NON_INTERACTIVE` | `1` never asks; the command fails or needs `--yes` |
| `ABOX_SUDO_REMEMBER` | how long a typed sudo password is remembered |
| `ABOX_OPEN` | the program that opens the login link (default `open` or `xdg-open`) |
| `ABOX_RELEASE_BASE` | a release served on **this machine** (`http://127.0.0.1:PORT/download`), to try one before it is published; anything else is refused. A box's `sudo abox update` refuses it, because its loopback is shared with the agents |
| `XDG_CONFIG_HOME`, `XDG_RUNTIME_DIR`, `TMPDIR` | where `abox/boxes.json` and the control sockets live |

## Security notes

- The client holds the registry and, in memory only, the sudo passwords you typed.
- Host keys follow your ssh configuration. A changed key stops the command and shows the `ssh-keygen -R` line.
- Everything the box says is data: the login link must have the web UI's exact form, the platform answer and a staging
  path are checked strictly, and a downloaded tree is checked for paths that leave its directory.
- A one-use login link is in the opener's command line for the moment it runs (with a foreground `abox web`, the switch
  service's `/start/<nonce>` instead). Another local user could see it, which is accepted on a single-user laptop.
  `--print` avoids it.
- A release is as trustworthy as the account that publishes it.
- The unpacked tree on the box is the login account's, `0700`. Root runs only the installer in it.
