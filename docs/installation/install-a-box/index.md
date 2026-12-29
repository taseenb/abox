---
title: Install a box
description: "Install abox on a Linux computer or VM over SSH from your laptop, interactively or scripted, and what it creates."
sidebar:
  order: 3
---

One command on your laptop installs a box. The client checks the computer or VM, sends abox to it, runs the installer there as root, registers the box, and offers to add a repository.

**Prerequisites:** the client installed ([The client on macOS and Linux](/docs/installation/client/)), a computer or VM that meets the [Requirements](/docs/installation/) and that you can SSH into as an admin account with sudo, and an API key or a subscription for your models. Claude takes an Anthropic API key or your own Claude subscription sign-in. OpenCode takes one key for each provider, including the key of a subscription plan, and no subscription sign-in.

## Run it

Log in as the admin account, not as root:

```sh
abox install admin@box.example.com
```

The box gets the same release as your client. For another one, add `--release VERSION`: the [releases page](https://github.com/taseenb/abox/releases) lists all of them.

Or install from a checkout of abox on your laptop:

```sh
bash scripts/build.sh                                # in the checkout: the binaries and the web UI
abox install admin@box.example.com --source DIR
```

Give `--release VERSION` or `--source DIR`, but not both. A client that you built yourself is no release, so it needs one of them.

Useful options:

| Option | What it does |
|---|---|
| `--name prod` | The box's name on your laptop (default: the first label of the host name) |
| `--repos owner/one,owner/two` | Repositories to set up |
| `--ext ID` | Add an extension. Repeat the option to add more. The IDs are those of the release's extensions, such as `docker`, `hindsight` and `mise` |
| `--ext none` | Add no extension but the harness, not even GitHub. You cannot use it with `--ext ID`. Add an extension later with `abox ext add ID` |
| `--harness ID[,ID]` | The harnesses to add, each an extension: `claude-code` (Claude), `opencode` (OpenCode), or both. Runs that name no harness use the first. Without it, the installer asks (below). `--harness none` installs no harness, and no work starts until you add one with `abox ext add ID` |
| `--option ID.KEY=VALUE` | Set an option of an extension that the install adds. To change an extension that a kept configuration already holds, use `sudo abox ext set` after the install |
| `-v`, `--verbose` | Print the installer's whole log as it runs, beside the steps |

## A box with no extension

`--harness none --ext none` installs a box with no extension. It passes its doctor with warnings. `abox status` and the web's Overview say what to add. Add a harness and a repo host with `abox ext add ID` (`claude-code` or `opencode`, then `github`) or in Configuration > Extensions. A box with no harness has no admin tree (`~/.abox/<harness>`) until you add one.

## What happens

1. The client checks the computer or VM: Ubuntu or Debian with systemd, sudo available, and abox not already installed. If abox is installed, use [upgrade](/docs/installation/upgrade-and-uninstall/) instead.
2. It fetches the release and checks it, and then sends it to a new directory on the box that only you can use.
3. It runs the box's installer as root through `ssh -t`. The client asks for the sudo password and hands it to sudo on the box ([remembered in memory](/docs/installation/client/#sudo), never on disk). You type the keys that the installer asks for on the box's terminal, so the client never sees them.
4. It registers the box on your laptop, asks each added extension's setup question (GitHub's is `Connect the box to GitHub now?`; [Connect the box](/docs/installation/github-app-or-token/#connect-the-box)), and then offers the repository wizard. A box not connected to GitHub yet is a warning at the end of the install, not a failure.

## What it prints

The install prints one line for each step, then a short summary. The first three lines are the client's. The rest is the box's installer, drawn on your terminal. A fresh install ends like this:

```text
✓ Checked admin@box.example.com · ubuntu 24.04, amd64, systemd: no abox yet
✓ Downloaded abox v0.44.0 · checked against its SHA256SUMS
✓ Sent abox 0.44.0 (21MiB) to box
✓ Preflight · 11 ok, 6 to do
✓ Accounts · abox, abox-agent, abox-dev, abox-web
✓ Host packages
✓ Tool tree · Node 26.15.1
✓ Runtime check
✓ Models · anthropic/claude-opus-5-5
✓ Credentials
✓ Agent services
✓ Web UI · 127.0.0.1:49381
✓ Admin configuration
! GitHub: not connected yet. Run sudo abox github setup
! Final check: the doctor found 6 warnings. See them with sudo abox doctor
abox 0.44.0 is installed in /opt/abox and runs as the service account abox. Open the web UI with sudo abox web.
The box is on standby until you add a repository. Run sudo abox repos add, then sudo abox standby off
log: /var/log/abox/install-20261204T091500Z.log
abox 0.44.0 is installed on box (ssh admin@box.example.com), registered as box
```

A `!` line is a warning to act on, not a failure. The `sudo abox ...` commands in the installer's lines are for a terminal on the box. From your laptop, type `abox ...` without `sudo`. The client then lists [what comes next](#what-comes-next).

The install log on the box, `/var/log/abox/install-<timestamp>.log`, always holds every line that the installer wrote. `-v` prints those lines on your terminal as they are written, beside the steps.

A failed step ends in `✗`. It is followed by the step's own details (the lines that the step wrote), the error, the log's path and what to run next:

```text
✗ Host packages
abox: could not install the packages ca-certificates curl git rsync gnupg apt-transport-https libatomic1 nftables
Details:
E: Unable to locate package rsync
abox: the install failed (exit 1). Log: /var/log/abox/install-20261204T091500Z.log
Next: run the same install again to repair the box. Or run sudo abox doctor --fix, or sudo abox uninstall.
```

## What the installer asks

- Which harnesses the box runs, Claude, OpenCode or both, when you give no `--harness`. Type their numbers, such as `1` or `1,2`. With both, it asks which one a run uses when its `/abox` line names none. A box that already runs a harness is not asked. Without a terminal, the install adds OpenCode and says how to add Claude.
- The default model and an optional small model. The box needs the default model to start work. Write each model as `provider/model`, optionally with `#variant`. Claude accepts `anthropic/...` models only.
- Each provider's API key. Press Enter to skip a key and add it later with `sudo abox provider login PROVIDER`. With Claude, you can sign in later with `abox claude login` instead of using an Anthropic key. See [Harnesses](/docs/how-to/harnesses/).
- Whether to enable Memory. It asks this only without `--ext`, and only once a model key is set.

Without a model or a key, the box installs, warns you, and starts no work.

The install adds the harnesses you chose and the `github` extension once for each box. All of them are `elevated`. The install does not ask for your consent. It writes what each one may do to the install log, and prints it only with `-v`. Docker is installed only if an extension you chose needs it.

## Scripted installs

Use `--non-interactive` with `--credential NAME=PATH`. PATH is a file **on the box** that holds the value alone. From the laptop, the install refuses `-`. Example names are `github_app_key`, `github_token` and `provider_openrouter`.

```sh
abox install admin@box.example.com --non-interactive --credential provider_openrouter=/home/admin/openrouter.key
```

This install has no default model, because `abox install` asks for it and has no option for it. Set it afterwards, then connect GitHub, add a repository and yourself, and start the box:

```sh
abox model set default PROVIDER/MODEL
abox github setup
abox repos add
abox people add NAME github:YOUR_LOGIN
abox standby off
```

Without `--harness`, a scripted install adds OpenCode.

## What comes next

The install ends with its next steps, which it reads from the box. It names a missing harness or repo host first. For each one, it shows the commands that add it, such as `abox -b BOX ext add github`, joined with "or". For the default box, the command is `abox ext add ID`. A box installed with `--harness none --ext none` misses both. The install itself asks you to connect GitHub and to add a repository. When it does not ask, such as with `--non-interactive` or `--repos`, the next steps show `abox -b BOX github setup` if GitHub is not connected, and `abox -b BOX repos add` if there is no repository. They show `abox -b BOX standby off` when the box is on standby. It then shows `abox -b BOX doctor` and `abox -b BOX web`. When the box cannot be read, it shows only the last two.

## Install on the box itself

Download and unpack the release on the box ([how](/docs/installation/#the-box)), then run its installer there:

```sh
sudo ./install.sh
sudo abox github setup
sudo abox repos add
sudo abox doctor
sudo abox standby off
```

The installer asks the same questions, but it does not offer to connect GitHub. It asks `Add a repository? [Y/n]` at its end only when the box is already connected, for example with `--credential`. Otherwise, it names the setup command to run first. To use the box from your laptop, register it there with `abox add NAME admin@box.example.com`.

## If it fails

A failed install is not registered, and running it again repairs it. If your connection drops, the install may still be running. First register the box under a name, and then check it:

```sh
abox add BOX admin@box.example.com
abox status
abox doctor
abox logs
```

## What it creates

- `/opt/abox`, `/etc/abox`, `/var/log/abox` and `/var/lib/abox` on the box.
- `/usr/local/bin/abox`, the box's `abox` command.
- The accounts `abox`, `abox-agent`, `abox-dev` and `abox-web` ([Accounts on the box](/docs/get-started/concepts/#accounts-on-the-box)).
- `~/.abox/config.json`, your own file, with mode 0600 and no secrets in it.
- The units `abox-agentd` and `abox-web`, with their helpers: sockets, the git gateway and the backup timer. The web UI listens on the box's `127.0.0.1:49381`.
- The harness's unit (`abox-opencode.service`, or `abox-claude-code.service` for Claude). It is a system unit that runs as the agents' account.
- The install log, `/var/log/abox/install-<timestamp>.log`.

**Next:** [The GitHub App or a token](/docs/installation/github-app-or-token/)
