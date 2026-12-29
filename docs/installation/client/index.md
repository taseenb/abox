---
title: The client on macOS and Linux
description: "Install the abox client on your laptop, register boxes, and how the client asks for sudo."
sidebar:
  order: 2
---

The client is the `abox` program on your laptop. It keeps a short list of boxes and runs their commands over SSH. It holds no agent code, no token and no key. It keeps a sudo password you type in memory for a time ([Sudo](#sudo)).

**Prerequisites:** macOS or Linux (arm64 or amd64) with `ssh`, and `curl` for the one-line install. See [Requirements](/docs/installation/).

## Install it

```sh
curl -fsSL https://github.com/taseenb/abox/releases/latest/download/install-client.sh | sh
abox self version
```

The script downloads `abox_<version>_<os>_<arch>` and `SHA256SUMS` from the same release, compares the SHA-256, runs the binary once, and installs it to `~/.local/bin`. It needs no root.

If your shell does not find `abox`, add the folder to your `PATH`: `export PATH="$HOME/.local/bin:$PATH"`, also in your shell's profile (`~/.zshrc` or `~/.bashrc`).

The script takes a few flags. `--prefix DIR` installs to `DIR/bin`, and `--version X.Y.Z` picks a release. When you use the pipe, pass the flags after `sh -s --`:

```sh
curl -fsSL https://github.com/taseenb/abox/releases/latest/download/install-client.sh | sh -s -- --version X.Y.Z
```

If a binary is already there, the script keeps it as `abox.prev`.

`abox self version` shows which binary this is: its version, platform and path, and whether `abox.prev` exists. `abox version` prints the version alone, with abox's badge beside it on a terminal with colour, and `abox -b BOX version` prints the box's.

The release also installs its documentation site in `~/.local/share/abox/docs`. With `--prefix`, the site is in `DIR/share/abox/docs`. `abox update` keeps it current. `abox docs` serves it on `127.0.0.1` until you press Ctrl-C, and asks whether to open it in your browser. `abox docs --print` prints the address only.

## The limit of the check

The checksum proves the download is intact and is the file that was published. It does not prove who published it. To be sure, build it yourself. This needs Go and Node:

```sh
git clone https://github.com/taseenb/abox
bash scripts/build.sh --host
```

Run the second line from inside the cloned folder. It writes the binary to `dist/abox_VERSION_OS_ARCH`. Install it with `install -m 755 dist/abox_VERSION_OS_ARCH ~/.local/bin/abox`.

## Register a box

```sh
abox add prod admin@box.example.com
abox list
```

The destination is anything `ssh` accepts: `user@host`, `user@host:2222`, a host name, or an alias from `~/.ssh/config`. Use an alias for a jump host or a special key. abox contacts nothing when you add a box, and ssh checks the host key.

Register as many boxes as you have. Each has its own repositories, keys and limits.

![A laptop connected to three boxes: a VM on the same computer, a PC on the network and a server in the cloud. Each box has the code of its repositories, and its own runs.](/docs/art/boxes-light.svg)

A box name has lower-case letters, digits and hyphens, starts with a letter, and has at most 32 characters. It cannot be an `abox` command word, such as `status` or `web`.

| Command | What it does |
|---|---|
| `abox show prod` | Show one box |
| `abox remove prod` | Forget a box. The box itself is untouched. |
| `abox remove prod --purge` | Forget a box, and delete what your computer keeps for it. |
| `abox purge prod` | Delete what your computer keeps for a box, also after you removed it. |
| `abox default prod` | Make it the default box |
| `abox default --unset` | Clear the default |
| `abox add prod admin@box.example.com --web-port 49395` | Choose the local port of the web UI tunnel |
| `abox disconnect` | End the connection that abox keeps open between commands |

## See every command

`abox commands` lists every command, where it runs and its options. A command runs on the `box`, on this machine (`client`), on `both`, or `anywhere`, which means on this machine or on the box when you choose one. `--all` also lists the hidden commands. `--json` prints the list for scripts. `abox` alone prints the common commands by topic. `abox help all` prints every command. A group's name alone prints that group's commands (`abox secret`). `-h` after a command prints its options and examples (`abox status -h`).

## Commands that ask

A command that asks a question (`abox -b prod ext add mise`, `abox -b prod model`) runs on the box's terminal over `ssh -t`, so what you type never passes through the client. A choice filters as you type. The list narrows to the names that contain your text, and Backspace widens it again. Enter chooses, and Esc or Ctrl-C cancels. When you cancel, the client prints nothing more and exits with 130. The hints at the end of such a command are written for this machine. They show `abox -b prod doctor`, not `sudo abox doctor`.

For a script, add `--json`: the command then runs on the box without a terminal and prints one JSON object and nothing else. Add `--yes` to answer any question the command would ask. `abox auth set` and `abox provider login` ask for a secret, so `--json` refuses them. Give the value with `--secret-file PATH` instead. The file is read on your laptop. For `abox auth set`, it holds one `NAME=value` per line. For `abox provider login`, it holds a `provider_<id>=KEY` line.

## Sudo

When a box command needs root, the client asks for the sudo password, without echo. It checks the password with `sudo -v` and sends it on standard input only. For the commands that use the box's terminal, such as `abox -b prod ext add`, the client also asks for the password. It hands the password to sudo on the box, so sudo does not ask there.

You type it once. The client keeps it in memory for 48 hours by default. Every later command to that box, from any of your terminals, uses it without asking. `abox config edit` uses it too.

```bash
abox remember          # how long it is remembered, and which boxes are remembered now
abox remember 12h      # remember for 12 hours (30m, 48h; from 1m to 720h)
abox remember 0        # remember nothing: a typed password serves its command only
abox lock              # forget every remembered password now
abox lock prod         # forget prod's only
```

If the box stops accepting the remembered password, the client tells you and asks again. A password that you pipe on standard input is used for that command only and is never remembered. `ABOX_SUDO_REMEMBER` (`12h`, `0`, ...) sets the time and takes priority over `abox remember`.

A small process of yours keeps the password. It never writes the password to disk. It locks the memory that holds the password, so the system does not write it to swap. If the system refuses that lock, the process still remembers the password. It forgets the password when the time is up, at `abox lock`, or at a reboot. Any program running as you could ask that process for the password, so run `abox lock` when you leave the machine. See [How abox protects you](/docs/security/how-abox-protects-you/#sudo).

## When a command fails

| You see | What to do |
|---|---|
| `could not reach prod` | The box is off or unreachable, or SSH refused you. `ssh -v user@host` shows why. |
| `REMOTE HOST IDENTIFICATION HAS CHANGED` | The box has another host key. If you reinstalled it, run the `ssh-keygen -R` line that abox shows. If not, stop: another machine may be answering. |
| `sudo on prod needs a password` | The command had no terminal to ask on, or `ABOX_NON_INTERACTIVE=1` is set. Run it from a terminal, or give the password on standard input. |
| `not installed on prod, or it is not on the PATH` | Install it with `abox install`. If it is installed, add `/usr/local/bin` to `secure_path` in the box's sudo configuration. |
| `prod's page was not opened` | Another program holds the box's local web port. The lines above the error name it and say how to free the port. If you can't free it, run `abox remove prod`, then `abox add prod admin@box.example.com --web-port PORT` with the free port that the `Move it` line names. |

**Next:** [Install a box](/docs/installation/install-a-box/)
